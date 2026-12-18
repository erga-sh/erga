# architecture decision records

an architecture decision record (ADR) captures one significant decision, its context, the alternatives considered, and its consequences. the process is described in [ADR-0001](0001-record-architecture-decisions.md).

| ADR | title | status |
|---|---|---|
| [0001](0001-record-architecture-decisions.md) | record architecture decisions | accepted |
| [0002](0002-go-modular-monolith.md) | Go modular monolith | accepted |
| [0003](0003-storage-architecture.md) | storage architecture | accepted |
| [0004](0004-relationship-to-source-code.md) | relationship to source code | accepted, partially superseded by [ADR-0008](0008-agent-setup-trust-boundary.md) for authorized `agent setup` operations and by [ADR-0010](0010-code-snapshot-ref-lifecycle.md) for the **what erga may change** rule on M3 snapshot refs |
| [0005](0005-work-tree-and-task-files.md) | work tree and task files | accepted |
| [0006](0006-cli-end-to-end-tests.md) | CLI end-to-end tests | accepted |
| [0007](0007-tiered-cross-platform-ci-and-merge-validation.md) | tiered cross-platform CI and merge validation | accepted |
| [0008](0008-agent-setup-trust-boundary.md) | agent setup trust boundary | accepted; partially supersedes [ADR-0004](0004-relationship-to-source-code.md) |
| [0009](0009-adapter-compatibility.md) | adapter compatibility across vendor releases | accepted |
| [0010](0010-code-snapshot-ref-lifecycle.md) | code snapshot ref lifecycle | accepted, partially supersedes [ADR-0004](0004-relationship-to-source-code.md) |
| [0011](0011-capsule-history-encoding.md) | capsule history encoding | accepted |
| [0012](0012-agent-launch-trust-boundary.md) | agent launch trust boundary | accepted |
| [0013](0013-deferred-hook-capture.md) | deferred hook capture | proposed |
