# end-to-end tests

these tests build the real erga binary once and run it as a separate process, the way a person or an agent runs it. the approach is decided in [ADR-0006](../docs/adr/0006-cli-end-to-end-tests.md).

- `harness_test.go` builds the binary and provides the helpers. `harness_self_test.go` tests the helpers.
- the other `_test.go` files hold the tests, one file per command or topic.

`make test` runs them uncached, after the unit tests. to run them alone:

```sh
go test -count=1 ./tests/
go test -count=1 ./tests/ -run TestCommands -v
```

always pass `-count=1`. `go test` caches a result by the test binary, which does not contain erga, so without it a cached result can hide a change to the CLI. they need no network and no agents.

## how to add a test

1. pick the file for the command, for example `init_test.go`, or create it in package `tests`.
2. run erga with `erga(t, args...)`. it runs in a new temporary directory, with standard input connected to the null device (never a terminal), and returns the exit code, standard output, and standard error.
3. assert all three:
   - `wantCode` with the number from [spec/CLI.md](../spec/CLI.md#output-and-exit-codes).
   - `wantStdout` and `wantStderr` with substrings. human-readable output is not a stable interface. with no substrings, the stream must be empty.
   - for `--json`, `wantJSON` instead of `wantStdout`. it fails unless standard output is exactly one JSON value, then decodes it so that the test can check the documented fields.

add a case to a table when only the data differs, as in `TestCommands`:

```go
{"unknown command is a usage error", []string{"nope"}, 2, nil, []string{`"nope" is not an erga command`}},
```

for more control, use `ergaWith(t, options{...}, args...)`:

- `dir`: the working directory, for example a `t.TempDir()` that several commands share. create files in it with `os.WriteFile` and `filepath.Join`.
- `env`: extra `KEY=value` entries, such as `NO_COLOR=1`. erga never sees `ERGA_*` or `GIT_*` variables from your shell, and `HOME` points to a temporary directory.
- `stdin`: data for standard input, followed by end of file.
- `stdinFile`: an `*os.File` connected directly to standard input, for input that streams or never ends, such as the read end of `os.Pipe`. do not pass another kind of reader: `os/exec` copies it in a goroutine that waiting for the process also waits for, so a blocking read stalls the test.
- `timeout`: the limit for the process. default: one minute.

a process that cannot start, exceeds its timeout, or is killed is a harness failure. the test then fails with `harness failure: …`, not with an exit code.

## concurrent processes

start all processes, then wait for each one. do not use sleeps to order them. `TestConcurrentProcesses` shows the pattern. for a command that takes the repository lock, such as `commit`, make the processes contend and check:

- each exit code: 0, or the documented failure for a held lock.
- every successful change is preserved, for example in `erga log`.
- the repository is intact afterwards, for example `erga status` exits 0.
- nothing is left behind, such as a lock file.

```go
p1 := start(t, options{dir: dir}, "commit", "-m", "one")
p2 := start(t, options{dir: dir}, "commit", "-m", "two")
r1, r2 := p1.wait(t), p2.wait(t)
```

## rules for humans and agents

- test only through the binary: arguments, environment, standard input, files, outputs, and exit codes. do not import erga's internal packages; those have unit tests next to their code.
- keep the harness small: no testing or assertion framework and no speculative abstractions. add a shared helper only when several tests repeat the same code.
- prefer table-driven tests.
- a passing test prints nothing. a failing test reports the command, the expected and actual results, and standard output and standard error. the `want…` helpers do this.
- use `filepath` for paths and do not assume a shell, so the tests pass on Linux, macOS, and Windows.
- do not test commands that do not exist yet.

## hook timing on Windows

the Windows CI job records timing with:

```sh
go test -race -v -count=1 -run '^(TestHookCaptureDeadline|TestCaptureHookBlockedInput)$' ./internal/cli ./tests
```

[the first full Windows run for #105](https://github.com/erga-sh/erga/actions/runs/47569316079/job/145828372816)
measured 3.8 ms under lock contention, 186.2 ms while the worker was still
unwinding, and 163.8 ms with blocked stdin. the worker observed cancellation
0.10 ms after its 150 ms deadline. these are sample timings from that run.
