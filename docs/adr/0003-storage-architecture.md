# ADR-0003: storage architecture

- status: accepted
- date: 2026-12-03

## context

erga needs to store immutable snapshots of the work tree, commit metadata, branches, tags, and a staging index, and later exchange them with remote repositories (M5). [VISION.md](../VISION.md) lists the storage architecture as an open decision, and [AGENTS.md](../../AGENTS.md) forbids choosing it without an explicit project decision.

forces:

- **Git semantics.** commands mirror Git; the closer the data model is to Git's, the less erga has to invent.
- **independence.** erga must work without a code repository, because later phases cover work that is not code.
- **privacy.** task state must not be published as a side effect of publishing source code, and sessions must never be published implicitly.
- **speed of delivery.** effort should go to what is specific to agentic work, not to reimplementing version control infrastructure.
- **single binary.** installing erga should not require other tools.

## options

### A: independent object store

erga defines its own content-addressed object format, ref layout, and pack format under `.erga/`.

- \+ full control over the data model, including structured task objects.
- − every piece must be designed, implemented, and tested: objects, refs, packing, garbage collection, transport, and a remote protocol.
- − no existing hosting: M5 needs an erga server before anyone can use a remote.

### B: dedicated Git object database

erga keeps a separate Git repository at `.erga/store/`, used as a database. the work tree is stored as Git trees and blobs, erga commits are Git commits, and erga metadata is encoded in the commit message. this repository is distinct from the project's own `.git`.

