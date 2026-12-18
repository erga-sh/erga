# hook capture timing

run the opt-in end-to-end timing test from the repository root:

```sh
ERGA_HOOK_TIMING_SAMPLES=300 go test -v -count=1 -timeout=25m -run '^TestHookCaptureTiming$' ./tests
```

in PowerShell, set `$env:ERGA_HOOK_TIMING_SAMPLES = '300'` before running the
same `go test` command. the **hook capture timing** manual GitHub Actions
workflow runs the same test on GitHub's Linux, macOS, and Windows runners. use
the job logs to compare results. GitHub requires the workflow on the default
branch before it can be dispatched.

the workload uses Claude Code's `SessionEnd` hook with synthetic 16 KiB, 1 MiB,
and 16 MiB transcripts. each sample pair uses a fresh erga repository and a new
transcript. **cold** is the first hook invocation for that repository and
transcript. **warm** follows immediately with one more record in the same
transcript. both start new caller and worker processes. the warm sample still
runs if the cold sample fails. it then measures another attempt with warmed
files and no previous capture. this protocol does not flush operating-system
caches or simulate a reboot. it does not cover Codex or a contended repository
lock.

the regular binary measures caller wall time from process launch through exit,
including runtime startup and output collection. the test reports nearest-rank
p50, p90, p99, and max for all attempts. hook timeout diagnostics and wall times
above 200 ms have separate counts because the specification's budget starts at
command entry. success means the catalog points to a normalized revision with
the attempt's marker when checked immediately after the caller exits. the test
reports timeouts and verified publication independently and never retries a
sample. the bounded Windows retry in the correctness suite is outside this
measurement.

a second pass builds an instrumented binary using a Go build overlay. it
reports caller startup, worker startup, and worker execution as separate
distributions. startup runs from the launch call to entry into Go's
`main`. worker execution runs from that entry to CLI return and includes
reading stdin, repository setup and lock acquisition, transcript processing,
publication, and cleanup. the worker records its timestamps after execution.
samples still unwinding when the caller returns may have no worker trace.
each distribution reports its own sample count. use the regular-binary pass
for reliability and overall latency because timing instrumentation can affect
the observed run. percentiles from the two passes should not be subtracted or
added together.
