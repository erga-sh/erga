# user guide

this guide walks through erga as it works on `main` today. M1 is local version control of one task. M2, in the sections below, is agent setup, capture, and local sessions. launch and `handoff` are still M3. every example in the M1 sections was run against a freshly built `bin/erga`, and the output is pasted as printed. ids, hashes, and dates will differ on your machine.

the behavior is defined in [spec/CLI.md](../spec/CLI.md) and [spec/CORE.md](../spec/CORE.md). if this guide and a specification disagree, the specification wins.

## concepts in one minute

- **Git versions code. erga versions work.** erga records the task: what to do, the plan, the decisions, and the brief for whoever continues. it never stores source code ([ADR-0004](adr/0004-relationship-to-source-code.md)).
- a **repository** is a `.erga` directory. its **work tree** is `.erga/work/`, which holds the task files for one task ([ADR-0005](adr/0005-work-tree-and-task-files.md)).
- you edit task files, stage them with `erga add`, and record them with `erga commit`, just like Git.
- every commit records a **code reference**: the Git commit, branch, and whether the code had uncommitted changes.

## install

erga needs Go (the version in `go.mod`) and, for code references, the `git` executable.

```sh
git clone https://github.com/erga-sh/erga.git
cd erga
make build            # builds bin/erga
export PATH="$PWD/bin:$PATH"
erga version
```

```text
erga dev
```

`erga help` lists the commands, and `erga help <command>` or `erga <command> --help` shows the usage of one.

## create a repository: `erga init`

```text
usage: erga init [<path>] [--title <text>] [--no-exclude]
```

the usual place for an erga repository is the root of the Git repository that holds the code. here, `shop` is a Go project on the Git branch `fix/login-timeout`:

```sh
cd shop
erga init --title "fix login timeout"
```

`init` prints nothing on success. it creates:

```text
.erga/
  config.json        repository settings, initially {}
  work/
    task.json        task id, title, status, timestamps
    task.md          the task brief, as a template
```

and the first task:

```json
{
  "version": 1,
  "id": "t_01M92B9X53B58BGDFJABMGG2JK",
  "title": "fix login timeout",
  "status": "open",
  "created_at": "2026-12-05T05:37:19.523957Z",
  "updated_at": "2026-12-05T05:37:19.523957Z"
}
```

### relationship to the Git repository

- when the directory is inside a Git working tree, `init` adds `.erga/` to the exclude file Git reports (`git rev-parse --git-path info/exclude`, normally `.git/info/exclude`). untracked task files then stay out of `git status` and out of `git add .` or `git add -A`. this is a convenience, not a guarantee ([ADR-0004](adr/0004-relationship-to-source-code.md)): it does not affect files under `.erga/` that Git already tracks, and `git add -f` still stages them. erga never edits a tracked file such as `.gitignore`. pass `--no-exclude` to skip this.
- `init` needs the `git` executable to install the rule. without it, `init` still succeeds, but writes no rule and warns:

  ```text
  erga: warning: skipping Git exclusion: git executable not available
  ```

  in that case, add `.erga/` to the exclude file yourself before running `git add`. to check, the file named by `git rev-parse --git-path info/exclude` should contain the line `.erga/`, and `git check-ignore -v --no-index .erga/work/task.md` prints the matching rule (no output means no rule), and `git ls-files .erga` lists task files Git already tracks (no output means none).
