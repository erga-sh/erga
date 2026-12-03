# agent instructions

## project

erga is a local-first, agent-agnostic version control system for agentic work. the core is written in Go only, and the website lives in a separate repository.

## style

- write `erga` in lowercase everywhere, including at the beginning of a sentence.
- begin sentences and headings in lowercase in documentation, CLI help, and other project copy. preserve the casing of technical names, code identifiers, and acronyms.
- keep the repository lean. add files, dependencies, and tooling only when they solve a current need. prefer widely supported standards and check current official documentation before adopting new tools or conventions.

## source of truth

before implementing any change, read the relevant specifications and architecture decision records (ADRs) before changing behavior.

- docs/VISION.md
- docs/ARCHITECTURE.md
- docs/ROADMAP.md
- docs/THREAT_MODEL.md
- spec/
- docs/adr/

an ADR with status `proposed` is not a decision. do not merge code that depends on one.

do not silently resolve contradictory specifications. identify the conflict and request a decision.

## development principles

- prefer simplicity over premature abstraction.
- follow git semantics wherever applicable.
- keep the core independent of agent vendors and cloud providers.
- local-first functionality must not require a cloud account.
- do not introduce distributed infrastructure without a demonstrated requirement.
- treat task state, agent sessions, and source code as distinct concepts.
- never store credentials or secrets in commits, capsules, or shared repositories.
- do not claim that external side effects can be automatically reversed.
- avoid modifying unrelated components.
- do not introduce dependencies without justification.

## design and implementation

- keep the core usable without a cloud account or a specific agent vendor.
- keep task state, agent sessions, and source code conceptually distinct.
- the storage architecture is decided in ADR-0003. do not choose a license without an explicit project decision.
- propose CLI, capsule, adapter, and recovery semantics in specifications before implementation.
- do not promise that external side effects can be undone by restoring local state.
- do not store credentials, secrets, or private session content in shared artifacts.
- prefer simple Go code and justify new dependencies.
- keep changes focused and add meaningful tests when behavior is implemented.

## workflow

1. state the task and acceptance criteria.
2. read the relevant documents and identify acceptance criteria.
3. identify unresolved decisions and architectural implications.
4. for design work, compare alternatives and record tradeoffs. seek a decision before coding dependent behavior.
5. for implementation work, make the smallest complete change, write and execute relevant tests. review the implementation against the specification. update affected documentation.
6. summarize changes, decisions, validation, limitations and next steps.

## commands

- `make build` builds `bin/erga`.
- `make test` runs the tests with the race detector.
- `make check` runs formatting, vet, tests, and lint. run it before proposing a change.

## definition of done

- acceptance criteria are satisfied.
- relevant tests pass.
- existing functionality is not broken.
- specifications and implementation remain consistent.
- security and privacy implications are considered.
- important architectural decisions are documented.

## agent independence

do not assume that future work will be performed by the same agent or model.

persist relevant decisions, progress, evidence, and pending work in repository artifacts rather than relying on conversation history.

erga should eventually be used to develop erga itself.
