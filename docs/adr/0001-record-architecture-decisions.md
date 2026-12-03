# ADR-0001: record architecture decisions

- status: accepted
- date: 2026-12-03

## context

erga is developed mostly by AI agents, often different agents in different sessions. a decision that exists only in a conversation is lost to the next agent. [AGENTS.md](../../AGENTS.md) requires decisions to be persisted in the repository.

## decision

significant decisions are recorded as ADRs in `docs/adr/`, one file per decision, named `NNNN-short-title.md` with a four-digit sequence number.

a decision is significant when it is hard to reverse, affects more than one component, changes a public format or command, or adds a dependency.

each ADR has these sections:

- **status:** `proposed`, `accepted`, `rejected`, `deprecated`, or `superseded by ADR-NNNN`.
- **date:** the date of the last status change.
- **context:** the problem and the forces at play.
- **options:** the alternatives considered, with their tradeoffs.
- **decision:** what was chosen. for a proposed ADR, the recommendation.
- **consequences:** what becomes easier, what becomes harder, and what follows.

rules:

- an agent may write a `proposed` ADR. only a maintainer moves an ADR to `accepted` or `rejected`.
- code that depends on a `proposed` ADR must not be merged.
- accepted ADRs are not rewritten. a changed decision gets a new ADR that supersedes the old one.
- the index in [README.md](README.md) is updated in the same change.

## consequences

- every agent can learn why the code is the way it is by reading `docs/adr/`.
- writing an ADR adds a small cost to significant changes. that cost is intended.
