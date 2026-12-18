package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const codexHookFile = ".codex/hooks.json"

func TestCodexHookSetupRoundTrip(t *testing.T) {
	f := newCommitFixture(t)
	installCodexProbe(t, &f.opts)
	hooks := filepath.Join(f.opts.dir, codexHookFile)
	instructions := filepath.Join(f.opts.dir, "AGENTS.md")
	if err := os.Mkdir(filepath.Dir(hooks), 0700); err != nil {
		t.Fatal(err)
	}
	const original = "{\r\n  \"hooks\": { \"Stop\" : [ { \"matcher\": \"\", \"hooks\": [{\"type\":\"command\",\"command\":\"existing-stop\"}] } ], \"SessionEnd\": [] },\r\n  \"description\": \"existing hook settings\"\r\n}\r\n"
	writeFixture(t, hooks, original)
	writeFixture(t, instructions, "# synthetic instructions\n")
	inline := filepath.Join(f.opts.dir, ".codex", "config.toml")
	const settings = "# synthetic settings\r\napproval_policy = 'on-request'\r\nsandbox_mode = 'workspace-write'\r\n"
	writeFixture(t, inline, settings)
	run := func(args ...string) result {
		t.Helper()
		return ergaWith(t, f.opts, append([]string{"agent", "setup", "codex"}, args...)...)
	}
	preview := run("--dry-run")
	preview.wantCode(t, 0)
	preview.wantStdout(t, "erga capture --hook codex")
	run().wantCode(t, 2)
	run("--scope", "user", "--yes").wantCode(t, 2)
	if readFixture(t, hooks) != original || readFixture(t, instructions) != "# synthetic instructions\n" {
		t.Fatal("preview, missing approval, or unsupported scope wrote a file")
	}
	first := run("--yes")
	first.wantCode(t, 0)
	if first.stdout != preview.stdout {
		t.Fatal("approved patch differs from dry run")
	}
	installed := readFixture(t, hooks)
	installedInstructions := readFixture(t, instructions)
	var config struct{ Hooks map[string][]json.RawMessage }
	if err := json.Unmarshal([]byte(installed), &config); err != nil {
		t.Fatal(err)
	}
	const group = `{"hooks":[{"type":"command","command":"erga capture --hook codex","timeout":1}]}`
	for event, count := range map[string]int{"Stop": 2, "SessionEnd": 1} {
		groups := config.Hooks[event]
		if len(groups) != count {
			t.Fatalf("%s has %d groups, want %d", event, len(groups), count)
		}
		var expected, actual any
		_ = json.Unmarshal([]byte(group), &expected)
		_ = json.Unmarshal(groups[count-1], &actual)
		if !reflect.DeepEqual(expected, actual) {
			t.Fatalf("%s hook = %s", event, groups[count-1])
		}
	}
	run("--yes").wantStdout(t)
	if readFixture(t, hooks) != installed || readFixture(t, instructions) != installedInstructions || readFixture(t, inline) != settings {
		t.Fatal("second setup changed installed bytes")
	}
	run("--yes", "--remove").wantCode(t, 0)
	if readFixture(t, hooks) != original || readFixture(t, instructions) != "# synthetic instructions\n" {
		t.Fatal("removal changed original bytes")
	}
	run("--yes", "--remove").wantStdout(t)

	// A hand-installed group is owned by its exact shape.
	handInstalled := strings.Replace(original, `[ { "matcher"`, "["+group+`, { "matcher"`, 1)
	handInstalled = strings.Replace(handInstalled, `"SessionEnd": []`, `"SessionEnd": [`+group+`]`, 1)
	writeFixture(t, hooks, handInstalled)
	writeFixture(t, instructions, installedInstructions)
	run("--yes").wantStdout(t)
	if readFixture(t, hooks) != handInstalled {
		t.Fatal("setup rewrote hand-installed hooks")
	}
	run("--yes", "--remove").wantCode(t, 0)
	if readFixture(t, hooks) != original {
		t.Fatal("removal changed bytes around hand-installed groups")
	}
}

