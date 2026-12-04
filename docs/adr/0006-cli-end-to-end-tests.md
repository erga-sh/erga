# ADR-0006: CLI end-to-end tests

- status: accepted
- date: 2026-12-04

the maintainer accepted option B on 2026-12-04, with the refinements recorded in the [decision](#decision).

## context

[ARCHITECTURE.md](../ARCHITECTURE.md#testing) requires CLI behavior to be tested end to end by running the built binary against temporary directories, with the tool chosen in M1 by an ADR. every later M1 command issue writes its end-to-end tests with this tool, and the M1 workflow test ([#18](https://github.com/erga-sh/erga/issues/18)) builds on it. changing it later means rewriting those tests, which is why this decision needs an ADR.

[spec/CLI.md](../../spec/CLI.md#output-and-exit-codes) makes these parts of the CLI a contract, so the tests must check them:

- **exit codes.** 0, 1, 2, and 3 have distinct meanings. "it failed" is not enough; a test must tell exit code 2 (usage) from 1 (failure) and 3 (no repository).
- **separate streams.** results go to standard output and diagnostics to standard error. `--json` output must be the only thing on standard output.
- **non-interactive runs.** erga never prompts when standard input is not a terminal. agents run erga without a terminal, so that is the default case to test.
- **concurrent processes.** several agents may run erga on one repository at the same time. the storage lock ([#5](https://github.com/erga-sh/erga/issues/5)) must be tested with real, simultaneous processes.
- **Linux, macOS, and Windows.** full CI runs every test on all three (see the [CI policy](../CI.md)).

further forces:

- **readability for humans and agents.** most tests will be written and read by agents in different sessions. they should be able to read and write tests without learning much that is erga-specific.
- **files and environment.** tests create work tree files and set variables such as `ERGA_DIR` and `NO_COLOR`.
- **dependency cost.** [AGENTS.md](../../AGENTS.md) asks for justification for every dependency.
- **no network and no agents.** tests must not depend on either ([ARCHITECTURE.md](../ARCHITECTURE.md#testing)).

## options

### A: testscript

[`github.com/rogpeppe/go-internal/testscript`](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript) runs scripts in txtar files. each script has commands such as `exec`, `stdout`, `stderr`, and `env`, followed by the files to create in a fresh work directory. it is the extracted form of the script engine that the Go project uses for `cmd/go`. facts checked on 2026-12-04 against v1.16.0:

- \+ very readable. a test is a short script with its input files next to it, which suits small command tests.
- \+ separate assertions on standard output and standard error (`stdout`, `stderr`, `cmp`), environment (`env`), files, and conditions such as `[windows]`. runs on Linux, macOS, and Windows.
- \+ standard input is empty unless the script sets it with `stdin`, so runs are non-interactive by default.
- − `exec` checks only success or failure (`! exec`). it cannot assert that an exit code is 2 rather than 1 or 3. that needs a custom command written in Go, which every reader must learn as well.
- − its usual setup (`testscript.Main`, `RunMain`) runs the test binary in place of the command under test. to run the real binary, a `TestMain` must still build it and put it on `PATH`.
- − concurrent processes run with `exec … &` and `wait`. after `wait`, `stdout` and `stderr` apply to the concatenated output of all background commands. separate assertions per process need named commands (`&name&`, `wait name`).
- − adds a dependency: `go-internal` requires `golang.org/x/mod`, `golang.org/x/sys`, and `golang.org/x/tools`. a second language (script commands, quoting rules, regular expressions in assertions) sits next to Go. a failing script is debugged from its log, not with Go tooling.

### B: plain Go tests that build the binary once and run it with `os/exec`

the harness in `tests/` builds `cmd/erga` once per test run. each test runs it with `os/exec` in a temporary directory through a small harness of helpers.

- \+ exact exit codes from `exec.ExitError.ExitCode()`.
- \+ standard output and standard error are captured into separate buffers and asserted separately.
- \+ when `Cmd.Stdin` is nil, `os/exec` connects standard input to the null device, which is never a terminal. a test can also pass a pipe that is never closed to prove that a command does not wait for input.
- \+ concurrency uses real processes: start several, then wait for each and assert each result on its own. a start barrier or lock contention test is ordinary Go code.
- \+ cross-platform with the standard library only (`path/filepath`, `.exe` suffix). no dependency.
- \+ the tests are ordinary Go: typed, table-driven where useful, debuggable, and written in the same style as the unit tests that agents and humans already read.
- − more verbose than a script. creating files and asserting output is Go code. small helpers keep this short.
- − erga maintains the harness, about 300 lines.
- − building the binary adds a few seconds to each test run of the package.
- − `go test` does not know that the tests depend on the CLI's sources, so a cached result can hide a change. the tests must run uncached.

### C: golden files

the expected output of each command is stored in `testdata/*.golden` and compared in full, with an `-update` flag to rewrite the files.

- golden files are an assertion style, not a runner. they still need A or B to run the binary, and exit codes and standard error need separate files or a combined format.
- \+ a change in output shows up as a reviewable diff, and `-update` makes broad output changes cheap.
- − [spec/CLI.md](../../spec/CLI.md#output-and-exit-codes) states that human-readable output is not a stable interface. golden files would fail on every change in wording and invite a blind `-update`, which also accepts unintended changes.
- − JSON output may gain fields within a major version. an exact comparison fails on such an allowed change. decoding the JSON and asserting the documented fields matches the contract.
- − output that contains versions, ids, dates, or temporary paths has to be normalized before comparison, and the normalization must work on every platform.

### comparison

| criterion | A: testscript | B: Go and `os/exec` | C: golden files |
|---|---|---|---|
| readability | best for short cases | good, plain Go | good for output, needs a runner |
| exact exit codes | needs a custom command | yes | needs a runner |
| separate stdout and stderr | yes | yes | separate files |
| non-interactive by default | yes | yes | needs a runner |
| concurrent processes | `&` and `wait`, named for separate output | yes, real processes | needs a runner |
| Linux, macOS, Windows | yes | yes | yes, with normalization |
| files and environment | built in | helpers | needs a runner |
| new dependencies | go-internal and three `golang.org/x` modules | none | none |

## decision

**option B, plain Go tests that build the real binary once and run it with `os/exec`.** testscript is not adopted, because the exit code contract would need a custom command, and the readability it adds does not justify a dependency and a second test language. golden files are not adopted as a general mechanism. a later change may propose a golden comparison for one specific output that is stable by specification.

the harness follows these rules:

- end-to-end tests live in `tests/`, in package `tests`, in `_test.go` files only. `go test ./...` runs them. they need no network and no agents.
- `TestMain` builds `github.com/erga-sh/erga/cmd/erga` once per run into a temporary directory, with the `go` command that runs the tests.
- the tests run uncached. `go test` caches a result by the test binary, which does not contain erga, so a cached result could hide a change to the CLI. `make test` and CI run the end-to-end package separately with `-count=1`. the harness does not try to track the CLI's sources itself.
- each process runs:
  - in a new temporary directory, unless the test gives one.
  - with standard input connected to the null device, unless the test gives finite data or an `*os.File`, such as a pipe. standard input is never a terminal. the harness does not accept other readers, because `os/exec` waits for the goroutine that copies them, and a blocking read would stall the test after erga exits.
  - with the test process's environment, without `ERGA_*` and `GIT_*` variables, and with `HOME`, `USERPROFILE`, and `XDG_CONFIG_HOME` pointing to a new temporary directory. extra variables from the test override inherited ones.
  - with a timeout, so that a hanging command fails the test instead of blocking the run.
- a result holds the exit code, standard output, and standard error separately. tests assert all three.
- exit codes are asserted as numbers, because the numbers are the documented interface.
- an exit code is a result only when erga exited on its own. a process that cannot start, exceeds its timeout, or is terminated by a signal is a harness failure. the test fails with a message saying so, never with an exit code. on Windows, a terminated process reports exit code 1, which the harness cannot tell apart from erga's own exit code 1.
- tests observe erga only from outside: arguments, environment, standard input, files, standard output, standard error, and exit code. they do not import erga's internal packages.
- human-readable output is asserted by substring, as it is not a stable interface.
- for `--json`, the entire standard output must be exactly one valid JSON value, with nothing else such as diagnostics or progress. the test decodes it and asserts the documented fields.
- concurrent tests start all processes before waiting for any, and do not use sleeps to order them. where a command takes the repository lock, the test makes processes contend for it and checks:
  - each exit code: success, or the documented failure for a held lock.
  - that every successful change is preserved.
  - that the repository is intact afterwards, for example `erga status` and `erga log` succeed.
  - that nothing is left behind, such as a lock file.
- the harness stays small: no testing or assertion framework and no speculative abstraction. a shared helper is added only when several tests repeat the same code. tests are table-driven where cases differ only by data. a passing test prints nothing. a failing test reports the command, the expected and actual results, and standard output and standard error.

[tests/README.md](../../tests/README.md) explains how to add a test.

## consequences

- the CLI issues of M1 write their end-to-end tests in `tests/` with this harness.
- no new dependency. the harness is erga's code to maintain. new helpers go into `tests/harness_test.go` only when several tests need them.
- tests are longer than equivalent scripts. if that turns out to hurt readability, a new ADR can adopt testscript on top of the same built binary.
- the end-to-end tests always run, even when nothing changed. they take a few seconds.
- the binary under test is built without the race detector, so these tests do not detect data races in erga. the unit tests run with `-race`, which finds races only in the code paths they execute; no test run guarantees that all races are found. a race-enabled end-to-end run remains possible later by building the binary with `-race`.
- interaction with a terminal, such as `erga commit` opening an editor when standard input is a terminal, is not covered. testing it would need a pseudo-terminal and its own decision.
