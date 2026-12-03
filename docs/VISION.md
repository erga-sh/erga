# Erga vision

## Purpose

Erga aims to version the work done with AI agents: task context, decisions, progress, and resulting artifacts. A person should be able to pause a task, inspect its history, and continue it with another agent or on another machine. Erga complements Git, which remains responsible for source code history.

## Principles

- **Local first:** Core workflows work on a user's machine without a hosted service.
- **Agent agnostic:** A task can move between agent tools without requiring one vendor's session format.
- **Portable:** Task state can be packaged and inspected through a documented format, subject to privacy controls.
- **Reviewable:** Changes to task state and handoffs are understandable to a human.
- **Honest recovery:** Restoring local task state does not imply reversal of actions taken in external systems.

## Initial audience and scope

The first audience is software developers using coding agents. Initial design work should define a task state model; a portable task capsule; handoff between agents; local history, branching, comparison, and recovery semantics; and the relationship between Erga state and a Git repository. The CLI should feel familiar to Git users where semantics truly match, but command names and behavior remain to be specified.

## Outside the first phase

- A hosted work registry or mandatory account.
- A website, web app, or TypeScript code in this repository.
- Guaranteed replay or reversal of external side effects.
- A promise to capture every vendor-specific session detail.

## Open decisions

- License and contribution terms.
- Git-backed storage versus another storage design.
- How task history relates to source code history.
- Exact capsule schema, privacy rules, and compatibility guarantees.
- CLI command set and recovery behavior.

These decisions require proposals and review before implementation. This document states direction, not a finished specification.