func TestCodexSetupRejectsInvalidConfigurationBeforeWriting(t *testing.T) {
	for _, test := range []struct{ name, file, data string }{
		{"malformed JSON", "hooks.json", `{"hooks":`},
		{"unknown standalone setting", "hooks.json", `{"unrecognized":true}`},
		{"missing command", "hooks.json", `{"hooks":{"Stop":[{"hooks":[{"type":"command"}]}]}}`},
		{"mis-cased command", "hooks.json", `{"hooks":{"Stop":[{"hooks":[{"type":"command","Command":"echo local"}]}]}}`},
		{"mis-cased type", "hooks.json", `{"hooks":{"Stop":[{"hooks":[{"Type":"command","command":"echo local"}]}]}}`},
		{"mis-cased mcp server", "hooks.json", `{"hooks":{"Stop":[{"hooks":[{"type":"mcp_tool","Server":"local","tool":"inspect"}]}]}}`},
		{"nested null MCP input", "hooks.json", `{"hooks":{"Stop":[{"hooks":[{"type":"mcp_tool","server":"local","tool":"inspect","input":{"metadata":{"optional":null}}}]}]}}`},
		{"null in MCP input array", "hooks.json", `{"hooks":{"Stop":[{"hooks":[{"type":"mcp_tool","server":"local","tool":"inspect","input":{"values":[null]}}]}]}}`},
		{"unsigned MCP input outside TOML integer range", "hooks.json", `{"hooks":{"Stop":[{"hooks":[{"type":"mcp_tool","server":"local","tool":"inspect","input":{"values":[9223372036854775808]}}]}]}}`},
		{"inline nonfinite MCP input", "config.toml", "[[hooks.Stop]]\n[[hooks.Stop.hooks]]\ntype = 'mcp_tool'\nserver = 'local'\ntool = 'inspect'\ninput = { metadata = { optional = nan } }\n"},
		{"malformed inline group", "config.toml", "[hooks]\nStop = true\n"},
		{"malformed TOML", "config.toml", `[hooks`},
		{"different group shape", "hooks.json", `{"hooks":{"Stop":[{"matcher":"", "hooks":[{"type":"command","command":"erga capture --hook codex","timeout":1}]}]}}`},
		{"inline conflict", "config.toml", "[[hooks.Stop]]\n[[hooks.Stop.hooks]]\ntype = 'command'\ncommand = 'erga capture --hook codex'\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newCommitFixture(t)
			installCodexProbe(t, &f.opts)
			path := filepath.Join(f.opts.dir, ".codex", test.file)
			if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			writeFixture(t, path, test.data)
			r := ergaWith(t, f.opts, "agent", "setup", "codex", "--yes")
			r.wantCode(t, 1)
			r.wantStderr(t, test.file)
			if readFixture(t, path) != test.data {
				t.Fatal("invalid configuration was modified")
			}
			if _, err := os.Stat(filepath.Join(f.opts.dir, "AGENTS.md")); !os.IsNotExist(err) {
				t.Fatalf("setup wrote instructions: %v", err)
			}
		})
	}
}

