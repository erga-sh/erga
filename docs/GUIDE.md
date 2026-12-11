# user guide

this guide walks through erga as it works on `main` today (M1: core version control). every example was run against a freshly built `bin/erga`, and the output is pasted as printed. ids, hashes, and dates will differ on your machine.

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
- erga reads Git through the `git` executable. without `--code` (not available in M1), it never changes your code, Git index, branches, or `HEAD`.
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
usage: erga commit [-m <message>] [-a | --all] [--allow-empty] [--kind <manual|checkpoint>] [--agent <name>]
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

revisions are full or abbreviated commit ids, `HEAD`, branch names, and `HEAD~<n>` (as in Git).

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

`erga show --json` adds `tree`, `parents`, `committer`, `metadata_version`, `task_id`, `models`, `session_ids`, `handoff_to`, and the `diff` as a string. `models` and `session_ids` stay empty until M2. `erga config <key> --json` prints `{"key": ..., "value": ...}`, and `erga config --list --json` prints an object of all set keys.

the field lists are in [spec/CLI.md](../spec/CLI.md).

## exit codes

| code | meaning |
|---|---|
| 0 | success |
| 1 | the command failed, for example invalid task files or a missing revision |
| 2 | usage error |
| 3 | no erga repository was found |

## end-to-end example: a person, an agent, and a second agent

Ada has a Go service in `shop`. she wants an agent to fix a login timeout, and another agent to finish the job later. dedicated agent integration and `erga handoff` arrive later (M2 and M3). in M1, the versioned task files are the handoff.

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

## remove a local session: `erga session rm`

run `erga session rm <id>` to remove that session's local normalized contents,
any retained raw copy, and its pending links on every task. use `--json` for
a result with `id` and `removed`. an id that is already absent exits 1.

existing commit trailers still refer to the old id. the vendor transcript stays
in place, so a later capture of the same vendor run creates a new erga id.
deletion removes local files. backups, snapshots, and copies elsewhere may still
hold the bytes. see the [removal specification](../spec/CLI.md#erga-session-rm-id---json).

## what comes next

M1 covers a single task in a local repository. agent adapters and sessions are part of M2. later milestones cover `handoff` and portable capsules (M3), multiple tasks, branches, and recovery (M4), and remotes (M5). see the [roadmap](ROADMAP.md).
