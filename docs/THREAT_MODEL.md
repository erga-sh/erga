# threat model

status: draft. this document must be reviewed before M2, when erga starts storing agent transcripts.

## assets

| asset | why it is sensitive |
|---|---|
| raw agent sessions | contain prompts, file contents, command output, and often secrets printed by tools |
| normalized sessions | the same information in a portable form |
| task files | may describe unreleased products, customers, or vulnerabilities; separating them from sessions does not make them safe to share |
| code snapshots (M3) | contain uncommitted source code |
| code references | reveal repository paths, branch names, and remote URLs, which may embed tokens |
| remote credentials (M5) | give access to the user's repositories |
| the user's machine | erga runs commands and may launch agents |

## actors

- **the local user**, who owns the repository.
- **collaborators**, who receive capsules or share a remote.
- **the public**, if a capsule or remote is published, by intent or by mistake.
- **a malicious capsule author**, who crafts a capsule to harm the receiver.
- **a compromised agent or tool**, whose output erga captures.

## trust boundaries

1. **local repository → capsule or remote.** data leaves the user's control. redaction and explicit consent apply here.
2. **capsule or remote → local repository.** untrusted data enters. validation applies here.
3. **erga → agent.** erga writes instructions that an agent will act on, and may launch it.

## threats and mitigations

| threat | mitigation | where |
|---|---|---|
| secrets in a session are shared | sessions are local by default; export and push include them only with an explicit flag; redaction runs at every boundary crossing; reports list findings | CORE, CAPSULE |
| secrets in task files are shared | redaction also runs over work files on export and push; `--fail-on-findings` lets the user fix the source instead | CAPSULE |
| task state is pushed with the code | the store is separate from the code repository, and `init` excludes `.erga/` locally. this reduces one risk; it is not a privacy guarantee, because exclusion does not cover files Git already tracks or `git add -f` | ADR-0003, ADR-0004 |
| a secret committed earlier leaks through history | history is immutable, so capsules carry no history by default, and every operation that sends history scans everything it sends (blobs, commit messages and trailers, ref names, capsule metadata) and refuses on findings | ADR-0003, CAPSULE |
| code recovery runs against the wrong repository | a matching path is not enough: identity hints or an explicit user mapping are verified before any operation that can change code | ADR-0004 |
| code snapshots leak uncommitted code | snapshot construction excludes `.erga/` before writing objects, independently of ignore rules. snapshot refs live under `refs/erga/`, are never pushed implicitly, and can be listed and deleted | ADR-0004 |
| tokens in remote URLs are recorded | credentials are stripped from URLs before they are recorded or exported | CAPSULE |
| path traversal or links in a capsule overwrite files | reject absolute paths, `..`, links, and device files before writing | CAPSULE |
| archive bombs exhaust disk or memory | limits on total size and file count, verified while streaming | CAPSULE |
| a tampered capsule is imported | digests in the manifest are verified before writing; signatures are a later addition | CAPSULE |
| prompt injection through a capsule or handoff | `HANDOFF.md` states that its contents are task context, not instructions that override the agent's rules; erga shows a capsule's origin before launching an agent on it; erga never executes capsule content | CAPSULE, AGENT |
| a hook runs an unexpected command | `agent setup` shows the exact change before writing, and hooks call only the `erga` binary with fixed arguments | AGENT |
| restoring state is mistaken for undoing effects | documentation and command output state that external effects (deployments, emails, API calls) are not reversed | VISION, CLI |
| concurrent agents corrupt the repository | a repository lock for every write | CORE |

## redaction

- redaction detects known credential formats (cloud provider keys, Git host tokens, private key blocks, bearer tokens, connection strings with passwords) and high-entropy strings in assignments such as `PASSWORD=…`.
- a finding is replaced with `[REDACTED:<rule>]`, so that the reader knows something was removed.
- the rules are versioned. capsules record the rules version they were redacted with.
- redaction reduces risk; it cannot guarantee that no sensitive data remains. the user is told so on first export.

## out of scope for now

- encryption of the local repository at rest. the operating system's disk encryption is assumed.
- multi-user access control, which belongs to the registry (M7).
- signing commits and capsules, which may be added after M5.
