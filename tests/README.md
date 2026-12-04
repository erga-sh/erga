# end-to-end tests

these tests build the erga binary once and run it as a separate process, the way a person or an agent runs it. the approach is described in [ADR-0006](../docs/adr/0006-cli-end-to-end-tests.md).

- `harness_test.go` builds the binary and provides the helpers.
- the other `_test.go` files hold the tests, one file per command or topic.

run them with the rest of the suite (`make test` or `go test ./...`), or alone:

```sh
go test ./tests/
go test ./tests/ -run TestVersion -v
```

they need no network and no agents.

## how to add a test

1. pick the file for the command, for example `init_test.go`, or create it in package `tests`.
2. run erga with `erga(t, args...)`. it runs in a new temporary directory, with standard input connected to the null device (never a terminal), and returns the exit code, standard output, and standard error.
3. assert all three. use exit code numbers from [spec/CLI.md](../spec/CLI.md#output-and-exit-codes). use `wantStdoutContains` for human-readable output, which is not a stable interface. decode JSON output and check its fields.

```go
func TestUnknownCommandIsUsageError(t *testing.T) {
	t.Parallel()
	r := erga(t, "nope")
	r.wantCode(t, 2)
	r.wantStdout(t, "")
	r.wantStderrContains(t, `"nope" is not an erga command`)
}
```

for more control, use `ergaWith(t, options{...}, args...)`:

- `dir`: the working directory, for example a `t.TempDir()` that several commands share. create files in it with `os.WriteFile` and `filepath.Join`.
- `env`: extra `KEY=value` entries, such as `NO_COLOR=1`. erga never sees `ERGA_*` or `GIT_*` variables from your shell, and `HOME` points to a temporary directory.
- `stdin`: data for standard input, followed by end of file.
- `stdinFile`: an `*os.File` connected directly to standard input, for input that streams or never ends, such as the read end of `os.Pipe`. do not pass another kind of reader: `os/exec` copies it in a goroutine that waiting for the process also waits for, so a blocking read stalls the test.

to run processes at the same time, start them all, then wait for each one:

```go
p1 := start(t, options{dir: dir}, "commit", "-m", "one")
p2 := start(t, options{dir: dir}, "commit", "-m", "two")
r1, r2 := p1.wait(t), p2.wait(t)
```

rules:

- test only through the binary: arguments, environment, standard input, files, outputs, and exit codes. do not import erga's internal packages; those have unit tests next to their code.
- use `filepath` for paths and do not assume a shell, so the tests pass on Linux, macOS, and Windows.
- do not test commands that do not exist yet.
