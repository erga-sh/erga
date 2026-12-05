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

the work protocol is a short set of instructions that erga installs into an agent's instruction file (for example `AGENTS.md`, or a vendor-specific file such as `CLAUDE.md`). it tells the agent to:

1. read `.erga/work/handoff.md`, `task.md`, and `plan.md` before starting.
2. keep `plan.md` current as steps start and finish.
3. append to `decisions.md` when it chooses between alternatives, including the rejected options.
4. after completing a meaningful step, record a checkpoint: `erga add -A` and then `erga commit --kind checkpoint -m "<summary>"`. the work tree contains only task state, so staging everything is safe.
5. before stopping, rewrite `handoff.md` for a reader with no access to this session, and run `erga handoff`.

the protocol must leave the task resumable without the session: anything learned in the session that a successor needs goes into the task files.

the protocol text is versioned. `erga agent setup <agent>` writes it between marker comments, so that it can be updated without touching the rest of the file.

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
| `SessionRef` | `Key string`, a stable, nonempty identity within the adapter and erga repository; `VendorID string`, empty if the vendor has no id; `Project string`, the absolute originating project directory; `Source string`, the absolute transcript path; `StartedAt time.Time`, zero when unknown. the adapter documents how it derives the same key for manual discovery and hooks, using a documented vendor identity and its namespace. when it cannot identify a run reliably, it fails capture. keys are opaque and are never interpreted as paths. |
| `Captured` | the core's successful capture result, with `ID string` (the erga id), `Revision string` (the normalized content digest), and `Changed bool` (whether a new normalized revision became current). the adapter writes the normalized data through the provided writer. the result carries no transcript bytes. |
| `Detection` | `Installed bool`, `Version string` (empty if unknown), `SessionStore string` (absolute directory or empty if unknown or unavailable), and `Capabilities []string` (distinct capability identifiers). capabilities report what works with the detected installation. |
| `Handoff` | `Project string` and `BriefPath string`, both absolute paths selected by the caller. the brief is a task file. |
| `Command` | `Path string` for the executable, `Args []string` for arguments excluding the executable, and `Dir string` for the absolute working directory. arguments are passed directly to the process. |
| `ErrNotSupported` | sentinel error for an unavailable operation. callers recognize it even when wrapped with `errors.Is`. returns that include an error carry no usable result. |

- `Name` returns the stable adapter id used in capture and detection, such as `claude-code`. ids consist of lowercase ASCII letters, digits, and internal hyphens, beginning with a letter, with no trailing or consecutive hyphens.
- `Detect` returns a zero detection and no error for a missing installation. it returns an error if probing fails. `Sessions` lists only sessions associated with the project, newest known start time first, unknown starts last, breaking ties by ascending key. a supported listing with no matches succeeds with an empty list.
- `ResolveHook` validates the vendor envelope and resolves the referenced run. the core gives it a bounded payload and an independently discovered project. this operation only resolves a reference. it may consult validated vendor metadata and must not open a payload-supplied transcript path before core validation. unsupported operations return `ErrNotSupported` and are omitted from capabilities. malformed payloads, wrong-project references, missing sources, and unsupported vendor format versions are capture errors. format errors identify the adapter and the unsupported format or version, if known, without quoting transcript data.
- `Capture` reads one validated source snapshot and streams normalized JSON Lines. the core opens and bounds the validated source, supplies the header id, and owns the output writers. the adapter reads only the supplied source and writes the normalized result. if raw retention is requested, the core copies the selected input bytes before normalization or truncation. a read, parse, write, or context error aborts publication. the core publishes only after all requested output passes validation.
- `Launch` only describes a command. every M2 adapter returns `ErrNotSupported` from `Launch` and omits the `launch` capability.
- adapters honor context cancellation during local I/O and parsing. capture and detection never execute transcript content, change the vendor's files, or use the network. configuration changes through `agent setup` follow its own rules.

streaming into core-owned writers keeps transcript buffers and storage policy out of adapter results. a separate hook resolver lets hook and manual capture use the same validation, identity, and publication path.

### capabilities

| capability | meaning |
|---|---|
| `protocol` | the protocol can be installed into the agent's instruction file |
| `capture.import` | past sessions can be read from the agent's local session store |
| `capture.hook` | documented agent events can resolve sessions for automatic capture |
| `launch` | M3: the agent can be started non-interactively with an initial prompt |
| `usage` | captured sessions include token usage |

### detection

