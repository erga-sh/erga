# ADR-0013: deferred hook capture

- status: proposed
- date: 2026-12-18

## context

[`erga capture --hook`](../../spec/CLI.md#erga-capture) must not block the agent. the [hook limits](../../spec/AGENT.md#limits-and-hook-exit-status) set a 200 ms caller budget and a 150 ms cooperative worker deadline. within that deadline the worker reads the payload, acquires the [repository lock](../../spec/CORE.md#concurrency), validates and normalizes the transcript snapshot, and publishes the revision and its pending link with one atomic catalog replacement. hook mode always exits 0. a timeout leaves the previous capture in place, never starts a background retry, and is reported only as a content-free diagnostic on standard error. manual capture is the documented recovery.

[#126](https://github.com/erga-sh/erga/issues/126) asked for timing evidence. the [timing procedure](../hook-capture-timing.md) measured a synthetic Claude Code `SessionEnd` workload at about 16 KiB, 1 MiB, and 16 MiB, with 300 cold and 300 warm attempts per size:

- **startup is small and roughly constant.** caller and worker startup each took about 3.5–5 ms at the median on Linux and on the local Mac, about 8–11 ms on the hosted macOS runner, and about 11–13 ms on the hosted Windows runner ([macOS run](https://github.com/erga-sh/erga/issues/126#issuecomment-7839422705), [hosted run](https://github.com/erga-sh/erga/issues/126#issuecomment-7840515250)).
- **worker execution grows with transcript size.** at about 16 MiB, the median worker execution was about 147 ms on Linux and on the local Mac, which is already at the 150 ms deadline. at about 1 MiB it was about 32 ms on Linux, 39–47 ms on macOS, and 135 ms on Windows.
- **large sessions are never captured by hooks.** at about 16 MiB, 0 of 1,800 hosted attempts and 0 of 600 local macOS attempts published a revision. on the hosted Windows runner, 0 of 600 attempts published at about 1 MiB, and about 4% of attempts timed out even at about 16 KiB.
- the budgets mostly held. no regular-binary sample on the local Mac exceeded 200 ms of caller wall time. on the hosted runners, 9 of 5,400 samples did, with a maximum of 298 ms on macOS at about 16 MiB. what fails at scale is capture, not the non-blocking guarantee.

the result is a silent coverage gap. a long agent session usually grows past a few MiB, and every later hook attempt for it times out. the agent sees only a diagnostic on standard error, and checkpoints then carry no session link unless someone runs manual capture. the 64 MiB hook-mode cap is never reached in practice because the deadline expires first.

the maintainer decided on #126 (decision 5, 2026-12-18) to draft a proposed ADR, without implementation. it evaluates a durable, bounded, owner-only capture marker and minimal deferred processing. the decision sets these constraints:

- the marker identifies the original session, project, task, and capture boundary.
- the ADR defines idempotency, interruption recovery, transcript changes, retention, deletion races, and checkpoint linking.
- it distinguishes queued capture from completed capture.
- stale queued work never silently substitutes another session and never resurrects a removed session.
- the hook latency budgets and the non-blocking guarantee stay unchanged.
- no persistent daemon, general scheduler, or background orchestration.

related constraints from accepted decisions:

- [ADR-0003](0003-storage-architecture.md#sessions): transcripts stay in protected local storage under `.erga/sessions/`, never in either Git store, and are never pushed.
- [ADR-0009](0009-adapter-compatibility.md): hook capture keeps the project authorization check, payload validation, format validation equal to manual import, the non-blocking response, and content-free diagnostics.
- [CORE](../../spec/CORE.md#session): owner-only protections on Unix and Windows, `session rm` without tombstones, and no automatic session retention in M2.
- [threat model](../THREAT_MODEL.md#transcript-storage): stored transcripts are sensitive local plaintext, and diagnostics never contain transcript content.

## options

1. **keep the budgets and document the limits.** state in [AGENT](../../spec/AGENT.md#limits-and-hook-exit-status) that hook capture is best-effort above roughly 1 MiB, and on Windows at any size, and point to manual capture. this needs no new mechanism. the gap remains silent in practice, because agents rarely act on hook diagnostics and users do not know which turns were lost. the documented limit would also depend on the machine.
2. **scale or raise the budgets.** allow a deadline that grows with transcript size, or a fixed budget of seconds. vendors tolerate longer hooks, but every completed turn would block the agent for that long, and lock waits would grow with it. this breaks the non-blocking guarantee that the maintainer kept in force. rejected by the decision.
3. **deferred capture with a durable marker.** the hook records a small, content-free, owner-only marker that names the session, project, task, and capture boundary, and returns. the next erga command that publishes or consumes captures, or an explicit capture command, normalizes and publishes the marked prefix under the repository lock. the hook's remaining size-dependent work is one sequential digest of the transcript prefix, much cheaper than normalization and publication, and no process outlives the command that started it.
4. **let the detached worker continue past the caller's return.** the caller returns at its deadline and the worker finishes the capture on its own. the code already detaches the worker. the remaining work is a background process that can outlive the agent turn and hold the repository lock while the agent's next `erga commit` fails on contention. vendor process-group cleanup and Windows job objects can kill it, and the spec forbids background retries because a killed lock owner needs [manual lock recovery](../../spec/CORE.md#concurrency). this is background orchestration in all but name. rejected.
5. **incremental capture.** keep per-session normalizer state and the last captured offset, so each hook processes only the appended records. this reduces the steady-state cost. the first capture of a large session, a rewrite, or a resume still costs the full transcript. the normalized file digest still covers the whole file unless the revision format changes, and Windows timed out about 4% of the time even at 16 KiB, where size is not the problem. it is a later optimization that works together with option 3. it does not replace it.
6. **protocol-driven capture.** the [work protocol](../../spec/AGENT.md#work-protocol) asks the agent to run `erga capture --latest` before each checkpoint. this needs no hook work. it depends on agent compliance, and `--latest` cannot identify the running session when several runs share a project, which is the association the hook payload provides. it remains a useful manual fallback. it is not a replacement for hooks.

## decision

recommend **option 3**: deferred hook capture with a durable marker, in the **always-defer** form described below. option 5 remains a possible later optimization. option 1's documentation of limits is still needed for the part of the hook path that remains: startup, payload validation, and the marker write.

### hook path

the hook performs the steps that identify what to capture, then records a marker instead of capturing:

1. discover the repository from the invocation directory, read the payload, and resolve the vendor session with the existing [association steps](../../spec/AGENT.md#repository-and-task-association) 1–3: project authorization, project association, and validation of the source file. nothing about these checks changes.
2. without taking the repository lock, read the current task id the same way step 4 reads it, and read the catalog's identity mapping for `(adapter id, SessionRef.Key)` and its [removal generation](#deletion-races). the catalog and `HEAD` are replaced atomically, so each lock-free read sees one consistent version. a capture racing with a task switch is attributed to the task this read observes, in place of the task under the lock.
3. record the capture boundary from the opened, validated source: its identity, its length `L` at opening, and a SHA-256 digest of the prefix `[0, L)`, read through the same validated handle (see [marker contents](#marker-contents)).
4. write the marker atomically to the queue and return.

the hook never takes the repository lock, never normalizes, and never publishes a revision or a pending link. the 200 ms and 150 ms budgets, the exit status rules, the neutral hook response, and content-free diagnostics are unchanged. if the deadline expires before the marker is installed, including while the prefix digest is still being computed, the hook reports a content-free timeout, as today, queues nothing, and leaves at most an unreferenced temporary file. the hook never writes a marker without a complete prefix digest.

the hook does not queue, and it reports a content-free diagnostic, when any of these holds:

- an association check or the task read fails.
- the source already exceeds the 64 MiB hook-mode snapshot cap.
- the queue is full.
- the queue cannot be created or verified with the required protections.

### marker contents

a marker is a small JSON object with a format version. it contains no payload bytes, no transcript text, and no value that is derived from message content, except for the prefix digest below. it records:

| field | purpose |
|---|---|
| format version | reject markers from an unknown format instead of guessing |
| queued time | UTC, used only for expiry |
| adapter id and hook event name | identify the adapter. the event name is used for diagnostics |
| `SessionRef.Key` | the vendor run identity used by the catalog mapping. it identifies the **original session** |
| erga session id or absent | the id that the catalog mapped to this run when the marker was written. absent means the run had no id yet |
| removal generation | the catalog's removal generation at the same lock-free read. it lets processing detect a marker that was planned before a `session rm` it could not see (see [deletion races](#deletion-races)) |
| canonical project root | the project root that association accepted. it identifies the **project** |
| task id | the task current at the lock-free read. it identifies the **task** |
| source path and file identity | the validated, symlink-resolved path, plus the file identity: device and inode, or the Windows volume serial and file index |
| boundary length `L` | the source length observed when the hook opened it. with the next row, it is the **capture boundary** |
| prefix digest | SHA-256 over the source bytes `[0, L)`. it is the evidence that processing captures exactly the bytes the hook observed. it contains no transcript content, like the digests the catalog already stores |

bounds:

- one marker is at most 8 KiB.
- a path or key that would exceed its own limit fails the hook instead of being truncated.
- the queue holds at most 64 markers. the count is checked before writing. concurrent hooks can exceed it only by the number of hooks running at the same moment.
- the values are fixed in the spec, not configurable. see [open questions](#open-questions).

### where markers live

markers live in `.erga/sessions/queue/`. erga session ids start with `s_`, so the name cannot collide with a session directory. this placement keeps markers inside the existing [session protections](../../spec/CORE.md#session): directories `0700`, files `0600`, and the same verified owner-only DACL on Windows. markers are never staged, committed, pushed, or included in capsules.

a marker is created like a session file: as a protected temporary file in the same directory, written, flushed, and atomically renamed to its final name. readers ignore temporary files. a processor removes a temporary file only once it is older than the hook budget by a wide margin, such as one minute, so a hook still writing one is not disturbed.

this write is a deliberate, narrow exception to the [concurrency rule](../../spec/CORE.md#concurrency): the hook adds files to this one directory without the repository lock. it never changes the catalog, the store, the index, refs, or session files. avoiding the lock is the point. lock contention with a running commit is one of the measured causes of hook timeouts.

### processing

processing runs under the repository lock, in the command that holds it. it runs in these commands only:

- **`erga commit`**, including checkpoints and the M3 `handoff` commit. after recovering any leftover commit receipt, and before selecting pending links, the commit processes every queued marker.
- **manual `erga capture`**: before its own capture.
- **an explicit queue command** that processes the queue and reports per-marker outcomes. the working name is `erga capture --queued`. it is the documented recovery and the way to process captures without committing.

read-only commands such as `status`, `log`, `show`, `session list`, and `session show` only read the queue and never process it. `session rm` does not process markers. it removes them (see [deletion races](#deletion-races)). no command starts a background process, and no command processes the queue on a timer.

order and work:

- process markers in ascending boundary order for each session, and sessions in ascending queued time.
- among markers for the same session and task, try the one with the largest boundary first. the hook checks no format, so a larger boundary can fail where a smaller one succeeds, for example when the later hook observed an incomplete trailing record or the larger prefix exceeds a cap. if a marker cannot be captured, record its failure and try the next smaller marker for that session and task. after the first successful capture, retire the remaining smaller markers as superseded. a smaller marker is never retired because a larger one exists, only because a larger one was captured.
- failures that apply to the session as a whole, rather than to one boundary, retire every marker of that session at once with the same reason: `session removed`, `stale after removal`, and `project changed`. a source that is missing or replaced fails each marker's own identity check, so trying the smaller markers costs no normalization.
- each marker is processed with the manual capture path. this means full association, project-root, and source rechecks under the lock, format validation, normalization of exactly the prefix `[0, L)`, and the hook-mode 64 MiB caps for the snapshot and the normalized output.
- there is no wall-clock deadline, as for manual capture today. work is bounded by the queue count and the per-marker caps.
- a command can be interrupted at any point (see [interruption recovery](#interruption-recovery)).

resolving the session at processing:

- **the marker has an erga id.** the catalog must still map `(adapter id, key)` to that same id. if the mapping is absent, or now names a different id, the session was removed, possibly with the run recaptured later. retire the marker as failed with reason `session removed`. never publish to another id and never create a new one.
- **the marker has no id.** first compare its removal generation with the catalog's. a marker from an older generation is retired as `stale after removal` (see [deletion races](#deletion-races)). otherwise, if the catalog now maps the run to an id, use it: it is the same vendor run, not a substitute. if it does not, create a new id under the existing [identity rules](../../spec/AGENT.md#identity-and-local-storage). `rm` deletes every visible marker for the removed run, and the generation check retires the markers it could not see, so a marker that predates a removal never creates an id.
- **the project root differs from the recheck,** for example because the `.erga` directory was copied or moved. retire the marker as failed with reason `project changed`.

publishing: a marker publishes for **its recorded task**, not for the task that is current at processing. pending links are already keyed by task id, and the catalog already holds links for tasks that are not current. this keeps a queued capture on the task where the work happened, like an immediate capture that won the lock before a switch. a changed revision becomes the session's current revision and the pending revision for that task. this follows the existing rules exactly, including that an unchanged digest reuses the record and leaves every pending link as it was.

retiring: after the catalog replacement that publishes a marker's result, delete the marker. the catalog replacement is the success point. marker deletion is cleanup.

### idempotency

- markers are uniquely named. their names include a digest of adapter, key, and task, plus the boundary. two hooks for the same boundary write equivalent content, and either one can win the rename.
- the catalog records, for each session's current revision, the source file identity and boundary it was captured from. manual capture records its opening length in the same way. a marker whose source identity matches and whose boundary is at or below the recorded boundary is **superseded**. it is retired without publishing, so a stale marker can never move a session back to an older revision.
- reprocessing a marker whose result is already published produces the same normalized bytes. that is the [determinism requirement](../../spec/AGENT.md#identity-and-local-storage). the digest is unchanged and nothing is linked again. the [linking table](../../spec/AGENT.md#linking-to-commits) row "unchanged recapture after a commit" applies as written.

### interruption recovery

| interruption | state afterwards | recovery |
|---|---|---|
| hook stops before the rename | at most an orphan temporary file | removed by a later processor once old enough. the turn is not queued. the next hook or a manual capture covers it |
| processor stops before the catalog replacement | the old catalog is authoritative. the marker is still queued | the next processing run starts over |
| processor stops after the catalog replacement, before marker deletion | revision and link published. the marker is still queued | the next run finds the marker superseded, or its digest unchanged, and retires it |
| commit stops after processing, before its ref | processed captures are pending links, as if captured earlier | existing receipt and pending-link rules |
| lock owner killed | existing [lock](../../spec/CORE.md#concurrency) recovery | unchanged. markers are unaffected |

processing never needs more than the existing atomic catalog replacement and the existing cleanup of unreferenced temporary files under the lock.

### transcript changes between marker and processing

the processor captures the marked prefix, not the current end of the file. this keeps the result equal to what the hook would have captured, even after the agent writes later turns, possibly for another task. later turns are covered by their own markers. at processing:

1. the source must exist at the recorded path, have the recorded file identity, and be at least `L` bytes long.
2. the SHA-256 over the bytes `[0, L)` that processing reads must equal the marker's prefix digest. processing computes it over the same stream it normalizes, and compares it before the catalog replacement. a mismatch discards the normalized temporary files.
3. the adapter's existing checks for its vendor's write pattern apply to the prefix, including the rules for an incomplete trailing record at `L`.

if any check fails, retire the marker as failed with reason `source changed` or `source missing`, and publish nothing. this matches the existing rule that a replaced, truncated, or rewritten source fails capture and leaves the previous capture intact. a vendor that compacts or rewrites transcripts in place therefore loses queued boundaries before the rewrite. manual capture of the current file remains available.

the prefix digest makes the guarantee exact. any change to a byte before `L` between the hook and processing, including an in-place rewrite that keeps the identity and the length, fails the marker as `source changed`. a published deferred capture therefore normalizes the same bytes that an immediate capture at hook time would have read. this holds for every adapter, and does not depend on whether a vendor writes only by appending. the Claude Code profile, for example, documents that its writer can append to or replace the file. the existing snapshot checks during one capture still apply on top of it.

### retention and expiry

- a queued marker expires 7 days after its queued time. the next processing run retires it as failed with reason `expired` and does not capture it. a vendor may remove or rotate its transcripts, and an old boundary is unlikely to still describe the file.
- a failed marker becomes a failure record. it contains the marker's identifying fields and a fixed reason code, and never any content. it is kept in `.erga/sessions/queue/failed/` until it is reported by the explicit queue command, or for 7 days, whichever comes first. at most 16 failure records are kept, and the oldest is dropped first.
- markers and failure records are not sessions. their expiry does not introduce automatic session retention, which remains out of scope ([threat model](../THREAT_MODEL.md#deletion-and-retention)).

### deletion races

`session rm <id>` runs under the lock. deleting the markers it can see is not enough. a hook can read the catalog, pause, and install its marker only after `rm` finished. while that marker is still a temporary file, `rm` cannot see it. a marker that carries an erga id is safe, because processing finds the id unmapped. a marker with no id is not safe on its own. for example, a hook reads no mapping for a run and pauses. another capture then creates the mapping, and `rm` removes it. when the hook resumes and installs its marker, the marker names no id, and nothing in the catalog or the queue shows that it predates the removal.

the catalog therefore holds a **removal generation**: a counter that starts at 0 and is incremented by every successful `session rm`. it records no id, key, path, or content. it records only how many removals have happened. every marker records the generation that its hook read together with the identity mapping.

`session rm` then performs these steps before the catalog replacement that is its success point:

1. delete every queued marker and failure record whose `(adapter id, key)` matches the removed entry, or whose erga id equals the removed id. this includes visible markers written before the run had an id.
2. restamp every surviving marker that has no erga id with the new generation, by atomically replacing it under the session protections. `rm` has checked these markers against the removed key, so they are known to be unrelated. markers that carry an id keep their generation, because their id already decides their fate.
3. replace the catalog with the entry removed and the generation incremented.

if `rm` fails after step 1, it reports that queued captures for that session were discarded. a failure after step 2 and before step 3 leaves markers with a generation newer than the catalog's. processing treats a marker newer than the catalog like a current one, and the next successful `rm` brings the catalog generation level with it.

processing decides a marker's fate under the lock, in this order:

- **marker carries an erga id:** if the catalog still maps that id to the marker's `(adapter id, key)`, process it. otherwise retire it as failed with reason `session removed`. it never creates or selects another id.
- **marker has no id, and its generation is at or above the catalog's:** no removal happened after its hook read the catalog. process it. if the catalog now maps the key, because an earlier marker created the id, use that id. otherwise create a new id.
- **marker has no id, and its generation is below the catalog's:** a removal happened after its hook read the catalog, and `rm` did not see the marker. it may describe a run that was removed. retire it as failed with reason `stale after removal`, and do not capture it.

the last rule is deliberately conservative. it can also retire an unrelated first capture whose hook happened to be running during a removal. the next hook event for that run queues a new marker with a larger boundary, and manual capture remains available. an unrelated hook that renames over a marker that `rm` just restamped writes the old generation again. that marker is also retired, with the same remedy. a missed capture is reported and can be repeated. a removed session that comes back cannot be undone.

| race | result |
|---|---|
| marker queued before `rm` | deleted by `rm`. it cannot resurrect the run |
| hook reads the catalog before `rm` replaces it, and installs its marker after `rm` deleted the queue entries | the marker carries the removed id. processing finds the id unmapped and retires it as `session removed` |
| hook reads no mapping, another capture then creates the id, `rm` removes it, and the hook installs its marker afterwards | the marker has no id and the old generation. processing retires it as `stale after removal`. it does not create a new id |
| hook reads the catalog after `rm` replaced it | the marker has no id and the current generation. it is a new hook event after removal, and processing creates a new id. this is the existing documented limitation: a hook can capture a still-active vendor session after removal |
| processing holds the lock when `rm` starts | `rm` exits 1, as today. the processor completes against the catalog it holds |

removal remains free of tombstones. a removed run can be captured again only by a hook event or manual capture after the removal, never by work queued before it.

**task changes:** a marker keeps its recorded task. a task switch neither moves it nor needs to process the queue first. if the recorded task no longer has a branch, the pending link stays inert, exactly like any other pending link for a task that is not current.

### checkpoint linking

- a checkpoint records only **completed** captures. because `commit` processes the queue first, markers present when the commit takes the lock are completed or failed before the commit selects pending links. completed markers for the commit's task are linked by that commit, exactly as if the hook had captured them immediately.
- a commit never writes an `Erga-Session` trailer, a placeholder, or any other reference for queued or failed work.
- a marker installed by a concurrent hook after the commit read the queue stays queued for the next commit. this is the existing row "capture finishes after the agent's checkpoint".
- a failed marker never blocks a commit. the commit succeeds with exit 0, as when a hook capture fails today, and reports each failure on standard error with a content-free diagnostic: session id if known, reason code, and `run erga capture to capture the current transcript`.

### user-visible status

the status vocabulary is **queued**: a marker waits for processing, **completed**: the catalog holds the published revision, and **failed**: a failure record exists.

- `status` adds `queued captures: <n>` and `failed captures: <n>` for the current task. JSON adds matching counts. a queued marker with no session id appears only in these counts.
- `session list` appends ` (capture queued)` or ` (capture failed)` to an entry with a marker or failure record. JSON adds `capture` with the value `completed`, `queued`, or `failed`.
- `session show` labels its header `capture: completed` or `capture: queued`. a queued capture means the shown revision is the last completed capture and newer turns are not yet captured. the shown revision is always a completed capture.
- the explicit queue command prints one line per marker, such as `captured <id>`, `unchanged <id>`, `superseded <id>`, or `failed <id or -> <reason>`, then reports and clears the failure records. it exits 1 if any marker failed, using the manual capture exit codes.
- the hook's own output does not change. successful queueing writes nothing, the same as a successful capture today.

### failure reporting

reasons form a fixed, content-free set: `session removed`, `stale after removal`, `project changed`, `source missing`, `source changed`, `unsupported format`, `size limit`, `expired`, `queue full`, `protection`. diagnostics and failure records name the erga id when one exists, and never include paths inside the transcript, transcript text, payload values, or vendor error text.

## consequences

- hook latency no longer includes normalization, lock waits, or publication. the hook's cost is startup, association, a lock-free task and catalog read, one sequential SHA-256 read of the prefix, and one protected small-file write. only the digest grows with transcript size. SHA-256 uses hardware instructions on the measured amd64 and arm64 runners, and the transcript was usually just written and is likely still in the page cache. even so, the cost of hashing up to the 64 MiB cap has not been measured. a hook that cannot finish hashing within its deadline queues nothing, as today. the [timing procedure](../hook-capture-timing.md) must measure this path on the hosted matrix, especially for Windows, where file protection and startup dominate, before this ADR is accepted.
- large sessions are captured reliably, but later: at the next commit, the next manual capture, or the explicit queue command. a session captured only by hooks, with no later erga command, stays queued until it expires.
- commit latency grows with queued work. it is bounded by the 64-marker queue and the 64 MiB caps, and in practice is about one normalization of the latest boundary per active session. this moves the work from every turn of the agent to checkpoints.
- the hook no longer acquires the repository lock. the synchronized lock-permission handoff between wrapper and worker is no longer needed on the hook path, which simplifies it. processing reuses the manual capture path.
- the hook writes to `.erga/` without the repository lock. CORE must state this narrow exception, and the queue directory must tolerate concurrent lock-free writers.
- new local state: the queue, failure records, a recorded boundary for each current revision, and the catalog's removal generation. these are protected, local, and never shared. the [threat model](../THREAT_MODEL.md) must list markers as local metadata. they include source paths and vendor session keys, which the catalog and normalized headers already hold.
- `session rm` gains queue cleanup, a restamp of id-less markers, a generation increment, and one failure message. it still writes no tombstone that identifies a removed session. the removal generation is a bare counter. [CORE](../../spec/CORE.md#session) currently says that `rm` writes no deletion history, so the spec must state this exception explicitly (see [open questions](#open-questions)).
- before implementation, the following specs need changes:
  - [AGENT](../../spec/AGENT.md): capture, limits and hook exit status, identity and local storage, and the linking table.
  - [CLI](../../spec/CLI.md): `capture`, `commit`, `status`, `session list`, `session show`, and `session rm`.
  - [CORE](../../spec/CORE.md): concurrency and session.
  - the [threat model](../THREAT_MODEL.md).
- the spec should still state option 1's guidance for the remaining hook path, and record that manual capture remains the recovery for failed markers.
- this ADR changes no milestone scope. which milestone carries it is a maintainer decision.

## open questions

1. **always-defer or inline-first?** this ADR recommends that the hook always queues. the alternative writes the marker first, then attempts an immediate capture within the existing deadline, and retires the marker on success. that alternative keeps small sessions visible immediately on fast machines. the cost is a durable write before every attempt, two code paths, and the lock handoff kept on the hook path. on Windows, even small sessions timed out about 4% of the time.
2. **lock-free queue writes.** is the narrow exception to the CORE concurrency rule acceptable? the alternative is a non-blocking attempt to take the lock in the hook, with no queueing when the lock is busy. that alternative reintroduces the loss under contention.
3. **bounds and expiry.** are an 8 KiB marker limit, 64 queued markers, a 7-day expiry, and 16 failure records the right fixed values?
4. **processing in `commit`.** should `commit` and `handoff` process the queue, which adds latency to checkpoints, or should only manual capture and the explicit queue command do so, with commits linking only earlier completed captures? a further choice is a wall-clock bound for commit-time processing. with such a bound, a capture that stays queued could later be superseded across tasks.
5. **processing caps.** should queued processing keep the 64 MiB hook-mode caps, as recommended, or use the 512 MiB manual caps, because no hook deadline applies?
6. **prefix digest.** is a full SHA-256 over `[0, L)` in the hook acceptable? it reintroduces size-dependent work on the hook path, which is the problem this ADR exists to solve. #126 did not measure hashing separately. at about 16 MiB, the whole worker execution was about 147 ms at the median on Linux and the local Mac, and about 136–143 ms on the hosted macOS and Windows runners. that figure includes reading, SHA-256, normalization, and fsync. the hash is one part of it, which is not measured. a 64 MiB prefix means reading and hashing four times as many bytes. on Windows, startup alone took about 11–13 ms at the median, and 1 MiB already timed out in 600 of 600 attempts. so a large session can again miss the budget and queue nothing. that is the failure this ADR is meant to remove, now at a larger size. the hosted matrix must measure the hash path up to 64 MiB before a choice. the alternatives:
   - **append-only scoping.** the hook records a cheap witness, and exact replay is promised only for adapters whose specs establish append-only writes. other sources either keep today's immediate capture or are captured with the weaker guarantee below. neither current adapter spec establishes append-only writes, so this alternative needs new vendor evidence before it defers anything.
   - **a cheap hook-time witness with a documented weaker guarantee.** the hook records identity, length, modification time, and a tail digest over the last up to 64 KiB, which is constant work. processing checks the witness and computes the full prefix digest itself, for its own snapshot checks and the revision. an in-place rewrite that keeps the identity and the length, the final 64 KiB, and the modification time is not detected. such a capture publishes the rewritten bytes for the original task. the spec would have to state that a deferred capture reflects the prefix as it exists at processing, verified only by the witness.
   the recommendation keeps the full prefix digest, because it is the only option that makes the marked-prefix guarantee exact for every adapter. if the hosted measurements show that it does not fit the budget at the sizes that matter, the cheap witness with the weaker guarantee is the fallback.
7. **command surface.** what are the name and output of the explicit queue command (`erga capture --queued` is a working name), and should it accept a session id to process only that session's markers?
8. **removal generation.** is a bare removal counter in the catalog compatible with the rule that `session rm` writes no deletion history? it identifies no session, but it shows how many removals have happened. the alternative is to make the hook take the repository lock briefly to publish its marker. that would remove the race, but it reintroduces the lock contention that this ADR avoids. if neither is acceptable, an id-less marker planned before a removal cannot be told apart from new work.
