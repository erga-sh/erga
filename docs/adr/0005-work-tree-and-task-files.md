# ADR-0005: work tree and task files

- status: accepted
- date: 2026-12-03

## context

erga needs a working state that humans and agents can read and edit, that `add`, `commit`, and `diff` can operate on, and that any agent can use without an adapter. the questions are where it lives, how repositories, tasks, branches, and work trees relate, and which formats it uses.

## concepts

these concepts are distinct. no operation changes one of them as a hidden side effect of another.

| concept | meaning | cardinality |
|---|---|---|
| repository | a store of work: one project or collection of tasks | holds many tasks |
| task | a unit of work, identified by a task id | has one or more branches |
| branch | a line of history of exactly one task | belongs to one task |
| commit | a snapshot of one task's state | belongs to one task |
| work tree | the editable state of one checked-out branch | one per repository at first; more later |
| session | one agent run, captured separately | referenced by commits |

## options

### location

1. **`.erga/work/`:** inside the erga directory. hidden from casual listings, but readable by agents. one directory to exclude from the code repository.
2. **a visible top-level directory** such as `work/`: more discoverable, but clutters the project and is easily committed to the code repository.

### tasks per work tree

1. **one task per work tree, many tasks per repository:** a work tree shows one branch, a branch carries one task, and a repository holds many tasks on different branches.
2. **many tasks per work tree:** a directory per task. every commit can mix tasks, and branching an approach for one task branches all of them.

### formats

1. **Markdown for prose, JSON for metadata:** Markdown is what agents and reviewers read best and diffs well. JSON is in Go's standard library and has no ambiguity.
2. **Markdown with YAML front matter:** one file per concept, but requires a YAML dependency and YAML's parsing pitfalls.
3. **a single structured file:** easy to validate, but poor for agents to edit and for humans to review.

## decision

recommendation: location 1, tasks per work tree 1, formats 1.

### work tree

- the work tree is `.erga/work/`. its path is a property of a repository handle in the code, never a global constant, so that more work trees can be added later.
- one work tree shows one branch at a time. working on two branches means switching between them; it does not allow simultaneous edits.
- parallel work by several agents needs several work trees, each with its own `HEAD` and index over a shared store, as `git worktree` does. this is out of scope for the first milestones, and nothing in M1 to M4 may prevent it.
- the storage interface addresses `HEAD` and the index through a work tree handle, even while there is only one work tree. per-work-tree state must never be assumed to be repository-wide.

### tasks and branches

- `erga init` creates a repository and its first task on branch `main`.
- `erga task new <title>` (M4) creates a new task: a new task id and a new branch without parents, named after the task, and switches to it.
- `erga branch <name>` creates an alternative line of the current task. the new branch keeps the task id.
- a commit that changes the task id in `task.json` is rejected. a task id changes only through `task new`.
- tasks have independent histories: the first commit of a task has no parent.
- creating or switching tasks never discards uncommitted work. like `git switch`, the command refuses when the work tree has changes that would be lost, and says how to keep them.
- merging or cherry-picking between branches of different task ids is rejected by default. reusing work across tasks is a separate feature, to be designed when it is needed.

### task files

the task files are listed in [spec/CORE.md](../../spec/CORE.md#task-files). only `task.json` and `task.md` are required.

- Markdown files are free-form, with one convention: in `plan.md`, steps are Markdown task list items. `- [ ]` is an open step and `- [x]` a completed one. tools that list open steps, such as capsule export, rely on this convention only.
- a task must be resumable from its work tree alone. anything a successor needs, including a summary of what a session did, belongs in the task files, not only in a session.

### JSON formats and schemas

- `task.json`:

  ```json
  {
    "version": 1,
    "id": "t_01JD6X3Q8Y9K2M4N5P6R7S8T9V",
    "title": "fix login timeout",
    "status": "in_progress",
    "created_at": "2026-12-03T21:00:00Z",
    "updated_at": "2026-12-03T22:30:00Z"
  }
  ```

- every JSON format erga defines has a JSON Schema in `spec/schemas/`, versioned with the format. the schema is normative, so that tools in other languages, such as a capsule viewer, do not depend on erga's Go code.
- the Go implementation validates with its own code; the erga binary does not include a schema library.
- tests keep the two from drifting apart. every fixture in `spec/schemas/examples/valid/` must pass both the JSON Schema and the Go validator, and every fixture in `invalid/` must fail both. the schema check needs a JSON Schema validator in tests: a test-only Go dependency, chosen and justified in the first issue that adds a schema. it is not compiled into the binary.
- schemas are written together with the first code that reads or writes the format.

### artifacts

| kind | where | travels with the task |
|---|---|---|
| embedded | a file under `artifacts/` | yes |
| external reference | an entry in `artifacts.json` with URI, media type, size, and SHA-256 | no: only the reference travels, and the receiver may not have access |

- `artifacts.json`:

  ```json
  {
    "version": 1,
    "artifacts": [
      {
        "name": "load test results",
        "uri": "s3://bucket/results.parquet",
        "media_type": "application/vnd.apache.parquet",
        "size": 1048576,
        "sha256": "…"
      }
    ]
  }
  ```

- capsule export reports which artifacts are embedded and which are references only.
- storing large artifacts by content hash outside the work tree is deferred until a task needs it.

## consequences

- every agent that can read files can continue a task, with or without an adapter.
- the task model needs no new dependency.
- until work trees exist, a project has one task checked out at a time, and two agents cannot edit the same repository's tasks in parallel.
- M6 merges operate on Markdown and JSON files with per-file rules, within one task.
- the test suite has one dependency that the binary does not.
