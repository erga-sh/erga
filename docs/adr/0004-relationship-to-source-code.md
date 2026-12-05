# ADR-0004: relationship to source code

- status: accepted
- date: 2026-12-03
- amended: 2026-12-05, [agent setup](#amendment-agent-setup) (accepted)

## context

most first-phase tasks change source code in a Git repository. erga must relate task history to code history without becoming a second code version control system. [AGENTS.md](../../AGENTS.md) requires task state, agent sessions, and source code to remain distinct concepts, and forbids promising that restoring local state undoes external effects.

agents usually work with uncommitted code. a typical case:

1. at 09:00 the code is at Git commit `a1b2c3`.
2. at 09:30 an agent has changed five files, tests pass, and erga records a checkpoint. nothing is committed to Git.
3. at 10:00 the agent has changed twelve more files and tests fail.
4. the user wants to return to the 09:30 checkpoint, or hand it to another agent on another machine.

if erga records only `a1b2c3` and "dirty", the task state of 09:30 can be restored, but the code it describes cannot. the task and the code drift apart, and a handoff describes code the receiver does not have. recovery and handoff are central to erga, so this case decides the design.

## options

1. **reference only:** record the Git commit id, branch, and a dirty flag.
2. **reference and patch:** also store the uncommitted diff as an erga artifact. untracked and binary files make patches incomplete, and applying them depends on the exact base.
3. **full snapshot in erga:** store the code tree in erga's store. duplicates Git, and puts code into task history and capsules.
4. **code snapshots in the source repository:** record the uncommitted state as Git objects in the code repository's own object database, without changing its branches, `HEAD`, index, or working tree, and keep them alive with refs under `refs/erga/`. `git stash create` is a related mechanism, but on its own it does not capture untracked files, so the exact construction is a question for the prototype.

| | dirty code recoverable | duplicates Git | complexity |
|---|---|---|---|
| 1 | no | no | low |
| 2 | partly | no | medium |
| 3 | yes | yes | high |
| 4 | yes, for the files Git sees | no | medium |

## decision

recommendation: **option 1 now, with the data model reserved for option 4, which is prototyped in M2 and enabled in M3.**

### recoverable and available

two different properties of a code reference, shown separately wherever erga shows a code reference:

- **recoverable:** erga recorded enough to reconstruct the code state. true when the reference is clean, or when it has a snapshot.
- **available:** the referenced code objects exist on this machine. a clean reference to a commit that was never pushed is recoverable but not available elsewhere.

the two are independent: recoverable depends only on what erga recorded, not on local objects. in M1, a reference is available when its recorded Git commit, with its tree, exists locally; a reference without a commit is not available. so a dirty reference without a snapshot is not recoverable, but may be available. from M3, availability of a reference with a snapshot also requires the snapshot objects.

### M1: reference only

- erga does not store source code. the code reference (see [spec/CORE.md](../../spec/CORE.md#code-reference)) records the base commit, branch, and dirty flag.
- a dirty reference without a snapshot is marked as not recoverable.
- the code reference has a reserved, optional `snapshot` field for option 4, so that M1 history stays valid later.

### M2: prototype of option 4

the prototype informs `spec/CODE.md` by answering:

- how staged, unstaged, and untracked changes are each preserved, while respecting `.gitignore` and excluding `.erga/`, and whether the difference between staged and unstaged must survive recovery.
- how snapshots are protected from Git's garbage collection, and when erga deletes them.
- how the code repository is identified (see [identity](#identity)).
- how it behaves in linked worktrees, shallow clones, with Git LFS, and with submodules.

### M3: local snapshots

if the prototype succeeds, checkpoint and handoff commits record a code snapshot by default when the code is dirty. `erga config code.snapshots false` disables it. snapshots are local: capturing them never sends them anywhere.

### M4: code recovery

- `--code` on `restore`, `reset`, and `switch` reconstructs the referenced commit or snapshot in the code repository.
- by default, `--code` refuses to run when the code repository has any uncommitted changes. an existing snapshot of those changes is not permission to overwrite them.
- an explicit opt-in to recover over a dirty working tree, partial failures, ordering, and whether the code repository ends in a detached `HEAD` are defined in `spec/RECOVERY.md`.

### M5: sharing snapshots

moving snapshots to another machine is a separate, explicit operation: pushing them under `refs/erga/` to a code remote, or including them in a capsule. no push, clone, or export of erga state sends code snapshots unless the user asks for them.

### rules for every phase

- **code-side operations use the `git` executable.** the user's code repository may use features go-git does not support, such as linked worktrees, sparse checkout, LFS, or SHA-256. the erga store keeps using go-git (ADR-0003), so erga without a code repository needs no Git installation.
- **Git availability is detected, not assumed.** a Git repository can exist on a machine without a usable `git` executable, for example in a container. when a command needs code-side functionality, erga checks for `git`. if it is missing, the command reports that, and erga continues without code features where that is safe: `commit`, for example, records no code reference and warns.
- **what erga may change in the code repository.** without `--code`, erga never changes the code repository's working tree, index, branches, or `HEAD`. from M3, it may add objects and refs under `refs/erga/` for snapshots.
- **exclusion.** `erga init` adds `.erga/` to the exclude file that Git itself reports (`git rev-parse --git-path info/exclude`), which also works in linked worktrees. this is a convenience, not a guarantee: it does not affect files Git already tracks, and `git add -f` overrides it. erga does not edit tracked files such as `.gitignore`. snapshot construction excludes every `.erga/` directory before writing objects, including files already staged or tracked there. this protection applies with any ignore rules and with `erga init --no-exclude` (see [#65](https://github.com/erga-sh/erga/issues/65#issuecomment-7436846159) and [#86](https://github.com/erga-sh/erga/issues/86)).

### identity

a code reference separates identity hints from location:

- **identity hints:** sanitized remote URLs and the repository's root commit ids. they are hints, not stable identifiers: the same repository can be reached by SSH and HTTPS URLs, forks share root commits, shallow clones may not contain the root, a repository can have several roots or none pushed anywhere, and remotes change.
- **location:** the path of the code repository relative to the erga repository, resolved again on each machine.
- erga finds candidate repositories by location, then by hints, after normalizing URLs (for example, treating `git@host:org/repo.git` and `https://host/org/repo` as one). when the match is missing or ambiguous, erga says so and does not guess. an explicit mapping, configured by the user, settles it. the mapping format is defined in `spec/CODE.md`.
- a matching local path alone does not establish identity. before code recovery or any other operation that can change or discard code, erga verifies the mapping: the repository at that path must match the reference's identity hints (for example, contain the base commit and share a root commit), or be confirmed by an explicit user mapping. otherwise the operation is refused.

## consequences

- M1 stays small. M1 checkpoints taken on dirty code are visibly marked as not recoverable.
- the first meaningful demo (M3) can hand off uncommitted work on the same machine, which is the common case. moving it to another machine waits for M5.
- erga adds objects and refs to the code repository from M3. users must be able to see and remove them, so `spec/CODE.md` defines a cleanup command.
- code features need an installed `git`. erga reports clearly when it is missing.

## amendment: agent setup

- status: accepted
- date: 2026-12-05

### context

the [rules for every phase](#rules-for-every-phase) say that without `--code`, erga never changes the code repository's working tree, and that erga does not edit tracked files such as `.gitignore`. the [CLI principles](../../spec/CLI.md#principles) say that a command changes only the erga repository, unless its flags explicitly name another target.

agent integration needs more. the work protocol lives in an agent's instruction file, such as `AGENTS.md`, which is often in the code repository's working tree and tracked, and capture hooks live in vendor configuration, in the project or at user level. the maintainer decided in [#65](https://github.com/erga-sh/erga/issues/65#issuecomment-7436846159) Q5 that "agent setup is an explicit exception to the general repository-only modification rule", and in [#86](https://github.com/erga-sh/erga/issues/86#issuecomment-7437147078) B3 to record that exception by amending this ADR. the amendment adds to the decision above; it does not rewrite it.

### decision

`erga agent setup` may write outside the erga repository, within this trust boundary:

- **what it may write:** only the targets that an adapter spec names for the selected scope (agent instruction files, vendor hook configuration, and generated local files), and the Git exclude file to exclude generated local files. in instruction files it writes only the marked protocol section; in configuration only erga's hook entries.
- **authorization:** nothing is written without explicit approval: a confirmation at a terminal, or an explicit non-interactive approval flag. the exact change is shown first, a dry run shows it and writes nothing, and without authorization a non-interactive run writes no file. tracked instruction files are changed only with that approval, and the change is labeled as tracked.
- **scope:** project-local, untracked configuration is preferred where the vendor supports it. user-level configuration requires an explicit scope selection, and user-level hooks must not capture unrelated projects or sessions.
- **preservation:** existing instructions, hooks, and configuration are preserved; vendor permissions are never weakened; unrelated configuration is never overwritten. setup is idempotent and has a documented removal procedure.
- **source control:** generated local files are excluded from source control through the exclude file that Git reports. erga still never edits `.gitignore` or any other tracked ignore file, and setup never stages, commits, or changes the code repository's index, branches, or `HEAD`.
- **shared content:** hook entries in files inside the project invoke `erga` by command name and contain no absolute local paths, so that a committed file leaks no local path and works for other collaborators.

the statements in the rules for every phase continue to hold for every other command. the exact behavior is specified in [spec/AGENT.md](../../spec/AGENT.md#agent-setup) and [spec/CLI.md](../../spec/CLI.md#erga-agent-setup-agent).

### consequences

- erga can install the work protocol and hooks with one command, so that level 1 integration works for any agent and capture is automatic where hooks exist.
- a command can now change files that are shared through the code repository. explicit approval, the labeled proposal, and the no-write default without a terminal keep that change visible and deliberate.
- the trust boundary from erga to agent configuration is reviewed in the [threat model](../THREAT_MODEL.md).
- the setup implementations (#77, #82, #84) depend on this amendment.
