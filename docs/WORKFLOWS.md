# erga workflows

status: illustrative. this document describes the target product experience, not a new specification or a claim that every feature is implemented. [ROADMAP.md](ROADMAP.md) defines delivery milestones; the specifications and accepted ADRs define behavior.

## 1. the target workflow

one task can outlive an agent session, a model, and a machine. an agent records meaningful progress in task files, and erga versions those files independently of source code history. the user or an external orchestrator decides when to continue, switch agents, or try a different approach.

```mermaid
flowchart TD
    start["user defines a task"] --> init["erga init · M1"]
    init --> work["current agent reads context and does work"]
    work --> update["update task files, decisions and plan"]
    update --> checkpoint["stage and commit a checkpoint · M1"]
    checkpoint --> next{"what should happen next?"}
    next -->|continue| work
    next -->|pause or switch agents| handoff["write handoff brief and record handoff · M3"]
    next -->|try another approach| branch["branch or recover task state · M4"]
    branch --> work
    handoff --> where{"where will work continue?"}
    where -->|same machine| local["selected agent reads the saved task state"]
    where -->|portable package| capsule["preview and export capsule · M3"]
    where -->|shared history| remote["explicit push and fetch or clone · M5"]
    capsule --> receive["inspect and import, or extract without erga"]
    remote --> receiveHistory["resolve the task history on the receiving machine"]
    receive --> resume["agent B reads the brief and resumes"]
    receiveHistory --> resume
    local --> resume
    resume --> work
    next -->|objective met| done["commit final task state"]
```

- M1 already supports the local edit, stage, commit and inspect loop, and manual continuation from task files. a task can be passed manually to another agent without a captured session.
- M2 adds the work protocol and optional agent session capture. capture complements checkpoints; it does not create them.
- M3 adds a dedicated handoff command, optional launch of a selected agent, portable capsules and local dirty-code snapshots, subject to the snapshot design. M4 adds branch and recovery commands. M5 adds remote collaboration and explicit snapshot transfer.
- the flow is about recording and moving work, not scheduling agents. no language model, hosted service or account is required by the core.

see [VISION.md](VISION.md), [CORE.md](../spec/CORE.md), [AGENT.md](../spec/AGENT.md), and [ROADMAP.md](ROADMAP.md).

## 2. what is versioned, and where

this diagram shows logical data boundaries for the target local workflow. it complements the package diagram in [ARCHITECTURE.md](ARCHITECTURE.md).

```mermaid
flowchart TD
    actor["human or agent"]
    cli["erga CLI"]
    subgraph project["optional source repository — owned by Git"]
        code["source files and Git index"]
        gitStore[("source Git object store and refs")]
        code -->|git add / git commit| gitStore
    end
    subgraph erga["local .erga repository"]
        direction TB
        work["work/ — editable task state"]
        index["index — staged task snapshot"]
        history[("store/ — task history and refs")]
        sessions[("sessions/ — private local records · M2")]
        work -->|erga add| index
        index -->|erga commit| history
        history -.->|session IDs only · M2| sessions
    end
    vendor[("vendor-owned session store")]
    actor -->|edit code| code
    actor -->|edit task files| work
    actor -->|run commands| cli
    cli -->|read code state via git| code
    cli -->|read commit and identity hints| gitStore
    cli -->|record code reference as metadata| history
    vendor -->|adapter reads and normalizes · M2| sessions
    cli -->|inspect or delete · M2| sessions
    cli -.->|local snapshot objects and refs/erga/ · M3| gitStore
```

erga also works without a source repository. authorized agent setup can write adapter-defined targets in the source work tree and use Git's exclude file for generated local files. source code is not stored in erga's task history. in M1, a dirty code reference records that the code differed from its base commit, not how it differed. `recoverable` and `available` describe different properties, and a reference alone does not make code available elsewhere.

in M2, the normalized session is stored locally by default. a byte-exact raw copy requires explicit opt-in. neither is part of the task work tree or the Git object store, and the original vendor file is untouched. the session link in a commit is metadata, not transcript content. session deletion removes erga-owned content, not historical links. this is a boundary enforced by erga-controlled storage and operations, not a guarantee against a user or agent copying sensitive content into versioned files.

