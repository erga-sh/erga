# redaction

status: draft. this specification defines redaction rules version `1` and how capsule export applies them. it follows the maintainer decisions on [#155](https://github.com/erga-sh/erga/issues/155) and [#154](https://github.com/erga-sh/erga/issues/154), and the session export rule in [#86 B2](https://github.com/erga-sh/erga/issues/86#issuecomment-7437147078). terms are defined in [CORE.md](CORE.md). the threat this addresses is in [THREAT_MODEL.md](../docs/THREAT_MODEL.md#redaction).

## principles

1. **small and in-house.** the rules are part of erga's source and use only the Go standard library. M3 adds no secret-scanning dependency.
2. **not comprehensive.** the rules detect the formats listed below and nothing else. erga never claims that a capsule is free of secrets or sensitive data.
3. **deterministic.** the same input and the same rules version give the same findings, the same output bytes, and the same report.
4. **never leaks what it finds.** no output, diagnostic, log, report, or capsule contains a matched value or any part of it.
5. **nothing silent.** every finding, every omitted file, and every file included without scanning is reported. every export prints the [limitation notice](#limitation-notice).
6. **no allowlist.** M3 has no persistent allowlist, inline marker, or configuration that suppresses a rule. the remedy for a false positive is `--fail-on-findings` and correcting the source.

## rules version

- the rules version is a positive decimal integer written as a JSON string, for example `"1"`.
- the rule set is compiled into erga. an erga release implements exactly one rules version. there is no runtime configuration and no remote rule update.
- any change that can change the findings or the output for some input bumps the version: adding, removing, or renaming a rule, changing a pattern, a threshold, a boundary, the processing order, or the replacement form. a change that only fixes a defect so that erga matches this specification does not bump it.
- each rules version is specified in this document before it is implemented. a capsule records the version in `capsule.json` as `redaction.rules_version` (see [CAPSULE.md](CAPSULE.md#manifest)), and every report states it.

## rules version 1

each rule has a stable id. the id appears in the replacement and in the report. patterns use Go [RE2 syntax](https://golang.org/s/re2syntax). where a pattern describes a token, the match must also not be immediately preceded or followed by a character of that token's alphabet, so that a token embedded in a longer word does not match.

| rule id | class | pattern | redacted part |
|---|---|---|---|
| `aws-access-key-id` | cloud provider key | `(?:AKIA\|ASIA)[0-9A-Z]{16}`, alphabet `[0-9A-Za-z]` | the whole match |
| `google-api-key` | cloud provider key | `AIza[0-9A-Za-z_-]{35}`, alphabet `[0-9A-Za-z_-]` | the whole match |
| `github-token` | Git host token | `gh[pousr]_[0-9A-Za-z]{36,255}` or `github_pat_[0-9A-Za-z_]{22,255}`, alphabet `[0-9A-Za-z_]` | the whole match |
| `gitlab-token` | Git host token | `glpat-[0-9A-Za-z_-]{20,255}`, alphabet `[0-9A-Za-z_-]` | the whole match |
| `private-key-block` | private key block | a line containing `-----BEGIN [0-9A-Z ]*PRIVATE KEY(?: BLOCK)?-----` through the next line containing the matching `-----END …-----` marker | from the start of the begin marker through the end of the end marker |
| `bearer-token` | bearer token | `(?i:bearer)[ \t]+` followed by a token `[0-9A-Za-z._~+/=-]{16,}` | the token; the word `Bearer` and the spaces stay |
| `url-credentials` | connection string with a password | `[A-Za-z][0-9A-Za-z+.-]*://[^\s/@:]*:` followed by a password `[^\s/@]+` and `@` | the password; scheme, user name, `@`, and host stay |
| `secret-assignment` | high-entropy assignment | see [secret assignments](#secret-assignments) | the value |

the class names are those of the [threat model](../docs/THREAT_MODEL.md#redaction). a rule detects only the forms in its pattern. for example, `github-token` does not detect the legacy 40-character hexadecimal tokens, and no rule detects HTTP basic credentials, cloud secret keys outside an assignment, or personal data.

### private key blocks

- the begin and end markers must name the same key type, for example `RSA PRIVATE KEY` or `PGP PRIVATE KEY BLOCK`.
- the block may span lines. in a JSON string the line breaks are the decoded characters, so an escaped key (`\n` in the JSON text) is matched the same way.
- if no end marker follows within 64 KiB of the begin marker, the block is unterminated. the redacted part then runs from the begin marker to the end of the scanned unit (the file, or the JSON string), because the key material after an unterminated marker cannot be delimited.

### secret assignments

a secret assignment is a name, an assignment operator, and a value.

- **name.** an identifier made of `[0-9A-Za-z_.-]` that ends, case-insensitively, with one of `password`, `passwd`, `secret`, `token`, `apikey`, `api_key`, `api-key`, `access_key`, `access-key`, `private_key`, `private-key`, `auth_key`, `auth-key`, or `credential`. the identifier must not be preceded by a character of `[0-9A-Za-z_.-]`. examples: `PASSWORD`, `DB_PASSWORD`, `client.secret`, `GITHUB_TOKEN`.
- **text form.** the name, optional spaces and tabs, an optional closing quote (`"` or `'`), one of `=`, `:`, or `:=`, optional spaces and tabs, an optional opening quote, and a value of one or more characters other than whitespace, `"`, and `'`. this covers shell and `.env` lines, YAML and similar key-value lines, and quoted keys in other formats.
- **JSON form.** in a [JSON-aware](#scanned-units) unit, an object member whose whole key is a name and whose value is a string. the whole string is the value.
- **value conditions.** the value is a finding only if all of these hold:
  - the length and entropy conditions are evaluated over the value with every valid [replacement marker](#matching) removed, so marker bytes neither add length nor entropy. for example, the value `x/[REDACTED:github-token]` is evaluated as `x/`. the redacted part is still the whole value.
  - it is at least 8 bytes long.
  - its Shannon entropy over byte frequencies is at least 3.0 bits per byte: `H = −Σ p(b) log2 p(b)` over the distinct bytes `b` of the value.
  - it does not start with `$`, `%`, `<`, or `{`, which mark variable references and placeholders such as `${DB_PASSWORD}`, `%TOKEN%`, or `<password>`.

## processing

### scanned units

redaction scans each unit in its final form, that is, as it would be written to the capsule.

- **JSON-aware units** are the members whose structure erga defines: `capsule.json`, `work/task.json`, `work/artifacts.json`, and every `sessions/<session-id>.jsonl` line. each JSON document or JSON Lines record is decoded. the rules run over every decoded string value and every decoded object key, independently. numbers, booleans, and nulls are not scanned. escaped content is decoded before matching, so `AKIA…` and an escaped key block are found.
- **text units** are every other member, including Markdown task files, other work tree files, and `HANDOFF.md`. the rules run over the bytes as UTF-8 text. other `.json` files are text units, so escape sequences inside them are not decoded; this is a [scanning limitation](#limitation-notice).
- **names** are scanned as text too: every member path, the path of every file in included history, and every included ref name. a finding in a name cannot be redacted without changing the capsule's structure, so it is [blocking](#outcomes).
- a name with a finding is never printed as it is. wherever erga would print it, in a finding, an omission entry, a refusal, a warning, or any other diagnostic, on standard output or standard error, it prints the **redacted form** instead: the name with each redacted region replaced by its [marker](#replacement), for example `work/artifacts/[REDACTED:github-token].bin`. names are scanned before any output that could contain them is produced.

a unit is **scannable** if it is valid UTF-8, contains no NUL byte, has no line longer than 4 MiB, and is at most 512 MiB. a line ends at `LF`. a `CR` immediately before `LF` belongs to the line ending. the 4 MiB line bound equals the normalized session line bound in [AGENT.md](AGENT.md#limits-and-hook-exit-status), so every valid normalized session line is scannable. a whole JSON document other than a JSON Lines record must fit in one 4 MiB bound. scanning streams by line, so memory is bounded by the line limit and the 64 KiB private key window, not by the size of a file.

### matching

- every rule runs over the whole unit. rules do not depend on file names, extensions, or position in the capsule.
- each rule runs independently over the original unit, never over another rule's output. within one rule, matches are found from left to right and do not overlap: after a match, the search continues at its end.
- every match of every rule is a finding, even when it overlaps a match of another rule. a match never suppresses another rule's match.
- a match whose redacted part consists entirely of one or more valid [replacement markers](#replacement) is not a finding. a valid marker is `[REDACTED:`, one or more rule ids of the current rules version in table order without repetition, separated by `,`, and `]`. any other match is a finding, including one whose redacted part has any other text before, between, or after markers, so text shaped like a marker cannot hide a value next to it and is not an inline allow mechanism.
- matching uses no randomness, clock, locale, environment, or network. results do not depend on the operating system or on map iteration order.

### replacement

- the redacted parts of all findings in a unit (in a JSON-aware unit, in one decoded string) are merged: parts that overlap or touch form one region, and the region covers their union. so when two detected values overlap, everything either rule would remove is removed.
- each region is replaced with one marker, `[REDACTED:<rule ids>]`, where `<rule ids>` are the distinct ids of the findings in the region, in the order of the rules table, separated by `,`. for example, `[REDACTED:github-token]`, or `[REDACTED:private-key-block,secret-assignment]` when a `PASSWORD=` value runs into a private key begin marker.
- each finding is still reported and counted on its own, so `counts.redacted` can exceed the number of markers.
- in a text unit, the replacement is written in place, and all other bytes are kept, including line endings.
- in a JSON-aware unit, only the affected JSON string token changes: the redacted string is encoded again as a JSON string and replaces the original token. all other bytes of the document or record are kept, so a JSON Lines session keeps one record per line and stays valid JSON. a record without findings is copied byte for byte.
- a finding in an object key is blocking, not redacted: renaming a key changes the meaning of a record.
- after redaction, `work/task.json` and `work/artifacts.json` must still validate against their schemas ([CORE.md](CORE.md#task-files)). if one would not, export fails and names the file.
- a marker can be longer than the text it replaces. after redaction, every record of every included session must still pass the reader checks for normalized sessions in [AGENT.md](AGENT.md#normalized-session), including the line bound. if a record would not, for example because markers push a record of nearly 4 MiB over the bound, export fails with exit code 1, writes no capsule, and the report adds a refusal with the session id, the record's line, and the reason `limit-after-redaction`. erga never truncates, splits, or drops the record.
- redaction of a unit repeats until a pass gives no findings: after the markers of one pass are written, the rules run again over the result. text that a merged region joined to a marker can match again (for example `PASSWORD=` followed by a marker and the text after a key end marker), and the next pass removes it. every later pass either replaces bytes that are not part of a valid marker or replaces two or more markers with one, so the number of such bytes, and then the number of markers, decreases and the process ends. findings of later passes are reported like the others, at the line of the original unit where the match starts; a match that starts inside a marker is located at the line where that marker's region starts.
- so running the rules over redacted output gives no findings.

### order

1. scan every name (member paths, history paths, ref names) and the path of every `--include-unscanned` value, so that every later diagnostic, including an integrity failure, can print names in their redacted form.
2. verify integrity (see [integrity](#integrity)).
3. scan and redact the work snapshot files, artifacts, and opted-in sessions.
4. generate `HANDOFF.md` from the redacted work files, then scan it as a text unit.
5. scan included history (see [history](#history)).
6. build `capsule.json`. scan its string values and keys before the `redaction` and `files` fields are added; those fields contain only counts, digests, the rules version, and member paths that were already scanned.

a run reports every finding it can determine. it does not stop at the first blocking finding.

### integrity

redaction runs only over content whose integrity has been verified at the export boundary.

- each Git object read for the work snapshot or for history must match its object id.
- each opted-in session revision must match the SHA-256 digest recorded for it in the catalog and pass the reader checks for normalized sessions in [AGENT.md](AGENT.md#normalized-session).
- a mismatch, a missing object, or a malformed session fails export with exit code 1 and names the commit, file, or session id. erga never repairs, rewrites, or replaces corrupted data, and never substitutes another revision or session.

## outcomes

each finding has one action:

- **redacted.** the value is replaced in the capsule. this is the default for findings in the work snapshot, artifacts, `HANDOFF.md`, opted-in sessions, and manifest values.
- **blocked.** the finding prevents export. findings are blocked when `--fail-on-findings` is given, when they are in history, or when they are in a name or a JSON object key.

if any finding is blocked, export writes no capsule. the output path is left as it was: erga writes the capsule to a temporary file and renames it into place only after every check has passed.

## binary and unscannable content

the maintainer decision is: "Exclude optional binary artifacts by default. Never silently omit required task files. Explicit binary inclusion requires a visible warning and a defined consent policy."

- **task files** are the files listed in [CORE.md](CORE.md#task-files) other than `artifacts/`: `task.json`, `task.md`, `plan.md`, `decisions.md`, `handoff.md`, and `artifacts.json`. if a task file present in the snapshot is not scannable, export fails with exit code 1 and names the file and the reason. a task file is never omitted.
- **optional files** are every other work tree file, including everything under `artifacts/`. an optional file that is not scannable is omitted by default. export continues, the report lists the file and the reason, `capsule.json` lists it in `redaction.omitted`, and `HANDOFF.md` lists it among the files not included. the receiver therefore knows that the work snapshot is incomplete.
- **sessions** are never omitted silently or included unscanned. an opted-in session that is not scannable fails export with exit code 1 and names the session id.
- the reason is one of `not-text` (invalid UTF-8 or a NUL byte), `line-too-long`, or `too-large`. a session can also be refused with `limit-after-redaction` (see [replacement](#replacement)).

### explicit inclusion

`--include-unscanned <member path>=<sha256>` includes one omitted optional file without scanning it. `<sha256>` is the file's SHA-256 digest as 64 lowercase hexadecimal characters, as listed for the file in the report's `omitted` entries.

each value is parsed before anything else: it is split at its last `=`. the part after it must be exactly 64 lowercase hexadecimal characters, and the part before it must be a non-empty member path. a path may itself contain `=`. only the path is scanned, by itself and never together with the digest. scanning it only decides how the path is printed; it adds no finding, since a member path in the snapshot is scanned as a name anyway. a value that cannot be parsed is a usage error whose diagnostic identifies the argument by position, for example `invalid --include-unscanned value (argument 2)`, and never prints its contents.

this is the consent policy:

- consent is per file. the flag names the exact member path, for example `work/artifacts/diagram.png=9c1e…`. it accepts no patterns or directories and may be repeated. consent for one path does not cover the same content at another path.
- there is no blanket bypass. no flag, configuration, or environment variable includes all unscannable files, skips scanning, or disables redaction or the report.
- consent is to the exact bytes. the file is included only if the SHA-256 digest of its content in the exported snapshot equals the digest in the flag. if a later commit replaces the file, rerunning the same command refuses export instead of including content the user did not approve. the warning and the manifest record the digest.
- consent is given only on the command line. export never prompts for it and reads no configuration for it, so the same command gives the same capsule.
- a named path that is not in the snapshot, is a task file, is a session, or is scannable, is a usage error (exit code 2). so is a digest that does not match the file's content; the diagnostic names the path and the actual digest. any change to the content invalidates the consent. a path in these diagnostics is printed in its [redacted form](#scanned-units) if it has a finding. this keeps a stale or mistyped consent from passing unnoticed, and no capsule is written.
- every file included this way prints a warning on standard error, even with `--json`: `warning: included without scanning: <path> (<size> bytes, sha256 <digest>). it may contain secrets.` `<path>` is the [redacted form](#scanned-units) if the name has a finding. the report lists it in `unscanned`, and `capsule.json` lists it in `redaction.unscanned`.

## history

the maintainer decision is: "Do not silently include unscannable history content. History findings must fail export, not rewrite history."

the history encoding is decided in [ADR-0011](../docs/adr/0011-capsule-history-encoding.md) and specified in [CAPSULE.md](CAPSULE.md#history). these rules apply to everything it carries:

- every text field of every included commit is scanned: the message including trailers, the identities, and any other metadata the encoding carries. so are ref names, the paths in every included tree, and every included blob.
- every finding in history is blocked. history is never redacted, rewritten, or partly included. the report names the commit and, where it applies, the path and line, or the field (`message`, `ref`, `path`).
- a history blob that is not scannable fails export, even if a file with the same content is included with `--include-unscanned`: that consent covers the work snapshot only. a blob is never dropped from history. so a task whose history contains an unscannable file can be exported only without history.
- the remedy is to export without history, or to correct the source and use a separate, explicit history rewrite. erga does not offer to rewrite history during export.

## `--fail-on-findings`

- every finding becomes blocked, wherever it is. the run still scans everything and reports every finding, so that the user can correct the sources in one pass.
- omitted files are not findings. `--fail-on-findings` does not fail on them, but the report always lists them.

## report

export always produces a redaction report, on success and on refusal. the report states the rules version, every finding, every omitted file, every file included without scanning, and the limitation notice.

a finding's location never contains matched content. it is the member path or history location and a 1-based line number in the unit as scanned. for a JSON Lines session, the line is the record's line. for a block that spans lines, it is the first line. the report never includes the value, an excerpt, its length, a hash or other derivative of it, or the column of a match. a path or ref name that itself contains a finding is reported in its [redacted form](#scanned-units), with `field: "path"` or `field: "ref"`. the same redacted form is used for that name in `omitted`, `unscanned`, `refusals`, and every warning.

findings are ordered by location: work snapshot and artifact members, `HANDOFF.md`, sessions, `capsule.json`, then history in the order the encoding stores commits. within a unit, by line, then by rule order in the table. members are ordered by path in ascending byte order.

### text form

the report is written to standard error. paths and other untrusted names have terminal control sequences escaped, as in [AGENT.md](AGENT.md#normalized-session).

```
redaction rules 1: 3 findings (2 redacted, 1 blocked), 1 omitted, 1 included without scanning
redacted  work/notes.md:12  github-token
redacted  sessions/s_01JD6X4A1B2C3D4E5F6G7H8J9K.jsonl:40  bearer-token
blocked   history 3f1c9a2… work/config.env:3  secret-assignment
omitted   work/artifacts/trace.bin  not-text  1024 bytes  sha256 5d2b…
unscanned work/artifacts/diagram.png  48213 bytes  sha256 9c1e…
notice: redaction rules 1 detect only the formats they list. they cannot find every secret or sensitive value. review the capsule before you share it.
```

the text form is not a stable interface.

### JSON form

with `--json`, export writes one JSON object to standard output, on success and on a refusal caused by a blocked finding, by an unscannable task file, session, or history blob, or by `limit-after-redaction`. its `redaction` member is the report object. other failures, such as a usage error, an integrity failure, or an I/O error, follow the general rule in [CLI.md](CLI.md#output-and-exit-codes) and write nothing to standard output. the rest of export's JSON result is specified with the capsule CLI ([#154](https://github.com/erga-sh/erga/issues/154)).

```json
{
  "rules_version": "1",
  "written": false,
  "counts": { "findings": 3, "redacted": 2, "blocked": 1, "omitted": 1, "unscanned": 1 },
  "findings": [
    { "path": "work/notes.md", "line": 12, "rule": "github-token", "action": "redacted" },
    { "path": "sessions/s_01JD6X4A1B2C3D4E5F6G7H8J9K.jsonl", "line": 40, "rule": "bearer-token", "action": "redacted" },
    { "commit": "3f1c9a2…", "path": "work/config.env", "line": 3, "rule": "secret-assignment", "action": "blocked" }
  ],
  "omitted": [
    { "path": "work/artifacts/trace.bin", "reason": "not-text", "size": 1024, "sha256": "5d2b…" }
  ],
  "unscanned": [
    { "path": "work/artifacts/diagram.png", "size": 48213, "sha256": "9c1e…" }
  ],
  "refusals": [],
  "notice": "redaction rules 1 detect only the formats they list. they cannot find every secret or sensitive value. review the capsule before you share it."
}
```

| field | meaning |
|---|---|
| `rules_version` | the rules version used |
| `written` | whether a capsule was written |
| `counts` | totals; `findings` is `redacted` plus `blocked` |
| `findings` | every finding, in report order. `path` is a member path, or a path in the commit for history. `commit` is present for history. `field` is present instead of `line` when the finding is in a name, a JSON object key, a commit message (`message`), or a ref name (`ref`); a key finding also has `line` |
| `omitted` | optional files left out, with `reason`, size, and SHA-256, so that a user can give [explicit consent](#explicit-inclusion) to that exact content |
| `unscanned` | files included with `--include-unscanned`, with size and SHA-256 |
| `refusals` | content that prevented export other than findings: `{ "path" or "session" or "commit", "reason" }`, with `line` for `limit-after-redaction` |
| `notice` | the limitation notice |

every array is present and may be empty. fields may be added within a major version, as for any JSON output.

### limitation notice

every export prints the notice on standard error, including with `--json`, on success and on refusal:

```
notice: redaction rules <version> detect only the formats they list. they cannot find every secret or sensitive value. review the capsule before you share it.
```

the scanning limitations behind it, which this document and the user documentation state:

- only the listed formats are detected. other secrets, personal data, and proprietary content pass unchanged.
- secret assignments with low-entropy or short values are not detected.
- escape sequences in text units, including JSON files that are not JSON-aware units, are not decoded. encoded, compressed, split, or obfuscated values are not detected.
- omitted files are not in the capsule, and files included with `--include-unscanned` were not scanned.

## exit codes

capsule export uses the codes in [CLI.md](CLI.md#output-and-exit-codes):

| exit code | redaction outcome |
|---|---|
| 0 | the capsule was written. findings may have been redacted and optional files omitted; the report lists them |
| 1 | no capsule was written: a blocked finding, an unscannable task file, session, or history blob, a schema or session-limit failure after redaction, or an integrity failure |
| 2 | usage error, including an invalid `--include-unscanned` value or a digest that does not match |
| 3 | no erga repository was found |

## test fixtures

- fixtures use synthetic secrets only. never use a real credential, including a revoked one, and never copy one from a transcript or a log.
- build token-shaped fixture values in the test from fragments (for example, a prefix and a generated body) instead of storing complete token-shaped strings in the repository. this keeps the repository from containing values that look real to other scanners, including push protection, and keeps them out of erga's own capsules.
- each rule has positive and negative cases, including each boundary: the alphabet boundary, minimum lengths, the entropy threshold, placeholders, and unterminated key blocks.
- the tests cover:
  - determinism: two runs over the same input give identical capsule bytes and identical reports.
  - no leakage: no fixture secret value, and no part of one beyond its fixed rule prefix (such as `ghp_`), appears in standard output, standard error, the report, or the capsule.
  - JSON validity: redacted `capsule.json`, task files, and sessions are valid JSON and JSON Lines, records without findings are byte-identical, and escaped secrets are found.
  - idempotence: rescanning a redacted capsule gives no findings.
  - marker text: a value made only of valid markers is not a finding; `PASSWORD=x/` directly followed by a synthetic `ghp_` token with a low-entropy body redacts only the token, and rescanning the result gives no finding; `https://user:[REDACTED:url-credentials]extra@host.example` and a marker with an unknown rule id are findings.
  - secret-bearing names: an optional binary file whose name contains a synthetic token blocks export, and its name appears only in redacted form in the finding, the omission entry, and every warning, in both report forms.
  - growth: a session record just under the line bound whose markers push it over the bound is refused with `limit-after-redaction` and no capsule is written.
  - overlap: a `PASSWORD=` value that runs into a private key begin marker on the same line is reported under both rules, and one merged marker removes the whole key block and the value.
  - limits: CRLF line endings, invalid UTF-8, NUL bytes, a line over 4 MiB, and an oversized file.
  - binaries: an omitted optional file, an unscannable task file and session that fail export, and `--include-unscanned` with its warning, manifest entry, and usage errors, including a file replaced in a later commit so that the approved digest no longer matches, a path containing `=` and an assignment-like name such as `work/artifacts/PASSWORD=<sha256>` (a valid value that gives no finding), and a malformed value whose contents never appear in the diagnostic.
  - history: a finding in a blob, a message, a ref name, and a path fails export and leaves the repository unchanged.
  - `--fail-on-findings`: every finding is reported and no capsule is written.
  - integrity: a corrupted object or session revision fails export without repair.
