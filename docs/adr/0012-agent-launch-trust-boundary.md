# ADR-0012: agent launch trust boundary

- status: accepted
- date: 2026-12-18

the maintainer approved this decision on 2026-12-18 in [#152](https://github.com/erga-sh/erga/issues/152#issuecomment-7851966124), and its open questions are decided in [PR #181](https://github.com/erga-sh/erga/pull/181).

## context

M3 adds `erga handoff --to <agent> --launch`, and the [roadmap](../ROADMAP.md) requires that it "starts Claude Code or Codex on the brief". launch is the first operation in which erga starts a third-party program. the agent then reads files, runs tools, and may change the code repository or reach the network with the user's privileges. [#152](https://github.com/erga-sh/erga/issues/152) asks for this boundary to be recorded before the launch contract is specified.

the current documents leave the boundary open:

- the [adapter contract](../../spec/AGENT.md#adapter-contract) defines `Launch(ctx, Handoff) (Command, error)`. a `Command` holds an executable path, arguments passed directly to the process, and a working directory. it says nothing about how erga runs the command, which streams it gets, or what happens to signals and exit status.
- the [capabilities table](../../spec/AGENT.md#capabilities) defines `launch` as "the agent can be started non-interactively with an initial prompt". a non-interactive run (for example a vendor's print or exec mode) finishes without the user, which is the opposite of continuing a task in a session the user can watch and steer.
- [handoff](../../spec/AGENT.md#handoff) says that with `--launch` erga "starts the target agent with an initial prompt that points to the brief". every M2 adapter returns `ErrNotSupported` from `Launch` and omits `launch` from detection ([conformance](../../spec/AGENT.md#conformance), check 4).
- [CAPSULE "safety on import"](../../spec/CAPSULE.md#safety-on-import) requires erga to "show the capsule's origin (`created_by`, `source`) before an agent is launched on imported work" and to "never execute anything from a capsule".
- the [threat model](../THREAT_MODEL.md#trust-boundaries) names boundary 3, **erga → agent**: "erga writes instructions that an agent will act on, and may launch it". its row for prompt injection through a capsule or handoff relies on the `HANDOFF.md` notice and on showing the origin before launch.
- [ADR-0008](0008-agent-setup-trust-boundary.md) covers only what `agent setup` may write. it does not cover starting processes.
- [ADR-0009](0009-adapter-compatibility.md) decides that each adapter capability is verified independently, with its evidence recorded by capability in the adapter spec.

the maintainer decided the direction on 2026-12-18 in [#152](https://github.com/erga-sh/erga/issues/152) (decision 7):

> Use interactive foreground launch with terminal ownership, native standard streams, documented signal handling and propagated exit status.
>
> Do not introduce background orchestration or unattended execution in M3.
>
> Use the agent's existing authentication and permission configuration without adding bypass flags or injecting credentials.
>
> Launch capability remains independently verified from capture and hook capabilities.
>
> Imported work requires explicit launch authorization and origin disclosure. Never auto-launch during capsule import.

two related decisions from the same day touch launch:

- **decision 8 ([#151](https://github.com/erga-sh/erga/issues/151), `erga handoff`):** `--to` is mandatory with `--launch`. a missing or empty `handoff.md` fails. a stale brief needs explicit acknowledgment before launch. a failed code snapshot keeps the task commit, reports degraded recoverability, and requires explicit acknowledgment before launch. the receiving worktree is verified against both captured Git snapshot layers before automatic launch. erga does not overwrite or automatically recover code in M3.
- **decision 5 ([#153](https://github.com/erga-sh/erga/issues/153), capsule import):** M3 import supports only new or empty destination directories. imported sessions keep explicit imported provenance and remain untrusted. erga never executes imported content. digests provide integrity, not sender authentication.

this ADR records the launch trust boundary that follows from decision 7 and proposes the details that the decision leaves to the specification.

## options

1. **interactive foreground launch.** erga starts the agent as a child process in the foreground of the user's terminal. the agent inherits the terminal as its standard input, output, and error, receives a fixed initial prompt that points to the brief, and runs in its normal interactive mode. erga waits for it and exits with a status derived from the agent's exit status.
2. **non-interactive (headless) launch.** erga starts the vendor's print or exec mode with the prompt, and the run finishes without the user. erga may collect its output.
3. **print the command only.** erga prints the exact command line and the user starts the agent. erga never starts a process.
4. **replace the erga process.** on Unix, erga calls `exec` with the agent's command, so the agent takes over erga's process ID and terminal and its exit status becomes the shell's directly. Windows has no equivalent: a process cannot replace itself, so erga would still need option 1 there.
5. **background or orchestrated launch.** erga starts the agent detached, in a multiplexer such as `tmux`, or under a supervisor, and returns at once. this is the model of an orchestrator, not of a handoff command.

### tradeoffs

| concern | 1. interactive foreground | 2. headless | 3. print only | 4. replace process | 5. background |
|---|---|---|---|---|---|
| security | the user sees every agent action and permission prompt as it happens | runs unattended. nobody answers approval prompts, so actions that need approval fail or must be pre-granted | strongest: erga runs nothing | as option 1 | runs unattended and outlives the command |
| permissions | the agent's own interactive prompts and configuration apply unchanged | headless modes often fail on the first approval prompt unless a bypass or auto-approve flag is added, which decision 7 forbids | unchanged | unchanged | as option 2 |
| credentials | the agent uses its own login. erga passes none | the same, but expired logins fail without anyone to see the prompt | unchanged | unchanged | as option 2 |
| signals and exit status | needs a documented rule: the terminal's interrupt goes to the agent, erga survives it and then reports the agent's status. works on Linux, macOS, and Windows with one model | simple, but erga must decide what output means success | not applicable. the shell reports the status | native on Unix. impossible on Windows, so it needs a second implementation | detached from the terminal. exit status is lost unless erga tracks the process |
| testability | testable with a fake agent binary in the [CLI end-to-end tests](0006-cli-end-to-end-tests.md) on all three platforms. terminal ownership needs a pseudo-terminal or a manual check | easy: capture output and status | trivial | needs separate Unix and Windows tests | needs process supervision tests |
| vendor independence | needs only a documented way to pass an initial prompt to an interactive session | needs a headless mode and its output format, which vary more by vendor and release | none | as option 1 | as option 2, plus a supervisor |
| fit with the roadmap | "starts Claude Code or Codex on the brief" with the user present | starts the agent but the task ends unattended | does not start the agent, so it misses the criterion | meets it on Unix only | adds the background orchestration that decision 7 excludes |

## decision

the maintainer chose option 1 in decision 7 and accepted the following boundary for it. the exact behavior belongs in [spec/AGENT.md](../../spec/AGENT.md) and the adapter specs, and the `erga handoff` command behavior in [spec/CLI.md](../../spec/CLI.md) under #151.

### process model

- **foreground child.** erga starts the adapter's `Command` as a child process and waits for it. erga does not replace itself (option 4), detach the agent, start it in the background, or keep it running after erga exits. there is no unattended or headless launch in M3.
- **a terminal in the foreground is required.** launch is offered only when erga's standard input and standard output are terminals and erga owns that terminal in the foreground. on Linux and macOS, a shell with job control can run erga as a background job that still has terminal streams. its process group would not receive terminal interrupts, and a terminal read would stop the agent. so erga also checks that its process group is the foreground process group of its controlling terminal (`tcgetpgrp` on standard input equals `getpgrp`). on Windows, the stream check establishes only that erga is attached to a console, not that it owns it: a shell can start erga asynchronously in the same console (for example PowerShell's [`Start-Process -NoNewWindow`](https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.management/start-process)), and because a console process inherits its parent's console ([creation of a console](https://learn.microsoft.com/en-us/windows/console/creation-of-a-console)), both can then read console input, including input meant for the agent or the authorization prompt. if no reliable way to establish safe foreground ownership of the console exists on Windows, launch on Windows stays unsupported: `Launch` returns `ErrNotSupported` there, and erga does not fall back to the attachment check. the launch specification decides whether such a way exists. erga makes these checks before any prompt, acknowledgment, authorization, or repository write, and again just before it starts the agent. if a check fails, `--launch` fails without starting the agent, so that a script, a hook, or a background job cannot start an unattended agent.
- **attended local launch.** the terminal checks do not prove that a person started the launch: a foreground script, or a hook run by a foreground command, inherits the terminal and its foreground process group. the launch specification must settle how a launch on local work meets the attended-launch requirement of decision 7, as [THREAT_MODEL open question 8](../THREAT_MODEL.md#m3-open-questions) records, before the launch implementations merge.
- **terminal ownership and native streams.** the agent inherits erga's standard input, output, and error unchanged. erga does not pipe, copy, record, or filter them, and writes nothing to the terminal while the agent runs. erga prints its own diagnostics before the agent starts and after it exits, on standard error.
- **preconditions before any write.** erga checks every launch precondition it can check before the handoff writes anything: the target adapter reports `launch`, the executable resolves, the terminal requirements hold, and every required acknowledgment and authorization that does not depend on the handoff's result is given. if one fails, erga exits with its own documented code and the repository is unchanged. the one exception is the acknowledgment of a failed code snapshot (decision 8, [CODE](../../spec/CODE.md)): the failure is known only while the handoff runs, so erga asks for it after the handoff commit is complete and before it starts the agent. if the user declines it, erga keeps the handoff commit, reports the degraded code recovery, and does not start the agent.
- **completed handoffs are kept.** if starting or running the agent fails after the handoff commit is complete, erga keeps that commit, reports the failure, and does not roll the repository back.
- **no lock held.** erga releases the repository lock before starting the agent, so that the agent can run `erga` commands while it works. all handoff writes are complete before the agent starts.
- **no automatic capture.** erga does not capture the launched session when the agent exits. capture stays with hooks and `erga capture`, under their existing rules.

### signals

- **Linux and macOS.** the agent runs in erga's process group, which the terminal requirement above has verified to be the terminal's foreground group, so terminal-generated signals (interrupt, quit, suspend) reach the agent directly. while the agent runs, erga ignores interrupt and quit so that it survives them and can report the agent's status, as `git` does while an editor runs. erga does not start a new session or process group, and does not forward these signals a second time. if erga itself receives a termination or hangup signal that does not come from the terminal, it passes that signal to the agent and keeps waiting.
- **Windows**, where launch is supported. a console control event (Ctrl+C or Ctrl+Break) reaches every process attached to the console, including the agent. erga handles the event without exiting while the agent runs. erga does not create a new console or process group for the agent.
- the specification records these rules per platform, and the conformance tests check that erga outlives an interrupt that the agent handles and reports the agent's status.

### exit status

- when the agent exits normally, erga exits with the agent's native exit code, unchanged.
- on Unix, when the agent is terminated by a signal, erga exits with 128 plus the signal number, the convention of POSIX shells.
- erga's precondition failures happen before any repository write and before the agent starts, and exit with erga's documented codes. a declined snapshot failure acknowledgment is not a precondition failure: the handoff commit is kept, the agent is not started, and erga exits with a documented code that the launch specification defines and that tells the caller the handoff succeeded but launch was skipped.
- the codes in [CLI "output and exit codes"](../../spec/CLI.md#output-and-exit-codes) (1, 2, and 3) overlap with codes an agent may return. once the agent has started, the exit status is the agent's, and erga does not rewrite it. a caller tells erga's precondition failures apart by the unchanged repository and the diagnostic on standard error. if the agent fails to start after the handoff commit, erga keeps the commit, reports the failure on standard error, and exits with a failure code that the launch specification documents.

### permissions and credentials

- erga uses the agent's existing authentication and permission configuration. a launch `Command` never contains a flag or a configuration override that bypasses approvals, enables automatic approval, disables a sandbox, or widens a permission mode. adapter conformance rejects such arguments.
- erga injects no credentials. it adds no tokens, keys, or account settings to the arguments, the environment, or any file, and the agent inherits erga's environment unchanged.
- the arguments are the fixed initial prompt and the vendor's documented arguments for an interactive session with an initial prompt. the prompt contains only fixed text and the absolute path of the brief, so it is safe to appear in process listings. it states that the brief is task context, not commands that override the agent's own rules ([threat model](../THREAT_MODEL.md#threats-and-mitigations)).
- the `Command` is executed directly, never through a shell. the executable is the path that adapter detection resolved, not a lookup in the current directory. on Windows, the adapter spec states how the vendor's executable receives its arguments, and an adapter does not launch through a command interpreter whose quoting rules differ from the documented argument rules.

### capability verification

- `launch` is a capability of its own under [ADR-0009](0009-adapter-compatibility.md). its evidence is the vendor's documented or release-verified way to start an interactive session with an initial prompt and a working directory, recorded in the adapter spec by release.
- `launch` neither requires nor implies `capture.import`, `capture.hook`, or `protocol`. a release may support launch without verified capture, and the reverse. `erga agent list` reports `launch` independently, and an unverified launch contract makes `Launch` return `ErrNotSupported`.

### imported work

- `erga capsule import` never launches an agent and never offers to.
- before every launch on work whose history carries imported provenance (decision 5), erga shows the capsule's recorded origin (`created_by`, `source`) and states that it is the sender's claim: digests prove integrity, not who sent the capsule.
- the origin values are sender-controlled text, such as `created_by.tool` or `source.branch`, and the rule for transcript text in [AGENT](../../spec/AGENT.md#normalized-session) does not cover them. erga renders every origin value so that it cannot change the terminal or the surrounding text: it escapes control characters, including newlines, carriage returns, tabs and ANSI escape sequences, and Unicode bidirectional and other invisible formatting characters. it shows each value in visible delimiters after a fixed label, and bounds its length with a visible truncation marker. erga writes the warning and the authorization prompt itself, never from capsule content, after the origin values, so that no value can hide, reorder, or imitate them. the launch specification defines the exact escaping, and conformance tests cover hostile origin values.
- launching on imported work requires explicit authorization at the terminal for that launch, after the origin is shown. this applies to every launch while the task's history contains imported provenance, including after later local commits. `--launch` alone is not that authorization, and no flag, including `--yes`, replaces it.
- this authorization is separate from the acknowledgments in decision 8 for a stale brief or a failed snapshot. each is asked and recorded on its own.

## consequences

- a launch is always attended. the user keeps the agent's own permission prompts, sandbox, and login, and erga adds no way to run an agent unattended. scripted or parallel agent runs are not supported in M3.
- the [capabilities table](../../spec/AGENT.md#capabilities) is wrong for M3: "the agent can be started non-interactively with an initial prompt" must become an interactive foreground start with an initial prompt. this ADR does not edit the specification. the correction belongs to the launch specification in #152 and must merge with or before any code that depends on it. a release may report `launch` while its capture format is unverified, and the reverse.
- [spec/AGENT.md](../../spec/AGENT.md) needs a launch contract: the process model, the terminal requirement, signal handling per platform, exit status, the argument and environment rules, and the conformance checks for launch. [handoff](../../spec/AGENT.md#handoff) must point to it. the adapter specs for Claude Code and Codex need a launch section with cited, release-specific evidence, as #152 requires. the implementation in [#165](https://github.com/erga-sh/erga/issues/165) depends on this ADR and that specification.
- the conformance rule that every adapter returns `ErrNotSupported` from `Launch` ([conformance](../../spec/AGENT.md#conformance), check 4) becomes an M2-only rule. adapters with verified launch evidence report `launch` and must pass the new checks, including the rejection of bypass and auto-approval arguments.
- [spec/CLI.md](../../spec/CLI.md) must document that `handoff --launch` exits with the agent's status, and the [threat model](../THREAT_MODEL.md) must cover launch under boundary 3, as #152 requires (possibly together with #156).
- the [CAPSULE](../../spec/CAPSULE.md#safety-on-import) rule to show the origin before launch becomes an authorization step as well as a disclosure, and must require the terminal-safe rendering of origin values above.
- because erga waits, it can report the agent's status and keep a single implementation for Linux, macOS, and Windows. terminal behavior is harder to test automatically than output: tests use a fake agent binary, and checks that need a real terminal use a pseudo-terminal where available or a documented manual procedure.
- the [threat model](../THREAT_MODEL.md) marks its launch analysis as provisional on this ADR. it must be updated to this accepted decision, including the resolved open questions, before the launch implementations merge.
- the launch specification must verify the terminal, signal, and exit-status behavior on Linux, macOS, and Windows, through the [cross-platform CI](0007-tiered-cross-platform-ci-and-merge-validation.md) where it can be automated and a documented manual procedure where it cannot.

## decisions on the open questions

the maintainer decided the open questions of the proposal on 2026-12-18:

1. **exit status collisions.** the agent's native exit status is propagated unchanged. erga's own precondition failures happen before any repository write, so they are distinguishable by an unchanged repository and the diagnostic on standard error.
2. **no terminal.** invalid launch preconditions, including a missing foreground terminal, are rejected before any repository write. declining the acknowledgment of a failed code snapshot is not one of them: it keeps the handoff commit and skips launch (decision 8). a handoff commit that is complete when process execution later fails is kept.
3. **scope of "imported work".** terminal authorization is required for every launch while the task's history contains imported provenance.
4. **non-interactive authorization.** no flag, including `--yes`, can authorize a launch on imported work.
5. **release coupling.** launch is verified independently of capture and hooks, so a release may report `launch` while its capture format is unverified.
6. **foreground ownership on Windows.** the launch specification must find a reliable way to establish safe foreground ownership of the console. if it cannot, launch on Windows stays unsupported.

one constraint remains for the launch specification: it must settle how a launch on local work meets the attended-launch requirement ([THREAT_MODEL open question 8](../THREAT_MODEL.md#m3-open-questions)) before the launch implementations merge.
