# CI policy

each pull request run classifies the paths changed from the event's merge base to its head. the test and lint jobs check out that exact PR head.

- documentation-only changes under `docs/**`, in Markdown files, or in `LICENSE` normally run only `merge-gate`.
- other changes default to Linux tests and lint. clearly platform-sensitive files add macOS, Windows, or both. CI infrastructure changes and classification errors require all three platforms. see [ADR-0007](adr/0007-tiered-cross-platform-ci-and-merge-validation.md) for the path rules.

each selected platform runs vet, build, race unit tests with `ERGA_REQUIRE_GIT=1`, and uncached race end-to-end tests. Linux also checks formatting.

## request extra PR validation

apply `ci:windows` for Windows, `ci:macos` for macOS, or `ci:full` for both. requests combine with each other and with the path rules. each also enables Linux and lint on docs-only changes.

apply labels after independent review and fixes, or earlier when debugging a platform issue. a push runs the requested checks again on the new SHA while the labels are attached. removing a label or changing unrelated labels leaves the existing gate result alone. rerunning failed jobs uses the original event and candidate commit.

## merge signal

require a successful `merge-gate` from the latest applicable PR run on the exact head SHA being merged. every check selected for that run or requested by the current CI labels must pass in the same run. the gate fails if it cannot read the current labels. wait for the run triggered by a new CI label even if an earlier run on the same SHA passed. an earlier head's gate result cannot authorize a newer head.

## main, milestone, and release validation

pushes to `main` run Linux tests and lint. before completing a milestone or cutting a release, open **Actions → ci → Run workflow**, select the candidate branch or tag, and confirm Linux, macOS, Windows, and lint pass on the intended SHA. a dispatch checks the selected ref without publishing a PR merge gate.

jobs restore Go and lint caches when available. only runs on `main` save caches, so PR-specific caches cannot evict shared entries.
