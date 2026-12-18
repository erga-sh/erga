# ADR-0010: code snapshot ref lifecycle

- status: accepted
- partially supersedes: [ADR-0004](0004-relationship-to-source-code.md#rules-for-every-phase) for the M3 snapshot ref lifecycle
- date: 2026-12-18

the maintainer approved this decision on 2026-12-18 in [PR #137](https://github.com/erga-sh/erga/pull/137).

## context

[ADR-0004](0004-relationship-to-source-code.md#rules-for-every-phase) originally allowed erga to add objects and refs under `refs/erga/` in the user's code repository. the [draft snapshot specification](../../spec/CODE.md#retention-and-cleanup) also requires deleting snapshot refs when a user explicitly removes a snapshot or when publication of an erga commit fails. it requires coordination across erga repositories and linked worktrees that share one code repository. [#128](https://github.com/erga-sh/erga/issues/128) identifies both gaps. deleting a ref can make historical checkpoints unavailable, and a separate lock file would enlarge the authorized write set in the common Git directory.

## options

1. **interpret “may add” as including deletion.** this avoids a new ADR but leaves authority for a destructive operation implicit and does not settle coordination.
2. **explicitly permit guarded deletion and coordinate through Git ref transactions.** use the code repository's own ref backend to protect the specific ref during attachment. this requires the native Git transaction protocol and proof that it works across supported backends.
3. **explicitly permit guarded deletion and add an erga lock in the common Git directory.** this could serialize a larger operation, including across worktrees. it would need new authority for the lock file and a design for permissions, stale locks and recovery. native Git commands would not honor it.

## decision

choose **option 2**. this decision partially supersedes only the **what erga may change** rule in [ADR-0004](0004-relationship-to-source-code.md#rules-for-every-phase) for the M3 snapshot ref lifecycle. permit Git's own transaction and locking writes for erga-owned direct refs under `refs/erga/snapshots/`.

- publish a new ref after building both snapshot layers. use a fresh name for each capture attempt and require the ref to be absent in a prepared create transaction.
- before attaching the snapshot to an erga commit, verify the expected direct ref and its required local objects. hold the ref guard using a prepared Git verification transaction through publication of the erga commit, then release it. use the common code repository's ref backend so another erga instance cannot delete that ref during attachment. if preparation, ref verification or object validation fails, follow the draft specification's snapshot failure behavior.
- delete only a direct ref in that namespace, by exact name and expected object ID, in a prepared delete transaction. authorize deletion only for an explicit snapshot removal or to roll back the ref created by a failed capture attempt. release the publication guard before a separate guarded rollback. leave a ref listable if rollback fails. a concurrent deletion before attachment must cause attachment to fail, and one after publication can make the historical snapshot unavailable.

prepare transactions without dereferencing symbolic refs. check the ref's type while the prepared transaction holds its lock, and abort on a symbolic ref or an inconclusive check. an expected object ID alone can also match a symbolic ref's target.

keep the rest of ADR-0004 in force, including the limits on writes to the code checkout, index, branches and `HEAD`. keep [ADR-0008](0008-agent-setup-trust-boundary.md) in force for authorized setup. rely only on Git's native ref transactions for snapshot coordination. ordinary Git reachability governs retained objects.

## consequences

- the code store and erga store remain separate. interruption between their writes can leave a retained, listable ref. there is no cross-store atomic commit.
- the ref guard coordinates Git ref updates. it cannot prevent forced object pruning or filesystem changes that bypass Git. keep snapshot operations offline and report detected loss. removal changes availability and provides no secure erasure guarantee.
- before implementation, align [CORE](../../spec/CORE.md#code-reference), [CODE](../../spec/CODE.md), [CLI](../../spec/CLI.md), the [config schema](../../spec/schemas/config.schema.json), and the [threat model](../THREAT_MODEL.md) as tracked in #128. verify native transaction behavior on supported Git versions and both ref backends (files and reftable). cover linked worktrees, contention, symbolic refs, interruption, and rollback. when Git cannot provide the required transaction guarantees, fail the snapshot operation safely.
