# architecture

status: draft. concepts are defined in [spec/CORE.md](../spec/CORE.md).

## shape

erga is a single Go binary built as a modular monolith ([ADR-0002](adr/0002-go-modular-monolith.md)). components have their own packages and interfaces, but they run in one process. there are no services, daemons, or databases to operate.

```mermaid
flowchart TB
    subgraph agents[agents]
        cc[Claude Code]
        cx[Codex]
        ag[Antigravity]
        lo[local agent]
    end
    agents --> adapter[agent adapters<br/>capture · normalize · launch]
    cli[cli] --> core
    adapter --> core
    subgraph core[erga core]
        repo[repository]
        task[task]
        session[session]
        capsule[capsule]
        recovery[recovery]
        privacy[privacy]
    end
    core --> storage[storage]
    storage --> local[(local store)]
    storage --> git[(Git backend)]
    core --> transport[transport]
    transport --> remote[(remote repository / registry)]
```

## packages

| package | responsibility | may import |
|---|---|---|
| `cmd/erga` | process entry point: parses nothing itself, calls `cli.Run` | `internal/cli` |
| `internal/cli` | commands, flags, help, human and JSON output, exit codes | every domain package |
| `internal/repository` | discovery, `init`, configuration, repository locking, local session storage, and operations that combine work tree, index, and store | `storage`, `storage/gitstore`, `task`, `session`, `code`, `lock`, and `golang.org/x/sys/windows` for session permissions and file replacement |
| `internal/storage` | snapshots, commits with erga metadata, refs, and the index, behind an interface in erga's own terms | standard library and `lock` only |
| `internal/storage/gitstore` | the Git implementation of the storage interface (ADR-0003) | `storage`, `lock`, the Git library |
| `internal/diff` | unified diffs in the format of `git diff`, from file versions that `storage` lists and reads | `storage`, `github.com/sergi/go-diff` |
| `internal/code` | the associated code repository: discovery, code references, exclusion, and later snapshots (ADR-0004); uses the `git` executable | standard library only |
| `internal/task` | the task model, `task.json` and `artifacts.json` validation, task file templates | standard library only |
| `internal/session` | the normalized session model, reading and writing JSON Lines | standard library only |
| `internal/agent` | the adapter interface, the adapter registry, and the work protocol text | `session`, `task` |
| `internal/agent/<name>` | one adapter per agent tool | `agent`, `session` |
| `internal/capsule` | capsule export, import, inspection, and `HANDOFF.md` generation | `repository`, `task`, `session`, `privacy` |
| `internal/recovery` | restore, reset, revert, and reflog semantics | `repository`, `storage` |
| `internal/privacy` | secret detection and redaction | standard library only |
| `internal/lock` | the repository lock file (`.erga/lock`) | standard library and `golang.org/x/sys/windows` for native lock errors |
| `internal/transport` | remotes, fetch, and push | `repository`, `storage`, `privacy` |

`internal/cli`, `internal/session`, `internal/privacy`, `internal/code`, and `internal/lock` are additions to the initial repository sketch. they keep command handling out of the domain packages and avoid import cycles between `agent`, `capsule`, and `transport`.

packages are created when the first code that needs them is written, not before.

## dependency rules

- domain packages never import `internal/cli`, and never print to the terminal. they return values and errors.
- `storage` knows nothing about tasks, agents, or sessions. no package outside `storage/gitstore` imports the Git library or uses Git object types.
- only `internal/code` runs the `git` executable, and only against the code repository, never against the erga store.
- the work tree path and per-work-tree state (`HEAD`, index) belong to a repository handle, never to global constants, so that more work trees can be added later.
- adapters depend on `agent` and `session` only. the core never imports a specific adapter, except the registry that lists the built-in ones.
- no package other than `transport` opens network connections. one exception exists until M5: `gitstore` has push, fetch, and clone functions from the storage prototype, which only tests call. M5 moves remote operations behind `transport`.
- functions that do input and output take a `context.Context` as their first argument.

## data flows

### commit (M1)

1. `cli` parses flags and opens the repository.
2. inside `repository.Locked`, `cli` stages tracked changes if requested and validates the staged task files.
3. `cli` builds the commit metadata from the task id, commit kind, any user-supplied agent name, and the code reference from `code` when available.
4. `repository` selects the exact pending and explicit session revisions and derives attribution from their headers. `storage` writes the commit object, then atomically publishes the branch ref or detached `HEAD`.
5. `repository` saves a receipt in the protected session catalog before the ref update and clears it with the consumed links afterward. the next repository write recovers a leftover receipt under the same lock. `cli` prints the result after the locked operation ends.

### capture (planned for M2)

1. a user command or an agent hook runs `erga capture`.
2. the adapter locates the vendor session and normalizes it. it reads the vendor store without changing it.
3. `repository` saves the normalized transcript in protected local storage under `.erga/sessions/`, keyed by session id. a raw copy requires explicit opt-in and preserves the vendor bytes. recapturing a vendor session updates the same record while its catalog entry exists. after `session rm`, a capture of that vendor session creates a new record and a new erga id. historical commit trailers keep the removed id.
4. under the repository lock, capture publishes a changed revision and a pending link for the current task. a separate `erga commit` consumes that task's pending links and records session ids in commit metadata. see the [capture and linking rules](../spec/AGENT.md#capture).

### handoff and capsule export (planned for M3)

1. the agent stopping work updates `handoff.md` and runs `erga handoff`.
2. `repository` records a `handoff` commit.
3. `capsule` reads the commit's tree, generates `HANDOFF.md`, selects history and, only on explicit opt-in, normalized sessions, which it previews before writing. it runs `privacy` secret scanning and redaction over every file, including those sessions, and writes the archive with its manifest. raw vendor transcripts are never exported.

