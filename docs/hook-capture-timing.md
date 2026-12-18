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

## macOS results (2026-12-18)

300 attempts per size and mode in each pass. local Mac mini (Mac18,5), Apple
M6 (12 logical CPUs), macOS 27.2.1 (26B131), 494.3 GB internal SSD (APFS),
Go 1.27.1 darwin/arm64, Git 2.54.0 (Apple Git-157). erga commit
`8d829f17fbd06b49ca7b49123a2a99c1666b9798`.

| target size | mode | approx. bytes | p50 (ms) | p90 (ms) | p99 (ms) | max (ms) | hook timeout | captured | wall >200 ms |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 16 KiB | cold | 18,189 | 37.67 | 40.84 | 45.30 | 47.44 | 0/300 (0.0%) | 300/300 (100.0%) | 0/300 |
| 16 KiB | warm | 18,572 | 26.65 | 28.63 | 32.69 | 40.38 | 0/300 (0.0%) | 300/300 (100.0%) | 0/300 |
| 1 MiB | cold | 1,051,764 | 51.56 | 58.17 | 79.51 | 117.07 | 0/300 (0.0%) | 300/300 (100.0%) | 0/300 |
| 1 MiB | warm | 1,052,150 | 40.61 | 47.13 | 62.49 | 73.57 | 0/300 (0.0%) | 300/300 (100.0%) | 0/300 |
| 16 MiB | cold | 16,781,681 | 157.73 | 159.24 | 164.33 | 172.84 | 300/300 (100.0%) | 0/300 (0.0%) | 0/300 |
| 16 MiB | warm | 16,782,068 | 157.55 | 158.58 | 162.11 | 170.32 | 300/300 (100.0%) | 0/300 (0.0%) | 0/300 |

timing build results. cells show sample count, then p50 / p90 / p99 / max in ms.

| target size | mode | caller startup | worker startup | worker execution |
| --- | --- | --- | --- | --- |
| 16 KiB | cold | n=300, 4.68 / 5.53 / 6.83 / 205.66 | n=300, 4.44 / 5.42 / 6.43 / 8.25 | n=300, 27.73 / 30.13 / 37.98 / 39.98 |
| 16 KiB | warm | n=300, 4.73 / 5.50 / 6.26 / 7.48 | n=300, 4.40 / 5.46 / 6.44 / 6.98 | n=300, 16.18 / 17.52 / 18.72 / 19.79 |
| 1 MiB | cold | n=300, 4.82 / 5.60 / 7.44 / 22.28 | n=300, 4.46 / 5.29 / 6.85 / 8.12 | n=300, 40.73 / 48.87 / 65.49 / 68.36 |
| 1 MiB | warm | n=300, 4.79 / 5.45 / 7.25 / 7.89 | n=300, 4.51 / 5.26 / 6.48 / 7.20 | n=300, 29.33 / 33.45 / 51.86 / 57.60 |
| 16 MiB | cold | n=300, 5.06 / 5.62 / 6.42 / 21.13 | n=300, 4.41 / 5.09 / 6.21 / 7.11 | n=300, 146.63 / 147.38 / 147.81 / 162.12 |
| 16 MiB | warm | n=300, 4.81 / 5.39 / 6.82 / 16.85 | n=300, 4.47 / 5.22 / 6.24 / 13.28 | n=300, 146.67 / 147.43 / 147.95 / 149.92 |

the 16 MiB workload timed out in all 600 attempts on this machine. the 16 KiB
and 1 MiB cases published every attempt. the warm 16 MiB case therefore
measures a repeat attempt without a prior capture. no regular-binary sample
exceeded 200 ms of caller wall time. this is a reliability finding for the
maintainer to assess with more workloads and the hosted matrix.
