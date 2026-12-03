# agent instructions

## project

erga is a local-first, agent-agnostic version control system for agentic work. the core is written in Go only, and the website lives in a separate repository.

## style

- write `erga` in lowercase everywhere, including at the beginning of a sentence.
- begin sentences and headings in lowercase in documentation, CLI help, and other project copy. preserve the casing of technical names, code identifiers, and acronyms.
- keep the repository lean. add files, dependencies, and tooling only when they solve a current need. prefer widely supported standards and check current official documentation before adopting new tools or conventions.

## source of truth

read `docs/VISION.md` and the relevant accepted specifications and architecture decision records (ADRs) before changing behavior. treat missing specifications as open questions. flag contradictions instead of resolving them silently.

## design and implementation

- keep the core usable without a cloud account or a specific agent vendor.
- keep task state, agent sessions, and source code conceptually distinct.
- do not choose a license or storage architecture without an explicit project decision.
- propose CLI, capsule, adapter, and recovery semantics in specifications before implementation.
- do not promise that external side effects can be undone by restoring local state.
- do not store credentials, secrets, or private session content in shared artifacts.
- prefer simple Go code and justify new dependencies.
- keep changes focused and add meaningful tests when behavior is implemented.

## workflow

1. state the task and acceptance criteria.
2. read the relevant documents and identify unresolved decisions.
3. for design work, compare alternatives and record tradeoffs. seek a decision before coding dependent behavior.
4. for implementation work, make the smallest complete change, test it, and update the related documents.
5. record material decisions, validation, limitations, and next steps in existing repository documents or the pull request.