`erga agent list` reports `Detection` for each built-in adapter. import and hook capabilities are independent. each vendor's adapter spec lists verified agent releases and transcript formats, the documented fields or format markers used to recognize them, and the supported hook events.

## normalized session

a normalized session is UTF-8 JSON Lines, with one header followed by zero or more events. [session.schema.json](schemas/session.schema.json) defines the records a 0.1 writer can emit. readers check JSON Lines framing, a single first-line header with a supported version, and consecutive sequence numbers across lines. writers emit a newline after each record. an example header and events:

```json
{"type":"session","version":"0.1","id":"s_01JD6X4A1B2C3D4E5F6G7H8J9K","agent":"claude-code","agent_version":"2.1.0","vendor_format":"example-jsonl/1","model":"example-model","vendor_session_id":"run-42","project":"/work/project","started_at":"2026-12-05T10:00:00Z"}
{"type":"event","seq":1,"time":"2026-12-05T10:00:02Z","kind":"tool_call","role":"assistant","tool":{"name":"Bash","input":{"command":"go test ./..."}}}
{"type":"event","seq":2,"kind":"tool_result","tool":{"name":"Bash","output":"ok"}}
{"type":"event","seq":3,"kind":"message","role":"assistant","text":"tests passed"}
{"type":"event","seq":4,"kind":"file_change","path":"task.md","change":"edit"}
{"type":"event","seq":5,"kind":"usage","input_tokens":10,"output_tokens":5}
{"type":"event","seq":6,"kind":"note","text":"vendor marker","data":{"marker":"example"}}
```

the header requires `type`, `version`, `id`, `agent`, `vendor_format`, and `project`. `project` holds the adapter's canonical absolute originating project path. `agent_version` records the release that wrote the transcript when known and `vendor_format` identifies the recognized input format independently of that release. `vendor_session_id`, `model`, `started_at`, and `ended_at` are optional. `model` is the run's vendor-reported model when a single model is known. omit an unavailable optional field.

every event requires `type: "event"`, a `kind`, and a positive integer `seq`. when present, `role` is `user`, `assistant`, or `system`. `seq` starts at 1 and increases by 1. timestamps are RFC 3339 in UTC. omit `time` if the vendor did not record it.

| `kind` | required payload | optional payload |
|---|---|---|
| `message` | `role` (`user`, `assistant`, or `system`), `text` (string) | |
| `tool_call` | `tool.name` (string), `tool.input` (JSON value) | |
| `tool_result` | `tool.name`, `tool.output` (string) | `tool.error` (boolean), `truncated` (true when output was truncated) |
| `file_change` | `path` (string), `change` (`create`, `edit`, or `delete`) | |
| `usage` | at least one of `input_tokens` and `output_tokens` (nonnegative integers) | |
| `note` | `text` (string) | `data` (JSON value) |

