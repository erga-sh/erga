# CI policy

each pull request run classifies the paths in `git diff --name-only <base>...<head>` using the commits from the event. the test and lint jobs check out that exact PR head.

| tier | changed paths | checks |
| --- | --- | --- |
| documentation only | `docs/**`, Markdown files (`*.md`), and `LICENSE` | `merge-gate` only |
| Linux only | documentation paths plus `internal/task/**`, `internal/diff/**`, and `spec/**` | Linux tests, lint, and `merge-gate` |
| full | any other path, including new paths outside the tiers above, or any error classifying the diff | Linux tests and lint on each update, plus macOS and Windows tests when full validation is requested |

`spec/` contains documentation, JSON schemas, and examples. the schemas used by tests are test inputs, with no platform-specific runtime inputs. review this tier if that changes.

Linux runs gofmt, vet, build, race unit tests with `ERGA_REQUIRE_GIT=1`, and uncached race end-to-end tests. full runs use the same test suite on macOS and Windows, with formatting checked on Linux.

## request full PR validation

after independent review and any fixes, apply the `ci:full` label to a full-tier PR. the label event starts a single run with Linux, macOS, Windows, and lint on the current head. apply the label earlier when debugging a platform issue.

a push starts a fresh fast run even when the label is still present. remove and reapply the label to request full validation of the new head. the workflow leaves the label in place so it needs no permission to edit the PR. removing it or changing unrelated labels leaves the existing gate result alone. rerunning failed jobs keeps the original event and candidate commit.

## merge signal

require a successful `merge-gate` from the PR's CI run on the exact head SHA being merged. the gate accepts a docs-only run with its code jobs skipped, or a Linux-only run with successful Linux tests and lint. for a full-tier PR it requires Linux, macOS, Windows, and lint to pass in the same full run. fast CI on its own leaves that gate failing. an earlier head's gate result cannot authorize a newer head.

## main, nightly, and release validation

pushes to `main` run Linux tests and lint. the nightly workflow runs all three platforms from `main`. before completing a milestone or cutting a release, open **Actions → ci → Run workflow**, select the candidate branch or tag, and confirm Linux, macOS, Windows, and lint pass on the intended SHA. a dispatch checks the selected ref and does not publish a PR merge gate.

jobs restore Go and lint caches when available. only runs on `main` save caches, so intermediate PR commits do not add their own entries.
