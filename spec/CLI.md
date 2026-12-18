# command line interface

status: draft. terms are defined in [CORE.md](CORE.md).

## principles

- **Git where the semantics match.** if a Git command does the same thing in erga, it has the same name, the same common flags, and the same behavior. if the semantics differ, the difference is listed in [divergences from Git](#divergences-from-git).
- **agents are first-class users.** state reports support `--json`. `diff` produces a Git-style patch or a text summary. commands never prompt when standard input is not a terminal and exit with documented codes.
- **no surprises outside the repository.** a command changes only the erga repository, unless its flags explicitly name another target (for example `--code`). `erga agent setup` is the explicit exception: it writes agent instruction files and agent configuration outside the erga repository, only after showing the exact change and receiving explicit approval ([`agent setup`](#erga-agent-setup-agent), [ADR-0008](../docs/adr/0008-agent-setup-trust-boundary.md)). `erga init` also adds `.erga/` to Git's exclude file. from M3, a dirty checkpoint or handoff commit can add a snapshot ref to the associated code repository, and the [`code snapshot`](#erga-code-snapshot-list---json) commands list and remove those refs, only as [CODE.md](CODE.md#snapshot-ref-transactions) and [ADR-0010](../docs/adr/0010-code-snapshot-ref-lifecycle.md) permit.

## invocation

```
erga [-C <path>] <command> [<args>]
```

| global option | meaning |
|---|---|
| `-C <path>` | run as if erga was started in `<path>` |
| `-h`, `--help` | show help for erga or for a command |
| `--version` | same as `erga version` |

| environment variable | meaning |
|---|---|
| `ERGA_DIR` | path to the `.erga` directory; disables repository discovery |
| `NO_COLOR` | when set, including to an empty value, disables colored output |

each `-C` is applied in order before the command. a relative path is resolved from the directory set by the previous `-C`, or from the starting directory for the first one. an empty path leaves the directory unchanged. a missing or unusable directory is exit code 1.

for commands that need a repository, `ERGA_DIR` selects the erga directory and disables discovery. a relative `ERGA_DIR` is resolved from the directory after `-C`. an empty override does not select a repository. when `ERGA_DIR` is unset, discovery searches for `.erga` in the directory after `-C` and then in its parents. `help` and `version` do not require a repository.

command options may follow positional arguments, as in `erga log main -n 5`. `--` ends option parsing for the command. for repeated options that take a single value, the last value wins. options that collect values document that behavior.

## output and exit codes

- results go to standard output. diagnostics, warnings, and progress go to standard error.
- `--json` writes a single JSON document to standard output. JSON output is a stable interface: fields may be added, but fields must not be removed or change meaning within a major version.
- human-readable output is not a stable interface.

| exit code | meaning |
|---|---|
| 0 | success, or any result from `capture --hook` |
| 1 | the command failed (for example, the repository is locked or a commit, ref, or file is missing) |
| 2 | usage error (unknown command, invalid flag, missing argument) |
| 3 | no erga repository was found |

for `diff --exit-code`, a successful comparison exits with code 1 if it finds differences, or 0 if it finds none. a successful comparison writes no error diagnostic. failures, such as a missing revision, still exit with their documented code and report a diagnostic on standard error.

## command overview

parity: **same** means Git semantics; **adapted** means a Git command whose behavior is adjusted; **erga** means a command without a Git equivalent.

| command | milestone | parity | summary |
|---|---|---|---|
| `version` | M0 | same | print the version |
| `help` | M0 | same | show help |
| `init` | M1 | adapted | create a repository and a new task |
| `status` | M1 | adapted | show task, changes, code state, and pending session count (M2) |
| `add` | M1 | same | stage work tree changes |
| `commit` | M1 | adapted | record the index, with provenance, code reference, and session links (M2) |
| `log` | M1 | adapted | list commits and linked sessions (M2) |
| `show` | M1 | adapted | show a commit and its linked sessions (M2) |
| `diff` | M1 | same | compare work tree, index, and commits |
| `config` | M1 | same | read and write repository configuration |
| `agent list`, `agent setup` | M2 | erga | detect built-in adapters and install integrations |
| `capture` | M2 | erga | import an agent session manually or through a hook |
| `session list`, `session show`, `session rm` | M2 | erga | list, read, and remove captured sessions |
| `code snapshot list`, `code snapshot rm` | M3 | erga | list and remove local code snapshot refs |
| `handoff` | M3 | erga | prepare a task for another agent |
| `capsule` | M3 | erga | export, import, and inspect capsules |
| `task` | M4 | erga | create tasks and list the tasks in a repository |
| `branch` | M4 | same | list, create, and delete branches; a new branch keeps the current task |
| `switch` | M4 | adapted | change branches |
| `checkout` | M4 | same | compatibility alias, see below |
| `restore` | M4 | adapted | restore work tree files |
| `reset` | M4 | same | move the current branch |
| `revert` | M4 | same | record a commit that undoes another |
| `reflog` | M4 | same | show the history of ref updates |
| `tag` | M4 | same | create and list tags |
| `remote` | M5 | same | manage remotes |
| `clone` | M5 | same | copy a repository |
| `fetch` | M5 | same | download commits |
| `pull` | M5 | same | fetch and integrate |
| `push` | M5 | adapted | upload commits without session transcripts |
| `merge` | M6 | adapted | combine branches of the same task, with task-aware conflicts |
| `cherry-pick` | M6 | same | apply a commit to the current branch |
| `compare` | M6 | erga | compare alternative approaches to a task |

this document specifies M0 and M1 commands fully. later commands are specified in their milestone, before implementation.

## M0 commands

### `erga version`

prints `erga <version>`. with `--json`: `{"version": "<version>", "commit": "<vcs revision or empty>", "go": "<Go version>"}`.

### `erga help [<command>]`

prints the command overview, or the help for one command. `erga <command> --help` is equivalent.

## M1 commands

### `erga init [<path>]`

creates a repository in `<path>` (default: the current directory) and a new task.

- fails with exit code 1 if `<path>/.erga` already exists.
- creates the store, an empty index, branch `main`, and a work tree with templates for `task.json` and `task.md`. the other task files are created on demand.
- `--title <text>` sets the task title. without it, the title is the directory name.
- if `<path>` is inside a Git working tree, erga adds `.erga/` to the exclude file that Git reports (`git rev-parse --git-path info/exclude`), so that task state is not committed with the code by accident. this also works in linked worktrees. it does not affect files Git already tracks, and `git add -f` overrides it. `--no-exclude` disables this. erga must not edit a tracked file such as `.gitignore` (ADR-0004).
- does not create a commit.
- if Git is unavailable, init still succeeds and warns that it skipped exclusion unless `--no-exclude` was given.

### `erga status`

shows:

- the current branch, or the detached commit.
- the task id, title, and status from the work tree. if `task.json` is missing or invalid, status still reports changes and emits a warning.
- staged changes, unstaged changes, and untracked files in the work tree.
- the code reference that the next commit would record if a Git repository is associated, and whether it is recoverable and available (ADR-0004). for example, `code: fix/login-timeout at 9b8e7d6, uncommitted changes (not recoverable, available)`. if `git` is not installed, status warns on standard error that code features are unavailable.
- from M2: `pending sessions: <count>`, counting only links whose selected normalized revision is available locally. list each remaining pending id separately as `pending session: <id> (contents missing)`, in ascending id order. pending links belong to the current task, including links on other branches of that task. use the checked-out HEAD task id or, before the first commit, the validated work tree task id, as in [capture](AGENT.md#repository-and-task-association). if there is no valid current task, report zero and no pending ids.

`-s`/`--short` gives the porcelain format of `git status --short`, with paths relative to the erga work tree root. it only reports work tree changes. `--short` and `--json` are mutually exclusive.

`--json` gives one object with these fields, all present:

| field | type and meaning |
|---|---|
| `branch` | string branch name, or null when detached |
| `commit` | string full HEAD commit id, or null before the first commit |
| `task` | object with string fields `id`, `title`, and `status`, or null when the work tree task metadata is missing or invalid |
| `changes` | array of changed paths sorted by path, empty on a clean work tree; each entry has the string fields `path`, `staged`, and `unstaged` |
| `git_available` | boolean, true when the Git executable is available |
| `code` | code reference object, or null when there is no associated code repository or Git is unavailable |
| `pending_session_count` (M2) | integer count of pending sessions whose selected normalized revision is available locally for the current task |
| `missing_pending_session_ids` (M2) | array of pending session ids for the current task whose selected normalized revision is missing, in ascending id order, empty when none |

`path` is relative to the work tree root and uses `/` separators. `staged` compares HEAD to the index and `unstaged` compares the index to the work tree. change values are `unmodified`, `added`, `modified`, `deleted`, `type_changed`, `renamed` (staged only), and `untracked` (unstaged only). a staged rename has an additional string field `old_path`. if a file is deleted in the index and recreated in the work tree, its entry has both `staged: "deleted"` and `unstaged: "untracked"`.

the code reference object is the same in `status`, `log`, and `show`. it has these fields, all present:

| field | type and meaning |
|---|---|
| `commit` | string full code HEAD commit id, or null before the first code commit |
| `branch` | string code branch name, or null when detached |
| `snapshot` | string full object ID of the snapshot's working commit ([CODE](CODE.md#object-layout-and-code-reference)), or null when the reference has no snapshot. always null before M3 |
| `path` | string path to the code work tree relative to the directory containing `.erga`, using `/` separators; null only in a recorded reference without a path |
| `remotes` | array of sanitized remote URL strings, possibly empty |
| `roots` | array of root commit id strings, possibly empty |
| `dirty` | boolean, true when the code work tree or index has uncommitted changes |
| `recoverable` | boolean, true when erga recorded enough to reconstruct the code state: the reference is clean or has a snapshot. it does not depend on local objects |
| `available` | boolean, in M1 true when the referenced commit, with its tree, exists locally in the configured `code.path` or the recorded location; false when there is no commit yet. a dirty reference may be available |

### `erga add <pathspec>...`

stages work tree changes into the index. `-A`/`--all` stages every change, including deletions. pathspecs are relative to the current directory when it is inside the work tree, and relative to the work tree root otherwise.

### `erga commit`

records the index as a new commit on the current branch.

- `-m <message>` sets the message. without `-m`, and with a terminal, erga opens `$VISUAL` or `$EDITOR`. without a terminal and without `-m`, the command fails with exit code 2.
- `-a`/`--all` stages all changes to tracked files first.
- `--allow-empty` permits a commit with no changes, which is useful to record a code reference or a session.
- `--kind <manual|checkpoint>` sets the commit kind. default: `manual`. `handoff` commits are created only by `erga handoff`.
- records separate author and committer signatures using [commit identity resolution](#commit-identity).
- `--agent <name>` records the supplied name directly as an `Erga-Agent` trailer. it is user-supplied attribution and requires no linked session. an empty name or a name containing a line break or control character is a usage error. if no attribution is supplied, M1 writes no `Erga-Agent` trailer.
- `--session <id>` (M2) selects a full erga session id for this commit in addition to the pending links for the task identified by the staged `task.json`. repeat to select more ids. each id is linked once. explicit selection never creates a pending link. a malformed id is a usage error (exit 2). a well-formed id absent from the local catalog exits 1 before publishing the ref. M1 rejects the flag with exit 2.
- in M2, every successful commit links that task's pending revisions, including when `--session` is absent. an explicit id already pending for the task uses that pending revision. other explicit ids use their current revision. publication of the commit ref consumes only the pending links selected for its task. a failure before publication preserves existing pending links and records no new links. capture ordering, publication, and recovery follow [session linking](AGENT.md#linking-to-commits).
- if any selected normalized revision is missing, exit 1 before publishing the ref and preserve all pending links. this applies to both automatic pending links and explicit `--session` selections. report the erga id whose selected revision is missing.
- the commit records one `Erga-Session` trailer per linked id and derives `Erga-Agent` and `Erga-Model` from the selected revisions under the [attribution rules](AGENT.md#linking-to-commits). the explicit `--agent` value is additive. the text success format stays the same and `commit` has no `--json`.
- the code reference is recorded automatically when an associated Git repository is found. if `git` is not installed, the commit is made without a code reference and erga prints a warning.
- requires `task.json` and `task.md` in the index. validates the staged `task.json` and, when present, staged `artifacts.json`. if HEAD exists, the staged task id must match the one in HEAD. a validation failure exits with code 1 and leaves HEAD unchanged.
- holds the repository lock from any tracked-file staging through validation, provenance collection, and the ref update.

### `erga log [<revision>]`

lists commits reachable from `<revision>` (default `HEAD`), newest first. supports `-n <count>`, `--oneline`, and `--json`. each entry shows the id, kind, author, agent, date, and message.

- commits are selected in committer date order from the starting commit and the parents reached so far, as in Git's default walk. each commit appears at most once.
- `-n` limits the number of entries. zero lists none. `--oneline` shows the abbreviated id and subject of each commit. when combined with `--json`, JSON takes precedence.
- in M2, default text output shows a `session: <id>` line for each linked session, in trailer order. add ` (contents missing)` when the normalized contents are unavailable locally. `--oneline` keeps one line per commit and appends ` [session: <id>]` for each linked session, including the same missing marker when applicable. commits without links have no session lines or suffixes.
- on an unborn branch, `log` with no revision succeeds with no entries. an explicitly supplied missing revision exits with code 1.
- `log` and `show` check for Git only when the selected history includes a recorded code commit. if the executable is missing, they emit the same warning as `status` on standard error in both text and JSON modes. the recorded code commit remains in the output where code references are shown, with `available: false` in JSON.
- `--json` writes an array, empty when there are no entries. each entry has the following fields:

| field | value |
|---|---|
| `id` | full commit id |
| `kind` | `"manual"`, `"checkpoint"`, `"handoff"`, or `null` for a commit without erga metadata |
| `author` | object with string fields `name` and `email` |
| `date` | author timestamp in RFC 3339 |
| `agents` | array of recorded `Erga-Agent` values in trailer order |
| `message` | commit message with the erga metadata block removed |
| `code` | the recorded [code reference object](#erga-status), or `null` when the commit records no code reference, including commits without erga metadata |
| `session_ids` (M2 for `log`, M1 for `show`) | array of linked session ids in trailer order, including ids whose contents are missing |
| `sessions` (M2) | array in the same order, with a string `id` and boolean `available` per entry. `available` reports whether the current normalized contents can be found locally |

commits with no session trailers have empty session arrays. a missing session does not cause a history command to fail. availability describes the session's current local normalized contents. it does not report whether the exact revision selected when the commit was made is still available. history displays links without reading transcript events. recorded agent attribution stays available in `agents` and in text even when the session is missing.

### `erga show [<revision>]`

shows a commit's metadata and its diff against its first parent. `--json` includes all metadata, including provenance, code reference, and linked session ids.

- defaults to `HEAD`. a missing revision, including an unborn `HEAD`, exits with code 1. a root commit is compared with an empty tree.
- the patch follows Git's unified diff format. binary changes are reported without dumping the file contents.
- M2 text output shows the same session lines as default `log` output, in the commit metadata before the diff.
- `--json` writes one object with the fields of a log entry and the following additional fields:

| field | value |
|---|---|
| `tree` | full tree id |
| `parents` | array of commit ids in parent order |
| `committer` | object with string fields `name`, `email`, and RFC 3339 `date` |
| `metadata_version` | integer from `Erga-Version`, or `null` |
| `task_id` | task id or `null` |
| `models` | array of recorded model ids in trailer order |
| `handoff_to` | recorded handoff target or `null` |
| `diff` | unified diff text, empty when the trees match; invalid UTF-8 bytes are replaced in JSON strings |

all array fields use `[]` when empty. agent values are recorded attribution. a manually supplied name is unverified and implies no version, model, or linked session.


### `erga diff`

| form | compares |
|---|---|
| `erga diff` | index and work tree |
| `erga diff --staged` | `HEAD` and index |
| `erga diff <rev>` | `<rev>` and work tree |
| `erga diff <rev1> <rev2>` | two commits |

the work tree comparison includes only paths tracked by the index. before the first commit, `--staged` compares the index against an empty snapshot. an explicit revision must resolve to a commit, even if it is `HEAD`.

the default output is a Git-style unified patch with rename detection enabled. matching file contents are paired first. edited regular files can match when at least 50% of the larger file's bytes are shared, using Git's chunk-based similarity rule. `diff` has no `--json` today. a structured JSON diff for agents is a possible future enhancement.

`--stat`, `--name-only`, and `--exit-code` behave as in Git. a `task.json` status change is also summarized on one line above the diff, for example `status: in_progress → done`.

similarity scoring has fixed work limits. after those limits are reached, remaining unmatched paths are shown as additions and deletions. large text comparisons use a bounded search that can resolve up to 64 line insertions or deletions in total. if the search reaches its limit, the patch keeps common leading and trailing lines and replaces the changed region as a single block.

### `erga config`

reads and writes `.erga/config.json`. `erga config <key>` reads, `erga config <key> <value>` writes, and `erga config --list` lists stored settings.

- the file is a JSON object with optional string keys `user.name`, `user.email`, `code.path`, and, from M3, `code.snapshots`, as defined in the [config schema](schemas/config.schema.json). unknown keys, non-string values, and malformed JSON are errors. an empty string counts as a set value.
- when `user.name` or `user.email` is unset, erga uses Git's effective configuration, then the operating system user. the operating system fallback uses the full name if available, otherwise the username, and uses `username@hostname` for the email.
- a relative `code.path` is resolved from the directory containing `.erga`. without it, Git configuration is read from that containing directory.
- `code.snapshots` is the string `true` or `false`. it controls local snapshot capture for dirty checkpoint and handoff commits ([CODE](CODE.md#milestones)). an unset value means capture is enabled. `erga config code.snapshots false` disables capture. writing any other value is exit code 2, and any other stored value makes the file invalid. the setting does not affect existing snapshots or the [`code snapshot`](#erga-code-snapshot-list---json) commands. it has no Git fallback.
- an unknown key on the command line is exit code 2. reading an unset key with no fallback is exit code 1. a valid config invocation outside a repository exits with code 3.
- reads print the value and `--list` prints stored settings as `key=value` lines. with `--json`, a read returns an object with string fields `key` and `value`, and `--list` returns an object mapping stored keys to string values. writes produce no output.

#### commit identity

`erga commit` resolves the name and email separately for each signature. for each field, it uses the first set value in this order:

1. `GIT_AUTHOR_NAME` or `GIT_AUTHOR_EMAIL` for the author, and `GIT_COMMITTER_NAME` or `GIT_COMMITTER_EMAIL` for the committer.
2. `user.name` or `user.email` in `.erga/config.json`.
3. `user.name` or `user.email` in Git's effective configuration, using the same lookup as `erga config`.
4. the operating system user's full name or username, and `username@hostname` for the email.

an unset variable falls through for that field only. for example, `GIT_AUTHOR_EMAIL` alone overrides the author's email, while the author's name and both committer fields use their own lookups. identity environment variables apply only to commit creation. `erga config` reads and lists configuration as specified above.

an explicitly empty value counts as set. if a selected value is empty, consists only of whitespace, or contains `<`, `>`, a carriage return, a line feed, or a NUL character, the commit fails with exit code 1 and leaves HEAD unchanged. the diagnostic names the environment variable or configuration key. invalid selected values never fall through to a lower-priority source.

both signatures use the local commit time. `GIT_AUTHOR_DATE` and `GIT_COMMITTER_DATE` have no effect.

## M2 commands

### `erga agent list [--json]`

detects agents without requiring an erga repository. runs each built-in adapter's
[detection](AGENT.md#detection), including adapters for absent agents. reports
the [status](AGENT.md#capability-status) of every capability for the detected
installation: `supported`, `unverified`, or `unsupported`. detection is local
and read-only. a status reports the evidence for the installed release, not the
project's configuration: hook entries already installed can still run when
`capture.hook` is `unverified` or `unsupported`, and each invocation is still
validated as specified in [capture](AGENT.md#capture).

text output has one line per adapter, sorted by adapter id in ascending byte
order. show the id, installation state (`installed` or `not installed`),
version, session store directory, and then the capabilities in three labeled
groups, in this order: `supported:`, `unverified:`, and `unsupported:`. each
group lists its capabilities in ascending byte order, separated by commas.
display `-` for an empty version, store, or group. for example:

```text
claude-code  installed      2.1.345  /home/user/.claude/projects  supported: capture.import,usage  unverified: capture.hook,protocol  unsupported: launch
codex        not installed  -        -                            supported: -  unverified: -  unsupported: capture.hook,capture.import,launch,protocol,usage
generic      installed      -        -                            supported: protocol  unverified: -  unsupported: capture.hook,capture.import,launch,usage
```

`--json` writes an array in the same order. each object has these fields:

| field | value |
|---|---|
| `name` | adapter id |
| `installed` | boolean from `Detection.Installed` |
| `version` | version string, empty when unknown |
| `session_store` | absolute directory string, empty when unknown or unavailable |
| `capabilities` | array of the distinct capabilities with status `supported`, in ascending byte order, empty when none |
| `capability_status` | object with one member for every capability defined in [AGENT.md](AGENT.md#capabilities), whatever the adapter implements. the member name is the capability, and its value is `"supported"`, `"unverified"`, or `"unsupported"` |

`capabilities` keeps its meaning: a capability is listed there exactly when its
`capability_status` value is `"supported"`. a capability added to AGENT.md adds
a member to `capability_status`. for the text example above, `--json` writes
(whitespace added):

```json
[
  {"name": "claude-code", "installed": true, "version": "2.1.345", "session_store": "/home/user/.claude/projects",
   "capabilities": ["capture.import", "usage"],
   "capability_status": {"capture.hook": "unverified", "capture.import": "supported", "launch": "unsupported", "protocol": "unverified", "usage": "supported"}},
  {"name": "codex", "installed": false, "version": "", "session_store": "",
   "capabilities": [],
   "capability_status": {"capture.hook": "unsupported", "capture.import": "unsupported", "launch": "unsupported", "protocol": "unsupported", "usage": "unsupported"}},
  {"name": "generic", "installed": true, "version": "", "session_store": "",
   "capabilities": ["protocol"],
   "capability_status": {"capture.hook": "unsupported", "capture.import": "unsupported", "launch": "unsupported", "protocol": "supported", "usage": "unsupported"}}
]
```

exit 0 on success, including when a vendor agent is absent. if a probe fails,
exit 1, identify the adapter on standard error, and emit no partial result.
invalid arguments or flags exit 2.

### `erga capture`

```text
erga capture --agent <name> (--latest | --session <vendor id>) [--keep-raw] [--json]
erga capture --hook <name>
```

- `--agent <name>` selects a built-in adapter for manual import. `--latest` takes the first matching run in the adapter's [session ordering](AGENT.md#adapter-contract). it skips a candidate only when the project checks establish that the run belongs elsewhere. if association cannot be verified before a match is selected, capture fails without publishing. `--session <vendor id>` requires exactly one match by vendor id. an absent or ambiguous match fails with exit 1. the vendor id is distinct from the erga id used in `commit` and `session show`.
- `--hook <name>` selects a built-in adapter and reads its event payload from standard input. it is incompatible with `--agent`, `--latest`, `--session`, `--keep-raw`, and `--json`. follow the [hook limits and exit status](AGENT.md#limits-and-hook-exit-status), including the 64 KiB payload limit and the bounded runtime. verify the run against the independently selected project.
- `--keep-raw` opts this manual invocation into retention of the byte-exact selected vendor snapshot. it still normalizes the capture. without the flag, capture writes only normalized contents and preserves any retained raw copy. the vendor original is never modified. the opt-in is a flag for one invocation.
- capture uses the [repository and task association rules](AGENT.md#repository-and-task-association). manual mode uses normal repository selection. hook mode discovers the repository from the physical invocation directory, skips before reading stdin when outside a repository, and rejects an override that would redirect it. resolve the task under the repository lock. an unborn branch with a valid work tree task supports capture. a repository with no valid current task fails capture.
- a changed capture becomes pending for the task current at publication. unchanged normalized content reuses the same id and revision and leaves pending links as they were, including when adding a raw copy. capture never stages files or creates a commit. checkpoints are commands the agent runs through the work protocol.

text output on a recorded manual capture is `captured <id>` when the normalized
revision changed and `unchanged <id>` otherwise. `--json` writes one object:

| field | value |
|---|---|
| `id` | erga session id |
| `revision` | lowercase SHA-256 digest of the normalized revision |
| `changed` | boolean, true when a new normalized revision became current |

on failure, standard output is empty and standard error gives a content-free
reason. output in either format, diagnostics, and logs must never include raw
or normalized transcript contents, including excerpts in parser errors. stored
transcripts are sensitive local plaintext. see the [session protections](CORE.md#session).

| exit | manual capture |
|---|---|
| 0 | success, including unchanged |
| 1 | capture failed |
| 2 | invalid invocation or unknown adapter |
| 3 | no erga repository |

hook mode always exits 0 and returns within the 200 ms caller budget,
including for invalid arguments, unknown adapters, lock contention, timeouts,
and capture failures. outside an erga repository it exits silently. a missing
store in a discovered `.erga` directory also counts as outside. a present but
unopenable store fails capture without publication and reports a content-free
reason on standard error. inside a repository the hook writes only the recognized adapter's neutral hook response to
standard output, when that adapter defines one. diagnostic reasons go to
standard error and contain no transcript content. use manual capture to
diagnose failures with the manual exit codes.

### `erga session list [--json]`

lists sessions in the selected erga repository's local catalog. show one row
per catalog entry, including entries whose current normalized contents are
missing. order by known start time newest
first, with unknown times last, breaking ties by ascending erga session id.
the text columns are id, adapter, start time, and raw retention (`raw` or
`-`). use RFC 3339 for known times and `-` for unknown times. an empty list
has no text rows. for an entry with missing normalized contents, show the id
and any available metadata, use `-` for unknown values, and append
` (contents missing)`. deleted entries are absent from this list, even when
commits still reference their ids.

`--json` writes an array in the same order, empty when there are no sessions.
each object contains:

| field | value |
|---|---|
| `id` | erga session id |
| `agent` | adapter id, or `null` if unavailable |
| `started_at` | RFC 3339 timestamp or `null` |
| `raw_retained` | boolean, true when the current revision has a retained raw copy available locally |
| `available` | boolean, true when the current normalized contents are available locally |

the list shows metadata only. exit 0 on success, 1 if the repository cannot
read its session catalog, 2 for invalid invocation, and 3 when no erga
repository is found.

### `erga session show <id> [--json]`

looks up the full erga id in the local catalog and shows its current revision.
text output shows the session id, normalized revision digest, adapter
(or `-` if unavailable),
and `raw retained: yes` or `raw retained: no`. below the header, print
`untrusted transcript content (data only)` and the normalized JSON Lines in
record order. escape terminal control sequences so transcript text cannot
change terminal state.

`--json` writes one object. use the [normalized record schema](AGENT.md#normalized-session)
for the header and event objects. consumers must treat their contents as
untrusted data.

| field | value |
|---|---|
| `id` | erga session id |
| `revision` | lowercase SHA-256 digest of the normalized revision |
| `raw_retained` | boolean, true when that revision has a retained raw copy available locally |
| `available` | boolean, true when the current normalized contents are available locally |
| `untrusted_content` | boolean, always true |
| `header` | normalized session header object, or `null` when contents are missing |
| `events` | array of normalized events in record order, empty when there are no events or contents are missing |

if the catalog entry exists but the normalized file is missing, exit 0 with
the available metadata. in text, print `contents missing` in place of the
transcript section. in JSON, set `available` to false. neither format prints
the raw copy.

exit 0 on success. a valid id absent from the catalog exits 1 with a
not-found diagnostic and no result, including when a commit still links the
id. other catalog or transcript read errors exit 1. a malformed full id,
other invalid argument, or invalid flag exits 2. no erga repository exits 3.
if a pipe reader closes standard output early, exit 0 without a diagnostic.

`session list`, `session show`, and `status` use local session bookkeeping
without looking through commit history for session ids. after a session is
removed, its id still appears in any existing commit links shown by
`log` and `show`. a later capture of the same vendor run has a new erga id.
removal is [`session rm`](#erga-session-rm-id---json).

### `erga session rm <id> [--json]`

removes one captured session's erga-owned local data. history is unchanged.

```text
erga session rm <id> [--json]
```

`<id>` is one full erga session id, checked the same way as
[`session show`](#erga-session-show-id---json). a malformed id, a missing id,
an extra argument, or an unknown flag exits 2. a valid invocation outside an
erga repository exits 3. the command never prompts.

#### what is removed

under the repository lock, a successful removal deletes only:

- the directory `.erga/sessions/<id>/` and every file in it, including each
  normalized revision `normalized/<sha256>.jsonl` and each retained raw copy
  `raw/<sha256>`.
- that id's catalog record: the identity mapping that points at it, its latest
  normalized digest, its raw digests by revision, and every other catalog
  field stored for that id.
- every pending link for that id, on every task.

`catalog.json` stays, without that id. other sessions stay. removal writes no
tombstone, removed-session entry, or deletion history, and it does not scan
commit history to find or forget the id.

a symbolic link is unlinked. its target is not deleted, and removal does not
follow a link out of `.erga/sessions/<id>/`.

#### what is kept

removal does not change commit objects, refs, reflogs, messages, or trailers.
an `Erga-Session` trailer that names the id stays. it does not change the
index, `HEAD`, the work tree, or either Git object store. it does not modify
or delete the original vendor transcript. backups, file system snapshots,
synchronized copies, and any other path outside the session directory and the
catalog update stay in place.

#### missing contents

each command that reads sessions already specifies how it presents missing
contents. removal adds no second format.

- [`session list`](#erga-session-list---json) is catalog-backed. it omits an id
  with no catalog entry, including a removed id that commits still name. an
  entry whose normalized file is missing stays listed, using that command's
  missing marker.
- [`session show`](#erga-session-show-id---json) exits 1 and prints no result
  when the id is absent from the catalog. a catalogued id whose normalized
  file is missing exits 0 with the metadata-only result that command specifies.
- [`status`](#erga-status) reports pending links for the current task. until
  removal, a pending id whose normalized revision is missing stays in that
  command's missing-pending list and is left out of the available count.
  removal deletes those links, so the id is then in neither place.
- [`log`](#erga-log-revision) and [`show`](#erga-show-revision) preserve
  historical ids and mark current local contents missing. a missing session
  does not fail the command. availability means current local contents, as
  those commands specify. neither command scans history for sessions.
- [`commit`](#erga-commit) exits 1 before publishing the ref when a selected
  normalized revision is missing, and it preserves pending links. after
  removal the id has no pending link. an explicit `--session` of the removed
  id is an absent catalog id and exits 1.
- capture reuses an erga id only while the catalog still maps that vendor run
  ([identity and local storage](AGENT.md#identity-and-local-storage)). after
  removal, capturing the same vendor run creates a new erga session id.
  existing trailers keep the old id.

#### procedure

1. take the [repository lock](CORE.md#concurrency). if it cannot be acquired,
   exit 1 with a clear message and change nothing.
2. read the catalog. if it has no entry for the id, release the lock and exit
   1. an unknown id, an id that was already removed, and a second run of a
   successful removal are this same state: erga keeps no removal record that
   could distinguish them. the diagnostic names the id, says it was not found,
   and does not assert that the id had been removed. the catalog and session
   files are unchanged.
3. the entry exists, so this invocation is a repository mutation. before
   deleting files or links, recover a leftover commit receipt as specified in
   [linking to commits](AGENT.md#linking-to-commits). if that recovery cannot
   tell whether the ref was published, exit 1, leave the session in place, and
   keep writes blocked as those rules require.
4. delete `.erga/sessions/<id>/` as specified above, and no other session
   directory. if that path is a symbolic link, unlink it and do not delete its
   target. if the path is already absent, continue. if a deletion fails, leave
   the catalog as receipt recovery left it, exit 1, and name the id without
   transcript contents. files already deleted stay deleted. the catalog entry
   remains, so a retry is still the missing-contents case and can finish the
   removal.
   on Windows, an open revision held by `session show` can cause this I/O
   error. let `session show` finish or stop it, then retry `session rm`.
5. atomically replace the catalog, with the protections in
   [CORE.md](CORE.md#session). start from the catalog after receipt recovery
   and drop that id's mapping, digests, and pending links on every task. write
   the replacement through a temporary file on the same filesystem. do not
   write a tombstone. remove that temporary file as part of the replacement.
   do not delete a temporary catalog file left by an earlier command, or
   unreferenced files under any other session directory. capture keeps that
   cleanup, as
   [identity and local storage](AGENT.md#identity-and-local-storage) specifies.

catalog replacement is the success point. text output is `removed <id>`.
`--json` writes one object with both of these fields:

| field | value |
|---|---|
| `id` | the removed erga session id |
| `removed` | boolean, always true |

standard error is empty on success. on failure, standard output is empty,
including with `--json`. output and diagnostics never include transcript
contents. exit 0.

an interruption before catalog replacement leaves the existing session record
authoritative. a retry removes what remains of that session and exits 0. an
interruption after replacement has removed the session, and a retry exits 1.
removal does not scan history, and it does not clean files left unreferenced
under another session.

a capture or commit that already holds the lock does not see the removal, and
`session rm` exits 1 when it cannot take the lock. a capture that takes the
lock after a successful removal generates a new id. the
[linking table](AGENT.md#linking-to-commits) orders these cases.

#### limitations

deletion removes the directory entries above. it is not secure erasure, and
erga does not promise that the deleted bytes are unrecoverable.

- the original vendor transcript is left untouched. a later hook, or a later
  manual capture, can import a session that is still active at the vendor.
  that capture creates a new erga session id. commit trailers keep the id
  that was removed.
- backups, file system snapshots, synchronized copies, and copies outside the
  removed directory are unaffected. copy-on-write file systems, solid-state
  storage, and remaining hard links can keep bytes after the directory entry
  is gone.
- M2 has no automatic retention, expiry, or bulk deletion. a session remains
  until this command removes it.

| exit | meaning |
|---|---|
| 0 | the catalog entry was removed. its files may already have been missing |
| 1 | the id is not in the catalog; or the lock, a deletion, a catalog read or replacement, or receipt recovery failed |
| 2 | usage error |
| 3 | no erga repository |

### `erga agent setup <agent>`

installs an agent's integration into the project: the [work protocol](AGENT.md#work-protocol) and, where the adapter supports them, capture hooks. it is the explicit exception to the [principle](#principles) that a command changes only the erga repository ([#65](https://github.com/erga-sh/erga/issues/65#issuecomment-7436846159) Q5, [ADR-0008](../docs/adr/0008-agent-setup-trust-boundary.md)). the rules that every target follows are in [AGENT.md](AGENT.md#agent-setup).

```
erga agent setup <agent> [--scope <project|user>] [--protocol-only] [--remove] [--dry-run | --yes]
```

- `<agent>` is a built-in adapter name. an unknown name is exit code 2.
- `--scope project` (the default) writes the project targets. `--scope user` writes user-level targets and must be given explicitly. a scope the adapter does not support is exit code 2.
- `--protocol-only` selects [protocol-only setup](AGENT.md#selection): only the protocol section is installed, or with `--remove` removed, and hook targets are left unchanged. without it, setup installs, or removes, the protocol section and, where the adapter has them, erga's hook entries. it combines with every other flag and scope. erga never selects it implicitly.
- `--remove` removes what setup installs instead of installing it.
- `--dry-run` shows the proposed change and writes nothing.
- `--yes` approves the proposed change without a prompt. `--dry-run` and `--yes` together are exit code 2.
- requires an erga repository (exit code 3 otherwise). the project directory is the directory that contains the erga directory, after `-C` and `ERGA_DIR` are applied. it does not require a code repository, a task, or the repository lock, because it does not change the erga repository.

#### capability requirements

after usage errors (exit code 2) and the repository check (exit code 3), and before validating targets or showing a proposal, setup checks the capabilities it installs against [detection](AGENT.md#capability-status):

| invocation | requirement | when not met |
|---|---|---|
| setup | `protocol` is `supported`, and the adapter spec's hook setup requirements are met for the installed release | exit 1. nothing is written and no proposal is shown, with `--dry-run`, with `--yes`, and at a terminal alike. standard error names the agent, the unmet requirement, and the status of the capability (`unverified` or `unsupported`). for an unmet hook requirement with `protocol` `supported`, it may mention `--protocol-only` |
| setup `--protocol-only` | `protocol` is `supported` | exit 1, as above |
| `--remove`, with or without `--protocol-only` | none. removal does not run detection | — |

a full setup request never falls back to protocol-only setup. an adapter without hook targets for the selected scope has no hook setup requirements.

#### targets

the targets for each agent and scope are defined in its adapter spec:

| agent | project scope | user scope | spec |
|---|---|---|---|
| `generic` | `AGENTS.md` | not supported | [adapters/generic.md](adapters/generic.md) |
| `claude-code` | defined by #71 | defined by #71 | `spec/adapters/claude-code.md` |
| `codex` | defined by #72 | defined by #72 | `spec/adapters/codex.md` |

#### files written outside the erga repository

`agent setup` writes only:

- the targets that the adapter spec names for the selected scope, and only the protocol section or erga's hook entries in them.
- the exclude file that Git reports (`git rev-parse --git-path info/exclude`), only to exclude a generated local file ([exclusion](AGENT.md#exclusion-from-source-control)).

it never writes `.gitignore` or another tracked ignore file, never stages or commits, and never changes the code repository's index, branches, or `HEAD`. the only other command that writes outside the erga directory is `erga init`, which creates the repository and adds `.erga/` to the same exclude file.

#### the proposal

before any write, setup computes every change for the selected agent and scope and shows it:

- standard output receives the proposed change as a Git-style unified patch, one file section per target that changes. project targets use paths relative to the project directory; user targets use absolute paths. a new file is shown against `/dev/null`, a deleted file with `/dev/null` as the new side. when nothing changes, standard output is empty.
- standard error receives one line per target: its path, the action (`create`, `update`, `remove`, `delete`, or `unchanged`), the scope, and its Git state (`tracked`, `untracked`, `ignored`, `not in Git`, or `unknown` when `git` is not available). a tracked target is always labeled, because the change would be shared through the code repository.
- for `--protocol-only`, standard error first states the selection when the adapter has hook targets for the selected scope: that this operation leaves hook configuration unchanged, so it neither installs nor removes hooks, and that hook entries already present, including erga's own from an earlier setup, can still run and capture sessions. it does not claim that capture is manual-only. it may add that `--remove` without `--protocol-only` also removes erga's hook entries. the proposal contains no hook target.
- the change that is applied is exactly the change that was shown.

#### approval

| invocation | nothing to change | changes pending |
|---|---|---|
| `--dry-run` | exit 0 | shows the proposal, writes nothing, exit 0 |
| `--yes` | exit 0 | shows the proposal and applies it, exit 0 |
| neither, standard input is a terminal | exit 0, no prompt | shows the proposal and asks on standard error whether to apply it. only `y` or `yes`, in any case, applies it. any other answer, or end of input, writes nothing, exit 1 |
| neither, standard input is not a terminal | exit 0 | shows the proposal, writes nothing, and reports that `--yes` or `--dry-run` is required, exit 2 |

so without authorization, a non-interactive run writes no file, for every target and scope (Q5). `--yes` and a confirmation at the terminal are the only forms of authorization; they cover tracked files and user-level files alike, which the proposal labels.

#### instruction file states

for each instruction file target, setup and `--remove` behave as follows. errors exit with code 1 and write no file, for any target; they are detected before anything is written, also with `--dry-run`.

| file state | setup | `--remove` |
|---|---|---|
| missing | create the file with the section | nothing to change |
| present, no marker lines | append the section | nothing to change |
| one section, current | nothing to change | remove the section |
| one section, outdated | replace the section | remove the section |
| one section of a newer protocol version | error: never downgrade | remove the section |
| duplicated, unbalanced, out of order, or malformed markers | error, naming the marker lines | error, naming the marker lines |
| not a regular file (a directory, a symbolic link, or another type) | error | error |
| not readable | error | error |
| read-only, and a change is pending | error; with `--dry-run`, a warning and exit 0 | error; with `--dry-run`, a warning and exit 0 |

- a file has one section when it has exactly two marker lines, a valid begin marker followed by the end marker ([markers](AGENT.md#markers)). any other combination of marker lines is an error, including a malformed marker and a marker inside a fenced code block. a line that is not a valid marker line, but starts with `<!-- erga:protocol` once leading spaces and tabs are removed, is a malformed marker, so an indented marker is an error rather than a file with no markers.
- fence delimiters follow [CommonMark 0.31.2](https://spec.commonmark.org/0.31.2/#fenced-code-blocks) (accessed 2026-12-05). setup uses a conservative rule for unclosed fences: an opener with no closing line contains every later line through the end of the file, including when the opener is inside a block quote or list item. the end of a block quote or list item does not close the fence for setup. before writing, setup applies these marker rules to the bytes that create, append, or replace would produce. if those bytes would be an error, setup writes nothing and exits with code 1, including with `--dry-run`. an append that would place `SEP` and `S` inside a fence still open at the end of the file is that error, and the error names the opening line of the fence. setup does not write a section that a later setup or `--remove` would reject.
- a section is current when its bytes equal the section of the current protocol version in the file's [line ending](AGENT.md#line-endings). a section whose version is newer than the current one is never replaced. any other section is outdated, including a current-version section with edits inside the markers; setup replaces it, and the proposal shows the edits it discards.
- setup never changes a file's permissions. a read-only file is left to the user.

#### byte rules

`LE` is the file's line ending ([line endings](AGENT.md#line-endings)), `S` is the section of the current protocol version written with `LE`, and `SEP` is the separator line setup owns: the exact bytes `<!-- erga:separator -->`, with no leading or trailing whitespace.

- **create:** the file is `S`.
- **append:** an empty file becomes `S`. a file `F` that ends with a line ending becomes `F` + `SEP` + `LE` + `S`. a file `F` that does not becomes `F` + `LE` + `SEP` + `LE` + `S`. if `F` has no `LF` and ends in a lone `CR`, append one `LF` to complete the first line ending, then write `SEP` and `S` with `CRLF`. removal leaves that completed line ending. if those bytes would put the section inside a fenced code block, append is an error and names the opening fence line, as [above](#instruction-file-states).
- **replace:** the bytes from the start of the begin marker line through the line ending of the end marker line are replaced by `S`. if the end marker line is the last line and has no line ending, the replaced range ends at the end of the file.
- **remove:** the same range is deleted. if the bytes immediately before that range are `SEP` followed by one line ending, either `LF` or `CRLF`, and `SEP` begins at the start of the file or immediately after a line ending, those bytes are deleted too. that is the separator append inserted. a blank line is not `SEP`, so removal leaves it, including the blank line before a section that was already in the file. the separator is still recognized when the surrounding line endings differ, for example `a\r\nb\n` + `SEP` + `\n` + `S` returns to `a\r\nb\n`. if the file is then empty, it is deleted.

#### idempotency

these properties are testable for every agent and scope:

- after a successful setup, a second run with the same erga version, agent, scope, and selection, while detection reports the same installation, shows an empty patch, writes nothing, and exits with code 0, with or without a terminal and with or without `--yes`. every target file stays byte-identical.
- the same holds for a second `--remove`, with or without `--protocol-only`.
- after a successful full setup, a protocol-only setup shows an empty patch and writes nothing. it never removes hook entries.
- content outside the section is byte-identical after setup and after removal, including line endings and a byte order mark, except that removal also deletes an immediately preceding `SEP` line. any other byte outside the section, including a blank line, stays.

#### removal

`erga agent setup <agent> --remove` removes the protocol section and erga's hook entries from the targets of the selected scope, under the same proposal and approval rules as setup. with `--protocol-only` it removes only the protocol section and leaves every hook target byte-identical, erga's own hook entries included, so removal matches a protocol-only setup and never touches hook configuration. removal never removes other instructions, hooks, or configuration. when setup creates the file or appends to a file without a section, a removal with no other change in between makes the instruction file byte-identical to its state before setup, or missing if it was missing, with two exceptions: a file that was empty before setup is deleted, and a file that did not end with a line ending keeps the one that setup added. removal can do that because the separator append inserts is the `SEP` line, not a blank line. a blank line before a section that was already in the file stays. after setup replaced an existing section, removal deletes the section as a whole, and the `SEP` line only when it is the line immediately before that section, so the file does not return to its state before that setup. exclude entries stay in place. the manual procedure is in [AGENT.md](AGENT.md#removal).

#### applying

1. setup validates every target before writing any. a validation error writes nothing.
2. after approval, setup reads every target again. if one has changed since the proposal was computed, it writes nothing and exits with code 1.
3. each file is written to a temporary file in the same directory and renamed over the target, so a failed write leaves the original unchanged. a new file is never published over a target that another process created after the proposal: setup moves the temporary file with an exclusive rename, or creates a hard link to it where the filesystem has no exclusive rename. on a filesystem that supports neither (for example exFAT on macOS), setup creates the target exclusively and writes the bytes into it directly. it still never overwrites a concurrently created target, but a concurrent reader can briefly see the new file partly written. if that write fails, setup checks that the target is still the file it created and, if so, attempts to remove it. this cleanup is best effort: the removal can fail and leave the partial file, and another process can replace the target between the check and the removal. an existing file keeps its permissions; a new file gets the user's default permissions. missing parent directories are created only where the adapter spec says so.
4. if a write fails after other targets were written, setup reports which targets were written and exits with code 1. running setup again completes the change.

## M3 commands

### `erga code snapshot list [--json]`

lists the code snapshot refs in the selected local code repository ([CODE](CODE.md#retention-and-cleanup)).

```text
erga code snapshot list [--json]
```

- the selected code repository is the Git repository associated with the erga repository, as for code references: the configured [`code.path`](#erga-config), or, without it, the repository containing the directory that contains `.erga`. linked worktrees and erga repositories that share one code repository share its refs, so the list includes snapshots captured through any of them.
- a snapshot ref is a ref under `refs/erga/snapshots/` that passes all three [snapshot ref recognition](CODE.md#object-layout-and-code-reference) checks: the ID format, the two-commit shape, and the snapshot identity on both commits. list every snapshot ref, including refs no longer referenced by an erga commit. listing does not read erga history.
- read refs without dereferencing a symbolic ref and without taking a lock, and read only the commits that recognition needs. listing changes nothing in either repository and runs no Git hooks. it does not check the availability of the snapshots' trees and blobs.
- every other entry under `refs/erga/snapshots/`, including a symbolic ref, a deeper name, and a ref whose commits are missing locally, is unrecognized. it is not listed, in text or in JSON, and erga never deletes it automatically. if there are any, print one content-free warning on standard error in both formats, `warning: <n> unrecognized refs under refs/erga/snapshots/ were not listed`. if some of them are direct refs with an ID in erga's format whose commits are missing locally, such as a ref left by a failed [rollback](CODE.md#snapshot-ref-transactions), append `; <m> have erga snapshot IDs but missing commits`, where `<m>` is their count. the capture failure diagnostic named such a ref when its rollback failed. the warning gives only counts. it never includes ref names, which are user-chosen and can contain arbitrary text, ref targets, or commit content. unrecognized refs do not change the exit code. the user can inspect them with Git.
- text output is one line per ref, `<commit> <ref>`, with the full object ID and the full ref name, ordered by ref name in byte order, as `git show-ref` prints refs. an empty list prints nothing.
- `--json` writes an array in the same order, empty when there are no snapshot refs. each object contains:

| field | value |
|---|---|
| `ref` | full ref name, `refs/erga/snapshots/<id>` |
| `commit` | full object ID that the ref points to, the snapshot's working commit |

exit 0 on success, including when unrecognized refs were skipped. exit 1 when Git is missing or unusable, no code repository is associated, or its refs cannot be read. an extra argument or an unknown flag exits 2. a valid invocation outside an erga repository exits 3. the command never prompts.

### `erga code snapshot rm <ref> [--json]`

removes one snapshot ref from the selected local code repository. the selected repository and the snapshot ref are defined by [`code snapshot list`](#erga-code-snapshot-list---json).

```text
erga code snapshot rm <ref> [--json]
```

`<ref>` is exactly one full ref name in the listed format, `refs/erga/snapshots/<id>`. abbreviations, patterns, and object IDs are not accepted. removal deletes only a ref that erga [recognizes](CODE.md#object-layout-and-code-reference) as a snapshot. a name outside `refs/erga/snapshots/`, a name with more than one component after that prefix, a name that `git check-ref-format` rejects, a missing or extra argument, or an unknown flag exits 2. a valid invocation outside an erga repository exits 3. the command never prompts.

#### procedure

removal uses only Git's native ref transactions, as specified in [snapshot ref transactions](CODE.md#snapshot-ref-transactions) ([ADR-0010](../docs/adr/0010-code-snapshot-ref-lifecycle.md)). every Git invocation runs offline with all Git hooks disabled, including `reference-transaction`, so preparing, committing, or aborting the delete runs no hook.

1. confirm that Git and the code repository's ref backend provide the required transaction guarantees. if they do not, exit 1 and change nothing.
2. read the ref by its exact name, without dereferencing. if it is absent, exit 1 with a diagnostic that names the ref and says it was not found. an unknown ref, a ref that was already removed, and a second run of a successful removal are this same state. if it is a symbolic ref, exit 1, refuse to remove it, and change nothing.
3. check the ID format, the two-commit shape, and the snapshot identity of the object ID read in step 2, with local reads only. if any check fails or cannot complete, for example because the commits are missing locally, exit 1 with a diagnostic that says the ref is not recognized as an erga snapshot and change nothing. the diagnostic names the ref the user gave and includes no commit content. these checks are structural safeguards, not cryptographic proof of ownership.
4. delete the ref in a prepared delete transaction, by its exact name, without dereferencing, with the object ID read in step 2 and recognized in step 3 as the expected old value. Git objects are immutable, so this old-value check atomically revalidates that the ref still points to the recognized snapshot. while the prepared transaction holds the ref's lock, check that the ref is still a direct ref, and abort on a symbolic ref or an inconclusive check. then commit the transaction.
5. if the transaction cannot be prepared, the check aborts it, or the ref no longer has the expected value, exit 1. erga leaves the ref as another writer left it and does not retry.

the committed transaction is the success point. text output is `removed <ref>`. `--json` writes one object with these fields:

| field | value |
|---|---|
| `ref` | the removed full ref name |
| `commit` | the object ID the ref pointed to |
| `removed` | boolean, always true |

standard error is empty on success. on failure, standard output is empty, including with `--json`.

#### what is kept

removal changes no other ref and writes no reflog. it does not change the erga repository, erga commits, or their `Erga-Code-Snapshot` trailers. it does not change the working tree, index, branches, or `HEAD` of any worktree. it does not run pruning or garbage collection. ordinary Git reachability governs the snapshot's objects, and other refs, reflogs, and Git's grace periods can keep them. removal is not secure erasure.

existing code references are immutable. a reference that names a removed snapshot can become unavailable, including checkpoints recorded through other worktrees or erga repositories that share the code repository ([CODE](CODE.md#retention-and-cleanup)). removal does not search erga history, map a recorded code reference to a checkout, or require identity verification, because it acts only on the selected repository's ref.

## divergences from Git

- **tasks are explicit.** `init` creates a task as well as a repository, and `task new` creates further tasks. `branch` never creates a task (ADR-0005).
- **one work tree at first.** a repository has one work tree until a later milestone adds the equivalent of `git worktree`.
- **commit metadata includes code and agent attribution.** `commit` records a code reference automatically and accepts user-supplied agent attribution with `--agent`.
- **sessions stay local.** `push` and `clone` never transfer sessions. M3 capsule export can include normalized sessions only after explicit opt-in, an export preview, secret scanning, and redaction.
- **restore does not touch code by default.** `restore` and `reset` act on erga state only. `--code` additionally restores the source repository, by default only when that repository has no uncommitted changes, and only through Git's own commands.
- **work stays within a task.** `merge` and `cherry-pick` between branches of different tasks are rejected by default.
- **no interactive modes.** erga does not implement `add -i`, `rebase -i`, or other interactive editors. agents cannot use them.
- **`checkout` is an alias.** `checkout <branch>` behaves like `switch <branch>`, and `checkout -- <path>` like `restore <path>`. new documentation uses `switch` and `restore`.
- **not implemented:** submodules, rebase, stash, sparse checkout, and hooks run by erga itself. each may be proposed later with a use case.
