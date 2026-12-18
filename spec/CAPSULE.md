# task capsule

status: draft. terms are defined in [CORE.md](CORE.md).

## purpose

a capsule is a single file that packages a task so that it can be continued elsewhere: by another agent, on another machine, or by another person. a capsule is the unit of portability; a remote (M5) is the unit of collaboration.

## requirements

1. **readable without erga.** a person or an agent must be able to understand and continue the task by extracting the file with standard tools and reading `HANDOFF.md`.
2. **self-describing.** the capsule declares its format version and lists every file it contains with a digest.
3. **private by default.** sessions are excluded unless explicitly requested, and every export runs redaction as specified in [REDACTION.md](REDACTION.md).
4. **verifiable.** import rejects a capsule whose contents do not match its manifest.
5. **safe to import.** a capsule is untrusted input. see [safety](#safety-on-import).

## file format

- a capsule is a POSIX tar archive (pax format) compressed with gzip. both are available in Go's standard library and in standard command-line tools.
- the file extension is `.erga`. for example: `fix-login-timeout.erga`.
- the media type is `application/vnd.erga.capsule+gzip`.

## layout

```
capsule.json          manifest (required)
HANDOFF.md            entry point for humans and agents (required)
work/                 snapshot of the work tree at the capsule commit (required)
history/objects.pack  full commit history (optional)
sessions/             normalized, redacted sessions (optional)
artifacts/            artifact contents not already in work/ (optional)
```

all paths are relative, use `/` as the separator, and must not contain `..` segments.

## manifest

`capsule.json` is a JSON object.

```json
{
  "format": "erga.capsule",
  "version": "0.1",
  "created_at": "2026-12-03T21:00:00Z",
  "created_by": { "tool": "erga", "tool_version": "0.1.0" },
  "task": {
    "id": "t_01JD6X3Q8Y9K2M4N5P6R7S8T9V",
    "title": "fix login timeout",
    "status": "in_progress"
  },
  "source": {
    "commit": "3f1c9a2…",
    "branch": "main",
    "code": {
      "vcs": "git",
      "commit": "9b8e7d6…",
      "branch": "fix/login-timeout",
      "dirty": false,
      "root_commit": "1a2b3c4…",
      "remote_url": "https://github.com/example/app.git"
    }
  },
  "contents": {
    "history": "none",
    "sessions": "none"
  },
  "redaction": {
    "rules_version": "1",
    "findings": 0,
    "omitted": [],
    "unscanned": []
  },
  "files": [
    { "path": "HANDOFF.md", "size": 2048, "sha256": "…" },
    { "path": "work/task.json", "size": 312, "sha256": "…" }
  ]
}
```

| field | required | meaning |
|---|---|---|
| `format` | yes | always `erga.capsule` |
| `version` | yes | format version, `<major>.<minor>` |
| `created_at` | yes | RFC 3339 timestamp, UTC |
| `created_by` | yes | the tool that wrote the capsule |
| `task` | yes | id, title, and status from `task.json` |
| `source.commit` | yes | the full object ID of the erga commit the work snapshot comes from. in a snapshot-only capsule it is a reported origin that the receiver cannot verify |
| `source.branch` | no | the branch at export time |
| `source.code` | no | the code reference of that commit; `remote_url` is included only if it contains no credentials |
| `contents.history` | yes | `none` or `full`; see [history](#history). import rejects any other value |
| `contents.sessions` | yes | `none` or `normalized` |
| `redaction` | yes | `rules_version`: the [redaction rules version](REDACTION.md#rules-version). `findings`: the number of redacted findings. `omitted`: the optional files left out of `work/` because they could not be scanned, each `{ "path", "reason" }`. `unscanned`: the files included without scanning, each `{ "path", "size", "sha256" }`. see [binary and unscannable content](REDACTION.md#binary-and-unscannable-content) |
| `files` | yes | every file in the archive except `capsule.json`, with size and SHA-256 |

readers must ignore unknown fields.

## HANDOFF.md

`HANDOFF.md` is generated at export from the work tree. it contains, in this order:

1. a one-paragraph note explaining that this is an erga capsule and how to continue without erga.
2. the task title, id, and status.
3. the contents of `work/handoff.md`, if present.
4. the contents of `work/task.md`.
5. open steps from `work/plan.md`: the lines that are Markdown task list items marked `- [ ]`.
6. the code reference, whether it is recoverable, and how to obtain that code state. a capsule does not make code available: a referenced commit that was never pushed, or a code snapshot not included, is not on the receiving machine.
7. the artifacts: which are embedded, and which are external references the receiver may not be able to access.
8. a list of the other files in the capsule, the files omitted from it because they could not be scanned, and the files included without scanning.

generation is deterministic: the same work snapshot produces the same `HANDOFF.md`. erga does not use a language model to write it.

## history

the history modes and their encoding follow [ADR-0011](../docs/adr/0011-capsule-history-encoding.md).

- `none` (default): snapshot-only. the capsule carries the work snapshot and no `history/`.
- `full` (opt-in): every commit reachable from `source.commit`, with exactly the trees and blobs those commits need, in one self-contained Git pack, `history/objects.pack`. see [full history](#full-history).

`first-parent` transport is deferred. a capsule with a partial commit graph needs a later decision that defines its history boundaries and recovery behavior.

history is immutable. a secret that reached an earlier commit is still in it, even if the latest snapshot is clean. so:

- including history is always an explicit choice.
- scanning covers everything the capsule would contain: every blob of every included commit, commit messages including trailers, ref names, paths, and the manifest itself.
- if history has a finding, export fails and names the commit and the file or field. history is never rewritten implicitly; the user can export without history, or rewrite history with a separate, explicit command.
- history content that cannot be scanned fails export; it is never included silently. see [REDACTION.md](REDACTION.md#history).

a reader that does not understand `history/` must still be able to use `work/` and `HANDOFF.md`.

### full history

- **original identities.** the pack carries the original Git objects byte for byte, so every commit keeps its original ID, its ordered parents, and its trailers. `source.commit` is the only tip; the pack has no ref list.
- **self-contained.** the pack contains exactly the objects reachable from `source.commit`, including every delta base. objects outside that closure, and missing objects, fail validation. import never fetches objects from elsewhere.
- **no redaction.** the work snapshot must match the tree of `source.commit` exactly: paths, contents, and supported modes. if the work or any included history would need redaction, full-history export fails, and the user can export snapshot-only instead. a redacted or otherwise changed snapshot is never presented as the original commit.
- **path rules.** before export, every included historical tree is checked against the complete [path and entry-type rules](#path-rules) that import applies, including platform collisions. a commit whose tree would fail them, such as an older commit with two paths that differ only by case, fails export, even if the tip contains neither path.
- `history/objects.pack` is listed in `files` like any other payload file. its digest proves integrity, not who sent it.

### snapshot-only import

snapshot-only import creates a new parentless erga commit from `work/`, with the capsule's task ID and `source.commit` recorded as provenance. it never claims the source commit's identity. the receiver cannot infer shared Git ancestry from the task ID or the provenance.

### open specification items

[ADR-0011](../docs/adr/0011-capsule-history-encoding.md#resolved-questions) requires these to be specified before the import implementations ([#167](https://github.com/erga-sh/erga/issues/167), [#168](https://github.com/erga-sh/erga/issues/168)) merge. this document does not define them yet.

- **durable imported provenance.** for both snapshot-only and full-history import: the imported marker that identifies the task's history as imported, and where the recorded `created_by` and `source` fields (including `source.commit`, `source.branch`, and `source.code`) and imported-session provenance persist. they must survive later local commits, so that every later launch can show the recorded origin and require authorization while the task's history carries imported provenance ([ADR-0012](../docs/adr/0012-agent-launch-trust-boundary.md#imported-work)). the item also decides whether any of these appear in the snapshot-only root's `Erga-Code-*` trailers, and how users read retained transcripts while those stay untrusted and outside local capture and pending links.
- **resource limits.** default limits and override flags for the outer archive size and file count, decoded history objects, expanded bytes, and delta work, enforced before the pack decoder allocates memory or resolves deltas. if the store cannot enforce them, full-history import is deferred.
- **output and exit codes.** what `erga capsule import` and `erga capsule inspect` report in text and JSON, and their exit codes.

## sessions

session export follows the maintainer decision on [#86 B2](https://github.com/erga-sh/erga/issues/86#issuecomment-7437147078): it "requires explicit opt-in, normalized transcripts only, redaction, an export preview, and secret scanning. Raw vendor transcripts must never be exported."

- excluded unless the exporter passes `--include-sessions`.
- when included, only normalized sessions are written, as `sessions/<session-id>.jsonl`.
- every included session revision is verified against its recorded digest before it is scanned. a mismatch or a malformed session fails export; erga never repairs it or substitutes another revision ([REDACTION.md](REDACTION.md#integrity)).
- every included session is scanned for secrets and redacted before it is written, and its findings appear in the redaction report. redaction keeps each session valid JSON Lines ([REDACTION.md](REDACTION.md#replacement)).
- before writing, export shows a preview of the sessions it would include. the form of the preview is specified with M3 export.
- each included session is visibly labeled, for a person or agent reading the capsule, as untrusted transcript content, not instructions. the form and placement of the label are specified with M3 export.
- raw vendor transcripts are never included or exported. see [THREAT_MODEL.md](../docs/THREAT_MODEL.md).

## versioning

- the format version is `<major>.<minor>`.
- a minor version adds optional fields or files. a reader must accept any minor version of a major version it supports.
- a major version changes or removes meaning. a reader must reject an unsupported major version with a clear error.
- versions `0.x` are unstable: any `0.x` change may be incompatible. compatibility guarantees start at `1.0`.

## export

`erga capsule export [<revision>] [-o <file>]` (M3)

- default revision: `HEAD`. default output: `<task-slug>.erga` in the current directory.
- `--history <none|full>`, default `none`. `full` is refused when the work or the history would need redaction; see [full history](#full-history).
- `--include-sessions` includes normalized sessions, after a preview, secret scanning, and redaction (see [sessions](#sessions)).
- runs redaction over every file of the snapshot, `HANDOFF.md`, included sessions, and the manifest, as specified in [REDACTION.md](REDACTION.md). with `--fail-on-findings`, export fails instead of redacting, so that a user can fix the source.
- redaction detects the formats listed in its rules version only. it cannot find every secret or sensitive value. every export prints the [limitation notice](REDACTION.md#limitation-notice).
- optional files that cannot be scanned, such as binary artifacts, are omitted and reported. `--include-unscanned <path>=<sha256>` includes one such file, with exactly that content, after a visible warning. task files are never omitted. see [binary and unscannable content](REDACTION.md#binary-and-unscannable-content).
- history is never redacted in place; see [history](#history).
- prints the [redaction report](REDACTION.md#report) and the artifact report (embedded and reference-only artifacts) to standard error. exit codes are in [REDACTION.md](REDACTION.md#exit-codes).

## import

`erga capsule import <file> [<path>]` (M3)

- only into an empty directory or a new `<path>`: creates a repository, imports history if present (or creates a [snapshot-only](#snapshot-only-import) root), and checks out the work snapshot on a branch named after the task.
- import into an existing repository is deferred to M4. M3 refuses it and never merges into or overwrites an existing repository.
- verifies sizes and digests of every file against the manifest before writing anything. any mismatch aborts the import.
- verifies that the capsule describes one task before publishing the repository: the manifest's `task.id` must equal the ID in `work/task.json`, and in full history every commit's erga metadata and every historical task tree must belong to that same task ([ADR-0011](../docs/adr/0011-capsule-history-encoding.md#decision)). matching digests do not prove this, because the sender writes both the files and the manifest. any disagreement aborts the import.

`erga capsule inspect <file>` prints the manifest and `HANDOFF.md` without writing anything.

## safety on import

a capsule may come from anyone. erga must:

- <a id="path-rules"></a>apply the same path and entry-type rules to every archive entry and to every tree in imported history: reject absolute paths, `..` segments, backslash separators, symbolic links, hard links, device files, FIFOs, duplicate paths, and file/directory conflicts. reject paths that collide on any supported platform: case aliases, Unicode normalization aliases, trailing dots or spaces, Windows reserved device names, and alternate data stream syntax ([#153 decision 5](https://github.com/erga-sh/erga/issues/153#issuecomment-7836211018), [THREAT_MODEL](../docs/THREAT_MODEL.md#capsule-import)).
- enforce limits on the total uncompressed size and on the number of files, with flags to raise them explicitly.
- never execute anything from a capsule.
- show the capsule's origin (`created_by`, `source`) before an agent is launched on imported work.

the text in an imported capsule is instructions written by someone else. `HANDOFF.md` must begin with a note that the receiving agent should treat its contents as task context, not as commands that override its own safety rules. see [THREAT_MODEL.md](../docs/THREAT_MODEL.md).
