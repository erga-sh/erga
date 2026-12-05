# code snapshots

status: draft. this specification follows [ADR-0004](../docs/adr/0004-relationship-to-source-code.md) and the [M2 prototype findings](https://github.com/erga-sh/erga/pull/91). sections marked proposed require maintainer approval before M3 implementation.

## capture and isolation

a snapshot records two layers of one Git checkout:

- the **staged tree** records the source index's staged paths, object IDs, and Git modes. an intent-to-add entry records no staged content.
- the **working tree** starts from that staged tree, then records additions, edits, and deletions as Git would stage them with `git add --all`, subject to the exclusion and conversion rules below. it includes eligible untracked files. Git ignores apply to untracked paths, so an ignored path already staged or tracked in the staged tree can still be captured. a staged deletion and a new untracked replacement at the same path remain distinct.

erga must use the `git` executable and an isolated index. capture must leave the user's working tree, index (including its bytes), branches, and `HEAD` untouched in every worktree. capture may add objects and create a ref in the snapshot namespace in the code repository. it must not write snapshot contents to the erga store, run hooks or external helpers such as filter drivers and filesystem monitors, or start Git maintenance. capture is local and must not fetch, push, or upload anything. inherited Git environment variables must not redirect capture to another repository, index, or object store.

the staged and working trees must remain independently readable so recovery can reproduce the staged/unstaged split. they represent Git content and modes. index flags, stat data, and other index bookkeeping are outside the format. unresolved merge and skip-worktree entries in the included paths make capture fail. this includes sparse indexes with such entries. see `TestSnapshotPreservesCheckout` and the index-entry checks in the [prototype](../internal/code/snapshot_test.go).

### privacy and Git rules

erga must exclude any entry whose path contains a component equal to `.erga`, case-insensitively, at any depth and in both layers. apply the exclusion to the entry and its descendants before any snapshot object is written. erga must never read reserved files for blob creation, even if they are staged, tracked, force-added, or unignored. `erga init --no-exclude` changes the init convenience rule only. the exclusion also covers a symlink or gitlink named `.erga`.

raw and normalized transcripts that erga captures must never enter either Git object store. snapshotting must neither copy transcripts to the erga store nor include them from `.erga/` in code Git objects, even unreachable ones. existing objects created by the user's independent Git commands remain subject to normal Git lifetime rules. text independently copied into source or task files is governed by those files' normal workflow. see the [threat model](../docs/THREAT_MODEL.md#what-is-never-committed-or-shared), [#65 Q2](https://github.com/erga-sh/erga/issues/65#issuecomment-7436846159), and [#86 A7 and B1](https://github.com/erga-sh/erga/issues/86).

for eligible paths, erga must honor Git's native ignore precedence, including `.gitignore`, `info/exclude`, and the effective `core.excludesFile` from repository, global, and system configuration, with Git's XDG default when unset. attributes must also follow Git's precedence, including `.gitattributes`, `info/attributes`, system attributes, and the effective `core.attributesFile` or its XDG default. resolve effective paths in a read-only Git query and preserve Git's home and XDG resolution. object-writing commands must keep unrelated global and system configuration isolated. if the effective paths cannot be resolved, capture must fail.

for the working tree, use Git's built-in conversions, including line endings and Git's file mode handling. external clean and process filters must stay disabled, including filters configured as required. the staged tree reuses existing Git objects. see `TestSnapshotNeverWritesErgaContents` and `TestSnapshotUsesUserIgnoreAndAttributes` for the whole-object-store scans and the conversion checks in the [prototype integration tests](../internal/code/snapshot_integration_test.go).

### Git variants

- **linked worktrees:** use the selected checkout's index, `HEAD`, and working files. write into the common Git object store and ref namespace. linked worktrees share repository hints and refs but have separate checkout state. see `TestSnapshotLinkedWorktreeAndIdentity`.
- **shallow clones:** capture uses local objects and must succeed without deepening a shallow clone when all needed objects exist. a shallow boundary is not a root commit. see `TestSnapshotShallowClone`.
- **submodules:** record the staged and working gitlink IDs in their respective superproject trees. nested dirty or untracked files are outside the snapshot. the superproject ref does not retain gitlink targets in the submodule's store. see `TestSnapshotSubmoduleGitlinks`.
- **Git LFS (proposed):** if a regular file eligible for addition to the working tree has effective `filter=lfs`, decline the whole snapshot before writing snapshot objects. this includes a materialized file and a file that appears to be a pointer. staged pointers can be reused as existing blobs when capture does not need to add an LFS-managed working file. erga must never run LFS filters, write into the LFS store, fetch LFS payloads, or put materialized LFS payloads into Git as a fallback. `TestSnapshotLFS` demonstrates the reason for the guard: bypassing a filter preserves a staged pointer but can turn a materialized working file into an ordinary Git blob.

the named tests are in the [prototype integration tests](../internal/code/snapshot_integration_test.go).

## object layout and code reference

the snapshot ref points to a commit holding the working tree. its sole parent is a parentless commit holding the staged tree. the base Git commit is recorded separately in the code reference and is outside the snapshot's ancestry. a snapshot therefore retains both captured layers without pinning base history. see `TestSnapshotRefRetainsObjectsUntilDeleted` in the [prototype integration tests](../internal/code/snapshot_integration_test.go).

erga must create a unique direct ref under `refs/erga/snapshots/<id>`, with an opaque single-component ID. creation must fail on collision and must not overwrite an existing ref. erga must not create a snapshot reflog.

**reference encoding (proposed).** use the existing [version 1 trailers](CORE.md#commit) for base commit, branch, dirty flag, remote and root hints, and relative checkout path. from M3, set the optional `Erga-Code-Snapshot` trailer (the code reference's `snapshot` field) to the working commit's full Git object ID in that repository's object format. the local ref retains the object and may be deleted independently of the metadata. older commits without the trailer keep their meaning. a detached checkout has no branch value. an unborn checkout has no base value.

**availability (proposed for snapshots).** keep [recoverability and availability](CORE.md#code-reference) separate. a dirty reference with a snapshot remains recoverable after local objects are lost, but its availability becomes false if either snapshot commit, tree or required blob is missing, or a recorded base commit or its tree or files are missing. the check uses local objects, without fetching or requiring earlier base ancestry. absence of a base on an unborn branch does not prevent a complete snapshot from being available. availability is scoped to the superproject and gives no guarantee that submodule targets or LFS payloads exist. the reference-only rules still apply when there is no snapshot.

## identity and mapping

use the code reference's `Erga-Code-Path` relative to the erga repository and its identity hints as defined by [CORE](CORE.md#code-reference) and [ADR-0004](../docs/adr/0004-relationship-to-source-code.md#identity). a path is a location hint. strip credentials, queries, and fragments from remote hints and normalize equivalent Git remote spellings, such as SSH and HTTPS spellings for the same host and repository. a shallow boundary cannot supply a root hint. forks can share roots, remotes can change, and linked worktrees can share both hints. check location first, then identity hints. if the target is missing or ambiguous, report that and refuse to guess.

**verification and mapping (proposed).** before any operation that could change or discard code, require a uniquely identified checkout. without explicit user confirmation, require the recorded base commit to be present and at least one recorded true root to match. a path, remote, or shared root alone cannot authorize a change. reuse the local JSON string `code.path` as the mapping target. resolve a relative value from the directory containing `.erga`, following [CLI configuration](CLI.md#erga-config). to override failed or ambiguous identity verification, the user must explicitly confirm that target checkout for the reference involved. an existing `code.path` alone supplies a candidate and does not authorize applying imported history. store no mapping in shared history. mapping does not waive object availability checks.

`TestSnapshotLinkedWorktreeAndIdentity` and `TestSnapshotShallowClone` in the [prototype integration tests](../internal/code/snapshot_integration_test.go) demonstrate why locating a checkout and verifying its identity are separate operations.

## retention and cleanup

Git garbage collection must retain both snapshot commits and their trees and blobs while the snapshot ref exists. deletion removes only the selected direct ref under `refs/erga/snapshots/`, with its expected old object ID as a guard against deleting a changed ref. ordinary Git reachability governs the remaining objects. other refs, reflogs, and Git's grace periods can keep objects after deletion. erga must not run pruning or promise secure erasure. existing code references are immutable and may become unavailable after deletion. see `TestSnapshotRefRetainsObjectsUntilDeleted` in the [prototype integration tests](../internal/code/snapshot_integration_test.go).

**listing and retention policy (proposed).** M3 provides `erga code snapshot list` and `erga code snapshot rm <ref>` for the selected local code repository. listing returns full snapshot ref names and working commit IDs, including refs no longer referenced by erga commits. removal requires one exact, listed-format ref name and must refuse symbolic refs and names outside the snapshot namespace. erga must retain refs until explicit deletion. age, task deletion, and loss of reachability in the erga store do not authorize cleanup. deletion can affect checkpoints in other worktrees or erga repositories using the same code store.

## moving checkouts and failures

**concurrent capture (proposed).** a snapshot is an observation of a live checkout. erga must compare the selected checkout, `HEAD` (including its symbolic target), and index before capture and before publication. it must discard the result on an observed change or on a detected change to an included file or a rule used during capture. eligibility and conversion must use the same observed ignore and attribute rules as the LFS guard. erga must not lock or edit the user's index, freeze the checkout, or claim a point-in-time guarantee for working files. users who need that guarantee must stop writers while capturing. the prototype reads the layers separately and demonstrates isolation against a stable checkout.

publish the retention ref only after both layers have been built. verify the ref target and required local objects before attaching the trailer. erga's snapshot removal and capture publication must be coordinated per common code repository until the erga commit records its reference. external Git does not participate in this coordination. forced immediate pruning during capture can race object publication, as [#91](https://github.com/erga-sh/erga/pull/91) records. treat detected loss as capture failure. objects written during a failed capture can remain until ordinary Git collection. if the erga commit fails after ref publication, remove only the ref that this attempt created, guarded by its expected target. if cleanup fails, the ref remains listable.

**capture failure (proposed).** when an M3 checkpoint or handoff cannot capture a snapshot because of an unsupported index, LFS, a detected race, or another capture error, report the reason and continue with a valid code reference without a snapshot where possible. omit the reference if its metadata cannot be read consistently. never attach a partial snapshot.

if Git is missing or unusable, warn and continue without a code reference where safe, including when making an erga commit. commands explicitly requesting code work, such as listing or removing snapshots or recovery with `--code`, must fail without changing code. erga-only operations require no Git installation. see [ADR-0004](../docs/adr/0004-relationship-to-source-code.md#rules-for-every-phase) and `TestGitUnavailable` in the [code reference tests](../internal/code/code_test.go).

## milestones

- **M2:** specifies and prototypes snapshots. no commit writes snapshot trailers.
- **M3:** enables local snapshots by default for dirty checkpoint and handoff commits. `erga config code.snapshots false` disables capture. snapshots travel only by explicit request.
- **M4:** `--code` on restore, reset, and switch can use the two layers to reconstruct the staged and working state. the recovery spec defines overwrite permissions, ordering, and partial failures. a dirty checkout must be refused by default, even if its changes already have a snapshot.
- **M5:** explicit snapshot transfer belongs to the code-side sharing design in ADR-0004.
