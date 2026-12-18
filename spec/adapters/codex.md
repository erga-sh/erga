# Codex adapter

status: draft for M2. adapter id: `codex`. this spec applies the
[adapter contract](../AGENT.md#adapter-contract), [session model](../CORE.md#session),
[threat model](../../docs/THREAT_MODEL.md), [#65 decisions][q65], and
[#86 decisions][q86].

## verification and capabilities

verified on 2026-12-05 against OpenAI's stable [Codex CLI 0.174.0 release][release].
the installed macOS CLI reported `codex-cli 0.174.0` for `codex --version`.
the hook and instruction interfaces were checked against the official guides
below and the tag. the local storage details were observed by reading the
tagged writer, record definitions, and lifecycle code. this verification used
no private transcripts and did not exercise live model turns or run on Linux
or Windows.

evidence is recorded per capability ([capability evidence](../AGENT.md#capability-evidence)).
when Codex is not installed, every capability is `unsupported`.

| capability | evidence | `supported` when | `unverified` when |
| --- | --- | --- | --- |
| `protocol` | release-independent: the documented [instruction discovery][instructions] establishes the target, its precedence, and its scope ([instruction discovery](#instruction-discovery)), independently of the hook contract | Codex is installed, whatever the release | never |
| `capture.import` | the local store and the [format compatibility](#local-store-and-format-compatibility) rules. each candidate still requires its own format check | a readable local store can be located and this adapter has a reader for its supported format | never. an unknown installed release is handled per candidate by the format rules |
| `capture.hook` | release-specific: the documented [command hooks][hooks] and the local source profile below, verified for 0.174.0 | the installed release is 0.174.0 and a local store can be resolved. project trust, hook approval, and source availability are checked separately | the installed release is not 0.174.0 or its version is unknown |
| `usage` | the usage mapping below | a supported capture mode reads the usage records in the mapping below. a session can contain no such records | never |
| `launch` | none in M2 | never | never |

any other case is `unsupported`.

resolve `codex` on `PATH` and run the executable directly with `--version`.
a missing executable gives the zero detection. a failed probe is an error.
for the verified output shape, record the release following `codex-cli `.
successful output with no recognizable release leaves the version empty.
the version switch and output were checked with the installed binary's
`--help` and `--version` and the [tagged CLI entry point][cli-source].
an absent or unreadable store does not imply a missing installation.
manual import can read an eligible file even if the currently installed
executable was upgraded. `Launch` returns `ErrNotSupported` with no command in
M2. launch starts in M3.

## instruction discovery

Codex reads one nonempty instruction file per directory. it checks
`AGENTS.override.md` before `AGENTS.md` and then checks configured project
fallback names. discovery reads the user instruction file in Codex home, then
walks from the project root (typically the Git root) to the current directory.
without a detected project root it checks only the current directory at
project scope. later instructions have precedence and the combined size is
bounded by `project_doc_max_bytes`. [OpenAI's instruction discovery guide][instructions]

## local store and format compatibility

`CODEX_HOME` selects the Codex home. when unset or empty, it is `~/.codex` on
macOS and Linux and `%USERPROFILE%\.codex` on native Windows. WSL uses the Linux
home inside WSL. resolve the effective home to a physical absolute directory.
an explicit override that cannot be resolved does not fall back to another
home. the effective Codex home is this adapter's
[vendor home](../AGENT.md#adapter-contract), which
[code snapshots](../CODE.md#privacy-and-git-rules) exclude when it is inside the
checkout. [OpenAI's configuration guide][config] · [tagged home resolution][home-source]

the following storage details are **undocumented format observations** from
the tagged release. the hook guide documents a transcript path but explicitly
says the format at that path can change. it does not specify the local writer's
layout or record schema. [OpenAI's common hook input fields][hook-input]

- active or resumable local rollouts use `<Codex home>/sessions/YYYY/MM/DD/rollout-<timestamp>-<thread-id>.jsonl`.
  archives use the flat `<Codex home>/archived_sessions/` directory.
  `Detection.SessionStore` is the canonical Codex home when the local store is
  known. discovery searches only the two rollout subtrees, without following
  directory links outside them. Codex also has compressed `.jsonl.zst` siblings
  and can produce alternative filenames and history bases on revert or fork.
  [tagged writer][writer] · [rollout roots][roots] · [compression source][compression]
- a plain rollout is UTF-8 JSON Lines. each record has an outer `timestamp`,
  `type`, and `payload`. paginated history records can carry an `ordinal`. the
  initial `session_meta` has the thread `id`, root `session_id`, originating
  `cwd`, start `timestamp`, `cli_version`, and `history_mode`. these fields
  were checked in the tagged serializer and metadata types.
  [rollout envelope][history] · [wire variants][wire] · [metadata types][events]

the initial verified M2 format is `codex-rollout-jsonl/1`, an erga
identifier for the plain, single-file root-thread layout verified with
Codex CLI 0.174.0. recognize the format using the first complete rollout
envelope and metadata, including a matching thread and session UUID, a
nonempty absolute `cwd`, a valid metadata timestamp, `source` of `cli` or
`exec`, and `history_mode` of `legacy` or `paginated`. accept either store
directory. reject fork and child metadata, external history bases,
alternative rollout filenames, and compressed-only sources. validate
recognized record shapes and framing throughout the selected snapshot.
additional fields on a recognized envelope are allowed.

the local format has no independent stable revision marker. for the initial
profile, the transcript's `cli_version` provides producer evidence alongside
the required record structure. 0.174.0 is the only verified producer for M2.
a different, missing, or invalid producer version leaves the format
unrecognized when there is no independent evidence for a supported format.
a filename, installed CLI version, or successful JSON parse alone cannot
establish compatibility. an unknown installed release does not prevent
manual capture when the file itself identifies a supported profile.

future profiles may establish compatibility for additional releases through
documented evidence and conformance fixtures. a release that uses the same
verified format keeps the same `vendor_format` and records its own
`agent_version` when the transcript establishes the latest writer.
the 0.174.0 resume path opens the rollout for append with no new
`session_meta`. the appended records carry no writer release. the initial
`cli_version` provides format evidence, and a metadata-only prefix can
establish its writer. ordinary unversioned records after it are indistinguishable
from a resume. omit `agent_version` for those captures and use
`Erga-Agent: codex`. for a resumed transcript, use a version only when the
records establish the latest writer. [tagged resume path][resume] ·
[tagged record serializer][append-records] · [maintainer decision][resume-decision]

validate the actual records even when producer evidence matches. reject
unrecognized formats and unsupported history modes without partial
publication, in manual and hook capture. report a content-free error naming
`codex` and any safe known format or version identifier. erga reads vendor
files as written. [tagged writer and resume behavior][writer]

## session association and snapshot

use the initial metadata's project directory, never a path guessed from the
filename, Git metadata, or current working directory. apply
[the core association checks](../AGENT.md#repository-and-task-association) to the
canonical origin and to the caller's canonical project and work tree. the root
session UUID is the `VendorID`. use that canonical UUID as the opaque key in the
`codex` adapter namespace of the erga repository. OpenAI documents the hook
session id and the distinct thread identifier for a fork. the tagged metadata
ties the root session id to its own thread id. there is no key component for the
path on disk, the date, archive status, or task. missing or ambiguous identity
fails capture. `Sessions` returns only project matches in contract order, using
the metadata start time. when validated metadata identifies a matching run but
the selected source profile is unsupported, report the format error.
`--latest` takes the newest run that passes the repository and work-tree
association checks, and capture repeats those checks under the lock. manual
discovery treats a UUID recorded in more than one rollout in the store as
ambiguous only when it is the selected run; other runs stay selectable. `--latest` must not silently fall back to an
older run. when a rollout's metadata establishes a project origin and start time but no
usable session UUID (the `id` is missing, not a string, or not a UUID), `Sessions` lists it in order without a key or vendor id,
carrying the content-free diagnostic `could not identify codex rollout`. if
`--latest` selects it, capture fails with that diagnostic and records nothing.
explicit `--session` never matches it. the origin and order are never inferred
from the filename or the invocation directory. [hook input fields][hook-input] · [App Server
lifecycle][app-server] · [tagged metadata][events]

the tagged writer appends newline-terminated records and flushes them. an
archive can move a source and vendor maintenance can replace it.
`SessionEnd` flushes the local rollout before dispatch in the verified release.
neither a complete turn nor a newline proves the session is finished. an
archive is treated as closed for framing, and a `sessions/` file is treated as
potentially appendable. there is no durable end marker used by this adapter.
a run can resume, so omit `ended_at` even after an end hook. `Stop` can observe a
prefix that precedes the final turn records. [tagged writer][writer] ·
[tagged end dispatch][hook-runtime] · [tagged turn lifecycle][turn] ·
[OpenAI's SessionEnd documentation][hook-end]

read a bounded prefix through the core's validated handle under the repository
lock. apply the [contract's limits](../AGENT.md#limits-and-hook-exit-status).
on an appendable source, omit only a final unterminated UTF-8 JSON record that
is complete except for its newline or is a valid prefix of a record, including a split final UTF-8 code point. an invalid
complete line, impossible JSON prefix, incomplete first record, or any
unterminated archived record fails. retain the same bytes read, including any
unterminated tail omitted from normalization, only if manual raw retention was
explicitly requested.
before publication, recheck file identity and length and verify the selected
prefix is unchanged by comparing its streaming digest on the same handle.
permit growth of an unchanged appendable prefix. a moved or replaced path,
shrink, changed prefix, or archive growth aborts publication. rereads and
verification count against the same capture deadline. erga never takes a
vendor write lock or modifies or deletes the vendor files.

## hooks

OpenAI documents command hooks in standalone `hooks.json` or inline
`[hooks]` in `config.toml`, at trusted project, user and system scopes.
managed requirements and plugins can also supply hooks. command hooks run
in the session working directory and receive one JSON object on standard
input. the guide lists session and subagent start/end events, prompt
submission, tool and permission events, model request events, compaction
events, `Interrupt`, and `Stop`. [OpenAI's hook guide][hooks]

install only these documented, non-experimental command events, verified
against the release's [hook schemas][hook-schemas] and dispatch code:

| event | capture point |
| --- | --- |
| `Stop` | the main agent is ready to end a turn, after tool work for that pass. another hook can ask for continuation. capture the bytes available and allow a later event to pick up appended records. [Stop][hook-stop] |
| `SessionEnd` | the main thread ends normally, is archived or deleted while open, or is closed after the documented idle interval. abrupt termination can leave only manual capture. use no matcher. [SessionEnd][hook-end] |

`PreCompact` is documented, but the verified rollout stores compaction as
an additional record and retains the preceding on-disk records in this
single-file profile. install neither compaction nor per-tool hooks. [PreCompact][hook-compact] ·
[tagged history replacement][session] · [tagged writer][writer]

`ResolveHook` accepts the supported `hook_event_name`, root UUID
`session_id`, absolute `cwd`, and absolute non-null `transcript_path`.
validate the required event-specific fields against the tagged wire types,
including `turn_id` and `stop_hook_active` for `Stop`, and `reason: "other"`
for `SessionEnd`. use only the event name, session id, directory, and path to
resolve the source. first resolve the
erga project independently from the invocation directory. require the
payload `cwd` to resolve to that invocation directory and require the rollout
origin to pass the same project and work-tree checks as manual discovery.
restrict transcript candidates to regular rollout files inside the two
verified store directories. validate containment after resolving symlinks
before opening any payload-derived path, and recheck identity on the opened
handle. require the initial metadata id to match the hook id and run the
same profile check as manual import. a null, missing, ambiguous, or
mismatched source gives a content-free failure with manual capture as the
fallback. hook capture checks for a duplicate UUID only in the selected
active date directory and the flat archive. for an archive payload, use the
date in the rollout basename to select the active directory. a duplicate
in a different active date directory is outside this check, but manual
capture detects it. payload fields are data and are never used as shell
commands. [OpenAI's common hook input fields][hook-input]

the installed hook follows the contract's 200 ms caller budget and 150 ms
worker deadline. its vendor-facing response is exit 0 with `{}` on standard
output, including on failure or timeout, with content-free diagnostics only.
`{}` makes no hook decision. the wrapper must never forward an exit 2 or
transcript text as a Codex response. use the wrapper's lock-safe cancellation
rules even when Codex has a longer vendor timeout. [OpenAI's hook output
fields][hook-output] · [Stop exit rules][hook-stop]

hook capture produces normalized data only. repeated and concurrent events
resolve to the same run key, and the core compares deterministic normalized
digests under the lock. an unchanged digest creates no new pending link. a
changed digest updates that run's pending link for the task current under
the lock. a later capture cannot rewrite a checkpoint that already succeeded.
hooks never stage files, create commits, or send transcript data over the
network. see [identity and local storage](../AGENT.md#identity-and-local-storage)
and [commit linking](../AGENT.md#linking-to-commits).

## normalization

the following mappings use **undocumented local wire
observations** from the tagged [record definitions][history], [wire
serializer][wire], [protocol events][events], [turn items][items],
[model items][models], and [persistence policy][policy]. they describe
local rollouts, independently of `codex exec --json` and App Server events.
write [normalized 0.1](../AGENT.md#normalized-session) using the supplied erga
id, `agent: "codex"`, the verified `vendor_format`, canonical originating
project, vendor UUID, metadata start time, and the latest writer release as
`agent_version` when established. omit `model` in M2 because a per-request model
or provider name does not establish a model for the whole run.

the [0.174.0 writer][writer-version] initializes structured
`session_meta.cli_version` from its package version when creating a rollout.
under the [shared attribution rule](../AGENT.md#linking-to-commits), this
tagged source and the conformance fixtures below establish the mapping.
a linked metadata-only prefix with a validated `0.174.0` writer value
contributes `Erga-Agent: codex/0.174.0`. treat it as vendor-reported,
unverified attribution. linked revisions with unversioned ordinary records
contribute `Erga-Agent: codex`. omit the installed CLI's version from capture
attribution.

stream events in file order with consecutive `seq` beginning at 1. use the
outer timestamp converted to UTC. skip unknown record kinds and additive
fields in a recognized format. fail on malformed JSON or an invalid field
needed by a recognized mapping. represent the activity recorded in the
selected prefix, including activity before a context reset, without replaying
the reset's embedded history.

| normalized kind | Codex record and mapping |
| --- | --- |
| `message` | in legacy history, `event_msg` payload types `user_message` and `agent_message` supply `message` text and the corresponding user or assistant role. in paginated history, `event_msg` with payload type `item_completed` and `item.type` of `UserMessage` or `AgentMessage` supplies the text content items (type `text` or `Text`, respectively). join text parts with LF in order. skip non-text-only items and duplicate model-facing `response_item` messages. emit no system messages because stored model context can include instruction and harness material. [persistence policy][policy] · [turn items][items] · [user input types][user-input] |
| `tool_call` | `response_item` payload `function_call` or `custom_tool_call`. use `name` and decode the JSON string in `arguments` for function calls. keep a freeform custom call's `input` as a JSON string. match a later result by `call_id` using correlation state capped by the snapshot byte limit. release matched entries. [response item definitions][models] |
| `tool_result` | `response_item` payload `function_call_output` or `custom_tool_call_output`. use the matching call's name and the output string, or join `input_text` parts of a structured output with LF. omit other media. a function result may omit `call_id`. use the result's recorded name if no call matches or the id is absent. skip when no name is available. omit `tool.error` when the wire result has no explicit success flag. apply the contract's UTF-8 truncation rule and `truncated` marker. skip duplicate display events. [response item definitions][models] |
| `file_change` | use successful legacy `event_msg/patch_apply_end` (`success: true`) or paginated `event_msg/item_completed` with `item.type: "FileChange"` and `status: "completed"`. sort `changes` keys by byte order. map `add`, `update`, `delete` to `create`, `edit`, `delete`. when an update has a different `move_path`, emit delete at the old path then create at the new path. paths are inert labels. omit patches, contents, failed changes, and writes inferred from command text. [protocol events and changes][events] · [file change item][items] |
| `usage` | use `token_usage_record.payload.usage.input_tokens` and `output_tokens` from the response record for the selected thread. count each response id once in source order. omit aggregate, cache, reasoning and rate-limit counters, including redundant `event_msg/token_count` updates. missing usage yields no usage event. [usage types][events] · [usage writer][session] |
| `note` | map an outer `compacted` record to fixed text `Codex compacted context` with no `data`. discard summaries and replacement history. unknown record kinds are skipped. [rollout envelope][history] |

also drop reasoning, encrypted fields, binary content, raw hook input, system
and developer context, tool variants outside the mapping, timing and
configuration metadata outside the header, and account and provenance data.
normalized and retained raw forms remain sensitive local plaintext. apply
the shared [untrusted text and diagnostic rules](../AGENT.md#normalized-session).

## setup and removal

follow Q5, the accepted [ADR-0008][setup-adr], and the shared
[setup rules](../AGENT.md#agent-setup).

| scope | exact targets and changes |
| --- | --- |
| project (default) | in the directory containing `.erga`, write the versioned work protocol marker block in `AGENTS.md`. if a nonempty `AGENTS.override.md` shadows it in that directory, target that file instead. write the two erga hook entries in `.codex/hooks.json`. for a generated local hook file in a Git work tree, add its anchored path to the Git exclude file if needed, subject to the exclusion checks in the shared setup rules. |
| user | proposed unsupported scope in M2. `--scope user` returns the shared unsupported-scope error before any write. no global instruction file or user/system hook is installed. |

the instruction target is release-independent, so `--protocol-only` setup
writes only the protocol marker block in `AGENTS.md`, or in the shadowing
`AGENTS.override.md`, on any installed release. it leaves `.codex/hooks.json` unchanged, and the
contents of that file do not affect the result. full setup has one hook setup requirement: the installed
release is 0.174.0, the release verified for `capture.hook`. on any other
release, or an unknown version, full setup fails before writing anything, the
instruction file included, and never falls back to protocol-only setup.

project setup uses the documented standalone file and does not change
`config.toml`. insert one dedicated matcher group with no matcher in each
of `hooks.Stop` and `hooks.SessionEnd`, each containing one command handler
with `type: "command"`, `command: "erga capture --hook codex"`, and
`timeout: 1` (seconds). the exact group shape identifies the erga entry.
keep a current entry byte-identical. if an entry with this fixed command
appears in another shape, or the same command is also registered inline at
this project layer, report the conflict before writing. preserve all
unrelated groups and configuration byte for byte. fail before writes for
malformed targets or an ineffective exclusion for generated local files.
a project hook inherited from the main checkout of a linked work tree may
only capture when the exact erga group is present in the independently
selected physical project's own hook file. a hook loaded from another project
cannot authorize writes here. the fixed command and the Codex hook payload
do not identify the configuration that invoked them. if a user configures
the same hook globally, a project with the exact local group still authorizes
the invocation. a project without the matching local group captures nothing.
[OpenAI's hook discovery and config shape][hook-config]

show the exact changes before applying them. label tracked targets, support
`--dry-run` and explicit interactive or `--yes` approval, and write nothing
without authorization. never modify tracked ignore files, register hook
trust, change approvals, grant sandbox access, or enable disabled hooks.
the user can review new or changed definitions via Codex's documented
`/hooks` interface. if project trust or policy disallows hooks, manual
capture is still available for eligible files. [OpenAI's hook trust rules][hook-trust]

`erga agent setup codex --remove --protocol-only` removes only the protocol
marker block, under the rules below, and leaves `.codex/hooks.json`
byte-identical. `erga agent setup codex --remove` uses the same approval,
needs no verified release, removes only the
protocol marker block and the exact erga groups from the project targets,
and leaves other settings, entries, and Git excludes intact. look for the
marked block in both instruction files at that directory so a later
override does not strand a previously installed block. if both contain
blocks, report ambiguity before writing. remove files with no remaining
content under the shared removal rules. an unchanged configuration that
contained neither erga group before setup returns to its original bytes,
or remains absent after removal if setup created it. an exact group is
removed even if it predates setup. hand removal uses the same markers and
hook group shapes. repeat setup and repeat removal are byte-identical no-ops
when already in the requested state.

## synthetic fixture plan

use [the shared conformance layout](../AGENT.md#conformance) under
`tests/fixtures/codex/<case>/`. make up every UUID, timestamp, prompt, path,
tool input, and tool output. substitute temporary canonical project and
store paths in source, hook, and expected output. use one fixed erga id per
case and label the fixture writer `0.174.0` and format
`codex-rollout-jsonl/1` unless testing rejection.

| case | evidence to check |
| --- | --- |
| legacy and paginated root runs | use separate `source/sessions/2026/12/05/rollout-<timestamp>-<uuid>.jsonl` cases. check message de-duplication, structured and freeform calls and outputs, a dropped result with no name, successful create/edit/delete/move, failed patch, per-response usage without duplicate totals, compaction note, and discarded metadata and media. compare to `expected.jsonl`. |
| lifecycle and append | supply both `Stop` and `SessionEnd` payload variants as separate cases using `hook.json`. repeat each event and manual capture against the same bytes. append an incomplete line, then complete it, and verify one id, stable sequencing, and updated revision. move the source to `source/archived_sessions/` and verify manual identity stays the same. replace or rewrite a source after opening and verify the previous publication survives. |
| attribution | link a verified metadata-only revision and check `Erga-Agent: codex/0.174.0`. link a revision with unversioned ordinary records and check `Erga-Agent: codex` even with a different installed version. use otherwise valid normalized revisions with missing or trailer-invalid `agent_version` to check the shared adapter-only fallback without treating unsupported vendor input as a successful capture. |
| format failures | use old, new, missing and malformed writer versions, unknown history mode, missing initial metadata, compressed-only input, fork/child/history-base or alternate rollout name, duplicate root UUID, incompatible record shapes, and complete malformed or archived partial lines. check `expected-error.txt` and no publication. |
| trust and scope | use mismatched hook UUID and cwd, null path, external path, symlink escape, linked and nested work trees, and an inherited hook without a local entry. test deadlines, stdout neutrality, normalized-only hooks, byte-exact manual raw copy, and byte-identical vendor files. |
| setup and removal | use synthetic project instructions, override, existing hooks, inline configuration, tracked and re-included generated paths, and an unrelated project. verify preview, preservation, effective exclusion, rejection of user scope, and idempotent install and removal. |

## sources

all OpenAI pages and tagged files below were accessed on 2026-12-05.
the tagged source is evidence for the observations, with no claim that its
local wire format is a public compatibility promise.

[q65]: https://github.com/erga-sh/erga/issues/65#issuecomment-7436846159
[q86]: https://github.com/erga-sh/erga/issues/86#issuecomment-7437147078
[setup-adr]: ../../docs/adr/0008-agent-setup-trust-boundary.md
[release]: https://github.com/openai/codex/releases/tag/rust-v0.174.0
[instructions]: https://developers.openai.com/codex/guides/agents-md#how-codex-discovers-guidance
[config]: https://developers.openai.com/codex/config-basic
[hooks]: https://developers.openai.com/codex/hooks
[hook-config]: https://developers.openai.com/codex/hooks#where-codex-looks-for-hooks
[hook-trust]: https://developers.openai.com/codex/hooks#review-and-trust-hooks
[hook-input]: https://developers.openai.com/codex/hooks#common-input-fields
[hook-output]: https://developers.openai.com/codex/hooks#common-output-fields
[hook-stop]: https://developers.openai.com/codex/hooks#stop
[hook-end]: https://developers.openai.com/codex/hooks#sessionend
[hook-compact]: https://developers.openai.com/codex/hooks#precompact
[app-server]: https://developers.openai.com/codex/app-server#lifecycle-overview
[cli-source]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/cli/src/main.rs#L115-L128
[home-source]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/utils/home-dir/src/lib.rs
[hook-schemas]: https://github.com/openai/codex/tree/rust-v0.174.0/codex-rs/hooks/schema/generated
[hook-runtime]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/core/src/hook_runtime.rs#L448-L522
[turn]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/core/src/session/turn.rs
[session]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/core/src/session/mod.rs
[writer]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/rollout/src/recorder.rs
[writer-version]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/rollout/src/recorder.rs#L950-L966
[roots]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/rollout/src/lib.rs#L86-L89
[compression]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/rollout/src/compression.rs
[history]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/history/src/lib.rs
[wire]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/history/src/rollout_payload.rs
[events]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/protocol/src/protocol.rs
[items]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/protocol/src/items.rs
[user-input]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/protocol/src/user_input.rs
[models]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/protocol/src/models.rs
[policy]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/rollout/src/policy.rs

[resume]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/rollout/src/recorder.rs#L1001-L1017
[append-records]: https://github.com/openai/codex/blob/rust-v0.174.0/codex-rs/rollout/src/recorder.rs#L2067-L2102
[resume-decision]: https://github.com/erga-sh/erga/issues/86#issuecomment-7781959333
