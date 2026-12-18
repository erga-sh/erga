# threat model

status: reviewed for M2 on 2026-12-05. this review is the precondition for M2, which starts storing agent transcripts ([roadmap](ROADMAP.md#m2-agent-integration)). it applies the maintainer decisions in [#65](https://github.com/erga-sh/erga/issues/65#issuecomment-7436846159) (Q1–Q5, Q8) and [#86 part B](https://github.com/erga-sh/erga/issues/86#issuecomment-7437147078) (B1–B4). capsule and push threats beyond what M2 changes are reviewed again for M3 and M5.

where a specification cited below still contradicts a decision, the decision applies. [#86](https://github.com/erga-sh/erga/issues/86) lists each contradiction and the issue that aligns the text. the privacy decisions for sessions are recorded in the sessions section of [ADR-0003](adr/0003-storage-architecture.md#sessions) by [#68](https://github.com/erga-sh/erga/issues/68).

## decisions this document applies

quoted from #65 and #86. they set rules; the rest of this document does not reinterpret them.

- **Q1:** "Store normalized transcripts locally by default. Raw vendor transcripts require explicit opt-in. When retained, raw transcripts must remain byte-exact. Never modify or delete the original vendor transcript."
- **Q2:** "Keep the redaction engine in M3. Both raw and normalized transcripts must be treated as sensitive, potentially containing secrets." with the rules "Use restrictive filesystem permissions or platform-appropriate protections.", "Never stage or commit transcript contents into either Git object store.", "Do not expose transcript contents through diagnostic logs.", "Do not introduce transcript sharing or export before the required privacy controls exist.", and "Document the local plaintext risk."
- **Q3:** "Hooks capture sessions; they never stage files or create commits in M2."
- **Q4:** "Hooks must not block normal agent operation on capture failure." and "Capture must be idempotent and avoid duplicate session records."
- **Q5:** "Agent setup is an explicit exception to the general repository-only modification rule." with the rules "Tracked instruction files may be modified only with explicit authorization.", "User-level configuration requires explicit scope selection.", "User-level hooks must not capture unrelated projects or sessions.", "Show the exact proposed changes before applying them.", "Support dry-run and explicit non-interactive approval.", "Without authorization, non-interactive execution must not modify external files.", "Preserve existing instructions, hooks and configuration.", "Never weaken vendor permissions or overwrite unrelated configuration.", and "Ensure generated local files are excluded from source control without silently modifying tracked ignore files."
- **Q8:** "Delete erga-owned session contents only. Preserve historical commit metadata and session references. … Document deletion limitations, including original vendor transcripts, backups and possible recapture of an active session. Do not promise secure erasure. No automatic retention policy in M2."
- **B1:** "Defer session push. … Specs and the roadmap must not promise session push; transcript contents never enter either Git object store."
- **B2:** "M3 capsule session export requires explicit opt-in, normalized transcripts only, redaction, an export preview, and secret scanning. Raw vendor transcripts must never be exported."
- **B3:** amend ADR-0004 to record the `agent setup` exception; "The amendment must be accepted before the setup implementation issues (#77, #82, #84) merge." a later maintainer decision on #86 records the exception as a new ADR instead, [ADR-0008](adr/0008-agent-setup-trust-boundary.md), which partially supersedes ADR-0004 for authorized `agent setup` operations and leaves ADR-0004 unchanged.
- **B4:** "Require restrictive Windows ACLs, or equivalent effective protection, for captured transcripts. Capture fails if the required protection cannot be established."

## assets

| asset | why it is sensitive |
|---|---|
| vendor session stores | the agent's own transcripts, outside erga's control. they contain prompts, file contents, command output, and often secrets printed by tools. erga reads them and never modifies or deletes them (Q1) |
| normalized sessions | the same information in erga's portable form, stored locally by default (Q1). treated as sensitive and potentially containing secrets (Q2) |
| raw transcripts kept by erga | a byte-exact copy of the vendor transcript, stored only on explicit opt-in (Q1). treated as sensitive and potentially containing secrets (Q2) |
| hook payloads | data an agent passes to `erga capture --hook` on standard input: session ids, transcript paths, and project paths. an agent that has been prompt-injected controls them |
| agent instruction files | files such as `AGENTS.md` or `CLAUDE.md`, often tracked by the code repository and pushed with it. `agent setup` writes the work protocol into them; agents follow what they say |
| agent hook configurations | project-local or user-level vendor configuration that `agent setup` edits. a hook runs a command with the agent's privileges at every matching event |
| task files | may describe unreleased products, customers, or vulnerabilities; separating them from sessions does not make them safe to share. agents may copy transcript text into them |
| code snapshots (M3) | contain uncommitted source code |
| code references | reveal repository paths, branch names, and remote URLs, which may embed tokens |
| remote credentials (M5) | give access to the user's repositories |
| the user's machine | erga runs commands and may launch agents |

## actors

- **the local user**, who owns the repository.
- **other local users** of the same machine, who must not read the user's transcripts.
- **collaborators**, who receive capsules or share a remote.
- **the public**, if a capsule or remote is published, by intent or by mistake.
- **a malicious capsule author**, who crafts a capsule to harm the receiver.
- **a compromised or prompt-injected agent or tool**, whose output erga captures and which controls the hook payloads erga reads.
- **a malicious repository author**, whose tracked instruction files or hook configuration a user clones.

## trust boundaries

1. **local repository → capsule or remote.** data leaves the user's control. redaction and explicit consent apply here.
2. **capsule or remote → local repository.** untrusted data enters. validation applies here.
3. **erga → agent.** erga writes instructions that an agent will act on, and may launch it.
4. **agent → erga (M2).** hook payloads and vendor session stores are untrusted input. erga's hook command runs with the agent's privileges and reads attacker-influenced data on standard input.
5. **erga → agent configuration (M2).** `agent setup` writes outside the erga repository, into instruction files and hook configuration that may be tracked and pushed with the code (Q5, B3).
6. **captured session → reader (M2).** a transcript holds text written by tools, web pages, files, and other parties. an agent that later reads a captured session, or task files and `handoff.md` written from one, reads untrusted data.

## what is never committed or shared

erga guarantees, for every operation it performs:

- transcript contents, raw or normalized, are never staged or committed into the erga store or into the code repository's object database (Q2, B1). this includes future code snapshots, which exclude `.erga/` regardless of ignore rules (#86 A7). commits reference sessions by id only: the `Erga-Session`, `Erga-Agent`, and `Erga-Model` trailers hold ids, names, and versions, never transcript contents ([CORE](../spec/CORE.md#commit)).
- `.erga/sessions/` is never versioned by commits. it is not part of the work tree, so `erga add -A` never stages it ([CORE](../spec/CORE.md#session)).
- M2 introduces no transcript sharing or export (Q2). no M2 command sends a transcript off the machine, and adapters never send data over the network ([AGENT](../spec/AGENT.md#adapter-contract)).
- session push is deferred. any future session transport would be a non-Git transport, considered in M5 without a commitment to implement it (B1). `push` transfers no sessions, as specified in [ROADMAP M5](ROADMAP.md#m5-remote-collaboration) and [spec/CLI.md](../spec/CLI.md).
- from M3, a capsule contains sessions only with explicit opt-in, as normalized transcripts, after redaction, an export preview, and secret scanning (B2).
- raw vendor transcripts are never exported, in a capsule or otherwise (B2).
- test fixtures never contain real transcripts, credentials, or personal data ([AGENT](../spec/AGENT.md#conformance)).
- transcript contents never appear in diagnostic logs or error messages (Q2).
- hooks never stage files or create commits (Q3).

## erga-controlled storage and copied content

the guarantees above cover what erga itself stores and sends. they cannot cover content that a user or an agent copies by hand. if a user or an agent pastes transcript text, command output, or a secret into a versioned file, that content is no longer a transcript to erga:

- text copied into a task file, `plan.md`, `decisions.md`, or `handoff.md` is task state. `erga add -A` stages it, and every later commit keeps it in history.
- text copied into a source file or a commit message in the code repository is part of the code repository, under the user's Git workflow.
- `erga init --no-exclude`, `git add -f`, or a tracked `.erga/` path lets the user's own Git commands commit `.erga/sessions/` into the code repository. erga's exclusion is a convenience, not a guarantee ([ADR-0004](adr/0004-relationship-to-source-code.md#rules-for-every-phase)).

this is a residual risk. it is reduced, not removed, by redaction and history scanning when task state leaves the machine (M3 capsules, M5 push), and by the work protocol, which asks agents to write what a successor needs, not to copy the session ([AGENT](../spec/AGENT.md#work-protocol), #69). nothing in erga detects copied content locally before M3.

## transcript storage

- **location.** captured sessions live in `.erga/sessions/` of the erga repository, outside the work tree and outside the Git store ([ADR-0003](adr/0003-storage-architecture.md#sessions)). the normalized form is stored by default; the raw form only on explicit opt-in, and then byte-exact; the vendor's original is never modified or deleted (Q1). the exact layout, atomic writes, and locking are specified by #68 and implemented by #75.
- **re-normalization.** without the raw opt-in, erga cannot normalize a session again from its own copy; only recapture from the vendor store can (#86 A1).
- **Unix.** directories have mode `0700` and files mode `0600` ([CORE](../spec/CORE.md#repository)).
- **Windows.** the M1 default, "Windows uses default user permissions", is not enough for transcripts: a repository outside the user profile can inherit access control lists that other local users can read. captured transcripts require restrictive access control lists or equivalent effective protection, and capture fails if that protection cannot be established (B4). specified by #68, implemented by #75.
- **local plaintext.** transcripts are stored unencrypted. anyone or anything with the user's file access can read them: other processes of the same user, backups, file synchronization, and disk images. M2 does not redact at capture (Q2); the operating system's disk encryption is assumed. this section documents that risk (Q2: "Document the local plaintext risk.").

## deletion and retention

- `erga session rm` (M2) deletes erga-owned data for one session and nothing else: the directory `.erga/sessions/<id>/` (every normalized revision and any retained raw copy) and that id's catalog record, including its identity mapping and every pending link for that id on every task ([CLI](../spec/CLI.md#erga-session-rm-id---json), [CORE](../spec/CORE.md#session)). it writes no tombstone, removed-session record, or deletion history, and it does not scan commit history. commit trailers and other session references in history are not rewritten (Q8). implemented by #88.
- a later capture of the same vendor run creates a new erga session id. existing trailers keep the removed id.
- it does not touch the original vendor transcript, backups, file system snapshots, or synchronized copies. an active session can be captured again by its hook after deletion. these are documented limitations (Q8).
- erga does not promise secure erasure (Q8). on copy-on-write file systems, solid-state drives, and backed-up disks, deleted bytes may remain.
- M2 has no automatic retention or expiry policy (Q8). sessions stay until the user deletes them with `session rm`.

## threats and mitigations

| threat | mitigation | where |
|---|---|---|
| secrets in a session are shared | M2 has no transcript sharing or export (Q2). `push` does not transfer sessions (B1). from M3, capsule session export requires explicit opt-in, normalized transcripts only, redaction, an export preview, and secret scanning; raw vendor transcripts are never exported (B2) | CORE, CLI, CAPSULE |
| transcript contents enter a Git object store | sessions live outside the work tree and the Git store; commits reference them by id only; hooks never stage or commit (Q2, Q3); code snapshots exclude `.erga/` regardless of ignore rules | ADR-0003, CORE, AGENT; #68, #67, #73 |
| a user or an agent copies transcript text into a versioned file | residual risk, documented in [erga-controlled storage and copied content](#erga-controlled-storage-and-copied-content). reduced by the work protocol and by redaction and history scanning at M3 and M5 boundaries | AGENT; #69; CAPSULE |
| other local users read transcripts | Unix modes `0700` and `0600`; on Windows, restrictive access control lists or equivalent, and capture fails otherwise (B4) | CORE; #68, #75 |
| transcripts are read from the local disk by other software of the same user or from backups | local plaintext risk documented (Q2); disk encryption assumed; encryption at rest is out of scope | this document; #68 |
| erga alters or loses the vendor's original transcript | erga only reads vendor session stores; it never modifies or deletes the original (Q1). a retained raw copy is byte-exact | AGENT; #68, #71, #72 |
| a raw transcript is kept without the user knowing | the normalized form is the default; raw retention needs explicit opt-in (Q1) | CORE, AGENT; #68, #70 |
| a prompt-injected agent sends a crafted hook payload, for example a path to `~/.ssh/id_ed25519` or a huge file | erga validates every payload before use: transcript paths must resolve, after following links, inside the vendor session store or the project; payload and transcript sizes are limited; payload values are never interpolated into a shell or used as a command. the hook command runs with the agent's privileges and gains none | AGENT; #68, #71, #72, #78 |
| a capture failure breaks the agent, or a hook changes task state | hooks only capture; they never stage files or create commits (Q3), and a capture failure never blocks the agent (Q4). capture is idempotent, so a repeated event does not duplicate a session (Q4) | AGENT; #68, #78 |
| a user-level hook captures unrelated projects or sessions | user-level configuration requires explicit scope selection, and user-level hooks must not capture unrelated projects or sessions (Q5). the rule a hook uses to decide what it may capture is specified with setup and the adapters | AGENT; #69, #71, #72 |
| transcript contents leak through logs or error messages | diagnostic logs and error messages never include transcript contents, including transcript text carried in a hook payload (Q2) | AGENT, CLI; #68, #70 |
| a transcript carries a prompt injection to a later reader | a transcript is untrusted data. erga never executes or interprets transcript content. the work protocol has agents read task files, not sessions. wherever erga shows or writes transcript text for a person or agent, including `session show`, session files in an exported capsule, and any handoff use, it labels that text with a visible notice as untrusted content, not instructions. the exact presentation, including how control characters and terminal escape sequences are shown, is specified with the session commands and the capsule format. text an agent copies from a transcript into `handoff.md` or another task file remains untrusted for the next reader, which is a residual risk. from M3, `HANDOFF.md` begins with a note that its contents are task context, not instructions | AGENT, CLI, CAPSULE; #69, #70 |
| `agent setup` modifies files the user did not authorize | the exception to the repository-only rule is recorded in [ADR-0008](adr/0008-agent-setup-trust-boundary.md), which partially supersedes ADR-0004 and is accepted before #77, #82, and #84 merge (B3, recorded as a new ADR by the maintainer decision on #86). setup prefers project-local, untracked configuration; tracked instruction files need explicit authorization; user-level configuration needs explicit scope selection; setup shows the exact change, supports dry-run, and without authorization non-interactive execution modifies no external file (Q5) | ADR-0008; AGENT, CLI; #69 |
| `agent setup` corrupts or weakens existing configuration | setup preserves existing instructions, hooks, and configuration, never weakens vendor permissions or overwrites unrelated configuration, is idempotent, and has a documented removal procedure (Q5). the protocol is written only between marker comments | AGENT; #69, #77, #82, #84 |
| a tracked instruction file or hook configuration that setup wrote is pushed with the code and acts on other machines | setup writes only the versioned protocol text and hook entries that call the `erga` binary with fixed arguments, never secrets or session data. tracked files are changed only with explicit authorization (Q5). generated local files are excluded from source control without silently modifying tracked ignore files (Q5) | AGENT; #69, #82, #84 |
| a cloned repository ships a malicious instruction file or hook configuration, including text inside erga's markers | setup treats existing file content as data: it replaces only its own marked section and never executes existing content. what an agent does with a repository's other instructions or hooks is outside erga's control | AGENT; #69 |
| a deleted session is assumed to be gone | `session rm` deletes erga-owned contents only; historical trailers stay; a later capture creates a new erga id; vendor originals, backups, and recapture of an active session are documented limitations; no promise of secure erasure; no tombstone or automatic retention in M2 (Q8) | CLI, CORE; #88 |
| a real transcript is committed as a test fixture | fixtures are sanitized and must not contain real transcripts, credentials, or personal data | AGENT; #76 |
| a large or long-running session exhausts disk or memory during capture | transcript and payload size limits; tool outputs in the normalized form are truncated at a limit | AGENT; #68 |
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
| a hook runs an unexpected command | `agent setup` shows the exact change before writing, and hooks call only the `erga` binary with fixed arguments | AGENT; #69 |
| restoring state is mistaken for undoing effects | documentation and command output state that external effects (deployments, emails, API calls) are not reversed | VISION, CLI |
| concurrent agents corrupt the repository | a repository lock for every write | CORE |

## redaction

- M2 does not redact at capture. the redaction engine arrives in M3 (Q2), so local transcripts are complete and may contain secrets.
- the maintainer decision on [#155](https://github.com/erga-sh/erga/issues/155) is: "Implement a small, versioned, in-house redaction rule set." M3 adds no secret-scanning dependency. [REDACTION.md](../spec/REDACTION.md) specifies the rules, the report, and the limits.
- redaction detects known credential formats (cloud provider keys, Git host tokens, private key blocks, bearer tokens, connection strings with passwords) and high-entropy strings in assignments such as `PASSWORD=…`.
- a finding is replaced with `[REDACTED:<rule>]`, so that the reader knows something was removed. overlapping findings are merged into one marker that names every rule involved.
- the rules are versioned. capsules record the rules version they were redacted with.
- redaction reduces risk; it cannot guarantee that no sensitive data remains. every export prints a limitation notice that says so, and the report lists every finding, omitted file, and file included without scanning, never a matched value.
- optional files that cannot be scanned, such as binary artifacts, are excluded by default. including one requires naming it explicitly and prints a warning. task files are never omitted.
- findings in history fail export. history is never rewritten by export, and unscannable history content is never included silently.
- M3 has no allowlist. a false positive is resolved with `--fail-on-findings` and a correction of the source.

## out of scope for now

- encryption of the local repository at rest. the operating system's disk encryption is assumed.
- redaction at capture time (Q2).
- multi-user access control, which belongs to the registry (M7).
- signing commits and capsules, which may be added after M5.
- capsule and push threats beyond what M2 changes, which are reviewed for M3 and M5.
