# agent integration

status: draft. terms are defined in [CORE.md](CORE.md).

## purpose

an agent adapter connects erga to one agent tool. adapters let erga capture what an agent did, normalize it into a vendor-neutral form, and prepare another agent to continue. the core never depends on a specific adapter.

## integration levels

erga integrates with agents at three levels. every agent gets level 1; adapters add levels 2 and 3.

| level | name | mechanism | requires |
|---|---|---|---|
| 1 | protocol | the agent follows the [work protocol](#work-protocol): it reads and updates the task files and runs erga commands | the agent can read files and run shell commands |
| 2 | capture | the adapter imports the agent's session records into erga | a readable session store or hook mechanism |
| 3 | launch | the adapter starts the agent with a handoff brief | a scriptable command line |

level 1 is what makes erga agent-agnostic: Claude Code, Codex, Antigravity, and local agents built on Ollama all support it without an adapter. levels 2 and 3 add fidelity and convenience.

## work protocol

the work protocol is a short set of instructions that erga installs into an agent's instruction file (for example `AGENTS.md`, or a vendor-specific file such as `CLAUDE.md`). it tells the agent to:

1. read `.erga/work/handoff.md`, `task.md`, and `plan.md` before starting.
2. keep `plan.md` current as steps start and finish.
3. append to `decisions.md` when it chooses between alternatives, including the rejected options.
4. after completing a meaningful step, record a checkpoint: `erga add -A` and then `erga commit --kind checkpoint -m "<summary>"`. the work tree contains only task state, so staging everything is safe.
5. before stopping, rewrite `handoff.md` for a reader with no access to this session, and run `erga handoff`.

the protocol must leave the task resumable without the session: anything learned in the session that a successor needs goes into the task files.

the protocol text is versioned. `erga agent setup <agent>` writes it between marker comments, so that it can be updated without touching the rest of the file.

## adapter contract

an adapter is a Go type in `internal/agent/<name>` that satisfies:

```go
type Adapter interface {
	// Name returns the adapter id, for example "claude-code".
	Name() string

	// Detect reports whether the agent is installed and what the adapter
	// can do with it on this machine.
	Detect(ctx context.Context) (Detection, error)

	// Sessions lists sessions the agent recorded for a project directory,
	// newest first.
	Sessions(ctx context.Context, project string) ([]SessionRef, error)

	// Capture reads one session and returns it in raw and normalized form.
	Capture(ctx context.Context, ref SessionRef) (Captured, error)

	// Launch returns the command that starts the agent on a handoff brief.
	// It does not start the process.
	Launch(ctx context.Context, h Handoff) (Command, error)
}
```

- an adapter that does not support a level returns `ErrNotSupported` from the corresponding method and does not list it in `Detection.Capabilities`.
- adapters must not write to the agent's own files, except `erga agent setup`, which edits only the marked protocol section and the hook configuration, and only after showing the change.
- adapters must not send data over the network.

### capabilities

| capability | meaning |
|---|---|
| `protocol` | the protocol can be installed into the agent's instruction file |
| `capture.import` | past sessions can be read from the agent's local session store |
| `capture.hook` | the agent can call erga at session events, so capture happens automatically |
| `launch` | the agent can be started non-interactively with an initial prompt |
| `usage` | captured sessions include token usage |

### detection

`Detection` reports: installed (bool), version, the location of the session store, and the capability list. `erga agent list` prints this for every built-in adapter.

## normalized session

a normalized session is a JSON Lines file. the first line is a header; each following line is one event.

header:

```json
{"type":"session","version":"0.1","id":"s_01JD…","agent":"claude-code","agent_version":"2.1.0","model":"<model id>","vendor_session_id":"…","project":"/path/to/project","started_at":"…","ended_at":"…"}
```

event:

```json
{"type":"event","seq":12,"time":"…","kind":"tool_call","role":"assistant","tool":{"name":"Bash","input":{"command":"go test ./..."}}}
```

| `kind` | meaning | main fields |
|---|---|---|
| `message` | text from a participant | `role` (`user`, `assistant`, `system`), `text` |
| `tool_call` | the agent invoked a tool | `tool.name`, `tool.input` |
| `tool_result` | a tool returned | `tool.name`, `tool.output`, `tool.error` |
| `file_change` | a file was created, edited, or deleted | `path`, `change` |
| `usage` | token or cost accounting | `input_tokens`, `output_tokens` |
| `note` | adapter-specific information without a better kind | `text`, `data` |

rules:

- normalization is lossy by design. the raw session is kept locally next to the normalized one, so that a future adapter version can normalize again.
- `seq` starts at 1 and increases by 1. `time` is RFC 3339 in UTC, or omitted if the vendor does not record it.
- readers must ignore unknown fields and treat unknown `kind` values as `note`.
- tool outputs larger than a limit (default 64 KiB) are truncated, with `"truncated": true`.
- redaction runs when a session leaves the machine (capsule, push), not at capture. the local raw form stays complete so that the user remains in control.

## capture

`erga capture` (M2):

- `erga capture --agent <name> --latest` captures the newest session for the current project.
- `erga capture --agent <name> --session <vendor id>` captures one session.
- `erga capture --hook <name>` is the entry point for agent hooks. it reads the hook payload from standard input, captures the session, and, when configured, creates a `checkpoint` commit.
- capturing the same vendor session again updates the stored session instead of duplicating it.
- the next `erga commit` links every session captured since the previous commit.

## handoff

`erga handoff [--to <agent>] [--launch]` (M3):

1. checks that `handoff.md` was updated since the last commit; if not, prints a warning that the brief may be stale. stages all work tree changes.
2. creates a commit of kind `handoff` that records the source agent and the target agent.
3. prints the path of the brief. with `--launch` and an adapter with the `launch` capability, starts the target agent with an initial prompt that points to the brief.

the core does not generate handoff text with a language model. the agent that stops working writes `handoff.md`, following the work protocol. this keeps the core offline, vendor-neutral, and deterministic.

## built-in adapters

| adapter | milestone | target levels |
|---|---|---|
| `generic` | M2 | 1 |
| `claude-code` | M2 | 1, 2, 3 |
| `codex` | M2 | 1, 2, 3 |
| `antigravity` | M3 | 1, and 2–3 where the tool allows |
| `ollama` | M3 | 1 |

each adapter is specified in `spec/adapters/<name>.md` before implementation. that document records where the vendor stores sessions, which hooks exist, how launch works, and the vendor version it was verified against. vendor formats change without notice; adapter specs must cite current vendor documentation and must not rely on undocumented behavior without saying so.

## conformance

- each adapter has sanitized fixture sessions under `tests/fixtures/<adapter>/`, with the expected normalized output.
- a shared conformance suite checks every adapter against the contract: deterministic normalization, valid sequence numbers, unknown-field tolerance, and no network access.
- fixtures must not contain real transcripts, credentials, or personal data.
