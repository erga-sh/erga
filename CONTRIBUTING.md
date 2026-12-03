# Contributing

Erga is in its design stage. Start with a focused issue or proposal. For product behavior, describe the user need, alternatives, tradeoffs, and acceptance criteria before implementation.

Use a short-lived branch and open a pull request. Keep each change small enough to review. Link the relevant specification or ADR, explain what changed, and report checks run. Do not merge a change that depends on an undecided architecture choice.

Go is the only implementation language in this repository. Format Go files with `gofmt` and run relevant Go tests once code exists. Keep the website and its TypeScript dependencies in its separate repository.

Never commit credentials or private agent transcripts. Remove sensitive content from examples and fixtures. If a license file exists, preserve it; otherwise, the project has not yet selected a license.
