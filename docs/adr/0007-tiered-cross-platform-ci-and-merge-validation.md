# ADR-0007: tiered cross-platform CI and merge validation

- status: accepted
- date: 2026-12-04

## context

running Linux, macOS, and Windows on every pull request update repeated expensive checks on commits that would never merge. the CI audit counted 60 runs in 17 hours and estimated about 930 billed minutes. macOS accounted for about half the estimated cost, and 13 macOS jobs were cancelled amid arm64 runner capacity constraints. the cache inventory reached about 7 GiB after one day, mostly from pull request refs. [issue #41](https://github.com/erga-sh/erga/issues/41)

erga supports all three platforms. the validation policy must keep that coverage where platform differences matter, while providing quick feedback on intermediate commits.

## options

| option | trade-off |
| --- | --- |
| full matrix on every update | gives immediate cross-platform feedback but repeats costly work on intermediate commits. |
| path-only tiering | saves work for docs and portable packages but still runs the full matrix on every update to a platform-sensitive pull request. |
| third-party path filters | offer reusable filter syntax but add a dependency for a small allowlist that Git and GitHub Actions can handle directly. |
| merge queue or required checks in branch protection | provide server-side enforcement. the repository's plan at adoption did not offer these controls. a merge queue would also validate the combined candidate with the current base. |
| Intel macOS images | provide a fallback when arm64 capacity is scarce but miss native arm64 coverage. |

## decision

use native GitHub Actions with Linux-first validation and an exact-head gate. classify `git diff --name-only <base>...<head>` from the event commits. read literal, NUL-delimited paths and classify both sides of renames.

- documentation-only changes are limited to `docs/**`, Markdown files, and `LICENSE`. they skip code checks.
- the Linux-only allowlist adds `internal/task/**`, `internal/diff/**`, and `spec/**`. Linux tests and lint run on each update.
- all other paths require the full tier. an unknown path, missing base, failed checkout or diff, empty diff, or malformed path output defaults to full.

the full tier runs Linux and lint on intermediate updates. apply `ci:full` after independent review and any fixes to run Linux, macOS, Windows, and lint together on the candidate head. a full run can also be requested early to debug a platform issue. the test suite retains the uncached CLI tests defined in [ADR-0006](0006-cli-end-to-end-tests.md).

require a successful `merge-gate` on the exact head SHA and use a merge operation conditional on that SHA. for the full tier, only success from all three platforms and lint in the same full run satisfies the gate. any required job that fails, times out, is cancelled, or skips leaves the gate unsatisfied. unrelated label events cannot publish a `merge-gate` result. a new commit starts fast CI even if `ci:full` is still attached. remove and reapply the label to request a fresh full run. rerunning failed jobs keeps the original event and candidate.

pushes to `main` run Linux and lint. the nightly run validates `main` on all three platforms. use `workflow_dispatch` for full validation on the intended ref before completing a milestone or cutting a release. a manual run publishes no PR merge gate. superseded PR runs are cancelled. nightly, manual, and `main` push runs are kept. jobs restore Go and lint caches when available, and only runs on `main` save them.

## consequences

- most updates get Linux feedback without consuming macOS or Windows capacity. full-tier merges can still wait for a hosted arm64 macOS runner.
- the label is a deliberate action on each final candidate. new commits need fresh validation, even when the previous head was green.
- the allowlist needs reevaluation when platform-sensitive code or runtime inputs move into those paths. `spec/` currently contains documentation, schemas, and examples, with no platform-specific runtime inputs.
- the gate validates the pull request head. a squash merge creates a different commit on `main`, where Linux runs on push and cross-platform coverage follows in the nightly run. this accepts a delay in detecting platform issues specific to the combined result.

see the [CI policy](../CI.md) for contributor instructions.
