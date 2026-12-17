# contributing

erga is in its design stage. start with a focused issue or proposal. for product behavior, describe the user need, alternatives, tradeoffs, and acceptance criteria before implementation.

use a short-lived branch and open a pull request. keep each change small enough to review. link the relevant specification or ADR, explain what changed, and report checks run. do not merge a change that depends on an undecided architecture choice.

use Go for all implementation code in this repository. format Go files with `gofmt` and run relevant Go tests once code exists. keep the website and its TypeScript dependencies in its separate repository. see the [CI policy](docs/CI.md) for merge checks and full validation.

never commit credentials or private agent transcripts. remove sensitive content from examples and fixtures. contributions are licensed under the MIT License (see LICENSE).