func TestCodexHookCapturesOnlyAuthorizedProject(t *testing.T) {
	f := newCommitFixture(t)
	other := newCommitFixture(t)
	f.gitCommand(t, exec.Command(f.git, "init"))
	writeFixture(t, filepath.Join(f.opts.dir, "source.txt"), "synthetic source")
	f.gitCommand(t, exec.Command(f.git, "add", "source.txt"))
	f.gitCommand(t, exec.Command(f.git, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "source baseline"))
	writeFixture(t, filepath.Join(f.opts.dir, ".git", "info", "exclude"), ".erga/\n")
	root, err := filepath.EvalSymlinks(f.opts.dir)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	f.opts.env = []string{"CODEX_HOME=" + home}
	installCodexProbe(t, &f.opts)
	setup := ergaWith(t, f.opts, "agent", "setup", "codex", "--yes")
	setup.wantCode(t, 0)
	setup.wantStdout(t, "info/exclude")
	f.gitCommand(t, exec.Command(f.git, "check-ignore", codexHookFile))
	f.add(t, "task.json", "task.md")
	f.commit(t, "baseline").wantCode(t, 0)
	tip := f.runGit(t, "rev-parse", "HEAD")
	state := func() string {
		t.Helper()
		return f.gitCommand(t, exec.Command(f.git, "status", "--porcelain", "--untracked-files=all"))
	}
	before := state()
	taskPath := filepath.Join(f.work, "task.md")
	task := readFixture(t, taskPath)
	index := filepath.Join(f.opts.dir, ".erga", "index")
	indexBefore := readFixture(t, index)
	codeHead := f.gitCommand(t, exec.Command(f.git, "rev-parse", "HEAD"))
	codeIndex := filepath.Join(f.opts.dir, ".git", "index")
	codeIndexBefore := readFixture(t, codeIndex)
	hookFile := filepath.Join(f.opts.dir, codexHookFile)
	hookBefore := readFixture(t, hookFile)
	instructions := filepath.Join(f.opts.dir, "AGENTS.md")
	instructionsBefore := readFixture(t, instructions)

	const name = "rollout-2026-12-05T10-00-00-00000000-0000-4000-8000-000000000083.jsonl"
	rel := filepath.Join("sessions", "2026", "12", "05", name)
	source := filepath.Join(home, rel)
	if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
		t.Fatal(err)
	}
	encode := func(value string) string {
		b, _ := json.Marshal(value)
		return string(b)
	}
	sourceText := readFixture(t, filepath.Join("fixtures", "codex", "paginated", "source", rel))
	writeSource := func(path, project string) {
		t.Helper()
		writeFixture(t, path, strings.ReplaceAll(sourceText, `"@PROJECT@"`, encode(project)))
	}
	invoke := func(opts options, fixture, project, path string) result {
		t.Helper()
		payload := readFixture(t, filepath.Join("fixtures", "codex", fixture, "hook.json"))
		opts.stdin = strings.NewReplacer(`"@PROJECT@"`, encode(project), `"@SOURCE@"`, encode(path)).Replace(payload)
		r := ergaWith(t, opts, "capture", "--hook", "codex")
		r.wantCode(t, 0)
		if strings.TrimSpace(r.stdout) != "{}" {
			t.Fatalf("hook response = %q", r.stdout)
		}
		return r
	}
	other.opts.env = f.opts.env
	otherRoot, err := filepath.EvalSymlinks(other.opts.dir)
	if err != nil {
		t.Fatal(err)
	}
	writeSource(source, otherRoot)
	invoke(other.opts, "paginated", otherRoot, source).wantStderr(t, "project hook")
	ergaWith(t, other.opts, "session", "list", "--json").wantStdout(t, "[]")

	invoke(f.opts, "paginated", root, source).wantStderr(t, "could not resolve hook session")
	outside := filepath.Join(t.TempDir(), name)
	writeSource(outside, root)
	invoke(f.opts, "paginated", root, outside).wantStderr(t, "could not resolve hook session")
	ergaWith(t, f.opts, "session", "list", "--json").wantStdout(t, "[]")

	writeSource(source, root)
	archive := filepath.Join(home, "archived_sessions", name)
	sameDay := filepath.Join(filepath.Dir(source), strings.Replace(name, "T10-", "T11-", 1))
	for _, duplicate := range []string{sameDay, archive} {
		if err := os.MkdirAll(filepath.Dir(duplicate), 0700); err != nil {
			t.Fatal(err)
		}
		writeSource(duplicate, root)
		invoke(f.opts, "paginated", root, source).wantStderr(t, "could not resolve hook session")
		if duplicate == archive {
			invoke(f.opts, "paginated", root, archive).wantStderr(t, "could not resolve hook session")
		}
		ergaWith(t, f.opts, "session", "list", "--json").wantStdout(t, "[]")
		if err := os.Remove(duplicate); err != nil {
			t.Fatal(err)
		}
	}

	otherDay := filepath.Join(home, "sessions", "2026", "12", "06", strings.Replace(name, "12-05", "12-06", 1))
	if err := os.Mkdir(filepath.Dir(otherDay), 0700); err != nil {
		t.Fatal(err)
	}
	writeSource(otherDay, root)
	manual := ergaWith(t, f.opts, "capture", "--agent", "codex", "--latest")
	manual.wantCode(t, 1)
	manual.wantStderr(t, "ambiguous")
	manual = ergaWith(t, f.opts, "capture", "--agent", "codex", "--session", "00000000-0000-4000-8000-000000000083")
	manual.wantCode(t, 1)
	manual.wantStderr(t, "ambiguous")

	for _, fixture := range []string{"paginated", "paginated", "legacy"} {
		invoke(f.opts, fixture, root, source).wantStderr(t)
	}
	list := ergaWith(t, f.opts, "session", "list", "--json")
	list.wantCode(t, 0)
	var sessions []map[string]any
	list.wantJSON(t, &sessions)
	if len(sessions) != 1 {
		t.Fatalf("got %d sessions", len(sessions))
	}
	ergaWith(t, f.opts, "status").wantStdout(t, "pending sessions: 1")
	if f.runGit(t, "rev-parse", "HEAD") != tip || state() != before ||
		readFixture(t, taskPath) != task || readFixture(t, index) != indexBefore ||
		f.gitCommand(t, exec.Command(f.git, "rev-parse", "HEAD")) != codeHead ||
		readFixture(t, codeIndex) != codeIndexBefore ||
		readFixture(t, hookFile) != hookBefore || readFixture(t, instructions) != instructionsBefore {
		t.Fatal("hook changed a commit, index, or work tree")
	}
}

