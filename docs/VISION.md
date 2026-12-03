# erga vision

status: draft

## purpose

erga versions the work done with AI agents: task context, decisions, progress, and resulting artifacts. a person should be able to pause a task, inspect its history, and continue it with another agent or on another machine. erga complements Git, which remains responsible for source code history.

git versions code. erga versions work.

## the problem

work done with agents is trapped in the place where it happened.

- **trapped in a session.** the objective, the decisions taken, the dead ends, and the remaining steps live in one conversation. when the session ends, is compacted, or hits a limit, that understanding is lost or degraded.
- **trapped in a vendor.** a task started in Claude Code cannot be continued in Codex, Antigravity, or a local model without manually rewriting the context.
- **trapped on a machine.** session state lives in vendor-specific directories on one computer. moving the work to a laptop, a server, or a colleague is manual.
- **not reviewable.** there is no history of how the task evolved, only the final code diff. a reviewer cannot see which approach was tried, why it was abandoned, or which agent produced which step.
- **not recoverable.** when an agent goes down a wrong path, there is no checkpoint of the task state to return to.

Git solved the equivalent problems for source code. erga applies the same model, with familiar commands, to the work itself.

## principles

- **local first:** core workflows work on a user's machine without a hosted service or account.
- **agent agnostic:** a task can move between agent tools without requiring one vendor's session format.
- **portable:** task state can be packaged and inspected through a documented format, subject to privacy controls.
- **reviewable:** changes to task state and handoffs are understandable to a human.
- **private by default:** captured sessions stay on the local machine unless a user explicitly shares them.
- **honest recovery:** restoring local task state does not imply reversal of actions taken in external systems.
- **git semantics:** where a Git concept applies, erga uses its name and behavior. erga diverges only where the domain requires it, and documents each divergence.

## target users

1. **developers using coding agents** (first phase): individuals who switch between agents, hit session limits, or work across machines.
2. **teams using agents:** people who hand work to each other, review agent-produced work, and want to reuse successful task setups.
3. **agentic work beyond code** (later): research, data analysis, writing, and operations tasks where the output is not a source tree.

## how erga differs

- **the task is the unit, not the commit.** tools such as Entire attach agent session context to Git commits so that code changes can be explained. erga versions the task itself, including work that has not produced a commit yet, failed attempts, and work that never touches code.
- **portable across agents.** the task capsule and the handoff brief are designed to be consumed by a different agent than the one that produced them.
- **independent of the code repository.** erga state can live next to a Git repository, but it does not require one and is not pushed with the code by accident.
- **no model inside the core.** the core does not call a language model. summaries and handoff notes are written by the agents doing the work, following an open protocol.

## first phase scope

the first audience is software developers using coding agents. the first phase delivers:

- a task state model and a work tree that humans and agents can read and edit.
- local history: commit, log, show, diff, status.
- capture of agent sessions from Claude Code and Codex, plus a generic adapter for any agent that can run shell commands.
- a portable task capsule and cross-agent handoff.
- branching, comparison, and recovery semantics.
- remote repositories for continuing work on another machine.

the milestones are defined in [ROADMAP.md](ROADMAP.md).

## non-goals

- replacing Git or storing source code history.
- a hosted work registry or a mandatory account in the first phase.
- a website, web app, or TypeScript code in this repository.
- guaranteed replay or reversal of external side effects.
- capturing every vendor-specific session detail.
- orchestrating or scheduling agents. erga records and moves work; it does not decide which agent runs next.

## decisions

decisions are recorded as ADRs in [adr/](adr/):

- storage architecture: [ADR-0003](adr/0003-storage-architecture.md).
- how task history relates to source code history: [ADR-0004](adr/0004-relationship-to-source-code.md).
- work tree layout and task file formats: [ADR-0005](adr/0005-work-tree-and-task-files.md).

still open: license and contribution terms.

this document states direction, not a finished specification.
