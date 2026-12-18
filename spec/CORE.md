# core concepts

status: draft. decisions referenced here are recorded in accepted ADRs.

this document defines the concepts every other specification and every implementation uses. when another document uses one of these terms, it means exactly what is defined here. the key words "must", "must not", "should", and "may" are used as described in RFC 2119.

## overview

```
repository
├── store        objects and refs (history)
├── work tree    the current task state, as files
├── index        the staged snapshot of the work tree
└── sessions     captured agent sessions (local, private)
```

a user or an agent edits the **work tree**, stages changes into the **index**, and records them as a **commit**. commits form a history on **branches**. agent activity is captured as **sessions**, which commits may reference. a **capsule** packages a task's state for another agent or machine.

repository, task, branch, commit, work tree, and session are distinct concepts. no operation changes one of them as a hidden side effect of another (ADR-0005).

## repository

a repository is a directory managed by erga. it is created by `erga init`.

- a repository consists of the erga directory, named `.erga`, and the work tree inside it (ADR-0005).
- `-C <path>` sets the starting directory. when `ERGA_DIR` is unset, erga searches that directory and its parents and uses the nearest `.erga`. when `ERGA_DIR` is set, it disables discovery and selects the erga directory directly. relative values are resolved from the starting directory, and an empty value selects no repository.
- `erga init` in a directory inside an existing repository creates an independent repository if the target directory has no `.erga` of its own.
- on Unix, a new repository is private by default. erga initializes its directories with mode `0700` and files with mode `0600`. on Windows, session storage has additional protection requirements described under [session](#session).
- a repository may live inside a Git working tree, but it must not require one.
- a repository holds one store, many tasks, and zero or more sessions. at first it has one work tree with one index; later versions may add work trees, each with its own `HEAD` and index.

## store

the store holds immutable objects addressed by content and mutable refs that name them.

- objects are immutable. an object id is derived from the object's content.
- refs are mutable names that point to commits: branches, tags, and `HEAD`.
- the storage format is defined by ADR-0003. nothing outside the storage package may depend on the format.

## work tree

the work tree is the set of files that describes the work at the current point in history. humans and agents read and edit it directly.

- the work tree is the `work/` directory inside the erga directory (ADR-0005). `erga init` names that directory `.erga`, so the usual path is `.erga/work/`. the work tree of the selected directory, including one named by `ERGA_DIR`, is that directory's `work/` subdirectory.
- the work tree shows one branch at a time, and therefore one task.
- the work tree contains the task files defined in [task files](#task-files) and any artifacts the task tracks.
- a task must be resumable from its work tree alone, without any session.
- erga must not modify the work tree except as a direct result of a command such as `init`, `restore`, or `switch`.

## index

the index is the snapshot that the next commit will record. `erga add` copies work tree changes into it, and `erga commit` records it. the semantics match Git's index.

## task

a task is a unit of work with an objective and acceptance criteria, described by the task files in the work tree.

- a task has a stable **task id**, assigned when the task is created and preserved across commits, branches, capsules, and repositories.
- a task has a **status**: `open`, `in_progress`, `blocked`, `done`, or `abandoned`.
- a repository holds many tasks. each branch carries exactly one task (ADR-0005).
- `erga init` creates the first task. `erga task new` creates another task: a new task id on a new branch without parents.
- `erga branch` creates an alternative line of the current task and keeps its task id. this is how erga represents "the same task with different agents".
- a commit that changes the task id in `task.json` is rejected.
- tasks have independent histories: a task's first commit has no parent.
- creating or switching tasks never discards uncommitted work.
- merging or cherry-picking between branches of different tasks is rejected by default.

### task files

as decided in ADR-0005, the work tree contains:

| path | format | purpose | written by |
|---|---|---|---|
| `task.json` | JSON | task id, title, status, timestamps | erga, on request |
| `task.md` | Markdown | objective, context, constraints, acceptance criteria | human or agent |
| `plan.md` | Markdown | steps and their progress | agent |
| `decisions.md` | Markdown | decisions with reasons and rejected alternatives | agent |
| `handoff.md` | Markdown | the brief for whoever continues the task | the agent that stops working |
| `artifacts/` | any | small artifacts tracked with the task | human or agent |
| `artifacts.json` | JSON | references to artifacts that are not stored | human or agent |

- erga validates `task.json` and `artifacts.json` against the schemas in `spec/schemas/`.
- version 1 rejects unknown fields, including fields inside artifact entries. field names are case-sensitive. all fields listed as required by the schemas must be present and non-null.
- task timestamps use RFC 3339 with a known UTC offset (`Z`, `z`, or `+00:00`) and seconds from `00` through `59`. generated timestamps use `Z`.
- external artifact references use absolute URIs and 64 hexadecimal digits for the SHA-256 digest. size is a byte count from 0 through 2⁶³ − 1. an empty list of references is valid.
- erga writes these JSON files with two-space indentation, a stable field order, and a final newline.
- Markdown files are free-form; the headings recommended by the generated templates are conventions, not requirements. one convention is relied on: in `plan.md`, `- [ ]` marks an open step and `- [x]` a completed one.
- missing optional files are not an error. only `task.json` and `task.md` are required.

## commit

a commit records a snapshot of the work tree together with metadata. a commit is immutable.

a commit contains:

- **tree:** the snapshot of the work tree.
- **parents:** zero or more parent commits.
- **message:** a human-readable description.
- **author:** the human identity on whose behalf the work was done, and a timestamp.
- **committer:** the identity that recorded the commit, and a timestamp. see [commit identity](CLI.md#commit-identity) for resolution of both signatures.
- **kind:** `manual` (created by an explicit command), `checkpoint` (records a meaningful step with `erga commit --kind checkpoint`, which agents run as part of the [work protocol](AGENT.md#work-protocol)), or `handoff` (created by a handoff).
- **agent provenance** (optional): the agent name, agent version, model, and session ids that produced the change.
- **code reference** (optional): the state of the source code when the commit was made. see [code reference](#code-reference).

the term **checkpoint** in user-facing text means a commit, typically one of kind `checkpoint`. erga does not have a separate checkpoint object.

commit metadata is encoded as trailers at the end of the commit message, which are its only source of truth (ADR-0003). version 1 keys:

| key | values | meaning |
|---|---|---|
| `Erga-Version` | one | metadata schema version, `1` |
| `Erga-Kind` | one | `manual`, `checkpoint`, or `handoff` |
| `Erga-Task` | one | task id |
| `Erga-Agent` | zero or more | user-supplied agent names or `<adapter>` with an optional `/<agent version>` from linked sessions |
| `Erga-Model` | zero or more | each distinct model id in the linked sessions |
| `Erga-Session` | zero or more | linked session ids |
| `Erga-Handoff-To` | zero or one | target agent, on `handoff` commits |
| `Erga-Code-Commit` | zero or one | base commit of the code reference |
| `Erga-Code-Branch` | zero or one | code branch |
| `Erga-Code-Dirty` | zero or one | `true` or `false` |
| `Erga-Code-Snapshot` | zero or one | reserved for code snapshots (ADR-0004) |
| `Erga-Code-Remote` | zero or more | sanitized remote URLs |
| `Erga-Code-Root` | zero or more | root commit ids |
| `Erga-Code-Path` | zero or one | path to the code working tree relative to the erga repository root, using `/` as the separator |

values are single-line. nested or large data belongs to session records, not to commit metadata. a manually supplied `Erga-Agent` is unverified attribution and needs no linked session. erga records the name as given, without inventing a version, model, or session id. names must be nonempty and contain no line breaks, control characters, or leading or trailing whitespace. omit `Erga-Agent` when there is no attribution. `Erga-Agent` and `Erga-Model` summarize who contributed to a commit; they do not attribute individual changes. per-change attribution lives in session records. [AGENT.md](AGENT.md#linking-to-commits) specifies selection and attribution from linked revisions.

## branch, HEAD, tag

- a **branch** is a movable ref to a commit. committing on a branch advances it.
- **HEAD** names the current branch, or a commit when detached.
- a **tag** is a fixed ref to a commit.
- these behave as in Git. the default branch is `main`.

## session

a session is the record of one run of an agent, captured by an agent adapter (see [AGENT.md](AGENT.md)).

- a session has an erga session id and, where available, the vendor's own session id.
- capture stores the **normalized** form defined in [AGENT.md](AGENT.md#normalized-session) by default. it retains a **raw** copy only with explicit opt-in, exactly as the vendor wrote it. erga never modifies or deletes the vendor original.
- on Unix, erga protects session directories with mode `0700` and files with mode `0600`. on Windows, each object is owned by the user SID of the effective capture token. its DACL is protected from inheritance and contains one explicit allow entry granting full access to that SID on that object. it contains no inherited entries and grants no access to any other SID, including SYSTEM or Administrators as separate principals. these requirements cover `.erga/sessions/`, every directory below it, the catalog, session files, and temporary files.
- on Windows, supply the security descriptor when creating each object, before writing any sensitive bytes. read back the owner and DACL from the created object before use and verify the owner SID, protected flag, and entries. verify existing objects before using them and verify replacements before publication. a null or missing DACL, an unexpected entry, or a filesystem that cannot enforce or report the required state fails verification. if erga cannot establish or verify the required protection, capture exits with code 1, leaves no partial session or link, and preserves any previous complete capture.
- sessions live outside the work tree in `.erga/sessions/`. erga never stages or commits captured transcripts into either Git object store. commit metadata references sessions by id. this guarantee covers erga-managed storage. users or agents can still copy sensitive text into versioned files.
- `session rm` deletes one session's erga-owned local data and nothing else: every file under `.erga/sessions/<id>/`, that id's catalog record, and every pending link for that id on every task. it writes no tombstone, removed-session record, or deletion history, and it does not scan or rewrite commits, trailers, or vendor transcripts. a later capture of the same vendor run creates a new erga session id. commands that read sessions use the missing-contents behavior in [CLI.md](CLI.md#erga-session-rm-id---json). the original vendor transcript, backups, and file system snapshots stay in place, an active session can be captured again, and deletion is not secure erasure. M2 has no automatic retention policy.
- a session is never required to continue a task. what a successor needs is written into the task files.
- both forms are sensitive local plaintext. capture does not redact them. diagnostics and errors must never include transcript contents.
- `push` never transfers sessions. M3 capsule export can include normalized sessions only after explicit opt-in, an export preview, secret scanning, and redaction. see the [threat model](../docs/THREAT_MODEL.md).

## artifact

an artifact is a file the task produces or depends on, other than the task files.

- an **embedded** artifact is a file under `artifacts/`. it is versioned like any other work tree file and travels with the task.
- an **external reference** is an entry in `artifacts.json` with URI, media type, size, and SHA-256 digest. erga does not store its content, and a receiver may not be able to access it.
- an external artifact URI must have no userinfo. a username alone, a username with a password, or an empty userinfo component is invalid.
- source code is not an artifact. it is referenced through the code reference.

## code reference

a code reference records the state of an associated source repository at commit time (ADR-0004).

- **identity hints:** the sanitized remote URLs and the root commit ids of the code repository. code remote hints omit user information, URL queries, and fragments. root commit ids come from the checked-out commit, branches, remote-tracking branches, and tags. the hints help find the same repository on another machine, but are not stable identifiers (forks, shallow clones, and changed remotes all break them).
- **location:** the path of the code repository relative to the erga repository, resolved again on each machine.
- **state:** the base commit (`HEAD`), the branch, and whether the working tree had staged, unstaged, or untracked changes, excluding `.erga/`. the branch is absent when `HEAD` is detached and the base commit is absent before the first commit. for submodules, the code reference records changes to the checked-out commit and the staged gitlink. from M3, a dirty state may also record a code snapshot.
- when erga cannot match a code reference to exactly one local repository, it says so and does not guess. an explicit user mapping settles it.
- a matching path alone does not establish identity. before code recovery or any other operation that can change or discard code, erga verifies that the repository matches the reference's identity hints, or is confirmed by an explicit user mapping, and refuses otherwise.
- a code reference is **recoverable** when erga recorded enough to reconstruct the code: it is clean, or it has a snapshot. it is **available** when the referenced objects exist on this machine: in M1, when its recorded Git commit, with its tree, exists locally. the two are independent, so a dirty reference without a snapshot is not recoverable but may be available. erga shows both wherever it shows a code reference.
- erga does not store source code. without `--code`, it never changes the code repository's working tree, index, branches, or `HEAD`. from M3 it may add snapshot objects, and it may create and delete erga-owned direct refs under `refs/erga/snapshots/`, only through Git's native ref transactions. it deletes such a ref only on explicit snapshot removal or to roll back the ref that a failed capture attempt created ([ADR-0010](../docs/adr/0010-code-snapshot-ref-lifecycle.md), [CODE](CODE.md#snapshot-ref-transactions)). snapshots are shared only by an explicit command.
- erga accesses the code repository through the `git` executable. it checks that `git` is available when a command needs it, and without it, records no code reference and warns.

## handoff

a handoff is the act of passing a task from one agent to another.

- the handoff brief is the contents of `handoff.md` at the handoff commit.
- a handoff creates a commit of kind `handoff` that records the source agent and the intended target agent.
- the brief must be understandable without erga installed. see [AGENT.md](AGENT.md#handoff).

## capsule

a capsule is a single file that packages a task's state for transfer. see [CAPSULE.md](CAPSULE.md).

## remote

a remote is another repository that this repository exchanges commits with, using `push`, `pull`, `fetch`, and `clone`. remote semantics are specified in milestone M5.

## identifiers

| identifier | form | example |
|---|---|---|
| object id | defined by the storage backend; displayed as lowercase hex | `3f1c9a2…` |
| task id | `t_` followed by a 26-character ULID | `t_01JD6X3Q8Y9K2M4N5P6R7S8T9V` |
| session id | `s_` followed by a 26-character ULID | `s_01JD6X4A1B2C3D4E5F6G7H8J9K` |

ULIDs sort by creation time and are generated without coordination. task ids use the lowercase prefix `t_` and accept uppercase, lowercase, or mixed-case Crockford base32 in the ULID. erga normalizes the ULID to uppercase when reading, writing, or comparing task ids. task ids generated within one process are ordered even within the same millisecond.

## revisions

commands that accept a revision resolve it to a commit id. the supported forms are a full object id, a unique abbreviated object id of at least 4 hexadecimal characters, a branch or tag name, `HEAD`, and the suffixes `~n` and `^n`. suffixes may be combined and are applied from left to right, for example `main~2^2`. this is a subset of Git's revision syntax with the same meaning. hexadecimal digits may be either case.

an abbreviated id is matched against every object. when several objects match, resolution fails and the error lists those objects' full ids. a full object id names that object. an annotated tag, named or addressed by its object id, peels to the commit it tags. a tree or a blob does not resolve to a commit.

`~n` is the nth first-parent ancestor, and `~` means `~1`. walking past the root commit is an error, distinct from an unknown revision. `^n` selects parent n, counting from 1, and `^` means `^1`. `^0` and `~0` are the commit itself. a parent that `^n` asks for and that the commit does not have is an unknown revision.

`HEAD` is the work tree's `HEAD`. when that branch has no commits yet, `HEAD` is an unknown revision.

a name that is already a full ref, such as `refs/heads/main`, is that ref. a short name is resolved by the first ref that exists, in this order, which is Git's short-name order from gitrevisions:

1. `refs/<name>`
2. `refs/tags/<name>`
3. `refs/heads/<name>`
4. `refs/remotes/<name>`

when a short name is both a ref and an abbreviated object id, the ref is used. a name that is both a branch and a tag resolves to the tag, because `refs/tags/<name>` is tried before `refs/heads/<name>`. a full object id is the object even if a ref has the same name.

## concurrency

several agents may run erga commands in the same repository at the same time. every command that writes to the store, the index, or refs must hold the repository lock (`.erga/lock`). it holds the lock across its whole sequence of reads, checks, and writes, for example from validating the task to updating the branch in `erga commit`, so that no other command can change what it checked before it writes. a command that cannot acquire the lock fails with a clear message rather than waiting indefinitely.