func TestCodexSetupChecksGeneratedFileExclusion(t *testing.T) {
	for _, test := range []struct {
		name, diagnostic string
		tracked          bool
	}{
		{name: "higher precedence rule", diagnostic: "re-includes"},
		{name: "tracked target", diagnostic: "tracked", tracked: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newCommitFixture(t)
			installCodexProbe(t, &f.opts)
			runGit := func(args ...string) {
				t.Helper()
				f.gitCommand(t, exec.Command(f.git, args...))
			}
			runGit("init")
			exclude := filepath.Join(f.opts.dir, ".git", "info", "exclude")
			original := readFixture(t, exclude)
			hooks := filepath.Join(f.opts.dir, codexHookFile)
			if test.tracked {
				if err := os.Mkdir(filepath.Dir(hooks), 0700); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, hooks, "{}")
				runGit("add", "--", codexHookFile)
				if err := os.Remove(hooks); err != nil {
					t.Fatal(err)
				}
			} else {
				writeFixture(t, filepath.Join(f.opts.dir, ".gitignore"), "!/.codex/hooks.json\n")
			}
			r := ergaWith(t, f.opts, "agent", "setup", "codex", "--yes")
			r.wantCode(t, 1)
			r.wantStderr(t, codexHookFile, test.diagnostic)
			for _, target := range []string{hooks, filepath.Join(f.opts.dir, "AGENTS.md")} {
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatalf("setup wrote %s: %v", target, err)
				}
			}
			if readFixture(t, exclude) != original {
				t.Fatal("setup changed the exclude despite the conflicting state")
			}
		})
	}
}

func TestCodexSetupAndRemovalWithInstructionOverride(t *testing.T) {
	f := newCommitFixture(t)
	installCodexProbe(t, &f.opts)
	path := filepath.Join(f.opts.dir, "AGENTS.md")
	override := filepath.Join(f.opts.dir, "AGENTS.override.md")
	writeFixture(t, path, "# local guidance\n")
	run := func(args ...string) result {
		t.Helper()
		return ergaWith(t, f.opts, append([]string{"agent", "setup", "codex", "--yes"}, args...)...)
	}
	run().wantCode(t, 0)
	protocol := readFixture(t, path)
	writeFixture(t, override, "# later override\n")
	hooks := filepath.Join(f.opts.dir, codexHookFile)
	installed := readFixture(t, hooks)
	conflict := run()
	conflict.wantCode(t, 1)
	conflict.wantStderr(t, "AGENTS.md", "AGENTS.override.md", "--remove")
	if readFixture(t, path) != protocol || readFixture(t, override) != "# later override\n" || readFixture(t, hooks) != installed {
		t.Fatal("setup changed files when a new override shadowed the installed protocol")
	}
	run("--remove").wantCode(t, 0)
	if readFixture(t, path) != "# local guidance\n" || readFixture(t, override) != "# later override\n" {
		t.Fatal("removal left or changed instruction bytes")
	}
	if _, err := os.Stat(filepath.Join(f.opts.dir, codexHookFile)); !os.IsNotExist(err) {
		t.Fatalf("removal left the generated hook file: %v", err)
	}
	run().wantCode(t, 0)
	if readFixture(t, path) != "# local guidance\n" || !strings.Contains(readFixture(t, override), "<!-- erga:protocol begin") {
		t.Fatal("setup did not use the nonempty override")
	}
	writeFixture(t, path, protocol)
	r := run("--remove")
	r.wantCode(t, 1)
	r.wantStderr(t, "both instruction files", "manually remove one", "--remove")
	if readFixture(t, path) != protocol {
		t.Fatal("removal changed ambiguous instruction files")
	}
}
