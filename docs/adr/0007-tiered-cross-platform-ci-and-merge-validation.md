# ADR-0007: tiered cross-platform CI and merge validation

- status: accepted
- date: 2026-12-04
- revised: 2026-12-05

## context

erga's public repository uses free GitHub-hosted runners and supports Linux, macOS, and Windows. the goal is a fast, reliable merge decision. making every update wait for all three platforms adds queue and execution time even when Linux covers the change. the [CI audit](https://github.com/erga-sh/erga/issues/41) recorded 13 macOS jobs cancelled amid arm64 runner capacity constraints and about 7 GiB of caches after one day, mostly from PR refs.

## options

| option | trade-off |
| --- | --- |
| full matrix on every update | gives immediate cross-platform feedback but makes every code change wait for the slowest runner queue and job. |
| broad path tiers with a final full run | reduce repeated work but defer platform feedback and group ordinary code with platform-sensitive changes. |
| Linux first with selective validation | adds only the platforms needed for a clear file-level rule or an explicit request. reviewers can request extra coverage for platform behavior in ordinary files. |
| third-party path filters | offer reusable filter syntax but add a dependency for a small allowlist that Git and GitHub Actions can handle directly. |
| merge queue or required checks in branch protection | can enforce an aggregate check. a merge queue would validate the combined candidate with the current base. |
| Intel macOS images | provide a fallback when arm64 capacity is scarce but miss native arm64 coverage. |

## decision

use native GitHub Actions on GitHub-hosted runners. for PRs, classify the diff from the event's merge base to its head, using literal NUL-delimited paths and treating both sides of a rename as changes. Linux tests and lint are the default for any code or other non-documentation change. changes limited to `docs/**`, Markdown files, and `LICENSE` skip code checks, subject to the rules below.

| changed files | extra platforms | why |
| --- | --- | --- |
| `.github/workflows/**`, `.github/actions/**`, or this ADR | macOS and Windows | workflow routing, shared setup and caching, and the CI contract affect all runners. |
| Go files with a Windows, Darwin, or Unix suffix, including architecture and test variants | Windows for `_windows`, macOS for `_darwin` and `_unix` | Linux already exercises the Linux side. the extra runner exercises the named OS or the other supported Unix platform. Go uses Windows, Darwin, and Linux suffixes to select files. `_unix` is a project convention for this classification. |
| other Go files with a build constraint on either side of the diff | macOS and Windows | the constraint can select different source on each OS. matching the directive conservatively avoids interpreting arbitrary build expressions in CI. a Linux suffix already limits the file to Linux. |
| `internal/lock/lock.go` and `internal/lock/lock_test.go` | macOS and Windows | these files cover exclusive file creation, lock permissions, and lock removal on different filesystems. |
| `internal/storage/gitstore/content.go` and `internal/storage/gitstore/gitstore.go` | Windows | these files implement Windows-specific name and file-mode handling and the distinction between Unix permission bits and Windows permissions. |
| unavailable, empty, or unreadable diff | macOS and Windows | the run cannot prove which checks are safe to skip. |

labels add to these requirements. `ci:windows` requests Windows, `ci:macos` requests macOS, and `ci:full` requests both. any of those labels also enables Linux and lint on a docs-only change. the test suite retains the uncached CLI tests defined in [ADR-0006](0006-cli-end-to-end-tests.md).

the labels present in the event select jobs for every new head, including on push. request extra platforms early when their results can influence the fix. the normal review flow adds labels after independent review and fixes, which avoids starting macOS jobs likely to be superseded. leaving a label attached starts fresh validation on a new SHA without a separate label change. unrelated label events and label removal leave existing gate results alone.

expect one validation run per PR head. ordinary code runs Linux and lint, and safe docs-only updates run classification and the gate. a platform label added after a head is already running or has passed starts one more run on that SHA. the additional run includes Linux and lint because the gate requires all selected results from the same run. superseded runs are cancelled, and a label left attached needs no extra run when the next commit is pushed.

`merge-gate` is the single aggregate merge check. it requires the jobs selected from the event and any additional jobs requested by current PR labels. it reads current labels directly from GitHub with its read-only PR token. failure to read them fails the gate. reruns keep the original event and candidate, so a rerun with a stale label snapshot cannot pass if it skipped a newly requested platform. a failure, timeout, cancellation, or missing result from a required job leaves the gate unsatisfied. wait for the current label-triggered run and merge only if the validated head SHA still matches.

pushes to `main` run Linux and lint. a recurring full run would compete with PRs for hosted runners without validating the candidate being merged. use `workflow_dispatch` for full validation on the intended ref before completing a milestone or cutting a release. a manual run publishes no PR merge gate. superseded PR runs are cancelled. manual and `main` push runs are kept. jobs restore Go and lint caches when available. only runs on `main` save them, so PR-specific entries cannot evict shared caches and slow future runs.

## public PR trust

use the `pull_request` event for PR validation. jobs that check out PR code get only read access to repository contents, checkout does not persist credentials, and fork runs receive no repository secrets. the gate does not check out PR files and gets only read access to pull requests. external actions are pinned to full commit SHAs.

a fork PR can run its own edited workflow, so `merge-gate` is trustworthy only alongside review of `.github/` changes. the orchestrator never merges an external `.github/` change without the user's approval.

## consequences

- most updates need only Linux. use platform labels for runtime OS branches such as `runtime.GOOS` in files outside the path rules.
- platform-sensitive PRs can wait for hosted runner capacity. each new commit must pass the selected checks on its own SHA.
- a squash merge creates a different commit on `main`. Linux checks it on push. a manual full run before a milestone or release checks the combined result on all three platforms.

see the [CI policy](../CI.md) for contributor instructions.