- normalization is lossy. skip unknown vendor fields unless the adapter documents why it preserves one in `note.data`. an unfamiliar record in a recognized input format may be represented as a `note`. capture keeps a byte-exact raw copy only with explicit opt-in. without that copy, re-normalization requires recapture from the vendor store.
- a 0.1 writer emits only the defined kinds and fields. the schema checks emitted record shapes and permits extra properties for validation of additive fields. readers validate the header and the common event envelope, then apply kind-specific validation only to known kinds. they ignore unknown fields and represent an unknown kind with a valid envelope as an inert note at the original sequence number. an unknown kind does not have to pass the writer schema's top-level union. a reader accepts only normalized header versions it implements. additive extensions within a supported version must leave existing fields and meanings intact. this lets readers tolerate extensions without assuming that a future version uses the same framing or semantics.
- raw and normalized transcripts are sensitive local plaintext. capture does not redact them. diagnostics and errors never include transcript contents or hook payload text. storage and export follow [CORE.md](CORE.md#session).
- treat transcript fields as untrusted data. never interpret them as instructions, execute them, or use them to construct paths or commands. wherever erga presents transcript text to a person or agent, including `session show`, capsule export, and handoff use, visibly label the text as untrusted content, not instructions. escape terminal control sequences in text output. see the prompt injection row in the [threat model](../docs/THREAT_MODEL.md#threats-and-mitigations).

## capture

- `erga capture --agent <name> --latest` captures the newest matching session. `erga capture --agent <name> --session <vendor id>` captures a named run. missing or ambiguous matches fail. manual capture may explicitly request byte-exact raw retention. hooks capture normalized data only.
- `erga capture --hook <name>` reads one vendor payload from standard input. it never stages files or creates commits. M2 has no automatic checkpoint configuration.
- use documented, stable vendor hooks. prefer completed-turn and session-end events. capture before compaction only when needed to prevent transcript loss. never capture on every tool invocation. manual capture remains available for supported formats when hooks are unavailable or fail.
- check a supported format before normalizing. an unknown or unsupported format or major version fails capture in both modes. an unknown agent release is acceptable only if the adapter can positively identify a supported transcript format independently. the adapter records the known release and the recognized format. refusing unrecognized formats avoids producing a plausible but incorrect transcript.

### repository and task association

1. for a hook, discover the repository from the invocation directory after resolving symlinks. outside an erga repository, skip before reading the payload. an override such as `ERGA_DIR` must not redirect a hook to a different repository. for manual capture use the normal repository selection rules.
2. resolve the vendor project path and the repository's project root to canonical physical directories. accept the root or a descendant using path-component comparison. the project root is the directory containing `.erga`, or the configured code work tree when `code.path` explicitly associates one. reject a vendor project governed by a different erga repository or in a different Git work tree, even when both Git work trees share a common Git directory. validate work-tree identity by the physical Git top-level path. never infer repository identity from a vendor session id or a shared Git directory. this lets a subdirectory or symlink alias match while keeping nested repositories and linked work trees distinct.
3. validate the resolved source independently of the payload. the opened file must be a regular file inside the adapter's verified vendor session store or the accepted project after resolving symlinks. reject a source that changes identity between validation and opening. never interpolate any payload value into a shell or use it as a command. the hook runs with the agent's privileges.
4. after acquiring the repository lock, recheck association and read the current task id from the checked-out HEAD snapshot. before the first commit, read it from the validated work tree `task.json`. capture and task switch use the same lock, so the task is still current when capture is recorded. if a switch wins the lock first, the new task gets the changed capture. if capture wins first, the old task keeps it. an invalid or missing current task fails capture. task id, not branch name, scopes pending links so alternative branches of one task share its queue.

a run spanning tasks keeps one erga session id. a changed capture becomes pending for the task current when recorded, leaving any earlier pending revision for another task intact. this retains one vendor identity without rewriting history or guessing where to split a transcript at a switch.

### limits and hook exit status

- the installed hook starts a 200 ms caller budget before spawning capture and passes the core a cooperative deadline at 150 ms from the same start. direct hook-mode invocation starts its own 150 ms deadline at command entry. this deadline covers reading standard input, waiting for the repository lock, normalizing, and publishing. when it expires, the core stops starting work, aborts unpublished changes, releases the lock, and exits. a publication already in progress may complete its atomic step before releasing the lock. the gap lets the core unwind before the caller's budget expires.
- before the worker may attempt lock acquisition, the wrapper must grant permission through a synchronized handoff. before sending permission, the wrapper disables hard stops. it may re-enable them only after the worker confirms it will take no lock or that it has released the lock. the permission is single-use. a timer or an absent lock file alone is insufficient proof that it is safe to stop the worker. the wrapper may forcibly stop the worker before granting permission or after that confirmation. while acquisition or ownership is possible, it only requests cooperative cancellation. this preserves the [repository lock](CORE.md#concurrency), which requires manual recovery if its owner is killed.
- the wrapper returns control to the agent at its deadline even if cancellation or lock release is still in progress. it must avoid waiting on the worker or on output streams the worker still holds. report a content-free timeout. the cancelled worker only finishes the current atomic step, if any, and unwinds. it never starts a background retry. manual capture can retry.
- hook payloads may contain up to 64 KiB of input bytes. the input transcript snapshot and normalized output are each capped at 64 MiB in hook mode and 512 MiB in manual mode. exceeding a cap skips publication and reports which limit was reached. manual capture has no hook deadline. these caps bound disk and work per attempt while giving a manual retry room for larger sessions. use binary units for all limits.
- stream normalization without buffering the transcript as a whole. bound each normalized line and any individual vendor record that must be buffered in full to 4 MiB. a larger record requiring full buffering fails with a size error. tool output is truncated to the longest UTF-8 prefix within the default 64 KiB limit, marked with `"truncated": true`. this keeps memory proportional to the bounded record buffers rather than session length.
- read a stable prefix of the open file, bounded by its length at opening. when the vendor appends, a later capture can add the new records. omit an incomplete trailing record only when the adapter recognizes the input as in progress and can distinguish an incomplete final record from corruption. a requested raw copy preserves the entire selected byte prefix, including any incomplete tail. when the observed source is replaced, truncated, or rewritten during capture, fail and leave the previous capture in place. the adapter spec must document how it checks its vendor's write pattern.
- exit 0 on success, unchanged recapture, or a hook outside an erga repository. exit 1 for capture failures, including malformed or oversized payloads, wrong-project references, unsupported input, timeout, lock contention, and unsafe storage. exit 2 for invalid invocation syntax. the installed hook must treat all capture statuses, including timeout, as non-blocking for the agent. surface a content-free reason for a failed or skipped in-repository capture through diagnostics. a failure before publication leaves the previous capture intact. if the catalog replacement has already completed when cancellation is observed, the complete capture remains recorded. retrying is safe.

### identity and local storage

on the first successful capture of an `(adapter id, SessionRef.Key)` pair in a repository, generate a random-backed ULID with the `s_` prefix. use uppercase Crockford Base32 and retry under the repository lock if the id already exists. the same pair reuses its id on later captures, regardless of task, branch, project subdirectory, or hook versus manual capture. using a generated id keeps vendor values out of filesystem names and commit trailers.

```text
.erga/sessions/
  catalog.json
  <session-id>/
    normalized/<sha256>.jsonl
    raw/<sha256>
```

the protected local catalog records the identity-to-id mapping, the latest normalized digest for each id, optional raw digests by revision, pending links keyed by task id and session id with the corresponding normalized digest, and any in-progress commit receipt described below. digests are 64 lowercase hexadecimal SHA-256 digits over the respective file bytes. `session show <id>` resolves the current revision. historical `Erga-Session` trailers identify the run even when its local contents change or are removed.

for the same snapshot and erga id, an adapter must produce identical normalized bytes. capture must not inject capture-time timestamps or other volatile data. compare the digest against the current revision. if unchanged, reuse the record and leave every pending link as it was. an explicit raw copy may be saved without creating a normalized revision or pending link. each normalized revision references at most the last explicitly retained raw snapshot for that revision. a normalized-only recapture does not remove a retained raw snapshot. changed normalized bytes become the current revision and replace any older pending revision for that session on the current task only. one catalog entry per task and session collapses repeated captures between commits without losing an earlier task's pending revision.

hold the [repository lock](CORE.md#concurrency) from reading the validated source snapshot and the current task through publication. this prevents a slow capture from publishing a stale snapshot after a newer capture. create files with the protections in [CORE.md](CORE.md#session) before writing any sensitive bytes. write to protected temporary files on the same filesystem and atomically install complete files before atomically replacing the catalog. the catalog replacement publishes the revision and link together. an interruption before replacement leaves the old catalog authoritative. clean up temporary and unreferenced files before the next session mutation under the lock. cataloged normalized revisions remain local until `session rm` removes the record, all its files, and all its pending references. the command leaves Git objects, commit refs, and vendor files alone.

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

`commit --session <id>` may be repeated. it adds explicit local session ids to the automatic set. a missing or invalid explicit id fails before the ref is published. when an id is both pending for this task and explicit, use the pending revision once. other explicit ids use their current revision. explicit links never consume another task's pending revision.

under the commit lock, persist a commit receipt in the catalog before publishing the branch ref. it contains the ref, its old tip (or absent), the intended commit id, and the task and revisions to consume. finalize by atomically removing the receipt and those pending links after the ref is published. before another repository mutation under the lock, recover a leftover receipt: if the ref is at the intended commit, consume the recorded links. if it is at its old tip, clear only the receipt. if neither matches, report inconsistent state and require recovery before continuing. the error identifies the ref and the old, intended, and observed tips without including transcript data. an interrupted ref update therefore cannot lose a link or cause the same pending revision to be linked again by a retry. publishing the ref is the commit's success point, including when a later output or cleanup step fails.

#### recovering an inconsistent receipt

1. stop repository writers. preserve a private backup of the protected catalog and inspect the recorded ref, the intended commit and its metadata, and any reliable local record of ref updates, such as a reflog when available. the existence of the commit object alone does not establish that its ref was published.
2. if the evidence establishes that this receipt published its ref, remove the receipt and only the recorded pending entries with matching task, session id, and revision. if the evidence establishes the ref was never published, clear only the receipt and keep the pending links.
3. make the repair by one atomic catalog replacement under the repository lock, with the session storage protections. do not move refs or rewrite commits as part of this repair. if the evidence is inconclusive, leave the catalog intact and keep writes blocked until the operator can establish which outcome occurred. M2 does not add a recovery command for this case.

derive `Erga-Agent` and `Erga-Model` from the exact selected revisions. use `<adapter>/<agent version>` if the version is available and valid as a trailer value, or just `<adapter>` otherwise. omit a missing or invalid model. apply the single-line and control-character rules in [CORE.md](CORE.md#commit) without quoting invalid metadata in diagnostics. add any explicit `--agent` as unverified attribution. write each distinct value once, sorted in ascending byte order within each trailer key, and write one `Erga-Session` per selected id. version and model must come from documented structured vendor metadata. never derive them from message text or tool output. no transcript text is staged or written to either Git store.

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
| `ollama` | M3 | 1 |

each adapter is specified in `spec/adapters/<name>.md` before implementation. that document records the vendor session store, supported hooks, run identity, and verified releases and formats with their detection rules. it describes launch for adapters that support it. M2 adapters must cite the vendor documentation they rely on and use documented, stable mechanisms.

## conformance

put synthetic or sanitized fixtures in `tests/fixtures/<adapter>/<case>/`. each case has vendor files under `source/`, an optional `hook.json` payload, and `expected.jsonl` for success or `expected-error.txt` naming the expected error class for failure. document the verified release and format, source entry, project path, adapter inputs, and any substitutions for temporary paths in the adapter spec. fixture data must contain no real transcripts, credentials, or personal data.

the shared suite must check:

1. given the same source, canonical project and fixed erga id, two captures produce identical normalized bytes and match the expected fixture. validate the header and events with the schema, exactly one header first and event sequence starting at 1 with no gaps.
2. adding an unknown vendor field to a known record does not change recognized values or sequencing. for a normalized 0.1 fixture, adding unknown fields or an unknown event kind preserves the known fields and sequence, with the unknown kind read as an inert note. reject an unknown-kind record with an invalid envelope and a known-kind record with an invalid payload.
3. run detection, manual discovery, hook resolution, and capture with network access denied and fail on any attempt to use the network. assert the vendor files are byte-identical afterward, including after failure. verify normalized-only default capture and byte-exact opt-in raw retention.
4. verify supported fixture formats capture successfully and an unsupported or unrecognized format produces the expected safe failure with no published change. every M2 adapter returns an error matching `ErrNotSupported` from `Launch`, has no usable command, and omits `launch` from detection.
5. for hook-capable adapters, confirm hook and manual discovery resolve the same run key. repeat an event and verify one record. force a capture failure and verify the installed hook lets the agent continue, including when wait expires. check that hook capture never changes the index or commit history.
6. exercise oversized payloads, oversized input and output, record limits, and tool-output truncation at a multibyte boundary. append a partial record and then complete it, and verify recapture updates the same record with consecutive sequence numbers. simulate protection failure and confirm there is no partial publication or link and the previous capture is intact. on Windows, test below a parent whose inherited ACL grants `Users` read access. verify the owner and protected owner-only DACL on every created session object, including temporary objects before the first sensitive write, or expect exit 1 with no partial publication or link. reject an existing session object that inherits an additional grant.
7. use synchronization barriers to exercise every capture, commit, and switch order in the [linking table](#linking-to-commits). verify explicit links, task selection, repeated capture and failed commit behavior. interrupt between publishing the ref and clearing the commit receipt, then verify recovery consumes each recorded pending revision once. for an unexpected ref tip, test proven publication, proven non-publication, and inconclusive evidence against the documented repair rules.
8. test project roots, descendants, symlink aliases and escapes, nested repositories, linked Git work trees, and a hook run outside an erga repository. assert no outside or unrelated session is stored. verify displayed transcript text carries the untrusted-content label and terminal control sequences are escaped.
9. inject deadline expiry at each step from input and lock acquisition through file installation, catalog replacement, and lock release. hard-stop the worker at each step where the wrapper permits it, and verify there is no lock left by capture and no partially published state. at steps where acquisition or ownership is possible, assert the wrapper never sends a hard stop, returns control at its deadline without waiting for the worker, and the worker releases its lock on cooperative cancellation. a subsequent write must be able to acquire the lock. verify that the catalog and pending links remain unchanged when cancellation precedes replacement and reflect one complete capture when replacement finishes.
