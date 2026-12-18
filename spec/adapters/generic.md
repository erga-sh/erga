# adapter: generic

status: draft. terms are defined in [CORE.md](../CORE.md); the adapter contract is in [AGENT.md](../AGENT.md).

## purpose

`generic` gives any agent integration level 1 without a vendor adapter: the agent follows the [work protocol](../AGENT.md#work-protocol) from its instruction file. it is for agents that read `AGENTS.md`, and for agents that have no erga adapter yet. it has no vendor and depends on no vendor tool, so it involves no vendor version.

## capabilities

`generic` reports `protocol` as `supported` and every other capability as `unsupported` ([capability status](../AGENT.md#capability-status)). it involves no vendor release, so no capability is `unverified`.

| method | behavior |
|---|---|
| `Name` | returns `generic` |
| `Detect` | never fails. reports installed, no version, no session store, and the capability list `["protocol"]` |
| `Sessions` | returns `ErrNotSupported` |
| `ResolveHook` | returns `ErrNotSupported`. `generic` installs no hooks |
| `Capture` | returns `ErrNotSupported` |
| `Launch` | returns `ErrNotSupported` |

it installs no hooks, so it never captures sessions. sessions of an agent that uses `generic` are not recorded by erga. `generic` reads no vendor store and documents no [vendor home](../AGENT.md#adapter-contract), so [code snapshots](../CODE.md#privacy-and-git-rules) protect no history file of such an agent inside the checkout.

## instruction file

`generic` targets `AGENTS.md`, the open instruction file format described at [agents.md](https://agents.md/) (accessed 2026-12-05). the format is plain Markdown without required fields. an `AGENTS.md` at the root of a repository applies to the whole repository, and agents read the nearest `AGENTS.md` in the directory tree, so a nested file takes precedence for its subtree.

## agent setup

`erga agent setup generic` follows [CLI.md](../CLI.md#erga-agent-setup-agent) and the rules in [AGENT.md](../AGENT.md#agent-setup).

| scope | targets | kind |
|---|---|---|
| project | `AGENTS.md` in the project directory (the directory that contains `.erga`) | instruction file |
| user | not supported: `AGENTS.md` has no user-level location. `--scope user` is exit code 2 | |

- setup writes only the marked protocol section in `AGENTS.md`. it writes no hook configuration and no generated local file, so it adds nothing to the Git exclude file.
- if the project directory is inside a larger repository, the file is a nested `AGENTS.md` and applies to the project directory's subtree.
- `AGENTS.md` is an instruction file that is commonly tracked and shared. a tracked `AGENTS.md` is changed only with explicit approval, and the proposal labels it as tracked. a new `AGENTS.md` is created untracked; whether to commit it is the user's choice. because it is not a generated local file, setup does not exclude it.
- `generic` has no hook targets and no hook setup requirements, so `--protocol-only` is accepted and writes the same change as full setup, with or without `--remove`.
- removal: `erga agent setup generic --remove`, or by hand as described in [AGENT.md](../AGENT.md#removal).

## conformance

`generic` has no capture, so it has no session fixtures. the conformance suite checks that it reports exactly the `protocol` capability, with every other capability `unsupported`, and that `Sessions`, `ResolveHook`, `Capture`, and `Launch` return `ErrNotSupported`.