## storage strategy

[ADR-0003](adr/0003-storage-architecture.md) decides a dedicated Git object database at `.erga/store/`, implemented with go-git behind a `storage` interface, so that another backend can replace it without changes outside `internal/storage`. the storage prototype ([#3](https://github.com/erga-sh/erga/issues/3)) confirmed go-git v5 for this design. its findings:

- the store is a bare repository; `git.Open` with a separate work tree file system works without a `.git` file in the work tree.
- the index is kept outside the store, at `.erga/index`, by wrapping go-git's storage. this is what makes the index per work tree. `HEAD` still lives in the store while there is one work tree; callers reach it only through the work tree.
- every storage write takes the repository lock itself, unless it runs inside `Store.Locked`. `Locked` takes the lock once and passes its function a context that carries the held lock; writes given that context use it instead of taking the lock again, so a caller can read, validate, and write under one acquisition. a context whose section has ended, or that holds another repository's lock, makes writes fail with `storage.ErrLockNotHeld`. the lock is released when the function, and any nested `Locked` function still running in another goroutine, returns or panics.
- go-git's transport for remotes on a local path runs the `git-upload-pack` and `git-receive-pack` executables. SSH and HTTPS remotes need no Git installation. M5 decides whether local-path remotes need an in-process alternative.
- go-git cannot clone a repository whose `HEAD` names a branch that does not exist. M5 must handle remotes created by other tools.
- `WorkTree.Diff` compares any two states (a commit, the index, or the work tree) and lists the changed paths with their mode and content id; `WorkTree.ReadFile` reads one file from any state ([#12](https://github.com/erga-sh/erga/issues/12)). the work tree state is the work tree's files at the paths the index tracks: untracked files are not part of it, as in `git diff`. the diff pairs exact renames by content id and uses git-compatible content similarity for edited regular files within fixed work limits.
- repository paths and host filesystem paths are validated separately. repository paths (all states) use `/` as the only separator (`\` is an ordinary filename character and is never rewritten to `/`), rejecting empty paths, NUL bytes, a leading `/`, and empty, `.`, or `..` components. commit trees are read with erga's path rules rather than go-git's tree walker, which hides unreadable subtrees and rejects names Git accepts, such as names with a tab.
- work tree reads go through `os.Root`, so they cannot leave the work tree. on Windows, `filepath.Localize` rejects drives, UNC paths, `\`, `:`, and reserved device names before the read. on other systems the repository path is opened as it is, including a name that is not valid UTF-8. those host restrictions apply only to the work tree and are rejected there with `storage.ErrInvalidPath`. literal Git names such as `C:\x`, `\notes`, `..\secret`, `a\b`, or `a:b.md` remain listable, comparable, and readable in commits and the index on every system, including Windows; `Diff` treats tracked paths that cannot exist in the local work tree as deleted there. a work tree file is executable when its owner execute bit is set, matching Git and the mode `Stage` records. on Windows the index decides that mode, as `core.fileMode` does.
- symbolic links are never followed: a link reads as its target, as Git records it. in the work tree, a path through a link, and a link that leads outside the work tree (an absolute target, `..` that climbs out, or a chain that resolves outside), are rejected with `storage.ErrInvalidPath`; `Diff` fails on a tracked link that leads outside rather than skipping it. a work tree link whose target is missing or whose target directory became a file remains readable as the link's target text.
- staging a symbolic link records the target `readlink` returns, including an absolute path, `..`, and a trailing separator, as Git does. the work tree filesystem passed to go-git returns that literal text. billy's chroot filesystem would rewrite an absolute target relative to the work tree (`/../../…/target`) and clean it, so the index would disagree with Git and with the work tree.
- `internal/diff` matches lines with `github.com/sergi/go-diff`, the Myers diff that go-git already uses, then moves each run of changed lines to the place Git usually chooses: as low as possible, but next to a change on the other side when it can be. this reproduced `git diff` on 81 of 86 changes in erga's own history; the rest are equally small diffs that pair different equal lines, such as blank lines. Git's indent heuristic is not reproduced: it would be a translation of Git's LGPL code, which needs a license decision first, and it changed none of those results.

on-disk layout (ADR-0003, ADR-0005):

```
.erga/
├── config.json     repository configuration
├── lock            present while a command writes
├── store/          objects, refs, and HEAD (backend-specific)
├── index           the staging area
├── work/           the work tree (task files and artifacts)
└── sessions/       protected local sessions, normalized by default (never versioned)
```

## errors and output

- errors are wrapped with context using `fmt.Errorf("…: %w", err)`. sentinel errors are defined for conditions the CLI maps to exit codes, such as `storage.ErrRepositoryNotFound` and `storage.ErrLocked`.
- the CLI is the only layer that decides wording and exit codes.

## testing

- unit tests live next to the code, in the same package, and use table-driven tests where cases vary only by data.
- CLI behavior is tested end to end by running the built binary against temporary repositories (`tests/`). the approach is recorded in [ADR-0006](adr/0006-cli-end-to-end-tests.md), and [tests/README.md](../tests/README.md) explains how to add a test.
- adapter conformance tests use sanitized fixtures (see [spec/AGENT.md](../spec/AGENT.md#conformance)).
- tests must not depend on network access or on agents installed on the machine.

## cross-platform support

erga targets macOS, Linux, and Windows on amd64 and arm64. paths are handled with `path/filepath`, and paths stored in objects and capsules always use `/`.
