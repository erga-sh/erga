package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// These tests cover protocol-only setup and the capability requirements
// (ADR-0009, spec/AGENT.md#selection, spec/CLI.md#capability-requirements).

const protocolOnlyStatement = "leaves hook configuration unchanged"

// snapshotFiles returns the contents of each path, with "" standing for an
// absent file, so a test can assert that nothing was written.
func snapshotFiles(t *testing.T, paths ...string) map[string]string {
	t.Helper()
	snapshot := make(map[string]string, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		switch {
		case os.IsNotExist(err):
			snapshot[path] = ""
		case err != nil:
			t.Fatal(err)
		default:
			snapshot[path] = "present:" + string(data)
		}
	}
	return snapshot
}

func wantUnchanged(t *testing.T, before map[string]string, context string) {
	t.Helper()
	paths := make([]string, 0, len(before))
	for path := range before {
		paths = append(paths, path)
	}
	after := snapshotFiles(t, paths...)
	for path, want := range before {
		if after[path] != want {
			t.Fatalf("%s changed %s", context, path)
		}
	}
}

// wantRefused checks a capability refusal: exit 1, no proposal on either
// stream, and a diagnostic naming the agent and each status.
func wantRefused(t *testing.T, r result, diagnostic ...string) {
	t.Helper()
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, diagnostic...)
	// One diagnostic line and no per-target proposal lines.
	if strings.Count(r.stderr, "\n") != 1 || !strings.HasPrefix(r.stderr, "erga: agent setup ") {
		r.errorf(t, "refusal is not a single diagnostic")
	}
}

func TestCodexHookSetupOnUnverifiedReleaseWritesNothing(t *testing.T) {
	f := newCommitFixture(t)
	installCodexProbe(t, &f.opts)
	f.opts.env = append(f.opts.env, "ERGA_TEST_CODEX_VERSION=0.175.0")
	f.gitCommand(t, exec.Command(f.git, "init"))
	before := snapshotFiles(t,
		filepath.Join(f.opts.dir, "AGENTS.md"),
		filepath.Join(f.opts.dir, codexHookFile),
		filepath.Join(f.opts.dir, ".git", "info", "exclude"))
	// Refusal precedes the proposal and approval in every mode, and never
	// falls back to protocol-only setup.
	for _, mode := range [][]string{{"--dry-run"}, {"--yes"}, nil} {
		r := ergaWith(t, f.opts, append([]string{"agent", "setup", "codex"}, mode...)...)
		wantRefused(t, r, "codex", "hook setup requires Codex 0.174.0", "capture.hook is unverified", "version 0.175.0", "--protocol-only")
	}
	wantUnchanged(t, before, "refused hook setup")
}

func TestCodexProtocolOnlySetupOnUnverifiedRelease(t *testing.T) {
	f := newCommitFixture(t)
	installCodexProbe(t, &f.opts)
	f.opts.env = append(f.opts.env, "ERGA_TEST_CODEX_VERSION=0.175.0")
	f.gitCommand(t, exec.Command(f.git, "init"))
	instructions := filepath.Join(f.opts.dir, "AGENTS.md")
	hooks := filepath.Join(f.opts.dir, codexHookFile)
	if err := os.Mkdir(filepath.Dir(hooks), 0700); err != nil {
		t.Fatal(err)
	}
	// Malformed hook configuration does not affect protocol-only setup.
	const malformed = "{\"hooks\": [\r\n"
	writeFixture(t, hooks, malformed)
	writeFixture(t, instructions, "# synthetic instructions\r\n")
	run := func(args ...string) result {
		t.Helper()
		return ergaWith(t, f.opts, append([]string{"agent", "setup", "codex", "--protocol-only"}, args...)...)
	}
	preview := run("--dry-run")
	preview.wantCode(t, 0)
	preview.wantStdout(t, "AGENTS.md", "erga:protocol begin")
	preview.wantStderr(t, protocolOnlyStatement, "can still run and capture sessions")
	if strings.Contains(preview.stdout, codexHookFile) || strings.Contains(preview.stderr, codexHookFile) ||
		strings.Contains(preview.stdout, "erga capture --hook") {
		t.Fatalf("protocol-only proposal contains a hook target:\n%s\n%s", preview.stdout, preview.stderr)
	}
	if strings.Contains(preview.stderr, "manual") {
		t.Fatal("protocol-only proposal claims manual-only capture")
	}
	first := run("--yes")
	first.wantCode(t, 0)
	if first.stdout != preview.stdout {
		t.Fatal("approved patch differs from dry run")
	}
	installed := readFixture(t, instructions)
	if !strings.HasPrefix(installed, "# synthetic instructions\r\n") || !strings.Contains(installed, "erga:protocol begin") {
		t.Fatalf("protocol not installed: %q", installed)
	}
	if readFixture(t, hooks) != malformed {
		t.Fatal("protocol-only setup changed hook configuration")
	}
	again := run("--yes")
	again.wantCode(t, 0)
	again.wantStdout(t)
	run("--remove", "--yes").wantCode(t, 0)
	if readFixture(t, instructions) != "# synthetic instructions\r\n" || readFixture(t, hooks) != malformed {
		t.Fatal("protocol-only removal did not restore the original bytes")
	}
}

