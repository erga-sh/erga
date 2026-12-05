# Claude Code adapter

status: draft for M2. adapter id: `claude-code`. this specification follows the [adapter contract](../AGENT.md#adapter-contract), [session storage](../CORE.md#session), and [M2 threat model](../../docs/THREAT_MODEL.md). setup follows the authorized #69 design, including the agent setup trust boundary in ADR-0008, pending in [PR #93](https://github.com/erga-sh/erga/pull/93). #93 must land before setup implementation.

## verification and capabilities

verification date: 2026-12-05. the installed executable reported `2.1.332 (Claude Code)` from `claude --version`; local `claude --help` also ran. the linked Anthropic references were read on that date. the model-backed probe was unavailable because Claude Code was temporarily disabled due to quota. no completed-turn or exit hook was observed live on this release. in particular, dispatch from the project-local settings, the hook working directory, transcript write visibility at each event, and actual transcript recognition and normalization remain unverified. synthetic cases below exercise the erga side of the contract.

| capability | M2 design from the built-in adapters table | detection gate |
| --- | --- | --- |
| `protocol` | install the versioned work protocol | a release verified for the instruction target below |
| `capture.import` | manually capture a local transcript | verified compatible local store and parser |
| `capture.hook` | capture at the end of a response and a session | verified command hook behavior and compatible parser |
| `usage` | include token counts when attributable to a model response | verified usage mapping |
| `launch` | deferred to M3 | always omitted; `Launch` returns `ErrNotSupported` with no command |

the capture and usage rows describe the intended capabilities in [AGENT.md](../AGENT.md#built-in-adapters). the only release checked here is 2.1.332, with version/help and documentation evidence for detection and setup. no local transcript revision is verified for capture yet. omit unverified capabilities from detection. if maintainers retain the strict documented-format-only reading of [#65 Q4](https://github.com/erga-sh/erga/issues/65#issuecomment-7436846159), M2 remains protocol-only for Claude Code and the built-in table needs to be updated before implementation.

## detection and setup

resolve `claude` on PATH and execute the resolved executable with `--version` directly, with cancellation and no network. a missing executable yields a zero detection; failure to run the probe is a detection error. extract the version from the version output (the suffix above was observed in the local probe). successful but unrecognized output leaves the version unknown. this version describes the installed executable, which may have changed since a transcript was written. [CLI reference, flags](https://code.claude.com/docs/en/cli-reference#cli-flags).

project scope is the default and the only supported scope in M2. resolve the project directory as specified by #93. setup may write these targets:

| target | contents |
| --- | --- |
| `CLAUDE.local.md` | the marked work protocol section from #93. Claude Code reads it alongside `CLAUDE.md` in the working directory and its ancestors. [memory, how CLAUDE.md files load](https://code.claude.com/docs/en/memory#how-claudemd-files-load). |
| `.claude/settings.local.json` | the project-local `SessionEnd` entry below, once hook support has been verified. [hooks, hook locations](https://code.claude.com/docs/en/hooks#hook-locations). |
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

`agent setup claude-code --remove` uses the same preview and authorization rules. remove the marked section and the reserved groups, leaving other content and local exclusions in place. apply #93's empty-file rules. to remove by hand, delete the same marked section and groups and prune containers that become empty. neither setup nor removal touches the session store.

## local session store

the documented terminal transcript layout is `<config>/projects/<project>/<session>.jsonl`. the default config directory is `~/.claude` on macOS and Linux and `%USERPROFILE%\.claude` on Windows. `CLAUDE_CONFIG_DIR` can relocate it. resolve the effective absolute directory and report its `projects` directory as `SessionStore` when available. local transcripts are plaintext JSON Lines. the documented store distinguishes primary transcripts from orphaned or superseded copies, subagents, and tool-result sidecars. only primary transcripts are candidates. capture never opens sidecars or modifies or deletes any vendor file. [settings files and who they affect](https://code.claude.com/docs/en/settings#settings-files-and-who-they-affect), [application data](https://code.claude.com/docs/en/claude-directory#application-data).

the documented layout groups transcripts by project, but the cited references do not provide a reversible folder-name encoding or a reliable on-disk finished marker. never reverse a lossy folder name, infer the project from the current directory or filename, or use mtime as an end time. manual discovery requires verified structured session identity and originating project metadata. sort candidates by the shared contract. a completed response is not a finished session, and even a session that ended can be resumed. treat both hook and manual sources as potentially growing. use the core's bounded snapshot and complete-record rule, rejecting malformed complete records. omit `ended_at` unless verified transcript metadata supplies it; a hook receipt alone must not change the normalized bytes. [hooks, session end](https://code.claude.com/docs/en/hooks#sessionend); [CLI reference, resume](https://code.claude.com/docs/en/cli-reference#cli-commands).

## hook resolution

the design considers only these documented lifecycle events:

| event | use |
| --- | --- |
| `Stop` | disabled in this version. this event fires when Claude finishes responding and does not cover user interruption or an API failure. [Stop](https://code.claude.com/docs/en/hooks#stop). |
| `SessionEnd` | a final capture opportunity at a documented session end, including normal exit or a session switch. it has no decision control. Claude gives these hooks a default overall budget of 1.5 seconds and cancels hooks that time out. the documentation does not specify how cancellation reaches child processes. [SessionEnd](https://code.claude.com/docs/en/hooks#sessionend). |

skip `PreCompact` unless evidence shows those two events lose information from the supported transcript. no tool invocation hooks. [hooks, event reference](https://code.claude.com/docs/en/hooks#hook-events).

a command hook supplies one JSON object on stdin. require `hook_event_name` to equal `Stop` or `SessionEnd`, and require nonempty strings for `session_id`, `transcript_path`, and `cwd`. require absolute paths and validate the session identifier as a UUID. ignore other fields, including response text, permission mode, stop recursion state, and exit reason. `cwd` is the current working directory at the event and is not proof of the run's originating project. [hooks, common input fields](https://code.claude.com/docs/en/hooks#common-input-fields); [CLI reference, session id](https://code.claude.com/docs/en/cli-reference#cli-flags).

the core discovers the repository from the invocation directory independently of the payload. compare the payload's canonical cwd and the verified transcript origin against that repository and physical Git work tree, including nested erga repositories and linked work trees. require the reported path to resolve to the validated primary transcript for the same session and inside the verified store. do not open it before core validation. reject missing or ambiguous identity, project mismatch, or a symlink escape. the adapter's run key is the documented vendor UUID in the canonical vendor store namespace, encoded as an unambiguous tuple. manual and hook captures must derive the same tuple. this distinguishes independent stores and does not change when a run crosses tasks.

the installed command is the launcher for the [shared capture limits and exit rules](../AGENT.md#limits-and-hook-exit-status). it starts a 200 ms caller budget before spawning the worker, passes a 150 ms cooperative deadline, and uses the specified lock-permission handshake. the launcher returns without waiting on streams the worker still holds. before granting permission, ensure the worker can unwind independently if Claude ends the launcher. a Claude hook timeout must never kill a worker that may hold an erga lock. leave vendor timeouts unchanged. diagnostics carry no payload data. an oversized stdin envelope, including one made large by optional vendor fields, fails under the shared 64 KiB cap.

direct CLI invocations keep exit 2 for invalid syntax. at the installed hook boundary, the launcher emits no Claude decision JSON, returns 0 for success or a clean skip, and maps all errors to 1, including syntax errors and timeouts. any argument parsing error in the launcher uses this mapping before it can reach the generic CLI error handler. this implements the shared rule that the installed hook treats all capture statuses as non-blocking. Claude interprets exit 2 from `Stop` as a request to continue the conversation. [hooks, exit code 2 behavior per event](https://code.claude.com/docs/en/hooks#exit-code-2-behavior-per-event).

the fixed project hook command resolves `erga` through Claude's PATH. a different binary may reject `--hook claude-code` and return 2 before entering the launcher. the fixed command passes that status directly to Claude, so it cannot pass a non-blocking `Stop` conformance check under version skew. a setup-time version check cannot protect later invocations after PATH or the binary changes. `Stop` stays disabled in this version. enabling it requires a spec change to the installed command and verification that a PATH-resolved binary returning 2 before hook mode cannot block `Stop`.

hooks never stage or commit. the core reuses the erga id per run and the normalized digest per revision, so duplicated events and retries are harmless. task association and publication occur under the repository lock. a later capture may publish a new revision once more of the transcript is visible. manual capture remains the fallback for a missed hook or a run that exceeds the hook budget.

## format compatibility and normalization

the filename layout, hook envelope, and session identifier are documented. the application-data reference describes transcript contents but specifies no stable record schema or revision marker. JSON Lines framing, a UUID filename, and the installed CLI version are insufficient to recognize a compatible format. the [Agent SDK session history API](https://platform.claude.com/docs/en/agent-sdk/session-history) has its own documented interface; it does not specify those on-disk records or replace the bounded byte source in the current adapter contract.

before enabling a parser, identify a supported format independently of the installed release. for a recognized format, an unknown installed release may still capture; an older, newer, or unrecognized file with an unsupported or unidentified format fails manual and hook capture without publishing. error text names `claude-code` and the format or version if known, without quoting transcript data. never substitute the installation version for the transcript writer's release. normalization follows the [0.1 schema](../schemas/session.schema.json). the following table defines the output semantics to verify against any approved parser.

| kind | mapping |
| --- | --- |
| `message` | emit visible text from user and assistant messages in record and block order. omit hidden reasoning, synthetic tool-result turns, and system prompts. |
| `tool_call` | emit the tool name and structured input from the call. never interpret the input as a command or a source path. |
| `tool_result` | match the result to the corresponding invocation by its vendor call id and use that invocation's name. retain inline text and an available error flag. serialize structured inline content deterministically as JSON text and apply the core truncation rule. omit orphaned results and references to spilled output and binary data. |
| `file_change` | omit in M2. a tool request or a transcript line cannot establish a file change. no filesystem or sidecar inspection is used during normalization. |
| `usage` | emit available nonnegative integer input and output token counts once per model response, when the supported mapping can identify a response unambiguously. omit cache usage counters, totals inferred from partial data, and duplicate counts. |
| `note` | none emitted in M2. drop unknown record kinds in a recognized format and unknown additive fields. reject invalid required fields in a known record. |

number emitted events consecutively from one, omitting timestamps that cannot be read from verified fields. use UTC for available times. the header records the canonical origin and verified vendor format separately from the optional producer release. emit a single model only when reliably known for the run, and use only documented structured metadata for commit attribution. drop system instructions, tool definitions, request parameters, hidden thinking, attachment data, and unrelated or unknown metadata. normalized and opt-in raw bytes are sensitive local plaintext. raw retention is manual only and byte-exact. diagnostics carry no payload or transcript. never stage transcript data or interpret it as instructions.

## proposed semantics (need maintainer decision)

- **local record compatibility.** authorize a version-pinned parser of the observed local records under #65 Q4, with live 2.1.332 evidence before claiming any capture capability. require positive recognition from independently verifiable producer/format evidence and required record structure. verify the origin, session and model-response identities, record and block shape, usage, and interrupted/appending behavior. a structural guess based on a handful of familiar fields is insufficient. publish the recognition rules and an erga format identifier after verification. if there is no reliable recognition rule, use protocol-only M2 support under the current contract. [Claude Code decision request on #86](https://github.com/erga-sh/erga/issues/86#issuecomment-7438692882).
- **commit attribution.** leave model and producer version out of attribution unless their fields are documented for the supported source. if release-pinned observations are accepted for normalization, maintainers should confirm whether these values may be header-only or must be omitted entirely to preserve the merged rule that trailers use documented structured metadata.
- **live source checks.** verify how the supported release appends, replaces, truncates, and compacts a primary transcript. require stable file identity and an unchanged selected prefix, allowing growth beyond that prefix only after confirming the supported write pattern. until the parser can distinguish an interrupted write from a corrupt record, fail capture on an incomplete tail. if compaction discards uncaptured records, confirm a `PreCompact` fallback only after verifying that it can read and publish the relevant prefix within the same budget.

## synthetic conformance plan

use [shared conformance](../AGENT.md#conformance). fixtures belong to #81. target release for the future success fixtures is 2.1.332; name the approved vendor format in each fixture once verified. use `source/projects/example/<uuid>.jsonl` as the primary entry, with `example` an opaque folder and a fixed synthetic UUID. substitute a temporary config root and canonical project `<tmp>/work` in the input metadata and optional `hook.json`. fix the erga id and compare the entire normalized byte stream to `expected.jsonl`. failures use `expected-error.txt`.

| case | evidence |
| --- | --- |
| messages, calls, results, usage | ordering through mixed blocks, result names joined by id, a result error flag, repeated response usage counted once, deterministic truncation, and consecutive sequence. hidden reasoning, unknown fields and records, and unsupported kinds are omitted. |
| manual and repeated hooks | same run by manual UUID, then repeated `SessionEnd` delivery; equal inputs give one id and revision. append an incomplete line then finish it; the completed line can produce a new revision under the same id. test a task switch between captures and a timed-out capture followed by a manual retry. |
| unrecognized or invalid | exercise unknown release with a positively recognized format once available, and unknown format with a known installed release. exercise invalid complete records, malformed hook envelope, event/UUID/path mismatch, copied or ambiguous sources, and unrelated projects or work trees. fail without publication. |
| setup and failure | exact preview, apply/reapply/remove with unrelated JSON and instructions preserved, policy settings unchanged, no user writes, no `Stop` installation, and malformed config rejected before writes. confirm failure/timeout produces no decision, staging, or commit. verify `SessionEnd` on a real exit when quota permits. for a future spec that enables `Stop`, verify a completed turn and use a stand-in binary on PATH that rejects the hook arguments with exit 2 to test the revised command. |

the synthetic cases test expected erga behavior. they cannot establish Claude Code's write or dispatch behavior or certify an on-disk format.