- \+ a proven, documented format, readable by standard Git tools for inspection and repair.
- \+ existing Git transports and hosts can carry erga history, for example a private repository `app-work` next to `app`. erga still owns authentication UX, validation of received history, conflict handling, and privacy checks before sending.
- \+ independent of the project's code repository: works for non-code work, and pushing code does not push task state.
- − erga inherits Git's model: file-oriented trees, and SHA-1 if remotes on common hosts must work.
- − anything committed stays in history. a secret that reaches a commit is not removed by fixing a later snapshot (see [privacy](#privacy)).

### C: refs inside the project's Git repository

erga stores its objects in the project's `.git`, under a separate ref namespace such as `refs/erga/` or a dedicated branch.

- \+ one repository, and the code remote can carry the history.
- − requires a Git repository, which conflicts with non-code work.
- − task state shares the code repository's lifecycle and audience. custom refs are not sent by a default `git push`, but they are sent by mirror pushes or a configured refspec, and a dedicated branch is sent by `git push --all`. one mistake publishes task state with the code.
- − mixes task history into the code repository.

### implementation of option B

- **B1: a pure-Go Git library**, go-git: a single binary and no external dependency. its compatibility matrix (checked on 2026-12-03, latest release v5.19.4) lists as missing: `gc`, `reflog`, `bundle`, `cherry-pick`, three-way merge, and index versions other than 2. merge is fast-forward only.
- **B2: the `git` executable:** complete and reference-correct, but requires Git to be installed, and parsing process output is fragile.

the B1 gaps matter less than they look:

- reflog and task-aware merge are erga features that erga must implement on its own model anyway (M4, M6). erga keeps its own reflog file.
- `bundle` is only a possible encoding for capsule history, which is specified later.
- `gc` is needed eventually. until then, a store grows without bound, which is acceptable for task state at early scale.

## decision

recommendation: **option B with B1, confirmed by a prototype before any dependent code is merged.**

### boundary

- the store lives at `.erga/store/` as a bare Git repository.
- `internal/storage` defines an interface in erga's own terms: snapshots, commits with erga metadata, refs, and the index. the Git implementation lives in `internal/storage/gitstore`.
- no package outside `internal/storage/gitstore` imports go-git or uses Git object types.
- switching from B1 to B2 is not an automatic fallback. it changes erga's installation requirements and needs its own ADR.

### commit metadata

- an erga commit's metadata is encoded as Git trailers at the end of the commit message. the trailers are the only source of truth for commit metadata; erga does not duplicate them elsewhere.
- the trailer schema is versioned with `Erga-Version`. keys are fixed and documented in [spec/CORE.md](../../spec/CORE.md#commit). values are single-line. a key that can have several values, such as `Erga-Session`, is repeated.
- data that is nested or large, such as token usage per session, does not belong in commit metadata. it belongs to the session record, which the commit references by id.
- several sessions, from different agents, may contribute to one commit. `Erga-Agent` and `Erga-Model` are repeatable and can summarize the distinct agents and models of linked sessions. `Erga-Agent` also supports user-supplied names, including names with no adapter version or linked session. these names are unverified attribution and do not imply a model or session id. a name cannot be empty or contain line breaks or control characters. omit `Erga-Agent` when there is no attribution. they do not say which agent made which change; that attribution lives in the session records and is specified with agent integration (M2).
- if a future need cannot be expressed as flat trailers, a new ADR may introduce a reserved metadata file in the commit tree. until then, there is one encoding.

```
fix the timeout by retrying the token refresh

Erga-Version: 1
Erga-Kind: checkpoint
Erga-Task: t_01JD6X3Q8Y9K2M4N5P6R7S8T9V
Erga-Agent: claude-code/2.1.0
Erga-Model: <model id>
Erga-Session: s_01JD6X4A1B2C3D4E5F6G7H8J9K
Erga-Session: s_01JD6X9Z8Y7X6W5V4U3T2S1R0Q
Erga-Code-Commit: 9b8e7d6…
Erga-Code-Branch: fix/login-timeout
Erga-Code-Dirty: true
```

### sessions

erga keeps captured transcripts in protected local storage under `.erga/sessions/`. the normalized form is the default. a raw copy requires explicit opt-in and preserves the vendor bytes. neither form enters either Git object store or travels through `push`. commit metadata may reference a session by id. see [CORE.md](../../spec/CORE.md#session) for protection and deletion rules.

the [session catalog and locking rules](../../spec/AGENT.md#identity-and-local-storage) keep revision and pending-link state outside Git. a task must be resumable from the work tree alone. removing a local session and its pending links preserves references in historical commits.

### object format

object ids use SHA-1, to remain compatible with common Git hosts. go-git supports SHA-256, so migration is possible when hosts support it.

### prototype

the first M1 issue is a prototype that verifies, with go-git v5 and tests:

1. a bare store at `.erga/store/` with the work tree at `.erga/work/`, where `HEAD` and the index are addressed through a work tree handle rather than assumed to be repository-wide (ADR-0005).
2. index read and write, staging, and status.
3. commits with trailers, branches, tags, and ref updates under erga's own lock.
4. that the store can be read, verified (`git fsck`), and modified by the `git` executable without corruption, in both directions.
5. clone, fetch, and push against a local bare repository and an SSH remote.

if the prototype fails on 1 to 4, this ADR is revisited before M1 continues. a failure on 5 is revisited before M5.

### privacy

- separating the store from the code repository prevents one class of accidental publication. it is not a privacy guarantee: task files can contain sensitive data too.
- every operation that exports or transmits content runs privacy scanning over everything it sends. this includes snapshot-only capsules, not only operations that send history.
- because history is immutable, every operation that sends history (push, capsule export with history) must scan everything it sends, not only the latest snapshot: every blob, commit messages including trailers, ref and tag names, and capsule metadata. it must refuse to send when it finds a secret. removing a secret from history requires rewriting history, which is a separate, explicit operation.
- scanning reduces risk. it detects known secret formats and likely secrets; it cannot detect every secret or sensitive value, and erga must never present it as a guarantee.
- capsules contain only the current snapshot by default (see [spec/CAPSULE.md](../../spec/CAPSULE.md#history)).

## consequences

- M1 builds on a proven format and spends its effort on erga's semantics.
- M5 reuses Git transports, but still needs its own specification for authentication, validation, and privacy checks.
- erga implements reflog, task-aware merge, and eventually garbage collection itself.
- if a future need cannot be met by Git's model, option A remains possible behind the same interface, with a migration command.
