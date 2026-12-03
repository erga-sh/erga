# Agent instructions

## Project

Erga is a Go-only, local-first, agent-agnostic version control system for agentic work. The website lives in a separate repository.

## Source of truth

Read `docs/VISION.md` and the relevant accepted specifications and architecture decision records (ADRs) before changing behavior. Treat missing specifications as open questions. Flag contradictions instead of resolving them silently.

## Design and implementation

- Keep the core usable without a cloud account or a specific agent vendor.
- Keep task state, agent sessions, and source code conceptually distinct.
- Do not choose a license or storage architecture without an explicit project decision.
- Propose CLI, capsule, adapter, and recovery semantics in specifications before implementation.
- Do not promise that external side effects can be undone by restoring local state.
- Do not store credentials, secrets, or private session content in shared artifacts.
- Prefer simple Go code and justify new dependencies.
- Keep changes focused. Add meaningful tests when behavior is implemented.

## Workflow

1. State the task and acceptance criteria.
2. Read the relevant documents and identify unresolved decisions.
3. For design work, compare alternatives and record tradeoffs. Seek a decision before coding dependent behavior.
4. For implementation work, make the smallest complete change, test it, and update the related documents.
5. In the handoff, record decisions, validation, limitations, and next steps in the repository. Do not rely on chat history.
