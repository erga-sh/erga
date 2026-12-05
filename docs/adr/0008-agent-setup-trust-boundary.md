# ADR-0008: agent setup trust boundary

- status: accepted
- date: 2026-12-05
- partially supersedes: [ADR-0004](0004-relationship-to-source-code.md), two restrictions in its rules for every phase, for authorized `erga agent setup` operations only

## context

[ADR-0004](0004-relationship-to-source-code.md#rules-for-every-phase) restricts what erga may change in the code repository: "without `--code`, erga never changes the code repository's working tree, index, branches, or `HEAD`", and "erga does not edit tracked files such as `.gitignore`". the [CLI principles](../../spec/CLI.md#principles) say that a command changes only the erga repository, unless its flags explicitly name another target.

agent integration needs more. the work protocol lives in an agent's instruction file, such as `AGENTS.md`, which is often in the code repository's working tree and tracked. capture hooks live in vendor configuration, in the project or at user level.

the maintainer decided in [#65](https://github.com/erga-sh/erga/issues/65#issuecomment-7436846159) Q5 that "agent setup is an explicit exception to the general repository-only modification rule", with the rules "Tracked instruction files may be modified only with explicit authorization.", "User-level configuration requires explicit scope selection.", "User-level hooks must not capture unrelated projects or sessions.", "Show the exact proposed changes before applying them.", "Support dry-run and explicit non-interactive approval.", "Without authorization, non-interactive execution must not modify external files.", "Preserve existing instructions, hooks and configuration.", "Never weaken vendor permissions or overwrite unrelated configuration.", and "Ensure generated local files are excluded from source control without silently modifying tracked ignore files." [#86](https://github.com/erga-sh/erga/issues/86#issuecomment-7437147078) B3 requires the exception to be recorded and accepted before the setup implementation issues (#77, #82, #84) merge.

## options

1. **amend ADR-0004:** add a section with its own status to the accepted ADR. [ADR-0001](0001-record-architecture-decisions.md) says that accepted ADRs are not rewritten and defines no amendment.
2. **a new ADR that partially supersedes ADR-0004:** record the exception and its trust boundary here, and supersede only the restrictions it changes.

the maintainer chose option 2 on [#86](https://github.com/erga-sh/erga/issues/86): "Choose option 2, with partial supersession. Keep ADR-0001 unchanged. Do not introduce a general additive amendment mechanism or a one-off exception. Move the proposed agent setup amendment into a new ADR, using the next available ADR number (e.g. ADR-0008: agent setup trust boundary). Explicitly supersede only the relevant restrictions in ADR-0004 for authorized agent setup operations. All other decisions in ADR-0004 remain in force. Preserve the original decision text. Record the relationship between the ADRs in the ADR index. Update the affected specification references. Preserve the substantive maintainer decisions in #65 and #86. This is a change to the trust boundary, not merely a clarification."

## decision

`erga agent setup` may write outside the erga repository, within this trust boundary.

- **what it may write:** only the targets that an adapter spec names for the selected scope (agent instruction files, vendor hook configuration, and generated local files), and the exclude file that Git reports, to exclude generated local files. in instruction files it writes only the marked protocol section; in configuration, only erga's hook entries.
- **authorization:** nothing is written without explicit approval: a confirmation at a terminal, or an explicit non-interactive approval flag. the exact change is shown first, a dry run shows it and writes nothing, and without authorization a non-interactive run writes no file. tracked instruction files are changed only with that approval, and the change is labeled as tracked.
- **scope:** project-local, untracked configuration is preferred where the vendor supports it. user-level configuration requires an explicit scope selection, and user-level hooks must not capture unrelated projects or sessions.
- **preservation:** existing instructions, hooks, and configuration are preserved; vendor permissions are never weakened; unrelated configuration is never overwritten. setup is idempotent and has a documented removal procedure.
- **source control:** generated local files are excluded from source control through the exclude file that Git reports, and setup fails before writing one that Git would still not ignore. setup never edits `.gitignore` or any other tracked ignore file, never stages or commits, and never changes the code repository's index, branches, or `HEAD`.
- **shared content:** hook entries in files inside the project invoke `erga` by command name and contain no absolute local paths, so that a committed file leaks no local path and works for other collaborators.

the exact behavior is specified in [spec/AGENT.md](../../spec/AGENT.md#agent-setup) and [spec/CLI.md](../../spec/CLI.md#erga-agent-setup-agent).

### what this supersedes

for authorized `erga agent setup` operations within the boundary above, and for nothing else:

- "without `--code`, erga never changes the code repository's working tree" in ADR-0004 is superseded: setup may write its targets in the working tree. the rest of that rule, about the index, branches, and `HEAD`, still applies to setup.
- "erga does not edit tracked files such as `.gitignore`" in ADR-0004 is superseded for tracked instruction files and tracked hook configuration. setup still never edits `.gitignore` or any other tracked ignore file.

all other decisions in ADR-0004 remain in force, and its text is unchanged. every other command keeps both restrictions.

## consequences

- erga can install the work protocol and hooks with one command, so that level 1 integration works for any agent and capture is automatic where hooks exist.
- a command can now change files that are shared through the code repository. this is a change to the trust boundary, not a clarification. explicit approval, the labeled proposal, and the no-write default without a terminal keep that change visible and deliberate.
- the trust boundary from erga to agent configuration is reviewed in the [threat model](../THREAT_MODEL.md).
- the setup implementations (#77, #82, #84) depend on this ADR being accepted.