see [ADR-0003](adr/0003-storage-architecture.md), [ADR-0004](adr/0004-relationship-to-source-code.md), [ADR-0005](adr/0005-work-tree-and-task-files.md), [ADR-0008](adr/0008-agent-setup-trust-boundary.md), [THREAT_MODEL.md](THREAT_MODEL.md), and [M2 decisions #65](https://github.com/erga-sh/erga/issues/65).

## 3. agent integration and checkpoint timing (M2)

this sequence illustrates the difference between session capture and a checkpoint. setup is explicitly authorized, and the vendor-specific events and configuration are defined in the adapter specifications. the two paths can happen in either order; the example shows a capture that finishes before a successful commit.

```mermaid
sequenceDiagram
    actor User
    participant Agent as Agent tool
    participant Erga as erga CLI / adapter
    participant Work as Task work tree
    participant Vendor as Vendor session store
    participant Sessions as Private session storage
    participant History as erga history

    User->>Erga: preview and authorize agent setup
    Erga->>Agent: install work protocol and supported hooks
    User->>Agent: start or continue task
    Agent->>Work: read task context
    Agent->>Work: update plan, decisions and progress
    Agent->>Vendor: record session activity (vendor behavior)
    opt Supported capture event or manual capture
        alt Automatic capture
            Agent->>Erga: invoke capture hook
        else Manual capture
            User->>Erga: request capture
        end
        Erga->>Vendor: read session without modifying it
        Erga->>Erga: validate and normalize
        Erga->>Sessions: store or update session
        Note over Erga,Sessions: no staging or commit on capture
        Note over Agent,Erga: hook failure must not block agent work
    end
    Agent->>Erga: stage task files and commit checkpoint
    Erga->>Work: read task files for staging
    Erga->>Sessions: resolve eligible captured session IDs
    Erga->>History: commit staged state and session references
    History-->>Erga: commit recorded
    Erga-->>Agent: checkpoint result
    Note over Sessions,History: session contents stay outside history
```

- a meaningful checkpoint is an agent-executed command following the work protocol, not a side effect of a turn-end hook. a generic protocol-only agent can checkpoint without capture.
- the illustrated link depends on successful capture and the eligibility rules of the session specification. a checkpoint cannot assume a future hook has completed. the M2 specs define pending links, repeated capture, failed commits and task/repository association; this diagram does not prescribe their concurrency implementation.
- capture is local, idempotent and treats vendor payloads and transcripts as untrusted input. failed hook capture must not interrupt normal agent work. manual capture requires a supported transcript format. the [Claude Code adapter](../spec/adapters/claude-code.md) keeps `Stop` disabled and enables the `SessionEnd` hook only after verification.
- M2 does not implement `erga handoff` or agent launch. the protocol ends with updating the handoff brief and checkpointing.

see [AGENT.md](../spec/AGENT.md), [#65](https://github.com/erga-sh/erga/issues/65), [#68](https://github.com/erga-sh/erga/issues/68), and [#79](https://github.com/erga-sh/erga/issues/79).

## 4. portable handoff and trust boundaries (M3)

a capsule is a portable representation of task state, not a vendor session replay and not a remote repository. the stopping agent writes the brief; erga generates the portable `HANDOFF.md` deterministically from the task snapshot. the receiving agent can be a different tool or model.

```mermaid
sequenceDiagram
    actor User
    participant A as Agent A
    participant ErgaA as erga on sender
    participant Capsule as Capsule file
    participant ErgaB as erga on receiver
    participant B as Agent B

    Note over A: agent writes handoff.md
    A->>ErgaA: record handoff
    ErgaA-->>A: handoff commit and brief path
    alt Continue on the same machine
        User->>B: select agent and task
        Note over ErgaA,B: optional launch via erga handoff --launch
        B->>ErgaA: read task state and code reference
    else Package the task for transfer
        User->>ErgaA: request capsule export
        ErgaA->>ErgaA: select committed snapshot and explicit extras
        Note over ErgaA: no history or sessions by default
        ErgaA->>ErgaA: scan all selected content and metadata
        ErgaA->>ErgaA: redact eligible content and report findings
        opt User explicitly requests normalized sessions
            ErgaA-->>User: export preview and privacy findings
            User->>ErgaA: authorize session inclusion
        end
        alt Export permitted by privacy policy
            ErgaA->>Capsule: write archive and manifest
            User->>ErgaB: inspect received capsule
            User->>ErgaB: request import
            ErgaB->>Capsule: verify manifest, sizes, digests and safe paths
            alt Validation succeeds
                ErgaB->>ErgaB: import task state on a new branch or repository
                User->>B: choose to continue the imported task
                B->>ErgaB: read imported task files and brief
            else Invalid or unsafe capsule
                ErgaB-->>User: refuse import without writing anything
            end
        else Export refused
            ErgaA-->>User: report findings, do not export
        end
    end
```

the sequence is illustrative: it does not define an additional interactive confirmation mechanism or an ordering contract for export internals. imported instructions and transcripts are untrusted context, not authority to execute commands. the receiver can also extract the archive with standard tools and read `HANDOFF.md` without installing erga; that path is deliberately not shown as a verified erga import.

historical content cannot be silently rewritten to remove secrets. raw vendor transcripts are never exported; normalized sessions are explicitly selected, previewed, scanned and redacted. secret detection cannot guarantee that every sensitive value is found. M5 remote collaboration exchanges task history. push and clone never transfer sessions.

the receiving machine still needs access to referenced source code and external artifacts. local code snapshots do not automatically travel in a capsule or a push; explicit cross-machine snapshot transfer is M5 scope.

if a dirty-code snapshot fails during handoff, automatic launch requires the user's explicit acknowledgment of the reduced code recovery capability. see [CODE.md](../spec/CODE.md#moving-checkouts-and-failures).

see [CAPSULE.md](../spec/CAPSULE.md), [ADR-0003](adr/0003-storage-architecture.md), [ADR-0004](adr/0004-relationship-to-source-code.md), and [M2 follow-up decisions #86](https://github.com/erga-sh/erga/issues/86).

## 5. conceptual model (UML)

this class diagram describes domain relationships, not Go types, persisted schemas or a database design. it includes the target multi-task and branch model (M4) and optional session links (M2). a work tree initially has one index and shows one task branch at a time.

```mermaid
classDiagram
    class Repository
    class WorkTree
    class Index
    class Task {
        taskId
        status
    }
    class Branch
    class Commit {
        commitId
        kind
    }
    class CodeReference {
        baseCommit
        dirty
        snapshot
    }
    class SessionReference {
        sessionId
    }
    class CapturedSession {
        sessionId
    }
    Repository "1" o-- "1..*" Task : holds
    Repository "1" o-- "1" WorkTree : initially
    Repository "1" o-- "0..*" CapturedSession : stores locally
    WorkTree "1" *-- "1" Index : stages through
    WorkTree --> "0..1" Branch : active branch
    WorkTree --> "1" Task : displays
    Task "1" -- "1..*" Branch : lines of work
    Task "1" -- "0..*" Commit : snapshots
    Branch --> "0..1" Commit : tip
    Commit --> "0..*" Commit : parents
    Commit "1" *-- "0..1" CodeReference : optional metadata
    Commit "1" *-- "0..*" SessionReference : metadata links
    SessionReference --> "0..1" CapturedSession : resolves if present
```

a branch retains the task ID; `task new` creates a new task with a parentless history. an unborn branch has no tip commit. a detached work tree has no active branch. a commit may link several captured sessions, and a session may be linked from several commits. the logical session reference remains even after the local session contents are deleted. no session is required to resume a task. additional work trees over a shared store are future work, not implied by this diagram.

see [CORE.md](../spec/CORE.md), [ADR-0005](adr/0005-work-tree-and-task-files.md), and [#87](https://github.com/erga-sh/erga/issues/87).