func TestCodexProtocolOnlyAfterFullSetup(t *testing.T) {
	f := newCommitFixture(t)
	installCodexProbe(t, &f.opts)
	f.gitCommand(t, exec.Command(f.git, "init"))
	instructions := filepath.Join(f.opts.dir, "AGENTS.md")
	hooks := filepath.Join(f.opts.dir, codexHookFile)
	if err := os.Mkdir(filepath.Dir(hooks), 0700); err != nil {
		t.Fatal(err)
	}
	const original = "{\r\n  \"hooks\": { \"Stop\": [ { \"hooks\": [{\"type\":\"command\",\"command\":\"existing-stop\"}] } ] },\r\n  \"description\": \"user settings\"\r\n}\r\n"
	writeFixture(t, hooks, original)
	ergaWith(t, f.opts, "agent", "setup", "codex", "--yes").wantCode(t, 0)
	installedHooks := readFixture(t, hooks)
	if !strings.Contains(installedHooks, "erga capture --hook codex") {
		t.Fatal("full setup installed no hooks")
	}
	full := snapshotFiles(t, instructions, hooks)

	// A protocol-only run after a full setup writes nothing and keeps hooks.
	again := ergaWith(t, f.opts, "agent", "setup", "codex", "--protocol-only", "--yes")
	again.wantCode(t, 0)
	again.wantStdout(t)
	wantUnchanged(t, full, "protocol-only setup after full setup")

	// After an upgrade to an unverified release, protocol-only removal still
	// needs no detection and leaves erga's hook entries in place.
	f.opts.env = append(f.opts.env, "ERGA_TEST_CODEX_VERSION=0.175.0")
	removed := ergaWith(t, f.opts, "agent", "setup", "codex", "--remove", "--protocol-only", "--yes")
	removed.wantCode(t, 0)
	removed.wantStderr(t, protocolOnlyStatement, "including erga's own", "--remove without --protocol-only")
	if strings.Contains(removed.stdout, codexHookFile) {
		t.Fatal("protocol-only removal proposed a hook change")
	}
	if _, err := os.Stat(instructions); !os.IsNotExist(err) {
		t.Fatalf("protocol-only removal left the instruction file: %v", err)
	}
	if readFixture(t, hooks) != installedHooks {
		t.Fatal("protocol-only removal changed hook configuration")
	}
	second := ergaWith(t, f.opts, "agent", "setup", "codex", "--remove", "--protocol-only", "--yes")
	second.wantCode(t, 0)
	second.wantStdout(t)

	// Full removal on an unverified release removes erga's hook entries and
	// restores the unrelated configuration byte for byte.
	ergaWith(t, f.opts, "agent", "setup", "codex", "--remove", "--yes").wantCode(t, 0)
	if readFixture(t, hooks) != original {
		t.Fatal("removal did not restore unrelated hook configuration")
	}
}

