# ADR-0007: tiered cross-platform CI and merge validation

- status: accepted
- date: 2026-12-04
- revised: 2026-12-05

## context

running Linux, macOS, and Windows on every pull request update repeated expensive checks on commits that would never merge. the CI audit counted 60 runs in 17 hours and estimated about 930 billed minutes. macOS accounted for about half the estimated cost, and 13 macOS jobs were cancelled amid arm64 runner capacity constraints. the cache inventory reached about 7 GiB after one day, mostly from pull request refs. [issue #41](https://github.com/erga-sh/erga/issues/41)

erga supports all three platforms. the validation policy must keep that coverage where platform differences matter, while providing quick feedback on intermediate commits.

## options

| option | trade-off |
| --- | --- |
| full matrix on every update | gives immediate cross-platform feedback but repeats costly work on intermediate commits. |
| broad path tiers with a final full run | save runner time on intermediate commits but group ordinary package changes with platform-sensitive work. |
| Linux first with selective validation | adds only the platforms needed for a clear file-level rule or an explicit request. reviewers can request extra coverage for platform behavior in ordinary files. |
| third-party path filters | offer reusable filter syntax but add a dependency for a small allowlist that Git and GitHub Actions can handle directly. |
| merge queue or required checks in branch protection | provide server-side enforcement. the repository's plan at adoption did not offer these controls. a merge queue would also validate the combined candidate with the current base. |
| Intel macOS images | provide a fallback when arm64 capacity is scarce but miss native arm64 coverage. |

## decision

use native GitHub Actions. for PRs, classify the diff from the event's merge base to its head, using literal NUL-delimited paths and treating both sides of a rename as changes. Linux tests and lint are the default for any code or other non-documentation change. changes limited to `docs/**`, Markdown files, and `LICENSE` skip code checks, subject to the rules below.

| changed files | extra platforms | why |
| --- | --- | --- |
| `.github/workflows/**`, `.github/actions/**`, or this ADR | macOS and Windows | workflow routing, shared setup and caching, and the CI contract affect all runners. |
| Go files with a Windows, Darwin, or Unix suffix, including architecture and test variants | Windows for `_windows`, macOS for `_darwin` and `_unix` | Linux already exercises the Linux side. the extra runner exercises the named OS or the other supported Unix platform. Go uses Windows, Darwin, and Linux suffixes to select files. `_unix` is a project convention for this classification. |
| other Go files with a build constraint on either side of the diff | macOS and Windows | the constraint can select different source on each OS. matching the directive conservatively avoids interpreting arbitrary build expressions in CI. a Linux suffix already limits the file to Linux. |
| `internal/lock/lock.go` and `internal/lock/lock_test.go` | macOS and Windows | these files cover exclusive file creation, lock permissions, and lock removal on different filesystems. |
| `internal/storage/gitstore/content.go` and `internal/storage/gitstore/gitstore.go` | Windows | these files implement Windows-specific name and file-mode handling and the distinction between Unix permission bits and Windows permissions. |
| unavailable, empty, or unreadable diff | macOS and Windows | the run cannot prove which checks are safe to skip. |

labels add to these requirements. `ci:windows` requests Windows, `ci:macos` requests macOS, and `ci:full` requests both. any of those labels also enables Linux and lint on a docs-only change. the test suite retains the uncached CLI tests defined in [ADR-0006](0006-cli-end-to-end-tests.md).

the labels present in the event apply to every newly validated head, including on push. a push can therefore spend extra runner minutes when a request remains attached. applying labels after independent review and fixes keeps that cost bounded and avoids a manual remove-and-reapply step for each new SHA. a label can also be applied earlier to debug a platform issue. unrelated label events and label removal leave existing gate results alone.

`merge-gate` is the single aggregate merge check. use the latest applicable PR run for the current head and require each selected job to have passed in that run. a failure, timeout, cancellation, or missing result from a required job leaves the gate unsatisfied. wait for the run triggered by a new validation label even if the same SHA has an earlier green gate. merge using an operation conditional on the validated head SHA. rerunning failed jobs keeps the original event and candidate.

pushes to `main` run Linux and lint. the private repository has no unconditional daily run. use `workflow_dispatch` for full validation on the intended ref before completing a milestone or cutting a release. a manual run publishes no PR merge gate. superseded PR runs are cancelled. manual and `main` push runs are kept. jobs restore Go and lint caches when available, and only runs on `main` save them.

## consequences

- most updates need only Linux. select extra runners when reviewing platform behavior that the path rules cannot infer from an ordinary file.
- platform-sensitive PRs can wait for hosted runner capacity. each new commit must pass the selected checks on its own SHA.
- a squash merge creates a different commit on `main`. Linux checks it on push. a manual full run before a milestone or release checks the combined result on all three platforms.

see the [CI policy](../CI.md) for contributor instructions.
