# ADR-0009: adapter compatibility across vendor releases

- status: accepted
- date: 2026-12-18

the maintainer approved this decision on 2026-12-18 in [PR #137](https://github.com/erga-sh/erga/pull/137).

## context

the [M2 pilot](https://github.com/erga-sh/erga/issues/115) encountered newer releases of both supported agents. Codex 0.178.0 could neither use capture hooks nor import its current rollout with a profile verified for 0.174.0. Claude Code 2.1.345 could not install even the work protocol with setup verified for 2.1.332. [#130](https://github.com/erga-sh/erga/issues/130) asks how erga can keep up with vendor releases while rejecting unsupported formats. [#132](https://github.com/erga-sh/erga/issues/132) and [#133](https://github.com/erga-sh/erga/issues/133) track verification of those specific releases.

instruction targets, hook registration and payloads, and transcript records can change independently. [adapter detection](../../spec/AGENT.md#detection) reports verified releases, formats, and hook events. the [existing capture rule](../../spec/AGENT.md#capture) already allows an unknown agent release when the adapter can positively identify a supported transcript format independently. the [Codex profile](../../spec/adapters/codex.md#local-store-and-format-compatibility) applies that rule to an unknown installed release. [the normalized session format](../../spec/AGENT.md#normalized-session) already distinguishes `vendor_format` from `agent_version`.

## options

1. **keep exact-release profiles and make verification repeatable.** document an evidence checklist and reuse conformance fixtures across compatible releases. a scheduled release check could flag releases for verification. this keeps the evidence boundary clear but still creates a gap for every unverified release, even when a capability's contract is stable.
2. **rely on the existing format recognition rule.** allow a writer release to reuse an existing format when the adapter can identify the format and validate the captured prefix against it. this reduces release churn where vendors give reliable format evidence. matching a familiar shape or accepting a version range alone cannot establish record meaning, project association, or resume behavior.
3. **verify capabilities separately.** let protocol-only setup use an independently verified instruction target on a detected release, and keep hook support and capture subject to their own evidence. this preserves the work protocol when hooks lag. capability reporting and setup must make the selected scope and reduced coverage clear.
4. **warn and allow unverified input.** this reduces immediate friction but can publish incomplete or misattributed captures or install hooks based on an unverified contract.

## decision

choose **option 3**, with option 1 as the verification workflow. verify each capability independently and clearly report unsupported capabilities. this decision narrows option 2 by specifying what evidence makes release-independent recognition reliable. keep transcript validation, origin verification, and writer attribution at least as strict as their existing rules.

- **protocol setup:** offer explicitly selected protocol-only setup for detected releases where the adapter spec establishes the instruction target, its precedence and write scope independently of the release-specific hook contract. retain the preview, approval, byte preservation and removal rules in [ADR-0008](0008-agent-setup-trust-boundary.md) and the [setup specification](../../spec/AGENT.md#agent-setup). if that instruction contract cannot be established, refuse the vendor-specific write. a hook setup request must fail before writing when its hook requirements cannot be met. protocol-only setup requires explicit selection and never serves as a silent fallback.
- **hook setup and capture:** require evidence for the installed release's event, payload, configuration and authorization rules. reuse a verified hook profile for another release after verifying the applicable contract. at runtime, check the project authorization, validate the payload, and subject the selected transcript to the same format validation as manual import. retain the non-blocking hook response and content-free diagnostics.
- **manual and hook import:** retain exact-release evidence where format recognition depends on the creating release or other release-specific metadata. an adapter may support release-independent recognition only after its spec identifies vendor-backed format evidence that establishes the grammar and semantics, including what happens on resume. validate every complete record in the bounded source snapshot before publishing. apply only the profile's documented rules for ignorable input and incomplete tails. reject unsupported or ambiguous input without publishing a revision or a pending link. keep origin checks and writer attribution independent of format recognition. a known format provides no latest-writer version by itself.

record the evidence by capability in each adapter spec. use release-tagged source or official release packages where allowed by the evidence rule, and sanitized conformance fixtures. the [Claude Code 2.1.332 evidence exception](../../spec/adapters/claude-code.md#verified-release-evidence) remains provisional under [#110](https://github.com/erga-sh/erga/issues/110). it permits the official npm release package because the tagged source omits the local writer. pin the package name, release version and published SHA-512 integrity, cite the bundle locations, and cover the profile with sanitized conformance fixtures. document a repeatable checklist for mapping releases to existing or new profiles. include positive fixtures, unsupported records and payloads, and a negative fixture for each new recognition path. keep the registry and core vendor-neutral. start with the checklist and fixtures, and consider release alerts if the verification backlog warrants them.

## consequences

- an independently verified protocol can still guide an agent to create checkpoints when hook support is unavailable. session linking still depends on a verified import or hook path.
- many releases may share the same fixtures and parser. vendors without reliable format markers or a documented stable contract still require release-specific checks.
- specify protocol-only selection and capability reporting in [CLI](../../spec/CLI.md), the evidence and recognition rules in [AGENT](../../spec/AGENT.md), and the supported capabilities in each adapter spec before implementation. verification of the releases in #132 and #133 remains separate.