- the Git repository is found automatically: erga uses the Git working tree that contains the repository, unless `code.path` is set (see [`erga config`](#settings-erga-config)).
- erga reads Git through the `git` executable. without `--code` (not available in M1), it never changes your code, Git index, branches, or `HEAD`. `erga agent setup` is the exception recorded in [ADR-0008](adr/0008-agent-setup-trust-boundary.md): with approval it may write its instruction and hook targets in the project directory. it still does not change the index, branches, or `HEAD`. see [set up an agent](#set-up-an-agent-erga-agent-setup).
- running `init` again fails with exit code 1:

```text
erga: repository already exists: mkdir /private/tmp/erga-guide/shop/.erga: file exists
```

### Git worktrees: one task per worktree

the erga work tree shows one task. to work on two tasks in parallel, use a linked Git worktree per task and run `erga init` in each. every worktree gets its own independent `.erga`, and the shared exclude file covers all of them:

```sh
git worktree add -b fix/rate-limit ../shop-rate-limit main
cd ../shop-rate-limit
erga init --title "add login rate limit"
erga status
```

```text
branch: main
task: t_01M92BCMABGZCJNS8M9KQ66S9F add login rate limit (open)
code: fix/rate-limit at 524e0b5a2b14faf0242f79e44664a2d5a5522a14 (recoverable, available)
untracked: task.json
untracked: task.md
```

`branch: main` is the erga branch. `fix/rate-limit` on the `code:` line is the Git branch. the two are separate.

### a repository outside the code

a repository can also live elsewhere, such as a planning notes directory. without a Git repository around it, there is no code reference until you set `code.path`:

```sh
erga init notes --title "plan the billing migration"
erga -C notes status        # code: no code repository
erga -C notes config code.path ../shop
erga -C notes status        # code: fix/login-timeout at 81124157... (recoverable, available)
```

### finding the repository

commands search for `.erga` in the current directory and its parents, so they work from anywhere inside the project, including `.erga/work/`. `-C <path>` runs as if started in `<path>`. `ERGA_DIR=<path to .erga>` selects a repository and disables discovery. when there is no repository, erga exits with code 3:

```text
erga: no erga repository found from /tmp/erga-guide
```

## settings: `erga config`

```text
usage: erga config {<key> [--json] | <key> <value> | --list [--json]}
```

settings live in `.erga/config.json`. M1 knows three keys: `user.name`, `user.email`, and `code.path`.

```sh
erga config user.name "Ada Lovelace"
erga config user.email ada@example.com
erga config --list
```

```text
user.email=ada@example.com
user.name=Ada Lovelace
```

when `user.name` or `user.email` is unset, erga uses your Git identity, then the operating system user, so `erga config user.name` prints a value even before you set one. an unset key with no fallback, such as `code.path`, exits with code 1. unknown keys are usage errors (exit code 2):

```text
erga: configuration key "code.path" is unset
erga: unknown configuration key "foo"
```

`code.path` is resolved relative to the directory that contains `.erga`.

## edit the task files

the task files are plain files that humans and agents edit directly ([spec/CORE.md](../spec/CORE.md#task-files)):

| file | purpose |
|---|---|
| `task.json` | task id, title, status, timestamps. required |
| `task.md` | objective, context, constraints, acceptance criteria. required |
| `plan.md` | steps and their progress |
| `decisions.md` | decisions, reasons, and rejected alternatives |
| `handoff.md` | the brief for whoever continues the task |
| `artifacts/` | small artifacts stored with the task |
| `artifacts.json` | references to artifacts that are not stored |

rules erga enforces at commit time:

- `task.json` and `artifacts.json` must match the schemas in [spec/schemas/](../spec/schemas/). unknown fields are rejected.
- `status` is one of `open`, `in_progress`, `blocked`, `done`, or `abandoned`.
- the task id never changes. a commit that changes it is rejected.
- in M1, erga does not update `updated_at` for you. edit it when you change the task.

## see what changed: `erga status`

```text
usage: erga status [-s | --short | --json]
```

```text
branch: main
task: t_01M92B9X53B58BGDFJABMGG2JK fix login timeout (in_progress)
code: fix/login-timeout at 524e0b5a2b14faf0242f79e44664a2d5a5522a14, uncommitted changes (not recoverable, available)
untracked: decisions.md
untracked: plan.md
```

the lines are the erga branch, the task, the [code reference](#code-references-recoverable-and-available) the next commit would record, and the changed task files. `--short` prints Git-style two-column codes (index, then work tree) and nothing else:

```text
A  task.json
?? task.md
```

## stage changes: `erga add`

```text
usage: erga add (-A | --all | <pathspec>...)
```

```sh
erga add plan.md decisions.md   # stage specific files
erga add -A                     # stage every change, including deletions
```

paths are relative to your current directory when it is inside the work tree (`.erga/work/`), and relative to the work tree root everywhere else. so from the project root, name task files as `plan.md`, not `.erga/work/plan.md`:

```text
erga: stage .erga/work/plan.md: not found: path did not match any files
```

## record a commit: `erga commit`

```text
usage: erga commit [-m <message>] [-a | --all] [--allow-empty] [--kind <manual|checkpoint>] [--agent <name>] [--session <id>]…
```

```sh
erga commit -m "describe the task"
```

```text
[88c95028f5739e043692063f59dbbb5b6239608c] describe the task
```

- `-a` first stages changes and deletions of files already tracked, like `git commit -a`. it does not add new files: a new `handoff.md` is left out of the commit and stays untracked. use `erga add <file>` or `erga add -A` for new files.
- `--kind checkpoint` marks an intermediate save. the default is `manual`. `handoff` commits come with `erga handoff` in M3.
- `--agent <name>` records which agent did the work. it is plain attribution: erga does not check it, and it needs no session.
- `--session <id>` links one captured session by its full erga id, and can be repeated. the commit also links sessions that capture left pending for the current task. see [sessions](#sessions).
- without `-m`, erga opens `$VISUAL` or `$EDITOR`. when standard input is not a terminal, `-m` is required (exit code 2).
- with nothing staged, commit fails with `erga: nothing to commit`. `--allow-empty` records a commit anyway, for example to record the current code reference.
- invalid task files fail with exit code 1 and nothing is recorded:

```text
erga: task.json in index: status: must be open, in_progress, blocked, done, or abandoned
```

## read history: `erga log` and `erga show`

```text
usage: erga log [-n <count>] [--oneline] [--json] [<revision>]
usage: erga show [--json] [<revision>]
```

```sh
erga log --oneline
```

```text
dd9a39f tests added, task done
8df65c1 hand off: tests remain
4a23f23 timeout from LOGIN_TIMEOUT, tests pending
88c9502 describe the task
```

`erga show` prints a commit's metadata, including its code reference, and its diff against its parent:

```sh
erga show 4a23f23
```

```text
commit 4a23f23ce5ae1c6fa41174468d7ef5f4b3383832
author: Ada Lovelace <ada@example.com>
date: 2026-12-05T06:37:45+01:00
kind: checkpoint
agent: claude-code
metadata version: 1
task: t_01M92B9X53B58BGDFJABMGG2JK
code: dirty=true, recoverable=false, available=true
  commit: 524e0b5a2b14faf0242f79e44664a2d5a5522a14
  branch: fix/login-timeout
  path: .
  root: 524e0b5a2b14faf0242f79e44664a2d5a5522a14

    timeout from LOGIN_TIMEOUT, tests pending

diff --git a/decisions.md b/decisions.md
...
```

revisions are full or abbreviated commit ids, `HEAD`, branch names, and `HEAD~<n>` (as in Git). when a commit links captured sessions, `log` and `show` list them. see [sessions](#sessions).

## compare: `erga diff`

```text
usage: erga diff [--stat] [--name-only] [--exit-code] [--staged | <rev> [<rev>]]
```

| command | compares |
|---|---|
| `erga diff` | index and work tree |
| `erga diff --staged` | `HEAD` and index |
| `erga diff <rev>` | `<rev>` and work tree |
| `erga diff <rev1> <rev2>` | two commits |

the output is a Git-style unified diff. when the task status changes, erga prints a summary line first:

```text
status: in_progress → done
diff --git a/plan.md b/plan.md
index 30a3c7d..094bf35 100644
--- a/plan.md
+++ b/plan.md
@@ -1,3 +1,3 @@
 - [x] read the timeout from `LOGIN_TIMEOUT`, default 30 seconds
-- [ ] add tests for the default and the override
-- [ ] run `go test ./...`
+- [x] add tests for the default and the override
+- [x] run `go test ./...`
...
```

the work tree side only includes files already in the index, so untracked files do not appear until you `erga add` them. `--exit-code` exits with 1 when there are differences, which is useful in scripts.

## code references: recoverable and available

each commit records the state of the code next to it: the Git commit (`HEAD`), the branch, and whether the code had uncommitted changes ([spec/CORE.md](../spec/CORE.md#code-reference)). erga reports two independent properties:

- **recoverable:** erga recorded enough to reconstruct the code. in M1 this means the code was clean (`dirty=false`). code snapshots for dirty states arrive in M3.
- **available:** the recorded Git commit, with its tree, exists in the local Git repository.

| situation | output |
|---|---|
| clean code, commit present | `(recoverable, available)` |
| uncommitted code changes | `uncommitted changes (not recoverable, available)` |
| Git repository without commits | `main at no commits yet (recoverable, not available)` |

the practical rule: **commit your code in Git before an erga commit you want someone else to continue from.** a dirty reference only tells the next agent that the code differed from the recorded commit. it does not say how.

`status`, `show`, and `log --json` use the same definitions.

## JSON output

`status`, `log`, `show`, and `config` accept `--json` and write one JSON document to standard output. fields may be added, but are not removed or redefined within a major version, so scripts and agents can rely on them.

`erga status --json`:

```json
{
  "branch": "main",
  "commit": "dd9a39ff20c5f023a400f982a23c1e3b4c80eb73",
  "task": {
    "id": "t_01M92B9X53B58BGDFJABMGG2JK",
    "title": "fix login timeout",
    "status": "done"
  },
  "changes": [],
  "git_available": true,
  "code": {
    "commit": "81124157c2e57779d784b94c8b2abc2ad6b1bf86",
    "branch": "fix/login-timeout",
    ...
  }
}
```

`erga log -n 1 --json` (an array, one object per commit):

```json
[
  {
    "id": "8df65c171d4b48ce64e4bff73dc9274798e168f3",
    "kind": "manual",
    "author": {
      "name": "Ada Lovelace",
      "email": "ada@example.com"
    },
    "date": "2026-12-05T06:37:53+01:00",
    "agents": [
      "claude-code"
    ],
    "message": "hand off: tests remain",
    "code": {
      "commit": "5ee8ed43510a83e475b2108334ed4d656ba1da57",
      "branch": "fix/login-timeout",
      "snapshot": null,
      "path": ".",
      "dirty": false,
      "recoverable": true,
      "available": true,
      "remotes": [],
      "roots": [
        "524e0b5a2b14faf0242f79e44664a2d5a5522a14"
      ]
    }
  }
]
```

`erga show --json` adds `tree`, `parents`, `committer`, `metadata_version`, `task_id`, `models`, `session_ids`, `handoff_to`, and the `diff` as a string. `log` and `show` also include `sessions`: each entry has an `id` and `available`, and `available` means the current local normalized contents. see [sessions](#sessions). `erga config <key> --json` prints `{"key": ..., "value": ...}`, and `erga config --list --json` prints an object of all set keys.

the field lists are in [spec/CLI.md](../spec/CLI.md).

## exit codes

| code | meaning |
|---|---|
| 0 | success |
| 1 | the command failed, for example invalid task files or a missing revision |
| 2 | usage error |
| 3 | no erga repository was found |

## end-to-end example: a person, an agent, and a second agent

Ada has a Go service in `shop`. she wants an agent to fix a login timeout, and another agent to finish the job later. this example is the M1 path: the versioned task files are the handoff. agent setup and capture are in the sections below. `erga handoff` arrives in M3.

**1. Ada describes the task.**

```sh
git switch -c fix/login-timeout
erga init --title "fix login timeout"
```

she writes `.erga/work/task.md`:

```markdown
## objective

login requests time out after 5 seconds on slow networks. raise the timeout and make it configurable.

## acceptance criteria

- the timeout is read from `LOGIN_TIMEOUT`, default 30 seconds.
- `go test ./...` passes.

## constraints

- do not change the public `auth` API.
```

sets `"status": "in_progress"` in `task.json`, and commits:

```sh
erga add -A
erga commit -m "describe the task"
```

**2. the first agent works and checkpoints.** it changes `auth.go`, writes `plan.md` and `decisions.md`, and saves its progress before the code is committed:

```sh
erga add plan.md decisions.md
erga commit --kind checkpoint --agent claude-code -m "timeout from LOGIN_TIMEOUT, tests pending"
```

the checkpoint records that the code was dirty: `dirty=true, recoverable=false`.

**3. the first agent hands off.** it commits the code in Git, so the reference becomes recoverable, then writes `handoff.md`:

```markdown
## state

`auth.go` reads `LOGIN_TIMEOUT` (default 30). committed on Git branch `fix/login-timeout`.

## next

- add tests for the default and the override (see `plan.md`).
- run `go test ./...`, then set the task status to `done`.
```

```sh
git commit -am "read login timeout from LOGIN_TIMEOUT"
erga add -A
erga commit --agent claude-code -m "hand off: tests remain"
```

```text
[8df65c171d4b48ce64e4bff73dc9274798e168f3] hand off: tests remain
```

**4. a second agent continues.** a different agent, with no shared conversation, starts from the repository alone:

```sh
erga status          # task, status, and the code it was left on
erga log --oneline   # how the work progressed
erga show            # the latest commit, its code reference, and what changed
cat .erga/work/task.md .erga/work/plan.md .erga/work/decisions.md .erga/work/handoff.md
```

`erga show` tells it which code to build on:

```text
commit 8df65c171d4b48ce64e4bff73dc9274798e168f3
author: Ada Lovelace <ada@example.com>
date: 2026-12-05T06:37:53+01:00
kind: manual
agent: claude-code
metadata version: 1
task: t_01M92B9X53B58BGDFJABMGG2JK
code: dirty=false, recoverable=true, available=true
  commit: 5ee8ed43510a83e475b2108334ed4d656ba1da57
  branch: fix/login-timeout
  path: .
  root: 524e0b5a2b14faf0242f79e44664a2d5a5522a14

    hand off: tests remain
...
```

it adds the tests, commits them in Git, ticks off `plan.md`, and sets the status to `done`. `erga diff` shows `status: in_progress → done`, and it records the result:

```sh
erga commit -a --agent codex -m "tests added, task done"
```

**5. Ada reviews.** `erga log` shows who did what, and each commit points to the exact code it describes:

```text
dd9a39f tests added, task done
8df65c1 hand off: tests remain
4a23f23 timeout from LOGIN_TIMEOUT, tests pending
88c9502 describe the task
```

## set up an agent: `erga agent setup`

```text
usage: erga agent setup <agent> [--scope <project|user>] [--protocol-only] [--remove] [--dry-run | --yes]
```

`erga agent setup <agent>` installs that agent's integration: the [work protocol](../spec/AGENT.md#work-protocol), and capture hooks where the adapter supports them ([spec/CLI.md](../spec/CLI.md#erga-agent-setup-agent)). it needs an erga repository. the project directory is the directory that contains `.erga`. running it again with the same erga version, agent, scope, and selection leaves every target byte-identical.

### what setup installs

`erga agent list` shows, for each adapter, which capabilities are `supported`, `unverified`, or `unsupported` for the installed release. `--json` adds a `capability_status` object with one member per capability. `unverified` means erga has no evidence for that release, not that the feature is broken.

without `--protocol-only`, setup installs the protocol section and, where the adapter has them, erga's hook entries. it requires `protocol` to be `supported` and the adapter's hook setup requirements, such as a verified release, to be met. otherwise it exits 1 before showing a proposal or writing anything, the protocol section included, and names the agent, the unmet requirement, and the capability status. it never falls back to installing the protocol alone.

`--protocol-only` is the explicit choice to install, or with `--remove` remove, only the protocol section. it requires only `protocol` to be `supported`. it leaves hook configuration byte-identical: it neither installs nor removes hooks, and hook entries already present, including erga's own from an earlier setup, can still run and capture sessions. without hook entries, sessions are captured with `erga capture`. removal runs no detection and needs no verified release.

### scopes

`--scope project` is the default. it writes files in the project directory. adapters prefer project-local, untracked configuration where the vendor supports it.

`--scope user` writes user-level configuration, and only when you pass it. an adapter with no user-level target rejects the scope and writes nothing. in M2, `generic`, `claude-code`, and `codex` all reject `--scope user`.

### the proposal and the approval prompt

before any write, setup shows the proposed change. standard output is a unified patch, one file section per target that changes, and empty when nothing changes. standard error has one line per target: its path, the action (`create`, `update`, `remove`, `delete`, or `unchanged`), the scope, and its Git state (`tracked`, `untracked`, `ignored`, `not in Git`, or `unknown` when `git` is not available). a tracked target is always labeled, because that change would be shared through the code repository. the change that is applied is the change that was shown.

| invocation | nothing to change | a change is pending |
|---|---|---|
| `--dry-run` | exit 0 | shows the proposal, writes nothing, exit 0 |
| `--yes` | exit 0 | shows the proposal and applies it, exit 0 |
| neither, and standard input is a terminal | exit 0, no prompt | shows the proposal and asks `apply the proposed changes? [y/N] ` on standard error. `y` or `yes`, in any case, applies it. any other answer, or end of input, writes nothing and exits 1 |
| neither, and standard input is not a terminal | exit 0 | shows the proposal, writes nothing, and exits 2. pending changes require `--yes` or `--dry-run` |

`--dry-run` and `--yes` together are a usage error (exit 2).

### files outside the repository

setup is the exception to the rule that a command changes only the erga repository ([ADR-0008](adr/0008-agent-setup-trust-boundary.md)). it writes only:

- the targets the adapter names for the selected scope. in an instruction file that is the marked protocol section. in hook configuration that is erga's hook entries.
- the exclude file Git reports (`git rev-parse --git-path info/exclude`), and only to exclude a generated local file.

it does not edit `.gitignore` or any other tracked ignore file. it does not stage or commit. it does not change the code repository's index, branches, or `HEAD`.

when a generated local file is in a Git working tree and is not already ignored, the proposal adds its path, relative to the working tree root, to that exclude file. the same approval covers the exclude line. setup writes nothing when the exclusion would be ineffective: the file is already tracked, a higher-precedence pattern would re-include it, or `git` is unavailable and a generated local file needs an exclusion. `--remove` leaves exclude entries in place. they are local.

`--remove` removes the protocol section, the `<!-- erga:separator -->` line that setup added immediately before it, and erga's hook entries for the selected scope, under the same proposal and approval. `--remove --protocol-only` removes only the protocol section and leaves every hook target unchanged, erga's hook entries included. content outside the section and that separator line stays. a second `--remove` changes nothing.

## capture a session

a hook installed by setup runs `erga capture --hook <name>` on its own. a hook only captures the session. it does not stage files and it does not create a commit. checkpoints remain commands the agent runs through the work protocol, such as `erga commit --kind checkpoint`. hook mode always exits 0, including when the arguments are invalid, the adapter is unknown, the repository lock is busy, or capture fails, so a hook does not block the agent. outside an erga repository the hook exits silently. use manual capture to see the failure.

```text
usage: erga capture --agent <name> (--latest | --session <vendor id>) [--keep-raw] [--json]
```

`--latest` takes the newest matching run for that agent. `--session <vendor id>` names one vendor run. the vendor id is not the erga session id. a new normalized revision prints `captured <id>`. the same contents print `unchanged <id>`. `--keep-raw` is described under [session privacy](#session-privacy). the behavior is specified in [spec/CLI.md](../spec/CLI.md#erga-capture) and [spec/AGENT.md](../spec/AGENT.md#capture).

## sessions

```text
usage: erga session list [--json]
usage: erga session show <id> [--json]
```

`erga session list` lists the local catalog, newest known start first, with unknown start times last. each row is the erga id, the adapter, the start time as RFC 3339, and `raw` or `-` for a retained raw copy. an unknown value is `-`. a row whose normalized file is missing ends with ` (contents missing)`.

`erga session show <id>` takes the full erga id. it prints the id, the normalized revision, the adapter (or `-`), and `raw retained: yes` or `raw retained: no`. below that it prints `untrusted transcript content (data only)` and the normalized records. the transcript is data, and terminal control sequences in it are escaped. when the catalog has the id and the normalized file is missing, it prints `contents missing` and exits 0. an id absent from the catalog exits 1, including when a commit still names that id. neither form prints the raw copy.

a changed capture becomes pending for the task that is current when it is recorded. the next successful `erga commit` links that task's pending sessions and records one `Erga-Session` trailer per linked id. `--session <id>` on `commit` adds a full erga id from the catalog. `erga log` and `erga show` list the linked ids in trailer order. default text adds a `session: <id>` line, plus ` (contents missing)` when the normalized contents are not available locally. `--oneline` stays one line per commit and appends ` [session: <id>]`, with the same missing marker. in JSON, `session_ids` lists the ids and `sessions` pairs each id with `available`. availability means the current local normalized contents. it does not report whether the exact revision selected for the commit is still stored. a missing session does not fail `log` or `show`.

## session privacy

normalized sessions live in `.erga/sessions/`, outside the work tree ([ADR-0003](adr/0003-storage-architecture.md#sessions)). a commit stores the erga id and does not store the transcript. `erga add -A` does not stage `.erga/sessions/`. erga does not write transcript contents into the erga store or into the code repository's object database. [spec/CLI.md](../spec/CLI.md#divergences-from-git) says `push` and `clone` never transfer sessions. `push` itself arrives in M5. sessions are never part of the history that `push` will transfer ([tested](../tests/m2_workflow_test.go)).

transcripts are stored unencrypted. a person or a program that can read the user's files can read them, including other processes of the same user, backups, file synchronization, and disk images. M2 does not redact a transcript at capture. on Unix, session directories are mode `0700` and session files are mode `0600` ([spec/CORE.md](../spec/CORE.md#session)). this is the local plaintext risk recorded in the [threat model](THREAT_MODEL.md#transcript-storage).

the stored default is the normalized session. `erga capture --keep-raw` on one manual invocation also keeps a byte-exact copy of the selected vendor snapshot, and still writes the normalized session. hooks store the normalized form only. the vendor's own transcript is left unchanged. without the raw copy, erga cannot normalize that session again from its own files. another capture from the vendor store can.

the Git exclude that `init` adds for `.erga/` is a convenience ([ADR-0004](adr/0004-relationship-to-source-code.md)). a path under `.erga/` that Git already tracks, or `git add -f`, can still commit session files into the code repository.

## remove a local session: `erga session rm`

```text
usage: erga session rm <id> [--json]
```

`erga session rm <id>` deletes that session's erga-owned local data and leaves commit history unchanged ([spec/CLI.md](../spec/CLI.md#erga-session-rm-id---json)). under the repository lock it removes `.erga/sessions/<id>/`, including every normalized revision and any retained raw copy, the catalog record for that id, and every pending link for that id on every task. success prints `removed <id>`. `--json` writes `id` and `"removed": true`. a full id that is not in the catalog exits 1. the command does not prompt.

`Erga-Session` trailers that name the id stay. `log` and `show` still list it and mark the contents missing. the vendor transcript stays in the vendor's store. backups, file system snapshots, synchronized copies, and any copy outside the removed directory stay as well. deletion removes those directory entries. it is not secure erasure. a later capture of the same vendor run, including a hook for a session that is still active at the vendor, creates a new erga id. the old trailers keep the removed id. M2 has no automatic retention. a session stays until this command removes it.

on Windows, `session rm` can report an I/O error while `session show` holds
the revision open. wait for `session show` to finish or stop it, then retry
`session rm`. the catalog still lists the session until removal succeeds.

## launch

launch arrives in M3. in M2 every adapter's launch operation returns unsupported and omits the `launch` capability ([spec/AGENT.md](../spec/AGENT.md#adapter-contract)). erga has no command that starts Claude Code or Codex.

## adapter notes

the per-agent targets and capture rules are in [spec/adapters/claude-code.md](../spec/adapters/claude-code.md), [spec/adapters/codex.md](../spec/adapters/codex.md), and [spec/adapters/generic.md](../spec/adapters/generic.md).

### Claude Code

`erga agent setup claude-code` supports project scope only. it writes the work protocol into `CLAUDE.local.md`. Git's exclude file gains `CLAUDE.local.md` only when setup creates that file. an existing `CLAUDE.local.md` is edited in place and is not added to the exclude file. a full setup also writes a `SessionEnd` hook into `.claude/settings.local.json`, which stays marked for exclusion. setup does not write `CLAUDE.md` or `.claude/settings.json`. both the protocol target and the hook are verified only for release 2.1.332, so on any other release setup fails before any write, with or without `--protocol-only`. on 2.1.332, `--protocol-only` leaves `.claude/settings.local.json` unchanged. removal does not require that release.

automatic capture for Claude Code runs at `SessionEnd` only. `Stop` is disabled in this version. Claude Code treats exit code 2 from `Stop` as a request to continue the conversation, and the installed command resolves `erga` through `PATH`, so a different binary can exit 2 before hook mode starts.

which transcript belongs to the project is provisional ([#110](https://github.com/erga-sh/erga/issues/110)). capture accepts a primary transcript in the expected project directory when the first structured `cwd` equals the erga project root, every later `cwd` stays inside that tree, and the transcript has no relocation record. a run started through a symlink alias of the project is never captured. if a newer run in that directory did not start exactly at the project root, for example a run of another project whose directory maps to the same Claude Code key, `--latest` fails instead of capturing an older run; capture the run you want with `--session`. the same issue tracks the provisional use of the integrity-pinned npm package as writer evidence for release 2.1.332. those checks do not authenticate a byte-identical copy placed in the expected directory.

### Codex

`erga agent setup codex` supports project scope only. it writes the work protocol into `AGENTS.md`, or into `AGENTS.override.md` when that file is nonempty and `AGENTS.md` has no protocol section. when installing, if `AGENTS.md` already has the protocol and `AGENTS.override.md` is nonempty, setup reports that the override shadows the protocol and writes nothing. `--remove` still removes the protocol from `AGENTS.md` in that state. if both files already contain a protocol section, setup writes nothing. a full setup also writes `Stop` and `SessionEnd` hooks into `.codex/hooks.json`, and requires release 0.174.0, the release verified for hooks. the instruction target is release-independent, so `--protocol-only` works on any installed release and leaves `.codex/hooks.json` unchanged. Git's exclude file gains `.codex/hooks.json` only when setup creates that file. an existing `.codex/hooks.json` is updated and is not added to the exclude file.

on a linked commit, Codex attribution is `Erga-Agent: codex` with no version when the latest writer is not established ([#108](https://github.com/erga-sh/erga/issues/108)). a resumed rollout appends records that carry no per-record writer version, so a revision that contains those records contributes `codex`. a metadata-only prefix whose validated writer value is `0.174.0` can contribute `codex/0.174.0`. capture does not take the version from the installed `codex` binary.

a Codex hook looks for a duplicate rollout id only in the selected active date directory and the flat archive, `archived_sessions` ([#114](https://github.com/erga-sh/erga/issues/114)). a duplicate in another active date directory is outside that check. manual capture still searches the whole store.

### generic

`erga agent setup generic` writes the work protocol into `AGENTS.md` and installs no hooks. it does not capture sessions. `AGENTS.md` is often a tracked file. a tracked target is changed only after the approval above, and the proposal labels it tracked. setup does not add `AGENTS.md` to the Git exclude file.

## what comes next

M1 is one task in a local repository. M2 on `main` is the agent setup, capture, and local sessions above. code snapshots are specified and prototyped, and are not recorded on commits yet. launch, `handoff`, and portable capsules are M3. later milestones cover multiple tasks, branches, and recovery (M4), and remotes (M5). see the [roadmap](ROADMAP.md).
