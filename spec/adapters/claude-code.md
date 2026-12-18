# Claude Code adapter

status: M2 manual import and `SessionEnd` hook profile with a provisional project association rule. adapter id: `claude-code`. this specification follows the [adapter contract](../AGENT.md#adapter-contract), [session storage](../CORE.md#session), and [M2 threat model](../../docs/THREAT_MODEL.md). setup follows the authorized #69 design and the agent setup trust boundary in [ADR-0008](../../docs/adr/0008-agent-setup-trust-boundary.md).

## verification and capabilities

verification date: 2026-12-05. the installed executable reported `2.1.332 (Claude Code)` from `claude --version`; local `claude --help` also ran. the linked Anthropic references were read on that date. the model-backed probe was unavailable because Claude Code was temporarily disabled due to quota. no completed-turn or exit hook was observed live on this release. in particular, dispatch from the project-local settings, the hook working directory, transcript write visibility at each event, and live hook dispatch remains unverified. the manual import profile below uses version-pinned release evidence and synthetic conformance fixtures. a live probe on 2026-12-17 ran the published 2.1.332 macOS arm64 release (`@anthropic-ai/claude-code-darwin-arm64@2.1.332`) once in a temporary project with a probe command hook in `.claude/settings.local.json`. Claude Code dispatched both `Stop` and `SessionEnd` from that file, ran the command in the project root, and supplied the fields that hook resolution requires. the transcript named by `transcript_path` existed in the expected project folder and ended with complete records at both events, and `erga capture --agent claude-code --latest` accepted it. this verifies project-local `SessionEnd` dispatch for 2.1.332 only.

| capability | M2 design from the built-in adapters table | detection gate |
| --- | --- | --- |
| `protocol` | install the versioned work protocol | a release verified for the instruction target below |
| `capture.import` | manually capture a local transcript | verified compatible local store and parser |
| `capture.hook` | capture at the end of a session | verified `SessionEnd` dispatch and compatible parser (2.1.332) |
| `usage` | include token counts when attributable to a model response | verified usage mapping |
| `launch` | deferred to M3 | always omitted; `Launch` returns `ErrNotSupported` with no command |

the installed CLI probe and the verified transcript profile are independent. only 2.1.332 is verified for the protocol target. a detected installation with a local projects directory advertises manual import and usage for recognized transcripts, even if the installed release is unknown. `capture.hook` is advertised with `capture.import` whenever the local store is available, because each hook-captured transcript passes the same writer check. hook installation, not detection, requires the installed release to be 2.1.332.

## detection and setup

resolve `claude` on PATH and execute the resolved executable with `--version` directly, with cancellation and no network. a missing executable yields a zero detection; failure to run the probe is a detection error. extract the version from the version output (the suffix above was observed in the local probe). successful but unrecognized output leaves the version unknown. this version describes the installed executable, which may have changed since a transcript was written. [CLI reference, flags](https://code.claude.com/docs/en/cli-reference#cli-flags).

project scope is the default and the only supported scope in M2. resolve the project directory as specified by #93. setup may write these targets:

| target | contents |
| --- | --- |
| `CLAUDE.local.md` | the marked work protocol section from #93. Claude Code reads it alongside `CLAUDE.md` in the working directory and its ancestors. [memory, how CLAUDE.md files load](https://code.claude.com/docs/en/memory#how-claudemd-files-load). |
| `.claude/settings.local.json` | the project-local `SessionEnd` entry below. setup writes it only when the installed release is 2.1.332; otherwise setup fails without writing. removal does not require a verified release. [hooks, hook locations](https://code.claude.com/docs/en/hooks#hook-locations). |
| Git's `info/exclude`, if applicable | root-anchored exclusions for the two local targets, relative to the Git work tree as specified by #93. |

setup leaves `CLAUDE.md`, `.claude/settings.json`, tracked ignore files, and user and managed configuration untouched. a pre-existing tracked instruction target follows #93's tracked-file approval rules. a tracked hook target is an error so automatic capture stays local. `--scope user` fails without writing anything, so no user hook can capture an unrelated project.

show the exact patch and tracked-file status before writing. `--dry-run` writes nothing; apply after terminal confirmation or explicit `--yes`. an unauthorized non-interactive call writes nothing. follow #93's validation and write rules, preserving other instructions, hook entries, permission settings, and line endings. repeat setup against current entries without changing any bytes. managed policy or disabled hooks can prevent dispatch; setup never changes those settings. [hooks, disable or remove hooks](https://code.claude.com/docs/en/hooks#disable-or-remove-hooks).

once supported, append the `SessionEnd` matcher group below, creating missing containers as needed. the example retains the proposed `Stop` group to show why its fixed command needs revision. setup in this version installs only `SessionEnd`.

```json
{
  "hooks": {
    "Stop": [
      {"hooks": [{"type": "command", "command": "erga capture --hook claude-code"}]}
    ],
    "SessionEnd": [
      {"hooks": [{"type": "command", "command": "erga capture --hook claude-code"}]}
    ]
  }
}
```

each single-handler group shown above, with no matcher and exactly those handler fields, is the reserved erga entry in its respective array. match by parsed JSON values, independently of whitespace and property order. preserve all other groups and handlers. fail without changes if malformed settings or a modified or duplicate erga group makes ownership ambiguous; show the conflict and let the user repair it. the command is fixed, resolves through PATH, has no project-specific paths, and substitutes nothing from stdin. [hooks, configuration and command hook fields](https://code.claude.com/docs/en/hooks#configuration).

`agent setup claude-code --remove` uses the same preview and authorization rules. remove the marked section and the reserved group, leaving other content and local exclusions in place, and apply #93's empty-file rules. an exact reserved group is removed even if it predates setup, and the bytes around it are preserved. setup records which containers it created as tab characters directly after the inserted group's opening brace: one when it added the `SessionEnd` array, two when it added the `hooks` object, and three when it created the file. JSON and Claude Code ignore this whitespace, and recognition compares parsed values. removal deletes only those recorded containers, and only while they hold nothing else, so settings that had no reserved group before setup are byte-identical after removal when nothing else changed them. an existing empty object or array keeps its bytes. a group without the marker is treated as appended to an existing array. a tracked hook target is an error for removal as well, so removal never deletes or edits a tracked settings file. setup rejects a proposed settings file larger than 1 MiB, the limit hook authorization reads. to remove by hand, delete the same marked section and group, and the containers setup created. neither setup nor removal touches the session store.

## local session store

the documented terminal transcript layout is `<config>/projects/<project>/<session>.jsonl`. the default config directory is `~/.claude` on macOS and Linux and `%USERPROFILE%\.claude` on Windows. `CLAUDE_CONFIG_DIR` can relocate it. resolve the effective absolute directory and report its `projects` directory as `SessionStore` when available. local transcripts are plaintext JSON Lines. the documented store distinguishes primary transcripts from orphaned or superseded copies, subagents, and tool-result sidecars. only primary transcripts are candidates. capture never opens sidecars or modifies or deletes any vendor file. [settings files and who they affect](https://code.claude.com/docs/en/settings#settings-files-and-who-they-affect), [application data](https://code.claude.com/docs/en/claude-directory#application-data).

the documented layout groups transcripts by project. the 2.1.332 local writer derives an ordinary project key from the absolute project path by replacing each non-ASCII-alphanumeric UTF-16 code unit with a hyphen. for keys longer than 200 characters, it uses the first 200 characters, a hyphen, and the absolute value of the signed 32-bit rolling hash of the original UTF-16 path, written in base 36. the hash starts at zero and multiplies by 31 before adding each code unit. derive the expected directory from the physical erga project root. cases using a vendor project key override fall outside this profile.

### provisional project association

accept only a primary transcript in that expected project directory in the configured local store, with a matching structured session UUID and all of the following properties.

- the first structured `cwd` equals the erga project root. missing early `cwd` fails. the comparison is exact, so a run whose first `cwd` names the project through a symlink alias does not match the project origin and is omitted from `Sessions`. `--session` naming its id reports no matching adapter session without a hint. known limitation, tracked in [#149](https://github.com/erga-sh/erga/issues/149): `--latest` can currently select an older valid run when such an omitted run is newer. this is not intended semantics.
- every later `cwd` is absolute and stays inside the same physical project tree. for a missing leaf, check its nearest existing ancestor. reject symlink escapes.
- the transcript contains no `relocated` record.

reject a misplaced or symlinked primary source, a relocated run, an invalid or rewritten opening record, or any mismatch without publishing. a recognized opening record has a null `parentUuid`, a 2.1.332 primary transcript envelope, and an RFC 3339 `timestamp`. an opening record without a readable timestamp is invalid, because the run could not be ordered by its start. reject compaction boundaries or compact summaries because they can replace context needed by this profile. the directory name is lossy and the transcript metadata is vendor-reported. these checks establish provisional association and cannot authenticate the origin of a byte-identical copy in the expected location. [maintainer decision](https://github.com/erga-sh/erga/issues/86#issuecomment-7782516119) · [revisit in #110](https://github.com/erga-sh/erga/issues/110)

encode the run key as the JSON tuple of the canonical vendor projects directory and the transcript's lowercase UUID. sort candidates by the shared contract using the opening record's timestamp. treat sources as potentially growing.

`Sessions` lists every primary candidate in the expected project directory except a run whose first structured `cwd` is a valid absolute path other than the erga project root. such a run started in another directory whose lossy key collides with the project's, so it is not associated with the project. a candidate rejected for any other reason, such as another release's envelope, an incomplete or malformed tail of a live transcript, or a later origin violation, stays listed and does not affect other candidates. capture reports its rejection only when it is selected: `--session` naming it fails, and `--latest` fails when it is the newest candidate, without falling back to an older run. a rejected candidate that established an opening timestamp sorts by it. otherwise, including a run whose opening record has no readable timestamp, its modification time orders it, which is never earlier than the start of an unmodified run, so a newer unreadable run cannot hide behind an older valid one. `--latest` therefore never picks an older run while a possibly newer candidate exists: it captures the newest valid run or fails with a content-free error and publishes nothing. vendor ids are file names in one directory, so a listing never contains a duplicate id. omit `ended_at` because the profile has no verified end marker. [hooks, session end](https://code.claude.com/docs/en/hooks#sessionend); [CLI reference, resume](https://code.claude.com/docs/en/cli-reference#cli-commands).

## hook resolution

the [shared hook exit rule](../AGENT.md#limits-and-hook-exit-status) supersedes the earlier exit-code proposal below.

the design considers only these documented lifecycle events:

| event | use |
| --- | --- |
| `Stop` | disabled in this version. this event fires when Claude finishes responding and does not cover user interruption or an API failure. [Stop](https://code.claude.com/docs/en/hooks#stop). |
| `SessionEnd` | a final capture opportunity at a documented session end, including normal exit or a session switch. it has no decision control. Claude gives these hooks a default overall budget of 1.5 seconds and cancels hooks that time out. the documentation does not specify how cancellation reaches child processes. [SessionEnd](https://code.claude.com/docs/en/hooks#sessionend). |

skip `PreCompact` unless evidence shows those two events lose information from the supported transcript. no tool invocation hooks. [hooks, event reference](https://code.claude.com/docs/en/hooks#hook-events).

a command hook supplies one JSON object on stdin. require `hook_event_name` to equal `Stop` or `SessionEnd`, and require nonempty strings for `session_id`, `transcript_path`, and `cwd`. require absolute paths and validate the session identifier as a UUID. ignore other fields, including response text, permission mode, stop recursion state, and exit reason. `cwd` is the current working directory at the event and is not proof of the run's originating project. [hooks, common input fields](https://code.claude.com/docs/en/hooks#common-input-fields); [CLI reference, session id](https://code.claude.com/docs/en/cli-reference#cli-flags).

hook capture requires the selected project's own `.claude/settings.local.json` to contain the reserved group for the payload's event. a hook invoked in an unrelated erga project without that local group captures nothing and exits 0. the fixed command and the payload do not identify which configuration layer ran the hook, so a globally configured hook in a project that has the local group is treated as authorized by that project. the core discovers the repository from the invocation directory independently of the payload. compare the payload's canonical cwd and the verified transcript origin against that repository and physical Git work tree, including nested erga repositories and linked work trees. require the reported path to resolve to the validated primary transcript for the same session and inside the verified store. do not open it before core validation. reject missing or ambiguous identity, project mismatch, or a symlink escape. the adapter's run key is the documented vendor UUID in the canonical vendor store namespace, encoded as an unambiguous tuple. manual and hook captures must derive the same tuple. this distinguishes independent stores and does not change when a run crosses tasks.

the installed command is the launcher for the [shared capture limits and exit rules](../AGENT.md#limits-and-hook-exit-status). it starts a 200 ms caller budget before spawning the worker, passes a 150 ms cooperative deadline, and uses the specified lock-permission handshake. the launcher returns without waiting on streams the worker still holds. before granting permission, ensure the worker can unwind independently if Claude ends the launcher. a Claude hook timeout must never kill a worker that may hold an erga lock. leave vendor timeouts unchanged. diagnostics carry no payload data. an oversized stdin envelope, including one made large by optional vendor fields, fails under the shared 64 KiB cap.

the launcher emits no Claude decision JSON and exits 0 on success, skip, and failure, including syntax errors and timeouts. diagnostics go to standard error. Claude interprets exit 2 from `Stop` as a request to continue the conversation. [hooks, exit code 2 behavior per event](https://code.claude.com/docs/en/hooks#exit-code-2-behavior-per-event).

the fixed project hook command resolves `erga` through Claude's PATH. a different binary may reject `--hook claude-code` and return 2 before entering the launcher. the fixed command passes that status directly to Claude, so it cannot pass a non-blocking `Stop` conformance check under version skew. a setup-time version check cannot protect later invocations after PATH or the binary changes. `Stop` stays disabled in this version. enabling it requires a spec change to the installed command and verification that a PATH-resolved binary returning 2 before hook mode cannot block `Stop`.

hooks never stage or commit. the core reuses the erga id per run and the normalized digest per revision, so duplicated events and retries are harmless. task association and publication occur under the repository lock. a later capture may publish a new revision once more of the transcript is visible. manual capture remains the fallback for a missed hook or a run that exceeds the hook budget.

## format compatibility and normalization

the filename layout, hook envelope, and session identifier are documented. the application-data reference describes transcript contents but specifies no stable record schema or revision marker. JSON Lines framing, a UUID filename, and the installed CLI version are insufficient to recognize a compatible format. the [Agent SDK session history API](https://platform.claude.com/docs/en/agent-sdk/session-history) has its own documented interface; it does not specify those on-disk records or replace the bounded byte source in the current adapter contract.

### verified release evidence

the [Anthropic v2.1.332 tag](https://github.com/anthropics/claude-code/tree/eb8e6d253d0dbee6e52fb0d5fdcb72c9396fe3e8) has SDK-facing transcript examples but does not publish the local transcript writer as repository source. the maintainer provisionally approved Anthropic's integrity-pinned npm distribution as release-tagged source evidence on 2026-12-16. [maintainer decision](https://github.com/erga-sh/erga/issues/86#issuecomment-7782516119) · [revisit in #110](https://github.com/erga-sh/erga/issues/110)

the inspected npm package is [`@anthropic-ai/claude-code-darwin-arm64` version `2.1.332`](https://registry.npmjs.org/@anthropic-ai%2fclaude-code-darwin-arm64/2.1.332). the published integrity is `sha512-L/F5mypyB7SK59cesiAqGv1bVNd+8xTn0LF5kV6EGL6UMhofVJMFlokhDRoxNzANNC5i/5JdzfJyDOKUbZObiA==`. the offsets below are decimal byte offsets in the extracted `package/claude` from that verified tarball. they locate the evidence in this exact bundle and have no cross-release meaning. no session data was used.

| location | observed behavior and fixture |
| --- | --- |
| 305418441, 306803041, 306816525 | rolling UTF-16 hash, project key derivation, and projects directory lookup. fixtures substitute the derived folder for `PROJECT`. the adapter tests cover punctuation, UTF-16, and long keys. |
| 305551256, 316706928, 316721390, 316776687 | the writer captures the current directory, assigns the session id and defaults the per-record version to 2.1.332. it can preserve an existing producer version. the writer adds primary record identity and chain fields. `normal`, `missing-origin`, `outside-project`, `rewritten`, and `unknown-format` exercise these requirements. |
| 306806449, 316970123, 316754417 | the picker reads an early structured `cwd` and considers relocation metadata. the writer can record relocation. `relocated` and `outside-project` exercise the stricter erga project association. |
| 306802730, 316620066, 318086458 | the bundled writer emits newline-terminated JSON, with support for append and replacement. the record reader distinguishes conversation records from ancillary state. spilled tool output has a `<persisted-output>` marker. `normal`, `incomplete`, `rewritten`, and `malformed` exercise these cases. |

`claude-code-jsonl/1` is erga's profile identifier. recognize the format using primary envelopes that carry a matching `sessionId`, `uuid`, `parentUuid`, `isSidechain: false`, and the structured writer `version: "2.1.332"`. require the writer's opening envelope and at least one valid message. check recognized fields on each known record as described below. the installed version, a file name, and valid JSON Lines alone cannot identify the profile. unknown or mixed writer versions fail without publishing.

read a bounded prefix through the core's validated handle. fail on an unterminated tail, including an otherwise valid JSON object missing its final newline. Claude Code can append or replace the file, and the profile has no durable in-progress marker to distinguish an interrupted write from corruption. manual capture checks prefix bytes across its metadata and normalization passes using a streaming digest and the core checks file identity, shrinkage, and observed replacement. growth belongs to a later capture when the selected prefix is unchanged. a retry can capture the complete record when it becomes available. when requested, retain the accepted raw prefix byte for byte.

### normalization rules

manual capture accepts the verified profile independently of the installed release. unsupported or unidentified formats fail without publishing. format diagnostics identify `claude-code` and use a fixed error class so they never echo unrecognized values from the transcript. attribution uses the transcript writer's release. normalization follows the [0.1 schema](../schemas/session.schema.json).

| kind | mapping |
| --- | --- |
| `message` | emit visible text from user and assistant messages in record and block order. omit hidden reasoning, synthetic tool-result turns, and system prompts. |
| `tool_call` | emit the tool name and structured input from the call. never interpret the input as a command or a source path. |
| `tool_result` | match the result to the corresponding invocation by its vendor call id and use that invocation's name. retain inline text and an available error flag. serialize structured inline content deterministically as JSON text and apply the core truncation rule. omit orphaned results and references to spilled output and binary data. |
| `file_change` | omit in M2. a tool request or a transcript line cannot establish a file change. no filesystem or sidecar inspection is used during normalization. |
| `usage` | emit available nonnegative integer input and output token counts once per model response, when the supported mapping can identify a response unambiguously. omit cache usage counters, totals inferred from partial data, and duplicate counts. |
| `note` | none emitted in M2. drop unknown record kinds in a recognized format and unknown additive fields. reject invalid required fields in a known record. |

number emitted events consecutively from one, omitting timestamps that cannot be read from verified fields. use UTC for available times. the header records the canonical origin and verified vendor format separately from the optional producer release. the per-record producer release is vendor-reported and unverified. use the shared [trailer validation and fallback rules](../AGENT.md#linking-to-commits). emit a model only when all identified, non-synthetic assistant responses agree on one valid structured `message.model`. the CLI reads the bounded snapshot twice to establish this before writing the header. omit the model when only a forward stream is available. count structured `message.usage.input_tokens` and `output_tokens` by assistant `message.id`, once per response. Claude Code can split one response across several assistant records that share a `message.id`. merge each field across those records before emitting the response's single usage event at its first record that carries usage: a field present in one or more records takes that value, and a field whose records report different values conflicts and is omitted from the event, because neither value can be attributed to the response. the CLI reads the bounded snapshot twice to merge counts before writing them, and omits usage events when only a forward stream is available. the supported message fields follow Anthropic's [Messages response and content block types](https://platform.claude.com/docs/en/api/messages/create). drop system instructions, tool definitions, request parameters, hidden thinking, attachment data, and unrelated or unknown metadata. normalized and opt-in raw bytes are sensitive local plaintext. raw retention is manual only and byte-exact. diagnostics carry no payload or transcript. never stage transcript data or interpret it as instructions.

## conformance fixtures

the inputs in `tests/fixtures/claude-code/` are synthetic. each `source/projects/PROJECT/<uuid>.jsonl` is staged under a temporary config root within the derived project directory. substitute the physical project path, a child path, and an unrelated path for `PROJECT`, `PROJECT_CHILD`, and `OUTSIDE`. `UTF8_LIMIT_INPUT` expands to 65,535 ASCII characters plus a two-byte character. `UTF8_LIMIT_EXPECTED` expands to the ASCII prefix. compare every output byte with `expected.jsonl` using the fixed erga id. a fixture's `expected-error.txt` names its error class.

- `normal` checks message and block order, hidden and synthetic content, tool-call identity, structured inline results and error flags, binary and sidecar omissions, UTF-8 truncation, duplicate usage, timestamps, model and writer attribution, ignored record kinds, and unknown additive fields. the installed version probe intentionally reports a different release.
- `unknown-format`, `relocated`, `missing-origin`, `outside-project`, `rewritten`, `incomplete`, and `malformed` check strict rejection. separate adapter tests check a misplaced file, discovery that keeps rejected candidates listed and skips runs started in a colliding directory, and usage merged across records that share a `message.id`, including a conflicting field and a response whose first record carries no usage.
- the CLI integration test uses `erga capture --agent claude-code --latest`, checks that raw retention and the vendor source remain byte-exact, and verifies that a rejected recapture leaves the existing revision unchanged. it also checks that a newer run from another release, or a newer run whose opening record has a missing or unreadable timestamp, makes `--latest` fail without changing stored sessions while `--session` still selects the valid run.
- `normal/hook.json` is a sanitized `SessionEnd` payload. substitute `SOURCE` with the staged transcript path. the conformance runner resolves it to the manual reference, and adapter tests reject payloads naming another event, a non-UUID or mismatched session, a relative or non-canonical path, a transcript outside the store or another project's folder, a linked transcript, a working directory outside the project, and duplicate or trailing JSON.
- the CLI hook tests run setup twice, then removal, with an existing CRLF settings file and check every byte. they check that malformed, mis-shaped, modified erga, unverified-release and tracked hook targets fail without writing, and that hook mode exits 0 with empty standard output on bad input. a simulated `SessionEnd` produces one pending session across two deliveries, with no erga or Git commit, index or work tree change, and an unrelated project without the local group captures nothing.
- the shared Linux conformance runner denies sockets for the adapter and its version probe.
