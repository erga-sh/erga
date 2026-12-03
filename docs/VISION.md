# erga vision

## purpose

erga aims to version the work done with AI agents: task context, decisions, progress, and resulting artifacts. a person should be able to pause a task, inspect its history, and continue it with another agent or on another machine. erga complements Git, which remains responsible for source code history.

## principles

- **local first:** core workflows work on a user's machine without a hosted service.
- **agent agnostic:** a task can move between agent tools without requiring one vendor's session format.
- **portable:** task state can be packaged and inspected through a documented format, subject to privacy controls.
- **reviewable:** changes to task state and handoffs are understandable to a human.
- **honest recovery:** restoring local task state does not imply reversal of actions taken in external systems.

## initial audience and scope

the first audience is software developers using coding agents. initial design work should define a task state model, a portable task capsule, handoff between agents, local history, branching, comparison, and recovery semantics, and the relationship between erga state and a Git repository. the CLI should feel familiar to Git users where semantics truly match, but command names and behavior remain to be specified.

## outside the first phase

- a hosted work registry or mandatory account.
- a website, web app, or TypeScript code in this repository.
- guaranteed replay or reversal of external side effects.
- a promise to capture every vendor-specific session detail.

## open decisions

- license and contribution terms.
- storage architecture, including Git-backed and independent alternatives.
- how task history relates to source code history.
- exact capsule schema, privacy rules, and compatibility guarantees.
- the CLI command set and recovery behavior.
- the agent adapter contract and interoperability fixtures.

these decisions require proposals and review before implementation. this document states direction, not a finished specification.
