# Codex design handoff

Erga is a Go-only, local-first, agent-agnostic version control system for agentic work. The website is a separate repository. Read `README.md`, `AGENTS.md`, and `docs/VISION.md` first. Preserve the existing branding and README. Review any future license file before changing it.

## Next work

1. Draft a domain model and task-state specification with examples and open questions.
2. Propose Git-familiar CLI behavior, including where Git semantics do not fit.
3. Draft a portable capsule format, privacy rules, and compatibility expectations.
4. Define an agent adapter contract and a small set of conformance fixtures.
5. Compare storage options and the task/source repository relationship in separate ADR proposals.
6. Document recovery semantics, especially external side effects.
7. Propose a short roadmap with reviewable milestones.

For each proposal, give alternatives, tradeoffs, and acceptance criteria. Keep license and storage choices undecided until the maintainers review them. Begin implementation only after the dependent specifications and ADRs are accepted.