func TestCodexSetupRequiresInstallation(t *testing.T) {
	opts := agentProject(t)
	opts.env = append(opts.env, "PATH="+t.TempDir())
	for _, selection := range [][]string{nil, {"--protocol-only"}} {
		r := ergaWith(t, opts, append([]string{"agent", "setup", "codex", "--yes"}, selection...)...)
		wantRefused(t, r, "codex", "protocol is unsupported", "not installed")
	}
	if _, err := os.Stat(filepath.Join(opts.dir, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("refused setup wrote AGENTS.md: %v", err)
	}
	// Removal runs no detection.
	writeFixture(t, filepath.Join(opts.dir, "AGENTS.md"), "local\n")
	r := ergaWith(t, opts, "agent", "setup", "codex", "--remove", "--yes")
	r.wantCode(t, 0)
	r.wantStdout(t)
}

func TestClaudeCodeProtocolOnlyRequiresVerifiedProtocol(t *testing.T) {
	f := newCommitFixture(t)
	installClaudeProbe(t, &f.opts)
	f.opts.env = append(f.opts.env, "ERGA_TEST_CLAUDE_VERSION=2.1.345")
	f.gitCommand(t, exec.Command(f.git, "init"))
	before := snapshotFiles(t,
		filepath.Join(f.opts.dir, claudeInstructions),
		filepath.Join(f.opts.dir, claudeSettings),
		filepath.Join(f.opts.dir, ".git", "info", "exclude"))
	for _, selection := range [][]string{nil, {"--protocol-only"}} {
		for _, mode := range []string{"--dry-run", "--yes"} {
			r := ergaWith(t, f.opts, append([]string{"agent", "setup", "claude-code", mode}, selection...)...)
			wantRefused(t, r, "claude-code", "protocol is unverified", "version 2.1.345")
		}
	}
	wantUnchanged(t, before, "refused setup")
}

func TestClaudeCodeProtocolOnlyLeavesSettingsUnchanged(t *testing.T) {
	f := newCommitFixture(t)
	installClaudeProbe(t, &f.opts)
	f.gitCommand(t, exec.Command(f.git, "init"))
	instructions := filepath.Join(f.opts.dir, claudeInstructions)
	settings := filepath.Join(f.opts.dir, claudeSettings)
	if err := os.Mkdir(filepath.Dir(settings), 0700); err != nil {
		t.Fatal(err)
	}
	// A tracked settings file blocks full setup but not protocol-only setup,
	// which never touches it.
	const tracked = "{ \"permissions\": {} }\n"
	writeFixture(t, settings, tracked)
	f.gitCommand(t, exec.Command(f.git, "add", "--", claudeSettings))
	ergaWith(t, f.opts, "agent", "setup", "claude-code", "--yes").wantCode(t, 1)
	r := ergaWith(t, f.opts, "agent", "setup", "claude-code", "--protocol-only", "--yes")
	r.wantCode(t, 0)
	r.wantStderr(t, protocolOnlyStatement)
	if strings.Contains(r.stdout, claudeSettings) || strings.Contains(r.stderr, claudeSettings) {
		t.Fatal("protocol-only setup proposed a settings change")
	}
	if !strings.Contains(readFixture(t, instructions), "erga:protocol begin") || readFixture(t, settings) != tracked {
		t.Fatal("protocol-only setup wrote the wrong targets")
	}
	r = ergaWith(t, f.opts, "agent", "setup", "claude-code", "--remove", "--protocol-only", "--yes")
	r.wantCode(t, 0)
	if _, err := os.Stat(instructions); !os.IsNotExist(err) || readFixture(t, settings) != tracked {
		t.Fatalf("protocol-only removal changed the wrong targets: %v", err)
	}
}

func TestClaudeCodeProtocolOnlyRemovalKeepsErgaHooks(t *testing.T) {
	f := newCommitFixture(t)
	installClaudeProbe(t, &f.opts)
	f.gitCommand(t, exec.Command(f.git, "init"))
	settings := filepath.Join(f.opts.dir, claudeSettings)
	if err := os.Mkdir(filepath.Dir(settings), 0700); err != nil {
		t.Fatal(err)
	}
	const original = "{\r\n  \"permissions\": { \"allow\": [\"Bash(ls)\"] }\r\n}\r\n"
	writeFixture(t, settings, original)
	ergaWith(t, f.opts, "agent", "setup", "claude-code", "--yes").wantCode(t, 0)
	installed := readFixture(t, settings)
	again := ergaWith(t, f.opts, "agent", "setup", "claude-code", "--protocol-only", "--yes")
	again.wantCode(t, 0)
	again.wantStdout(t)
	// Removal needs no verified release.
	f.opts.env = append(f.opts.env, "ERGA_TEST_CLAUDE_VERSION=2.1.345")
	ergaWith(t, f.opts, "agent", "setup", "claude-code", "--remove", "--protocol-only", "--yes").wantCode(t, 0)
	if readFixture(t, settings) != installed || !strings.Contains(installed, "erga capture --hook claude-code") {
		t.Fatal("protocol-only removal changed erga's hook entries")
	}
	if _, err := os.Stat(filepath.Join(f.opts.dir, claudeInstructions)); !os.IsNotExist(err) {
		t.Fatalf("protocol-only removal left the protocol: %v", err)
	}
	ergaWith(t, f.opts, "agent", "setup", "claude-code", "--remove", "--yes").wantCode(t, 0)
	if readFixture(t, settings) != original {
		t.Fatal("full removal did not restore unrelated settings")
	}
}

func TestGenericProtocolOnly(t *testing.T) {
	opts := agentProject(t)
	// generic has no hook targets, so protocol-only setup is the same
	// change as setup and states no hook selection.
	full := setupAgent(t, opts, "--dry-run")
	r := setupAgent(t, opts, "--protocol-only", "--yes")
	r.wantCode(t, 0)
	if r.stdout != full.stdout || strings.Contains(r.stderr, protocolOnlyStatement) {
		t.Fatalf("generic protocol-only setup differs:\n%s\n%s", r.stdout, r.stderr)
	}
	setupAgent(t, opts, "--remove", "--protocol-only", "--yes").wantCode(t, 0)
	if _, err := os.Stat(filepath.Join(opts.dir, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("generic protocol-only removal left AGENTS.md: %v", err)
	}
}

func TestAgentListCapabilityStatus(t *testing.T) {
	opts := options{env: []string{"ERGA_DIR=", "ERGA_TEST_CLAUDE_VERSION=2.1.345", "ERGA_TEST_CODEX_VERSION=0.175.0"}}
	config := installClaudeProbe(t, &opts)
	if err := os.Mkdir(filepath.Join(config, "projects"), 0700); err != nil {
		t.Fatal(err)
	}
	store, err := filepath.EvalSymlinks(filepath.Join(config, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	opts.env = append(opts.env, "CODEX_HOME="+filepath.Join(t.TempDir(), "missing"))
	r := ergaWith(t, opts, "agent", "list")
	r.wantCode(t, 0)
	r.wantStderr(t)
	lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	want := [][]string{
		{"claude-code", "installed", "2.1.345", store, "supported:", "capture.import,usage", "unverified:", "capture.hook,protocol", "unsupported:", "launch"},
		{"codex", "installed", "0.175.0", "-", "supported:", "protocol", "unverified:", "capture.hook", "unsupported:", "capture.import,launch,usage"},
		{"generic", "installed", "-", "-", "supported:", "protocol", "unverified:", "-", "unsupported:", "capture.hook,capture.import,launch,usage"},
	}
	if len(lines) != len(want) {
		t.Fatalf("agent list:\n%s", r.stdout)
	}
	for i, line := range lines {
		// Columns are aligned, and the groups are separated by two spaces.
		if strings.Join(strings.Fields(line), " ") != strings.Join(want[i], " ") ||
			!strings.Contains(line, "  "+want[i][4]+" "+want[i][5]+"  "+want[i][6]+" "+want[i][7]+"  ") {
			t.Fatalf("line %d = %q", i, line)
		}
	}
	if columns := strings.Index(lines[0], "supported:"); strings.Index(lines[1], "supported:") != columns || strings.Index(lines[2], "supported:") != columns {
		t.Fatalf("columns are not aligned:\n%s", r.stdout)
	}

	r = ergaWith(t, opts, "agent", "list", "--json")
	r.wantCode(t, 0)
	var rows []struct {
		Name             string
		Capabilities     []string
		CapabilityStatus map[string]string `json:"capability_status"`
	}
	r.wantJSON(t, &rows)
	wantStatus := []map[string]string{
		{"capture.hook": "unverified", "capture.import": "supported", "launch": "unsupported", "protocol": "unverified", "usage": "supported"},
		{"capture.hook": "unverified", "capture.import": "unsupported", "launch": "unsupported", "protocol": "supported", "usage": "unsupported"},
		{"capture.hook": "unsupported", "capture.import": "unsupported", "launch": "unsupported", "protocol": "supported", "usage": "unsupported"},
	}
	wantSupported := []string{"capture.import,usage", "protocol", "protocol"}
	if len(rows) != 3 {
		t.Fatalf("rows: %+v", rows)
	}
	for i, row := range rows {
		if strings.Join(row.Capabilities, ",") != wantSupported[i] || len(row.CapabilityStatus) != 5 {
			t.Fatalf("row %d: %+v", i, row)
		}
		for capability, status := range wantStatus[i] {
			if row.CapabilityStatus[capability] != status {
				t.Fatalf("row %s: %s is %q, want %q", row.Name, capability, row.CapabilityStatus[capability], status)
			}
		}
	}
}

func TestCodexProtocolOnlyOverrideRecoveryKeepsHooks(t *testing.T) {
	f := newCommitFixture(t)
	installCodexProbe(t, &f.opts)
	f.gitCommand(t, exec.Command(f.git, "init"))
	hooks := filepath.Join(f.opts.dir, codexHookFile)
	ergaWith(t, f.opts, "agent", "setup", "codex", "--yes").wantCode(t, 0)
	installedHooks := readFixture(t, hooks)
	override := filepath.Join(f.opts.dir, "AGENTS.override.md")
	writeFixture(t, override, "override\n")

	// The shadowing error recommends the removal that keeps the selection.
	r := ergaWith(t, f.opts, "agent", "setup", "codex", "--protocol-only", "--yes")
	r.wantCode(t, 1)
	r.wantStderr(t, "AGENTS.override.md shadows", "erga agent setup codex --remove --protocol-only")
	ergaWith(t, f.opts, "agent", "setup", "codex", "--remove", "--protocol-only", "--yes").wantCode(t, 0)
	ergaWith(t, f.opts, "agent", "setup", "codex", "--protocol-only", "--yes").wantCode(t, 0)
	if !strings.Contains(readFixture(t, override), "erga:protocol begin") {
		t.Fatal("protocol was not moved to the override")
	}
	if readFixture(t, hooks) != installedHooks {
		t.Fatal("following the recovery instruction changed erga's hooks")
	}
}
