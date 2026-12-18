# roadmap

status: draft.

each milestone ends in something a user can run. each one is split into GitHub issues before work starts. see [issue guidelines](#issue-guidelines).

## overview

```mermaid
flowchart LR
    M0[M0 foundation] --> M1[M1 core version control]
    M1 --> M2[M2 agent integration]
    M2 --> M3[M3 portable work]
    M1 --> M4[M4 branching and recovery]
    M3 --> M5[M5 remote collaboration]
    M4 --> M5
    M4 --> M6[M6 advanced version control]
    M5 --> M7[M7 erga registry]
```

most of M4 depends only on M1, so it can run in parallel with M2 and M3 when there is capacity. only `--code` recovery from snapshots waits for M2's snapshot design.

## M0: project foundation

status: done ([#2](https://github.com/erga-sh/erga/pull/2)).

**goal:** every agent that works on erga has the same understanding of what to build and how.

scope: vision, core specifications, architecture, roadmap, initial ADRs, threat model draft, development guidelines, Go module, CI.

acceptance criteria:

- [x] VISION, CORE, CLI, CAPSULE, AGENT, ARCHITECTURE, ROADMAP, and THREAT_MODEL documents exist and do not contradict each other.
- [x] ADR-0003 (storage), ADR-0004 (relationship to source code), and ADR-0005 (work tree) are accepted or replaced.
- [x] `go build ./...`, `go test ./...`, and lint pass in CI on every pull request.
- [x] `erga version` and `erga help` work.

## M1: core version control

status: done ([#53](https://github.com/erga-sh/erga/pull/53), [#61](https://github.com/erga-sh/erga/pull/61)).

**goal:** a single person can version task state locally, with Git-like commands.

scope: the storage prototype, `init`, `status`, `add`, `commit`, `log`, `show`, `diff`, `config`, the repository lock, the storage backend from ADR-0003, and JSON schemas for `task.json` and `artifacts.json`.

depends on: ADR-0003, ADR-0004, ADR-0005 accepted. the first issue is the storage prototype defined in ADR-0003; no other storage-dependent code is merged before it passes.

acceptance criteria:

- [x] the storage prototype passes, including interoperability with the `git` executable ([#3](https://github.com/erga-sh/erga/issues/3), [#4](https://github.com/erga-sh/erga/pull/4)).
- [x] every M1 command behaves as specified in [spec/CLI.md](../spec/CLI.md), with end-to-end tests in `tests/`. [#52](https://github.com/erga-sh/erga/pull/52) resolved #50 and #51. [#53](https://github.com/erga-sh/erga/pull/53) covers the history warning and clarifies the `diff` output contract.
- [x] commits record the complete code reference, including identity hints and location, when the repository is inside a Git working tree. `status`, `log`, and `show` report whether it is recoverable and available in JSON (`TestCommitCodeReference`, `TestM1Workflow`, and `TestCodeReferenceAgreement`; [#52](https://github.com/erga-sh/erga/pull/52)).
- [x] every fixture in `spec/schemas/examples/` gets the same verdict from the JSON Schema and from the Go validator (`TestSchemaFixtures` in `internal/task/schema_test.go`).
- [x] when `git` is not installed, commands still work without code features and say so (`TestInitWithoutGit`, `TestStatusWithoutGit`, `TestCommitCodeReference`, `TestHistoryWithoutGit`, and `TestDiffPatchReconstructsTarget`).
- [x] an end-to-end test runs the whole local workflow with the real binary: `init`, edit task files, `status`, `add`, `commit`, `log`, `show`, `diff`. `TestM1Workflow` in `tests/workflow_test.go` landed in [#49](https://github.com/erga-sh/erga/pull/49) and ran in the hosted full test suite on macOS, Linux, and Windows.
- [x] erga's own development is tracked with erga, and a second agent continues a task from the versioned task files alone, without the first agent's conversation. issue #18 tracked itself in `.erga/` and a second agent continued it from `.erga/work/` alone; the report is in the pull request that closes [#18](https://github.com/erga-sh/erga/issues/18).
- [x] `--json` output is available for `status`, `log`, `show`, and `version` (`TestStatusFresh` in `tests/status_test.go`, `TestHistoryLogAndShow` in `tests/history_test.go`, `TestVersionJSON` in `tests/cli_test.go`, `TestM1Workflow` in `tests/workflow_test.go`).
- [x] two concurrent `erga commit` processes never corrupt the repository; one of them fails with a clear message (`TestCommitLockContention` in `tests/commit_test.go`). [#61](https://github.com/erga-sh/erga/pull/61) fixes the Windows delete-pending lock for #57.
- [x] works on macOS, Linux, and Windows in CI. the [hosted full run](https://github.com/erga-sh/erga/actions/runs/47437904058) passed the uncached end-to-end suite on all three platforms at `09625f7`. the [M1 milestone full run](https://github.com/erga-sh/erga/actions/runs/47492949132) on main `520e7fa` passed Linux, macOS, Windows, and lint.

demo: from an existing project directory, run the built `erga` binary. edit the task files under `.erga/work/` and record two versions.

```sh
erga init --title "review the project"
# edit .erga/work/task.md and create .erga/work/plan.md
erga status
erga add -A
erga commit -m "record the task and plan"
# update .erga/work/plan.md
erga diff
erga add plan.md
erga commit -m "update the plan"
erga log --oneline
erga show HEAD
erga diff HEAD~1 HEAD
```

issue order. issues that change the same interface are not independent: #5, #7, #11, and #12 all touch `internal/storage`, and the command issues share `internal/cli`. agents work in separate Git worktrees and rebase in this order:

| step | issues | merges after |
|---|---|---|
| 1 | [#5](https://github.com/erga-sh/erga/issues/5) storage lock, with [#6](https://github.com/erga-sh/erga/issues/6) task, [#8](https://github.com/erga-sh/erga/issues/8) test harness ADR, [#9](https://github.com/erga-sh/erga/issues/9) CLI foundation in parallel | — |
| 2 | [#7](https://github.com/erga-sh/erga/issues/7) code references, [#11](https://github.com/erga-sh/erga/issues/11) revisions, [#12](https://github.com/erga-sh/erga/issues/12) contents and diffs | #5 |
| 3 | [#10](https://github.com/erga-sh/erga/issues/10) repository | #5, #6, #7, #9 |
| 4 | [#13](https://github.com/erga-sh/erga/issues/13) `init` and `config`, then [#15](https://github.com/erga-sh/erga/issues/15) `add` and `commit` | #13 after #8, #9, #10. #15 after #13, #12 |
| 5 | [#14](https://github.com/erga-sh/erga/issues/14) `status`, [#16](https://github.com/erga-sh/erga/issues/16) `log` and `show`, [#17](https://github.com/erga-sh/erga/issues/17) `diff` | #15, #11, #12 |
| 6 | [#18](https://github.com/erga-sh/erga/issues/18) end-to-end workflow test and dogfooding | all of the above |

## M2: agent integration

**goal:** work done by Claude Code and Codex is captured automatically and linked to task history.

scope: adapter contract, `generic`, `claude-code`, and `codex` adapters, the work protocol, `agent list`, `agent setup`, `capture`, `session list`, `session show`, `session rm`, and the design and prototype of code snapshots (ADR-0004).

depends on: M1, and [THREAT_MODEL.md](THREAT_MODEL.md) reviewed, because this milestone starts storing transcripts.

acceptance criteria:

- [x] `spec/adapters/claude-code.md` and `spec/adapters/codex.md` are written and cite the vendor documentation they were verified against ([#96](https://github.com/erga-sh/erga/pull/96), [#95](https://github.com/erga-sh/erga/pull/95)).
- [x] `erga agent setup <agent>` installs the work protocol and, where supported, hooks; running it twice changes nothing ([#104](https://github.com/erga-sh/erga/pull/104), [#112](https://github.com/erga-sh/erga/pull/112), [#113](https://github.com/erga-sh/erga/pull/113)).
- [x] sessions from both agents are normalized locally and linked to commits. raw transcripts are kept only with explicit opt-in, preserve the original bytes, and never replace the vendor original ([#99](https://github.com/erga-sh/erga/pull/99), [#101](https://github.com/erga-sh/erga/pull/101), [#103](https://github.com/erga-sh/erga/pull/103), [#109](https://github.com/erga-sh/erga/pull/109), [#111](https://github.com/erga-sh/erga/pull/111)).
- [x] `session rm` removes local capture data without changing commit history ([#107](https://github.com/erga-sh/erga/pull/107)). `push` does not transfer sessions (`checkM2SessionsNeverInPushableHistory` in `tests/m2_workflow_test.go`, [#118](https://github.com/erga-sh/erga/pull/118); erga push itself arrives in M5).
- [x] the adapters support the work protocol and capture. launch is deferred to M3 ([#93](https://github.com/erga-sh/erga/pull/93), [#105](https://github.com/erga-sh/erga/pull/105), [#111](https://github.com/erga-sh/erga/pull/111), [#109](https://github.com/erga-sh/erga/pull/109), [#113](https://github.com/erga-sh/erga/pull/113), [#112](https://github.com/erga-sh/erga/pull/112)).
- [x] each adapter passes the conformance suite using sanitized fixtures ([#100](https://github.com/erga-sh/erga/pull/100), [#109](https://github.com/erga-sh/erga/pull/109), [#111](https://github.com/erga-sh/erga/pull/111)).
- [x] `spec/CODE.md` specifies code snapshots, and a prototype answers the questions listed in ADR-0004 ([#94](https://github.com/erga-sh/erga/pull/94), [#91](https://github.com/erga-sh/erga/pull/91)).

demo: the user runs `erga agent setup claude-code` and works on a task in Claude Code. hooks capture the session. Claude Code runs the work protocol commands and creates checkpoints. the user runs `erga log` to see checkpoints with linked sessions and can run `erga capture` manually when hook capture is unavailable.

## M3: portable work

**goal:** a task started with one agent is continued by another. this is the first meaningful product demo.

scope: `handoff`, `capsule export`, `capsule import`, `capsule inspect`, redaction, code snapshots on checkpoint and handoff commits, the `antigravity` adapter (protocol-only is sufficient, [#157](https://github.com/erga-sh/erga/issues/157)), and a documented local-model workflow through the generic adapter ([#158](https://github.com/erga-sh/erga/issues/158)).

depends on: M2.

acceptance criteria:

- [ ] a capsule exported by erga can be extracted with `tar` and understood from `HANDOFF.md` alone.
- [ ] import verifies digests and rejects every case listed in [spec/CAPSULE.md](../spec/CAPSULE.md#safety-on-import), with tests.
- [ ] export never includes sessions unless asked, and always reports redaction findings. session export includes normalized sessions only, after a preview, secret scanning, and redaction, and never exports raw vendor transcripts ([#86 B2](https://github.com/erga-sh/erga/issues/86#issuecomment-7437147078)).
- [ ] `erga handoff --to <agent> --launch` starts Claude Code or Codex on the brief.
- [ ] a handoff taken while the code had uncommitted changes records a code snapshot, and the receiving agent on the same machine continues from exactly that code.

demo: start a task in Claude Code, hand it off with uncommitted code, and finish it in Codex on the same machine; then export a capsule and finish it with a local model through the generic adapter.

## M4: branching and recovery

**goal:** try alternative approaches and return to an earlier state safely.

scope: `task new`, `task list`, `branch`, `switch`, `checkout`, `restore`, `reset`, `revert`, `reflog`, `tag`, and `--code` recovery from commits and code snapshots.

acceptance criteria:

- [ ] recovery semantics are specified in `spec/RECOVERY.md` before implementation, including what is and is not restored.
- [ ] every command that moves a ref writes a reflog entry, and `reflog` can recover a commit lost by `reset`.
- [ ] `--code` refuses by default to run when the code repository has any uncommitted changes, and leaves both repositories consistent when it fails halfway.
- [ ] `--code` verifies the code repository's identity before changing it; a repository that only matches by path is refused.
- [ ] `branch` keeps the task id; only `task new` creates one, as a parentless branch.
- [ ] `task new` and `switch` refuse to discard uncommitted work.

depends on: M1, and M2's code snapshot design for `--code` from snapshots.

demo: run the same task on two branches, one agent after the other, discard the worse branch, and recover it again from the reflog.

## M5: remote collaboration

**goal:** continue a task on another computer.

scope: `remote`, `clone`, `fetch`, `pull`, `push`, and a remote protocol based on the storage decision.

depends on: M3, M4.

acceptance criteria:

- [ ] remote semantics are specified in `spec/REMOTE.md` before implementation.
- [ ] a task pushed from one machine is cloned and continued on another, with history.
- [ ] `push` never transfers sessions. it scans every blob it sends and refuses to send a secret found anywhere in history.
- [ ] code snapshots can be moved to another machine by an explicit command, and a code reference resolves the code repository by identity, not by path.
- [ ] verified end to end with a remote hosted on a cloud machine (for example AWS) and with a private Git hosting provider, if ADR-0003 makes that possible.

## M6: advanced version control

**goal:** combine and compare lines of work.

scope: `merge`, `cherry-pick`, task-aware conflict resolution, `compare`.

depends on: M4.

acceptance criteria:

- [ ] merging or cherry-picking between different tasks is rejected by default.
- [ ] merge semantics for each task file are specified before implementation. for example, `decisions.md` combines both sides, and conflicting `task.json` status values require a choice.
- [ ] `compare` reports, for two branches of the same task: status, steps completed, decisions, agents and models used, and token usage where captured.

## M7: erga registry

**goal:** share, discover, and reuse work across teams and organizations.

scope: to be specified. likely: private organization repositories, search, permissions, and reusable task templates. this is the first milestone that may require hosted infrastructure, and it lives in a separate repository if it does.

depends on: M5.

## later

- **work trees:** several work trees over one store, each with its own `HEAD` and index, so that agents can work on several tasks or branches in parallel. M1 to M4 must not prevent this (ADR-0005).

## issue guidelines

- one issue should be completable by one agent in one session, without waiting for another open issue.
- each issue links the specification section it implements and states acceptance criteria that a test can check.
- issues that would decide an open question are design issues: their output is a proposed ADR or a specification change, not code.
- label every issue with its milestone (`M1`, `M2`, …) and its area (`cli`, `storage`, `task`, `agent`, `capsule`, `recovery`, `transport`, `docs`).
