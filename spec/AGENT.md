# agent integration

status: draft. terms are defined in [CORE.md](CORE.md).

## purpose

an agent adapter connects erga to one agent tool. adapters let erga capture what an agent did, normalize it into a vendor-neutral form, and prepare another agent to continue. the core never depends on a specific adapter.

## integration levels

erga integrates with agents at three levels. every agent gets level 1; adapters add levels 2 and 3.

| level | name | mechanism | requires |
|---|---|---|---|
| 1 | protocol | the agent follows the [work protocol](#work-protocol): it reads and updates the task files and runs erga commands | the agent can read files and run shell commands |
| 2 | capture | the adapter imports the agent's session records into erga | a readable session store or hook mechanism |
| 3 | launch | the adapter starts the agent with a handoff brief | a scriptable command line |

level 1 is what makes erga agent-agnostic: Claude Code, Codex, Antigravity, and local agents built on Ollama all support it without an adapter. M2 covers levels 1 and 2. level 3 starts in M3.

## work protocol

the work protocol is a short set of instructions that `erga agent setup` installs into an agent's instruction file (for example `AGENTS.md`, or a vendor-specific file such as `CLAUDE.md`). it is how every agent reaches level 1: the agent reads and updates the task files and records checkpoints itself. hooks only capture sessions; they never stage files or create commits ([#65](https://github.com/erga-sh/erga/issues/65#issuecomment-7436846159) Q3).

the protocol must leave the task resumable without the session: anything learned in the session that a successor needs goes into the task files, written in the agent's own words. transcript contents never go into task files, because `erga add -A` stages the whole work tree and transcript contents must never enter a Git object store (Q2).

### versions

the protocol text is versioned with a positive integer. a change to the text, including a wording change, is a new version. the version in this document is the one that the current erga installs. older versions are not kept in this document; `erga agent setup` replaces any older section (see [agent setup](#agent-setup)).

| version | milestone | change |
|---|---|---|
| 1 | M2 | first version. ends with updating `handoff.md` and a checkpoint; there is no `erga handoff` call (Q6). |

M3 introduces `erga handoff` and a new protocol version that uses it (Q6).

### markers

the installed protocol is a section of the instruction file between two marker lines. the markers are HTML comments, so rendered Markdown does not show them:

- the begin marker is exactly `<!-- erga:protocol begin version=<N> -->`, where `<N>` is the protocol version in decimal without leading zeros.
- the end marker is exactly `<!-- erga:protocol end -->`.
- a valid marker line contains the marker and nothing else: no leading or trailing whitespace. the line ending (`LF` or `CRLF`) is not part of the comparison.
- a line that is not a valid marker line, but starts with `<!-- erga:protocol` once leading spaces and tabs are removed, is a malformed marker. an indented marker is malformed. setup and `--remove` report it and write nothing, so they do not append a second section and do not leave the indented lines in place.
- the section is the begin marker line, the protocol text, and the end marker line, each terminated by a line ending.

### protocol v1

the section installed for version 1 is the following text, byte for byte, with `LF` line endings (see [line endings](#line-endings) for files that use `CRLF`). the code block fence is not part of the text; the text ends with a line ending after the end marker.

````markdown
<!-- erga:protocol begin version=1 -->
## erga work protocol

this project records task state with erga, and a successor must be able to continue the task from the task files alone. first select the repository with the same rules erga uses, from the current directory. when `ERGA_DIR` is set to a non-empty path, that path is the erga directory and parent directories are not searched. a relative path is resolved from the current directory. when `ERGA_DIR` is unset, the erga directory is the nearest `.erga` directory found by starting at the current directory and moving up. when `ERGA_DIR` is empty, or no erga directory is selected, stop: do not edit task files and do not record a checkpoint. the task files are `work/handoff.md`, `work/task.md`, `work/plan.md`, and `work/decisions.md` inside the selected erga directory. run each erga command from the current directory, without `-C` and without changing `ERGA_DIR`, so the command selects that same repository. follow these steps.

1. before starting, read `work/handoff.md`, `work/task.md`, and `work/plan.md` in the selected erga directory. a missing file is not an error.
2. keep `work/plan.md` in the selected erga directory current: mark a step `- [x]` when it is done, and add or change steps when the plan changes.
3. when you choose between alternatives, append the decision to `work/decisions.md` in the selected erga directory, with the reason and the rejected options.
4. after completing a meaningful step, record a checkpoint: run `erga add -A`, then `erga commit --kind checkpoint -m "<summary>"`. the work tree contains only task state, so staging everything is safe.
5. never copy session transcripts, raw tool output, credentials, or other secrets into the task files. `erga add -A` stages every task file, and transcript contents must never be committed. write what a successor needs in your own words.
6. before stopping, rewrite `work/handoff.md` in the selected erga directory for a reader with no access to this session: the current state, what is done, what remains, and open questions. then record a checkpoint as in step 4.

<!-- erga:protocol end -->
````

rules for the text:

- it contains no `erga handoff` call (Q6), no vendor-specific instruction, and no absolute path.
- it selects one repository for every task file and every erga command, using the same rules as [repository selection](CLI.md#invocation), including `ERGA_DIR`. a non-empty `ERGA_DIR` names the erga directory and disables the upward search. an empty `ERGA_DIR` selects no repository, and the agent stops without editing task files or recording a checkpoint. when `ERGA_DIR` is unset, the repository is the nearest `.erga` found by moving up from the current directory. every task file path is `work/<file>` inside that selected directory, the same directory `erga add` and `erga commit` stage, not `.erga/work/<file>` under its parent. commands run from that same current directory, without `-C` and without changing `ERGA_DIR`, so a relative `ERGA_DIR` is not resolved from another directory. an agent may read the instruction file from a subdirectory, for example through a parent `AGENTS.md`, and a path relative to its current directory would then miss the task files.
- it refers only to commands and flags that exist in the milestone that installs it.
- it has agents read task files, not sessions, and makes no handoff use of transcript text. text an agent nevertheless carries over from a session into a task file stays untrusted for the next reader, a residual risk recorded in the [threat model](../docs/THREAT_MODEL.md). the M3 protocol version that uses `erga handoff` must keep the threat model's rule that any handoff use of transcript text carries a visible untrusted-content label.

## agent setup

`erga agent setup <agent>` installs an agent's integration: the work protocol and, where the adapter supports them, capture hooks. it is the explicit exception to the rule that a command changes only the erga repository ([#65](https://github.com/erga-sh/erga/issues/65#issuecomment-7436846159) Q5, recorded in the [ADR-0008](../docs/adr/0008-agent-setup-trust-boundary.md)). the command line, the proposal, approval, exit codes, and the behavior for each file state are specified in [CLI.md](CLI.md#erga-agent-setup-agent). this section defines what an adapter contributes and the rules every target follows.

### targets

each adapter spec (`spec/adapters/<name>.md`) lists, for each scope it supports, every file setup may write and what it writes there. there are two scopes:

- **project** (the default): files in the project directory, which is the directory that contains the erga directory (`.erga`). adapters prefer project-local, untracked configuration where the vendor supports it (Q5).
- **user**: user-level configuration outside the project, for example in the home directory. it is used only when the user selects it explicitly (Q5). an adapter that has no user-level target does not support this scope.

a target is one of:

- **instruction file:** a Markdown file the agent reads. setup writes only the marked protocol section ([markers](#markers)).
- **hook configuration:** a vendor configuration file. setup writes only erga's hook entries.
- **generated local file:** a file setup creates that is meant to stay on this machine, for example a vendor's local settings file. it is excluded from source control as described in [exclusion](#exclusion-from-source-control). which targets are generated local files is stated in the adapter spec.

setup writes no other files: nothing outside the targets the adapter spec names for the selected scope, apart from the Git exclude file for generated local files. it does not change permissions of existing files, stage files, create commits, or change the code repository's index, branches, or `HEAD`.

### selection

setup installs one of two selections ([ADR-0009](../docs/adr/0009-adapter-compatibility.md)):

- **full** (the default): the protocol section and, where the adapter spec names hook targets for the selected scope, erga's hook entries.
- **protocol-only**, selected only with `--protocol-only`: the protocol section alone. hook targets are not written, and their contents do not affect the result.

rules for both selections:

- **protocol requirement.** setup requires `protocol` to be `supported` for the detected installation ([capability status](#capability-status)). otherwise it fails with exit code 1 before writing anything and before showing a proposal, and names the agent and the status of `protocol`. if the adapter spec cannot establish the instruction contract for the installed release, setup refuses the vendor-specific write; it never substitutes another target, such as `AGENTS.md` through `generic`.
- **hook requirement.** full setup also requires the hook setup requirements that the adapter spec states for the installed release. when they are not met, full setup fails with exit code 1 before writing anything, the protocol section included, and before showing a proposal. it names the agent, the unmet requirement, and the status of `capture.hook`, and may mention `--protocol-only` as an explicit choice.
- **no silent fallback.** protocol-only setup is never selected implicitly: not by an unverified or unknown release, a missing hook mechanism, a configuration value, or an environment variable. a hook setup request either installs its hooks or fails.
- **coverage is reported accurately.** protocol-only setup and protocol-only removal state, with the proposal, that they leave hook configuration unchanged: they install no hooks, and hook entries already present, including erga's own from an earlier full setup, can still run and capture sessions. `--remove` without `--protocol-only` removes erga's hook entries too. without such entries, sessions are captured only with `erga capture` where `capture.import` is `supported`, and session linking depends on that capture.
- **existing hooks are kept.** protocol-only setup leaves erga's hook entries from an earlier full setup in place. it never removes, adds, or validates hook entries.
- an adapter with no hook targets for the selected scope, such as `generic`, writes the same change for both selections.

### rules for every target

these rules restate #65 Q5 for implementers.

- **show before writing.** the exact change to every target is shown before it is applied. `--dry-run` shows it and writes nothing.
- **explicit approval.** nothing outside the erga repository is written without approval: a confirmation at a terminal, or `--yes`. without approval, a non-interactive run writes no file.
- **tracked files.** a file tracked by Git is changed only with that approval, and the proposal labels it as tracked, so that the user sees that the change would be shared through the code repository.
- **user scope.** user-level configuration is written only with `--scope user`. user-level hooks must not capture unrelated projects or sessions: a user-scope hook entry identifies the project it was installed for, and `erga capture --hook` captures nothing for a payload from any other project. the identification and the capture side are specified in the adapter specs and with `capture`.
- **preserve existing content.** content outside the protocol section and outside erga's hook entries is preserved byte for byte, including line endings. existing instructions, hooks, and configuration are never removed, reordered, or rewritten.
- **never weaken permissions.** setup never adds, removes, or changes a vendor permission, approval, or sandbox setting, and never overwrites unrelated configuration.
- **idempotent.** running setup again with the same erga version, agent, scope, and selection, while detection reports the same installation, writes nothing: every file stays byte-identical. a protocol-only run after a full setup also writes nothing.
- **removal.** `--remove` removes what setup installed, with the same proposal and approval rules and the same selection ([removal](#removal)).

### hooks

in a full setup, vendor hook installation is part of the same setup operation as the protocol: the adapter supplies the hook configuration changes for the selected scope, and they are shown, approved, and applied together with the protocol section. the vendor file formats, events, and how erga's entries are recognized are defined in the adapter specs (`claude-code`: #71, `codex`: #72). every adapter follows these rules:

- hooks only capture. a hook entry runs `erga capture --hook <name>` and is never configured to stage files or create commits (Q3).
- setup parses the existing configuration and adds only erga's entries. malformed configuration is an error, and nothing is written.
- a hook entry that is already present and current is left unchanged, so that a second run adds no duplicate.
- **no absolute local paths in project files.** hook entries in files inside the project directory, whether tracked or not, invoke `erga` by its command name, resolved from `PATH`, and refer to project files only by paths relative to the project directory. an untracked file can be committed later, and an absolute path to the erga binary or the user's home would leak local paths into a shared repository and break for other collaborators. absolute paths are allowed only in user-scope files, which are not in any repository.
- when `erga` is not found on `PATH`, setup warns that the installed hooks will not run until it is.

### exclusion from source control

generated local files must be excluded from source control without silently modifying tracked ignore files (Q5).

- when a generated local file is in a Git working tree and not already ignored, setup proposes adding its path, relative to the working tree root, to the exclude file that Git reports (`git rev-parse --git-path info/exclude`), as `erga init` does for `.erga/`. this change is part of the proposal and needs the same approval.
- setup never edits `.gitignore` or any other tracked ignore file.
- the exclusion must be effective. setup fails with exit code 1 before writing any target, naming the file and the reason, when a generated local file would not be ignored by Git after the proposed exclusion:
  - the file is already tracked. an exclusion does not affect tracked files, and setup does not untrack it.
  - a pattern with higher precedence than the exclude file re-includes the path, for example a `!` pattern in a `.gitignore`. `git check-ignore -v --no-index <path>` reports the deciding pattern.

  setup does not work around either case by editing a tracked ignore file or the index; the user resolves it.
- if the project directory is in a Git working tree and `git` is not available, setup cannot ensure the exclusion. it fails without writing when a selected target is a generated local file.
- removal leaves exclude entries in place. they are local and do not affect other users.

### removal

`erga agent setup <agent> --remove` removes the protocol section and erga's hook entries from the targets of the selected scope, under the same proposal and approval rules. `erga agent setup <agent> --remove --protocol-only` removes only the protocol section and leaves every hook target unchanged, erga's own hook entries included. a file that becomes empty is deleted. the exact byte-level rules are in [CLI.md](CLI.md#removal).

removal removes only erga's own content: the marked protocol section, the `<!-- erga:separator -->` line immediately before it, and erga's hook entries as the adapter spec identifies them, even an entry that predates setup. it never removes or rewrites other instructions, hooks, or configuration. removal does not depend on detection: it needs no installed agent and no verified release, so an integration can be removed after the agent is upgraded or uninstalled.

without erga, the integration can be removed by hand:

1. in the instruction file, if the line immediately before the begin marker is exactly `<!-- erga:separator -->`, delete that line. it is the separator setup inserted, and no other line is. then delete every line from the begin marker through the end marker. do not delete a blank line. delete the file if nothing else remains.
2. remove erga's hook entries as described in the adapter spec.
3. optionally, remove the lines setup added to the Git exclude file.

### line endings

a target file keeps its line endings. setup writes the protocol section with the line ending of the file's first line: `CRLF` if that line ends in `CRLF`, otherwise `LF`. a file without any line ending, and a new file, use `LF`. if appending to an unterminated file completes its first line ending by adding `LF` after a final `CR`, follow the [append rule](CLI.md#byte-rules) and write the section with `CRLF`.

## adapter contract

an adapter is a Go type in `internal/agent/<name>` that satisfies:

```go
type Adapter interface {
	Name() string
	Detect(ctx context.Context) (Detection, error)
	Sessions(ctx context.Context, project string) ([]SessionRef, error)
	ResolveHook(ctx context.Context, project string, payload []byte) (SessionRef, error)
	Capture(ctx context.Context, ref SessionRef, id string, source io.Reader, normalized io.Writer) error
	Launch(ctx context.Context, h Handoff) (Command, error)
}
```

| type | fields and meaning |
|---|---|
| `SessionRef` | `Key string`, a stable, nonempty identity within the adapter and erga repository; `VendorID string`, empty if the vendor has no id; `Project string`, the absolute originating project directory; `Source string`, the absolute transcript path; `StartedAt time.Time`, zero when unknown; `Diagnostic CaptureDiagnostic`, empty for an identified run. an associated run with a known start but no usable identity may be listed with empty `Key` and `VendorID` and a content-free `Diagnostic`, so `--latest` fails on it instead of falling back to an older run. the core never captures or matches such a reference. the adapter documents how it derives the same key for manual discovery and hooks, using a documented vendor identity and its namespace. when it cannot identify a run reliably, it fails capture. keys are opaque and are never interpreted as paths. |
| `Captured` | the core's successful capture result, with `ID string` (the erga id), `Revision string` (the normalized content digest), and `Changed bool` (whether a new normalized revision became current). the adapter writes the normalized data through the provided writer. the result carries no transcript bytes. |
| `Detection` | `Installed bool`, `Version string` (empty if unknown), `SessionStore string` (absolute directory or empty if unknown or unavailable), `Capabilities []string` (distinct capability identifiers with status `supported`), and `Unverified []string` (distinct capability identifiers with status `unverified`). the two lists are disjoint. every other capability is `unsupported` ([capability status](#capability-status)). |
| `Handoff` | `Project string` and `BriefPath string`, both absolute paths selected by the caller. the brief is a task file. |
| `Command` | `Path string` for the executable, `Args []string` for arguments excluding the executable, and `Dir string` for the absolute working directory. arguments are passed directly to the process. |
| `ErrNotSupported` | sentinel error for an unavailable operation. callers recognize it even when wrapped with `errors.Is`. returns that include an error carry no usable result. |

- `Name` returns the stable adapter id used in capture and detection, such as `claude-code`. ids consist of lowercase ASCII letters, digits, and internal hyphens, beginning with a letter, with no trailing or consecutive hyphens.
- `Detect` returns a zero detection and no error for a missing installation. it returns an error if probing fails. `Sessions` lists only sessions associated with the project, newest known start time first, unknown starts last, breaking ties by ascending key. a supported listing with no matches succeeds with an empty list.
- `ResolveHook` validates the vendor envelope and resolves the referenced run. the core gives it a bounded payload and an independently discovered project. this operation only resolves a reference. it may consult validated vendor metadata and must not open a payload-supplied transcript path before core validation. unsupported operations return `ErrNotSupported` and are omitted from capabilities. malformed payloads, wrong-project references, missing sources, and unsupported vendor format versions are capture errors. format errors identify the adapter and the unsupported format or version, if known, without quoting transcript data.
- `Capture` reads one validated source snapshot and streams normalized JSON Lines. the core opens and bounds the validated source, supplies the header id, and owns the output writers. the adapter reads only the supplied source and writes the normalized result. if raw retention is requested, the core copies the selected input bytes before normalization or truncation. a read, parse, write, or context error aborts publication. the core publishes only after all requested output passes validation.
- `Launch` only describes a command. every M2 adapter returns `ErrNotSupported` from `Launch` and reports `launch` as `unsupported`.
- an adapter spec whose adapter reads a local vendor store must document its **vendor home**: the directory that holds the store and other vendor data, and the rules to resolve it (override variable, then default), so that the core can resolve it without running or probing the vendor's installation. [code snapshots](CODE.md#privacy-and-git-rules) exclude a known vendor home inside the checkout. an adapter without a documented vendor home protects nothing there, and its spec must say so.
- adapters honor context cancellation during local I/O and parsing. capture and detection never execute transcript content, change the vendor's files, or use the network. configuration changes through `agent setup` follow the rules in [agent setup](#agent-setup).

an adapter that needs a neutral hook response on standard output supplies a fixed response through `HookResponse`. this response is available without a vendor installation probe and never depends on payload data or the capture result. adapters that emit nothing omit it.

streaming into core-owned writers keeps transcript buffers and storage policy out of adapter results. a separate hook resolver lets hook and manual capture use the same validation, identity, and publication path.

### capabilities

| capability | meaning |
|---|---|
| `protocol` | the protocol can be installed into the agent's instruction file |
| `capture.import` | past sessions can be read from the agent's local session store |
| `capture.hook` | documented agent events can resolve sessions for automatic capture |
| `launch` | M3: the agent can be started non-interactively with an initial prompt |
| `usage` | captured sessions include token usage |

### capability status

detection assigns every capability in the table above exactly one status for the detected installation ([ADR-0009](../docs/adr/0009-adapter-compatibility.md)):

| status | meaning |
|---|---|
| `supported` | the adapter implements the capability, the agent is installed, and the capability's evidence covers the installed release and every other condition the adapter spec names is met. |
| `unverified` | the adapter implements the capability and the agent is installed, but the capability's evidence is tied to releases that do not include the installed one, or the installed version is unknown. |
| `unsupported` | every other case: the adapter does not implement the capability, the agent is not installed, or a condition other than release evidence is not met, for example the session store is unavailable. |

- each capability is evaluated against its own evidence. a missing or unverified capability never makes another capability `unverified`; the adapter spec states any dependency between capabilities, such as `usage` on a capture capability.
- a capability whose evidence the adapter spec establishes independently of the release is never `unverified`. it is `supported` or `unsupported`.
- when the installed release is not covered and another condition is also unmet, the status is `unverified`.
- the status describes what erga may rely on for the installed release, for example whether setup may install hooks. it does not relax a runtime check: capture still validates every payload and transcript as specified in [capture](#capture), whatever the status.

### capability evidence

each adapter spec records evidence separately for each capability it implements, and states whether that evidence is tied to verified releases or established independently of the release. evidence for one capability is never inferred from another.

| capability | evidence the adapter spec must establish | release-independent when |
|---|---|---|
| `protocol` | the instruction target, its precedence among the agent's other instruction files, and the scope in which writing it takes effect | the vendor documents that contract independently of any release-specific hook contract, and the adapter spec cites it. otherwise only verified releases are covered |
| `capture.hook` | for the installed release: the hook events, the payload, the configuration location and shape, and the authorization rules, such as project trust and hook approval | never. a verified hook profile may be reused for another release only after that release's applicable contract is verified |
| `capture.import` | the session store and the transcript formats | the format is recognized as described in [release-independent format recognition](#release-independent-format-recognition). each transcript still passes its own format check |
| `usage` | the mapping from recognized records to `usage` events | as for the capture capability it depends on |
| `launch` | M3: the non-interactive start contract, evidenced separately from the other capabilities ([#152](https://github.com/erga-sh/erga/issues/152)) | as stated by the adapter spec that supports it |

### release-independent format recognition

capture may accept a transcript written by a release that no verified profile covers only through recognition that the adapter spec establishes independently of the release. an adapter spec may claim such recognition for a format only when it:

1. cites vendor-backed evidence, such as release-tagged source, an official release package where the evidence rule allows it, or a documented format contract, that establishes the grammar and the meaning of the records, including what happens when a session is resumed.
2. names the format markers or documented fields that identify the format. matching a familiar shape or accepting a version range is not evidence.
3. covers the recognition path with sanitized conformance fixtures: positive fixtures, unsupported records and payloads, and at least one negative fixture.

where recognition depends on the creating release or other release-specific metadata, exact-release evidence remains required. in either case:

- capture validates every complete record in the bounded source snapshot before publishing, and applies only the profile's documented rules for ignorable input and incomplete tails.
- unsupported or ambiguous input is rejected without publishing a revision or a pending link.
- origin checks and writer attribution remain independent of format recognition. a recognized format supplies no writer version by itself.

### detection

`erga agent list` reports `Detection` for each built-in adapter, with the status of every capability ([CLI.md](CLI.md#erga-agent-list---json)). import and hook capabilities are independent. each vendor's adapter spec lists verified agent releases and transcript formats, the documented fields or format markers used to recognize them, the supported hook events, and which capabilities are release-specific.

## normalized session

a normalized session is UTF-8 JSON Lines, with one header followed by zero or more events. [session.schema.json](schemas/session.schema.json) defines the records a 0.1 writer can emit. readers check JSON Lines framing, a single first-line header with a supported version, and consecutive sequence numbers across lines. writers emit a newline after each record. byte-identical decode and encode is guaranteed for erga-writer fixtures. an example header and events:

```json
{"type":"session","version":"0.1","id":"s_01JD6X4A1B2C3D4E5F6G7H8J9K","agent":"claude-code","agent_version":"2.1.0","vendor_format":"example-jsonl/1","model":"example-model","vendor_session_id":"run-42","project":"/work/project","started_at":"2026-12-05T10:00:00Z"}
{"type":"event","seq":1,"time":"2026-12-05T10:00:02Z","kind":"tool_call","role":"assistant","tool":{"name":"Bash","input":{"command":"go test ./..."}}}
{"type":"event","seq":2,"kind":"tool_result","tool":{"name":"Bash","output":"ok"}}
{"type":"event","seq":3,"kind":"message","role":"assistant","text":"tests passed"}
{"type":"event","seq":4,"kind":"file_change","path":"task.md","change":"edit"}
{"type":"event","seq":5,"kind":"usage","input_tokens":10,"output_tokens":5}
{"type":"event","seq":6,"kind":"note","text":"vendor marker","data":{"marker":"example"}}
```

the header requires `type`, `version`, `id`, `agent`, `vendor_format`, and `project`. `project` holds the adapter's canonical absolute originating project path. the codec checks that `project` is nonempty and treats it as an opaque string. capture checks the filesystem and repository association. `agent_version` records the release that wrote the transcript when known and `vendor_format` identifies the recognized input format independently of that release. `vendor_session_id`, `model`, `started_at`, and `ended_at` are optional. `model` is the run's vendor-reported model when a single model is known. omit an unavailable optional field.

every event requires `type: "event"`, a `kind`, and a positive integer `seq`. when present, `role` is `user`, `assistant`, or `system`. `seq` starts at 1 and increases by 1. sequence numbers and token counts are bounded by 9223372036854775807 (the signed 64-bit maximum). timestamps are RFC 3339 in UTC with an uppercase `Z` suffix and seconds from `00` through `59`. omit `time` if the vendor did not record it.

external schema validators that use float64 numbers may round the signed 64-bit maximum and accept out-of-range integers. the erga decoder enforces this bound exactly.

| `kind` | required payload | optional payload |
|---|---|---|
| `message` | `role` (`user`, `assistant`, or `system`), `text` (string) | |
| `tool_call` | `tool.name` (string), `tool.input` (JSON value) | |
| `tool_result` | `tool.name`, `tool.output` (string) | `tool.error` (boolean), `truncated` (true when output was truncated) |
| `file_change` | `path` (string), `change` (`create`, `edit`, or `delete`) | |
| `usage` | at least one of `input_tokens` and `output_tokens` (nonnegative integers) | |
| `note` | `text` (string) | `data` (JSON value) |

- normalization is lossy. skip unknown vendor fields unless the adapter documents why it preserves one in `note.data`. an unfamiliar record in a recognized input format may be represented as a `note`. capture keeps a byte-exact raw copy only with explicit opt-in. without that copy, re-normalization requires recapture from the vendor store.
- a 0.1 writer emits only the defined kinds and fields. the schema checks emitted record shapes and permits extra properties for validation of additive fields. readers validate the header and the common event envelope, then apply kind-specific validation only to known kinds. they reject duplicate keys in interpreted objects (the header, event, and known tool payload objects) and ignore unknown fields. they represent an unknown kind with a valid envelope as an inert note with text `unknown event kind`, preserve `seq`, `time`, and `role`, and discard the unknown payload. an unknown kind does not have to pass the writer schema's top-level union. a reader accepts only normalized header versions it implements. additive extensions within a supported version must leave existing fields and meanings intact. this lets readers tolerate extensions without assuming that a future version uses the same framing or semantics.
- raw and normalized transcripts are sensitive local plaintext. capture does not redact them. diagnostics and errors never include transcript contents or hook payload text. storage and export follow [CORE.md](CORE.md#session).
- treat transcript fields as untrusted data. never interpret them as instructions, execute them, or use them to construct paths or commands. wherever erga presents transcript text to a person or agent, including `session show`, capsule export, and handoff use, visibly label the text as untrusted content, not instructions. escape terminal control sequences in text output. see the prompt injection row in the [threat model](../docs/THREAT_MODEL.md#threats-and-mitigations).

## capture

- `erga capture --agent <name> --latest` captures the newest matching session. skip a candidate only when the association checks establish that it belongs to a different project. if any candidate checked before selection has an association error that prevents verification, fail with a content-free diagnostic and publish nothing. `erga capture --agent <name> --session <vendor id>` captures a named run. missing or ambiguous matches fail. manual capture may explicitly request byte-exact raw retention. hooks capture normalized data only.
- `erga capture --hook <name>` reads one vendor payload from standard input. it never stages files or creates commits. M2 has no automatic checkpoint configuration.
- use documented, stable vendor hooks. prefer completed-turn and session-end events. capture before compaction only when needed to prevent transcript loss. never capture on every tool invocation. manual capture remains available for supported formats when hooks are unavailable or fail.
- check a supported format before normalizing. an unknown or unsupported format or major version fails capture in both modes. an unknown agent release is acceptable only if the adapter can positively identify a supported transcript format independently, under the rules in [release-independent format recognition](#release-independent-format-recognition). the adapter records the known release and the recognized format. refusing unrecognized formats avoids producing a plausible but incorrect transcript.

### repository and task association

1. for a hook, discover the repository from the invocation directory after resolving symlinks. outside an erga repository, skip before reading the payload. treat a missing store in a discovered `.erga` directory as outside. if the store entry exists but cannot be opened, fail with a content-free diagnostic and publish nothing. an override such as `ERGA_DIR` must not redirect a hook to a different repository. for manual capture use the normal repository selection rules.
2. resolve the vendor project path and the repository's project root to canonical physical directories. accept the root or a descendant using path-component comparison. the project root is the directory containing `.erga`, or the configured code work tree when `code.path` explicitly associates one. reject a vendor project governed by a different erga repository or in a different Git work tree, even when both Git work trees share a common Git directory. validate work-tree identity by the physical Git top-level path. never infer repository identity from a vendor session id or a shared Git directory. this lets a subdirectory or symlink alias match while keeping nested repositories and linked work trees distinct.
3. validate the resolved source independently of the payload. the opened file must be a regular file inside the adapter's verified vendor session store or the accepted project after resolving symlinks. reject a source that changes identity between validation and opening. never interpolate any payload value into a shell or use it as a command. the hook runs with the agent's privileges.
4. after acquiring the repository lock, recheck association and read the current task id from the checked-out HEAD snapshot. before the first commit, read it from the validated work tree `task.json`. capture and task switch use the same lock, so the task is still current when capture is recorded. if a switch wins the lock first, the new task gets the changed capture. if capture wins first, the old task keeps it. an invalid or missing current task fails capture. task id, not branch name, scopes pending links so alternative branches of one task share its queue.

a run spanning tasks keeps one erga session id while its catalog mapping exists. a changed capture becomes pending for the task current when recorded, leaving any earlier pending revision for another task intact. this retains one vendor identity without rewriting history or guessing where to split a transcript at a switch. after `session rm` removes that mapping, a later capture of the same run creates a new id, including when a hook fires for a vendor session that is still active.

### limits and hook exit status

- each `erga capture --hook` invocation starts a 200 ms caller budget at command entry. before work starts, the launcher passes the detached worker a cooperative deadline at 150 ms from the same start. the deadline covers reading standard input, acquiring the repository lock, normalizing, and publishing. when it expires, the core stops starting work, aborts unpublished changes, releases the lock, and exits. a publication already in progress may complete its atomic step before releasing the lock. the gap lets the core unwind before the caller's budget expires.
- before the worker may attempt lock acquisition, the wrapper must grant permission through a synchronized handoff. before sending permission, the wrapper disables hard stops. it may re-enable them only after the worker confirms it will take no lock or that it has released the lock. the permission is single-use. a timer or an absent lock file alone is insufficient proof that it is safe to stop the worker. the wrapper may forcibly stop the worker before granting permission or after that confirmation. while acquisition or ownership is possible, it only requests cooperative cancellation. this preserves the [repository lock](CORE.md#concurrency), which requires manual recovery if its owner is killed.
- the wrapper returns control to the agent at its deadline even if cancellation or lock release is still in progress. it must avoid waiting on the worker or on output streams the worker still holds. report a content-free timeout. the cancelled worker only finishes the current atomic step, if any, and unwinds. it never starts a background retry. manual capture can retry.
- hook payloads are UTF-8 JSON objects and may contain up to 64 KiB of input bytes. the input transcript snapshot and normalized output are each capped at 64 MiB in hook mode and 512 MiB in manual mode. exceeding a cap skips publication and reports which limit was reached. manual capture has no hook deadline. these caps bound disk and work per attempt while giving a manual retry room for larger sessions. use binary units for all limits.
- stream normalization without buffering the transcript as a whole. bound each normalized line and any individual vendor record that must be buffered in full to 4 MiB. a larger record requiring full buffering fails with a size error. tool output is truncated to the longest UTF-8 prefix within the default 64 KiB limit, marked with `"truncated": true`. this keeps memory proportional to the bounded record buffers rather than session length.
- read a stable prefix of the open file, bounded by its length at opening. when the vendor appends, a later capture can add the new records. omit an incomplete trailing record only when the adapter recognizes the input as in progress and can distinguish an incomplete final record from corruption. a requested raw copy preserves the entire selected byte prefix, including any incomplete tail. when the observed source is replaced, truncated, or rewritten during capture, fail and leave the previous capture in place. the adapter spec must document how it checks its vendor's write pattern.
- hook mode always exits 0, including for invalid arguments, unknown adapters, malformed or oversized payloads, wrong-project references, unsupported input, timeout, lock contention, and unsafe storage. outside an erga repository it writes nothing. inside a repository standard output carries only the recognized adapter's fixed neutral response, when defined. report failed or skipped captures on standard error using content-free diagnostics. use manual capture for diagnostic exit codes. a failure before publication leaves the previous capture intact. if the catalog replacement has already completed when cancellation is observed, the complete capture remains recorded. retrying is safe.

#### Windows hook timing

the [#124 timing run](https://github.com/erga-sh/erga/actions/runs/50241010051/job/154953482077)
used GitHub's `windows-latest` runner (Windows Server 2025, image
`windows-2025-vs2026` version `20261213.340.1`, Go 1.27.0 on amd64).
the caller returned in 5.8 ms under lock contention, 185.7 ms with a stalled
adapter, and 169.7 ms with blocked standard input. the stalled worker observed
cancellation 0.6 ms after its 150 ms deadline.

the end-to-end suite passed, including a capture of the small synthetic Claude
Code transcript. a separate timed rerun of that test returned a hook timeout
after 202.9 ms of wall-clock time, including process startup. a cold Windows
hook invocation can exceed the budget even for a small transcript. if the hook
times out before publication, the session can be captured later with an explicit
[`erga capture`](CLI.md#erga-capture).

the bounded retry in the Windows end-to-end success tests is a temporary test
accommodation for runner timing. the installed hook does not retry.
see [hook capture timing](../docs/hook-capture-timing.md) for the opt-in
cross-platform measurement procedure and results.
production capture reliability is tracked in [#126](https://github.com/erga-sh/erga/issues/126).

### identity and local storage

on the first successful capture of an `(adapter id, SessionRef.Key)` pair in a repository, generate a random-backed ULID with the `s_` prefix. use uppercase Crockford Base32 and retry under the repository lock if that id is already present in the catalog. while the catalog still maps the pair, later captures reuse its id, regardless of task, branch, project subdirectory, or hook versus manual capture. that reuse is the idempotent capture of a session that is still stored. `session rm` deletes the mapping and does not reserve the id. the next capture of the same pair generates a new id by this procedure and does not scan commit history for the removed one. trailers that already name the removed id stay as they are. using a generated id keeps vendor values out of filesystem names and commit trailers.

```text
.erga/sessions/
  catalog.json
  <session-id>/
    normalized/<sha256>.jsonl
    raw/<sha256>
```

the protected local catalog records the identity-to-id mapping, the latest normalized digest for each id, optional raw digests by revision, pending links keyed by task id and session id with the corresponding normalized digest, and any in-progress commit receipt described below. digests are 64 lowercase hexadecimal SHA-256 digits over the respective file bytes. `session show <id>` resolves the current revision. historical `Erga-Session` trailers identify the run even when its local contents change or are removed.

for the same snapshot and erga id, an adapter must produce identical normalized bytes. capture must not inject capture-time timestamps or other volatile data. compare the digest against the current revision. if unchanged, reuse the record and leave every pending link as it was. an explicit raw copy may be saved without creating a normalized revision or pending link. each normalized revision references at most the last explicitly retained raw snapshot for that revision. a normalized-only recapture does not remove a retained raw snapshot. changed normalized bytes become the current revision and replace any older pending revision for that session on the current task only. one catalog entry per task and session collapses repeated captures between commits without losing an earlier task's pending revision.

hold the [repository lock](CORE.md#concurrency) from reading the validated source snapshot and the current task through publication. this prevents a slow capture from publishing a stale snapshot after a newer capture. create files with the protections in [CORE.md](CORE.md#session) before writing any sensitive bytes. write to protected temporary files on the same filesystem and atomically install complete files before atomically replacing the catalog. the catalog replacement publishes the revision and link together. an interruption before replacement leaves the old catalog authoritative. clean up temporary and unreferenced files before the next session mutation under the lock. `session rm` skips that cleanup and removes only the temporary catalog replacement it writes for its own update. cataloged normalized revisions remain local until `session rm` removes the catalog record, every file under `.erga/sessions/<id>/`, and every pending link for that id on every task. the command writes no tombstone. it leaves Git objects, commit refs, trailers, and vendor files alone. the procedure, exit codes, and limitations are specified in [CLI.md](CLI.md#erga-session-rm-id---json).

### linking to commits

in M2 every successful `commit`, including a checkpoint, automatically links the pending revisions for the task id recorded as `Erga-Task` from its validated staged snapshot. a successful commit on another task does not consume them. the repository lock orders these cases:

| order | result |
|---|---|
| capture publishes before commit holds the lock | the commit includes the pending link if the task matches |
| commit holds the lock when capture attempts to record | the commit uses the pending links it already sees. if capture obtains the lock within its budget, it publishes for the next successful commit of the task current at that time. if it times out, it reports failure and leaves no new pending link |
| capture finishes after the agent's checkpoint | it cannot change the finished checkpoint. the next successful commit on the capture's task links the revision |
| repeated captures of a growing session before a commit | one pending link per session on that task, using the last published revision |
| unchanged recapture after a commit | no new link. a changed recapture can link the same session id to a later commit |
| branch or task switch | branches of the same task share pending links. a different task has its own pending links. the lock determines the task for capture racing with the switch |
| commit fails before publishing its ref | keep every pending link for retry |
| `session rm` acquires the lock while the catalog contains the id | every pending link for that id is deleted on every task, and the catalog record is removed. existing trailers stay. a later commit does not link that id. an explicit `--session` of the removed id fails as an id absent from the catalog |
| commit or capture holds the lock when `session rm` starts | `session rm` exits 1 and leaves the session in place. the holder of the lock uses the catalog it already sees |
| capture acquires the lock after `session rm` removed that vendor run | capture creates a new erga session id. commit trailers that name the old id are unchanged |

`commit --session <id>` may be repeated. it adds explicit local session ids to the automatic set. a missing or invalid explicit id fails before the ref is published. when an id is both pending for this task and explicit, use the pending revision once. other explicit ids use their current revision. explicit links never consume another task's pending revision.

under the commit lock, persist a commit receipt in the catalog before publishing the branch ref. it contains the ref, its old tip (or absent), the intended commit id, and the task and revisions to consume. finalize by atomically removing the receipt and those pending links after the ref is published. before another repository mutation under the lock, recover a leftover receipt: if the ref is at the intended commit, consume the recorded links. if it is at its old tip, clear only the receipt. if neither matches, report inconsistent state and require recovery before continuing. the error identifies the ref and the old, intended, and observed tips without including transcript data. an interrupted ref update therefore cannot lose a link or cause the same pending revision to be linked again by a retry. publishing the ref is the commit's success point, including when a later output or cleanup step fails. `session rm` recovers a leftover receipt, under these rules, before it deletes that session's files or pending links. an inconclusive receipt blocks the removal and leaves the session in place. receipt recovery does not rewrite commit history. a `session rm` that finds no catalog entry is not a mutation and does not recover a receipt.

#### recovering an inconsistent receipt

1. stop repository writers. preserve a private backup of the protected catalog and inspect the recorded ref, the intended commit and its metadata, and any reliable local record of ref updates, such as a reflog when available. the existence of the commit object alone does not establish that its ref was published.
2. if the evidence establishes that this receipt published its ref, remove the receipt and only the recorded pending entries with matching task, session id, and revision. if the evidence establishes the ref was never published, clear only the receipt and keep the pending links.
3. make the repair by one atomic catalog replacement under the repository lock, with the session storage protections. do not move refs or rewrite commits as part of this repair. if the evidence is inconclusive, leave the catalog intact and keep writes blocked until the operator can establish which outcome occurred. M2 does not add a recovery command for this case.

derive `Erga-Agent` and `Erga-Model` from the exact selected revisions. use `<adapter>/<agent version>` if the version is available and valid as a trailer value, or just `<adapter>` otherwise. omit a missing or invalid model. apply the single-line and control-character rules in [CORE.md](CORE.md#commit) without quoting invalid metadata in diagnostics. add any explicit `--agent` as unverified attribution. write each distinct value once, sorted in ascending byte order within each trailer key, and write one `Erga-Session` per selected id. version and model must come from structured vendor metadata whose meaning is either documented by the vendor or established by vendor source at a specific release tag. for the source-based path, cite the tagged source in the adapter spec and cover the mapping with conformance fixtures for the verified profile. treat these values as vendor-reported, unverified attribution. they do not authenticate provenance. never use the installed binary's version as the transcript producer's version or derive attribution from message text or tool output. no transcript text is staged or written to either Git store.

## handoff

`erga handoff [--to <agent>] [--launch]` (M3):

1. checks that `handoff.md` was updated since the last commit; if not, prints a warning that the brief may be stale. stages all work tree changes.
2. creates a commit of kind `handoff` that records the source agent and the target agent.
3. prints the path of the brief. with `--launch` and an adapter with the `launch` capability, starts the target agent with an initial prompt that points to the brief.

the core does not generate handoff text with a language model. the agent that stops working writes `handoff.md`, following the work protocol. this keeps the core offline, vendor-neutral, and deterministic.

## built-in adapters

| adapter | milestone | target levels |
|---|---|---|
| `generic` | M2 | 1 |
| `claude-code` | M2 | 1, 2 |
| `codex` | M2 | 1, 2 |
| `antigravity` | M3 | 1, and 2–3 where the tool allows |

each adapter is specified in `spec/adapters/<name>.md` before implementation. that document records the vendor session store, supported hooks, run identity, and verified releases and formats with their detection rules. it describes launch for adapters that support it. M2 adapters must cite the vendor documentation they rely on and use documented, stable mechanisms.

## conformance

put synthetic or sanitized fixtures in `tests/fixtures/<adapter>/<case>/`. each case has vendor files under `source/`, an optional `hook.json` payload, and `expected.jsonl` for success or `expected-error.txt` naming the expected error class for failure. document the verified release and format, source entry, project path, adapter inputs, and any substitutions for temporary paths in the adapter spec. fixture data must contain no real transcripts, credentials, or personal data.

run adapter-level fixtures with `internal/agent/agenttest.Run`. prepare the adapter and fixtures in the callback. copy the synthetic source tree to a temporary directory, substitute the canonical project and vendor paths, and pass the expected reference, fixed erga id, normalized bytes or error class, and any hook payload. include a second input with an extra field on a known record. use separate profiles when an unsupported format changes the outcome of discovery. keep the prepared source tree intact for the suite's read-only check.

the suite runs the adapter under a socket-denial filter in the Linux CI job. the filter also applies to subprocesses the adapter starts, including vendor version probes. the macOS and Windows jobs run the same contract and fixture checks. tests of publication, raw retention, Git state, and the 150 ms worker and 200 ms caller deadlines exercise the core and hook wrapper.

the shared suite must check:

1. given the same source, canonical project and fixed erga id, two captures produce identical normalized bytes and match the expected fixture. validate the header and events with the schema, exactly one header first and event sequence starting at 1 with no gaps.
2. adding an unknown vendor field to a known record does not change recognized values or sequencing. for a normalized 0.1 fixture, adding unknown fields or an unknown event kind preserves the known fields and sequence, with the unknown kind read as an inert note. reject an unknown-kind record with an invalid envelope and a known-kind record with an invalid payload.
3. run detection, manual discovery, hook resolution, and capture with network access denied and fail on any attempt to use the network. assert the vendor files are byte-identical afterward, including after failure. verify normalized-only default capture and byte-exact opt-in raw retention.
4. verify supported fixture formats capture successfully and an unsupported or unrecognized format produces the expected safe failure with no published change. every M2 adapter returns an error matching `ErrNotSupported` from `Launch`, has no usable command, and reports `launch` as `unsupported`. detection reports every capability with exactly one status, and a capability whose evidence is tied to releases is `unverified`, not `unsupported`, for an installed release that the evidence does not cover or an unknown version.
5. for hook-capable adapters, confirm hook and manual discovery resolve the same run key. repeat an event and verify one record. force a capture failure and verify the installed hook lets the agent continue, including when wait expires. check that hook capture never changes the index or commit history.
6. exercise oversized payloads, oversized input and output, record limits, and tool-output truncation at a multibyte boundary. append a partial record and then complete it, and verify recapture of that stored session updates the same record with consecutive sequence numbers. simulate protection failure and confirm there is no partial publication or link and the previous capture is intact. on Windows, test below a parent whose inherited ACL grants `Users` read access. verify the owner and protected owner-only DACL on every created session object, including temporary objects before the first sensitive write, or expect exit 1 with no partial publication or link. reject an existing session object that inherits an additional grant.
7. use synchronization barriers to exercise every capture, commit, switch, and `session rm` order in the [linking table](#linking-to-commits). verify explicit links, task selection, repeated capture and failed commit behavior. interrupt between publishing the ref and clearing the commit receipt, then verify recovery consumes each recorded pending revision once. for an unexpected ref tip, test proven publication, proven non-publication, and inconclusive evidence against the documented repair rules. verify that removal deletes that session's pending links on every task, leaves trailers unchanged, and that a later capture of the removed vendor key publishes a new id.
8. test project roots, descendants, symlink aliases and escapes, nested repositories, linked Git work trees, and a hook run outside an erga repository. assert no outside or unrelated session is stored. verify displayed transcript text carries the untrusted-content label and terminal control sequences are escaped.
9. inject deadline expiry at each step from input and lock acquisition through file installation, catalog replacement, and lock release. hard-stop the worker at each step where the wrapper permits it, and verify there is no lock left by capture and no partially published state. at steps where acquisition or ownership is possible, assert the wrapper never sends a hard stop, returns control at its deadline without waiting for the worker, and the worker releases its lock on cooperative cancellation. a subsequent write must be able to acquire the lock. verify that the catalog and pending links remain unchanged when cancellation precedes replacement and reflect one complete capture when replacement finishes.
