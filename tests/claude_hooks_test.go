package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

const (
	claudeSettings     = ".claude/settings.local.json"
	claudeInstructions = "CLAUDE.local.md"
	claudeVendorID     = "10000000-0000-4000-8000-000000000001"
)

// installClaudeProbe puts a fake claude, and a fake codex, that report the
// verified releases first on PATH and points the session store at a temporary config root.
// ERGA_TEST_CLAUDE_VERSION selects another reported release.
func installClaudeProbe(t *testing.T, opts *options) string {
	t.Helper()
	config := t.TempDir()
	opts.env = append(opts.env, "CLAUDE_CONFIG_DIR="+config, "PATH="+installProbe(t, "claude", "codex")+string(os.PathListSeparator)+os.Getenv("PATH"))
	return config
}

// installCodexProbe puts a fake codex that reports the verified release first
// on PATH. ERGA_TEST_CODEX_VERSION selects another reported release.
func installCodexProbe(t *testing.T, opts *options) {
	t.Helper()
	opts.env = append(opts.env, "PATH="+installProbe(t, "codex")+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// installProbe copies the test binary, which TestMain runs as a fake vendor
// CLI under each given name, into a new directory and returns the directory.
func installProbe(t *testing.T, names ...string) string {
	t.Helper()
	bin := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if err := os.WriteFile(filepath.Join(bin, name), binary, 0700); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

func TestClaudeCodeSetupRoundTrip(t *testing.T) {
	f := newCommitFixture(t)
	installClaudeProbe(t, &f.opts)
	f.gitCommand(t, exec.Command(f.git, "init"))
	exclude := filepath.Join(f.opts.dir, ".git", "info", "exclude")
	excludeBefore := readFixture(t, exclude)
	settings := filepath.Join(f.opts.dir, claudeSettings)
	instructions := filepath.Join(f.opts.dir, claudeInstructions)
	if err := os.Mkdir(filepath.Dir(settings), 0700); err != nil {
		t.Fatal(err)
	}
	const original = "{\r\n  \"permissions\": { \"allow\": [\"Bash(ls)\"] },\r\n  \"hooks\": { \"SessionEnd\": [ { \"hooks\": [{\"type\":\"command\",\"command\":\"existing-end\"}] } ] }\r\n}\r\n"
	writeFixture(t, settings, original)
	run := func(args ...string) result {
		t.Helper()
		return ergaWith(t, f.opts, append([]string{"agent", "setup", "claude-code"}, args...)...)
	}
	preview := run("--dry-run")
	preview.wantCode(t, 0)
	preview.wantStdout(t, "erga capture --hook claude-code", claudeInstructions, "info/exclude")
	if strings.Contains(preview.stdout, `"Stop"`) {
		t.Fatal("setup proposed the disabled Stop hook")
	}
	run().wantCode(t, 2)
	run("--scope", "user", "--yes").wantCode(t, 2)
	if readFixture(t, settings) != original || readFixture(t, exclude) != excludeBefore {
		t.Fatal("preview, missing approval, or user scope wrote a file")
	}
	if _, err := os.Stat(instructions); !os.IsNotExist(err) {
		t.Fatalf("preview wrote instructions: %v", err)
	}

	first := run("--yes")
	first.wantCode(t, 0)
	if first.stdout != preview.stdout {
		t.Fatal("approved patch differs from dry run")
	}
	for _, path := range []string{claudeSettings, claudeInstructions} {
		f.gitCommand(t, exec.Command(f.git, "check-ignore", "--", path))
	}
	installed, installedInstructions, installedExclude := readFixture(t, settings), readFixture(t, instructions), readFixture(t, exclude)
	var config struct {
		Permissions map[string]any
		Hooks       map[string][]json.RawMessage
	}
	if err := json.Unmarshal([]byte(installed), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Hooks["SessionEnd"]) != 2 || len(config.Hooks) != 1 || config.Permissions == nil {
		t.Fatalf("installed settings = %s", installed)
	}

	again := run("--yes")
	again.wantCode(t, 0)
	again.wantStdout(t)
	if readFixture(t, settings) != installed || readFixture(t, instructions) != installedInstructions || readFixture(t, exclude) != installedExclude {
		t.Fatal("second setup changed installed bytes")
	}

	run("--yes", "--remove").wantCode(t, 0)
	if readFixture(t, settings) != original {
		t.Fatalf("removal left settings %q", readFixture(t, settings))
	}
	if _, err := os.Stat(instructions); !os.IsNotExist(err) {
		t.Fatalf("removal left instructions: %v", err)
	}
	run("--yes", "--remove").wantStdout(t)
}

func TestClaudeCodeSetupRemovalRestoresMissingSettings(t *testing.T) {
	f := newCommitFixture(t)
	installClaudeProbe(t, &f.opts)
	ergaWith(t, f.opts, "agent", "setup", "claude-code", "--yes").wantCode(t, 0)
	ergaWith(t, f.opts, "agent", "setup", "claude-code", "--yes", "--remove").wantCode(t, 0)
	for _, path := range []string{claudeSettings, claudeInstructions} {
		if _, err := os.Stat(filepath.Join(f.opts.dir, path)); !os.IsNotExist(err) {
			t.Fatalf("removal left %s: %v", path, err)
		}
	}
}

func TestClaudeCodeSetupRejectsBeforeWriting(t *testing.T) {
	modified := `{"hooks":{"SessionEnd":[{"hooks":[{"type":"command","command":"erga capture --hook claude-code","timeout":5}]}]}}`
	for _, test := range []struct{ name, settings, version, diagnostic string }{
		{"malformed JSON", `{"hooks":`, "", "malformed"},
		{"hooks not an object", `{"hooks":[]}`, "", "not an object"},
		{"modified erga group", modified, "", "modified erga hook group"},
		{"unverified release", "", "2.1.999", "claude-code: protocol is unverified"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newCommitFixture(t)
			installClaudeProbe(t, &f.opts)
			if test.version != "" {
				f.opts.env = append(f.opts.env, "ERGA_TEST_CLAUDE_VERSION="+test.version)
			}
			settings := filepath.Join(f.opts.dir, claudeSettings)
			if test.settings != "" {
				if err := os.Mkdir(filepath.Dir(settings), 0700); err != nil {
					t.Fatal(err)
				}
				writeFixture(t, settings, test.settings)
			}
			r := ergaWith(t, f.opts, "agent", "setup", "claude-code", "--yes")
			r.wantCode(t, 1)
			r.wantStderr(t, test.diagnostic)
			if test.settings != "" && readFixture(t, settings) != test.settings {
				t.Fatal("invalid settings were modified")
			}
			if test.settings == "" {
				if _, err := os.Stat(settings); !os.IsNotExist(err) {
					t.Fatalf("setup wrote settings: %v", err)
				}
			}
			if _, err := os.Stat(filepath.Join(f.opts.dir, claudeInstructions)); !os.IsNotExist(err) {
				t.Fatalf("setup wrote instructions: %v", err)
			}
		})
	}
}

func TestClaudeCodeSetupRejectsTrackedHookTarget(t *testing.T) {
	f := newCommitFixture(t)
	installClaudeProbe(t, &f.opts)
	f.gitCommand(t, exec.Command(f.git, "init"))
	settings := filepath.Join(f.opts.dir, claudeSettings)
	if err := os.Mkdir(filepath.Dir(settings), 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, settings, "{}\n")
	f.gitCommand(t, exec.Command(f.git, "add", "--", claudeSettings))
	r := ergaWith(t, f.opts, "agent", "setup", "claude-code", "--yes")
	r.wantCode(t, 1)
	r.wantStderr(t, claudeSettings, "tracked")
	if readFixture(t, settings) != "{}\n" {
		t.Fatal("setup changed a tracked hook target")
	}
}

func TestClaudeCodeRemovalRejectsTrackedHookTarget(t *testing.T) {
	f := newCommitFixture(t)
	installClaudeProbe(t, &f.opts)
	f.gitCommand(t, exec.Command(f.git, "init"))
	ergaWith(t, f.opts, "agent", "setup", "claude-code", "--yes").wantCode(t, 0)
	settings := filepath.Join(f.opts.dir, claudeSettings)
	installed := readFixture(t, settings)
	f.gitCommand(t, exec.Command(f.git, "add", "-f", "--", claudeSettings))
	r := ergaWith(t, f.opts, "agent", "setup", "claude-code", "--remove", "--yes")
	r.wantCode(t, 1)
	r.wantStderr(t, claudeSettings, "tracked")
	if readFixture(t, settings) != installed {
		t.Fatal("removal changed a tracked hook target")
	}
}

func TestClaudeCodeRemovalNeverAddsExclusion(t *testing.T) {
	for name, gitignore := range map[string]string{"unexcluded": "", "re-included by .gitignore": "!/.claude/settings.local.json\n"} {
		t.Run(name, func(t *testing.T) {
			f := newCommitFixture(t)
			installClaudeProbe(t, &f.opts)
			settings := filepath.Join(f.opts.dir, claudeSettings)
			if err := os.Mkdir(filepath.Dir(settings), 0700); err != nil {
				t.Fatal(err)
			}
			const original = "{\n  \"model\": \"x\"\n}\n"
			writeFixture(t, settings, original)
			// Setup before git init leaves the settings file unexcluded.
			ergaWith(t, f.opts, "agent", "setup", "claude-code", "--yes").wantCode(t, 0)
			f.gitCommand(t, exec.Command(f.git, "init"))
			if gitignore != "" {
				writeFixture(t, filepath.Join(f.opts.dir, ".gitignore"), gitignore)
			}
			exclude := filepath.Join(f.opts.dir, ".git", "info", "exclude")
			excludeBefore := readFixture(t, exclude)
			r := ergaWith(t, f.opts, "agent", "setup", "claude-code", "--remove", "--yes")
			r.wantCode(t, 0)
			if strings.Contains(r.stdout, "info/exclude") || readFixture(t, exclude) != excludeBefore {
				t.Fatalf("removal changed the exclude file:\n%s", r.stdout)
			}
			if readFixture(t, settings) != original {
				t.Fatalf("removal left settings %q", readFixture(t, settings))
			}
		})
	}
}

func TestClaudeCodeHookCapturesPendingSession(t *testing.T) {
	f := newCommitFixture(t)
	runCapture := hookCaptureFixture(t, f.opts.dir)
	other := newCommitFixture(t)
	config := installClaudeProbe(t, &f.opts)
	other.opts.env = f.opts.env
	f.gitCommand(t, exec.Command(f.git, "init"))
	writeFixture(t, filepath.Join(f.opts.dir, "source.txt"), "synthetic source")
	f.gitCommand(t, exec.Command(f.git, "add", "source.txt"))
	f.gitCommand(t, exec.Command(f.git, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "source baseline"))
	writeFixture(t, filepath.Join(f.opts.dir, ".git", "info", "exclude"), ".erga/\n")
	ergaWith(t, f.opts, "agent", "setup", "claude-code", "--yes").wantCode(t, 0)
	f.add(t, "task.json", "task.md")
	f.commit(t, "baseline").wantCode(t, 0)

	root, err := filepath.EvalSymlinks(f.opts.dir)
	if err != nil {
		t.Fatal(err)
	}
	otherRoot, err := filepath.EvalSymlinks(other.opts.dir)
	if err != nil {
		t.Fatal(err)
	}
	quote := func(path string) string {
		b, _ := json.Marshal(path)
		return string(b[1 : len(b)-1])
	}
	folder := regexp.MustCompile(`[^a-zA-Z0-9]`)
	stage := func(project string) string {
		t.Helper()
		source := filepath.Join(config, "projects", folder.ReplaceAllString(project, "-"), claudeVendorID+".jsonl")
		if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
			t.Fatal(err)
		}
		input := readFixture(t, filepath.Join("fixtures", "claude-code", "normal", "source", "projects", "PROJECT", claudeVendorID+".jsonl"))
		writeFixture(t, source, strings.NewReplacer("PROJECT_CHILD", quote(filepath.Join(project, "child")), "PROJECT", quote(project)).Replace(input))
		return source
	}
	hook := readFixture(t, filepath.Join("fixtures", "claude-code", "normal", "hook.json"))
	invoke := func(opts options, project, source string) result {
		t.Helper()
		opts.stdin = strings.NewReplacer("SOURCE", quote(source), "PROJECT_CHILD", quote(project), "PROJECT", quote(project)).Replace(hook)
		r := ergaWith(t, opts, "capture", "--hook", "claude-code")
		r.wantCode(t, 0)
		r.wantStdout(t)
		return r
	}

	// A hook configured outside the unrelated project captures nothing there.
	otherSource := stage(otherRoot)
	invoke(other.opts, otherRoot, otherSource).wantStderr(t, "project hook")
	ergaWith(t, other.opts, "session", "list", "--json").wantStdout(t, "[]")

	state := func() string {
		t.Helper()
		return f.gitCommand(t, exec.Command(f.git, "status", "--porcelain", "--untracked-files=all"))
	}
	tip := f.runGit(t, "rev-parse", "HEAD")
	before := state()
	index := filepath.Join(f.opts.dir, ".erga", "index")
	indexBefore := readFixture(t, index)
	codeHead := f.gitCommand(t, exec.Command(f.git, "rev-parse", "HEAD"))
	codeIndex := filepath.Join(f.opts.dir, ".git", "index")
	codeIndexBefore := readFixture(t, codeIndex)

	// Payloads that name a transcript outside the store or another project's
	// folder are rejected without capturing.
	source := stage(root)
	outside := filepath.Join(t.TempDir(), claudeVendorID+".jsonl")
	writeFixture(t, outside, readFixture(t, source))
	invoke(f.opts, root, outside).wantStderr(t, "could not resolve hook session")
	invoke(f.opts, root, otherSource).wantStderr(t, "could not resolve hook session")
	invoke(f.opts, otherRoot, source).wantStderr(t, "could not resolve hook session")
	ergaWith(t, f.opts, "session", "list", "--json").wantStdout(t, "[]")

	capture := func() result { return invoke(f.opts, root, source) }
	runCapture(capture).wantStderr(t)
	runCapture(capture).wantStderr(t)
	list := ergaWith(t, f.opts, "session", "list", "--json")
	list.wantCode(t, 0)
	var sessions []map[string]any
	list.wantJSON(t, &sessions)
	if len(sessions) != 1 {
		t.Fatalf("got %d sessions", len(sessions))
	}
	ergaWith(t, f.opts, "status").wantStdout(t, "pending sessions: 1")
	if f.runGit(t, "rev-parse", "HEAD") != tip || state() != before || readFixture(t, index) != indexBefore ||
		f.gitCommand(t, exec.Command(f.git, "rev-parse", "HEAD")) != codeHead || readFixture(t, codeIndex) != codeIndexBefore {
		t.Fatal("hook changed a commit, index, or work tree")
	}
}

func TestClaudeCodeHookFailureExitsZero(t *testing.T) {
	f := newCommitFixture(t)
	installClaudeProbe(t, &f.opts)
	ergaWith(t, f.opts, "agent", "setup", "claude-code", "--yes").wantCode(t, 0)
	for _, payload := range []string{"", "not json", `{"hook_event_name":"SessionEnd"}`, strings.Repeat(" ", 70<<10)} {
		opts := f.opts
		opts.stdin = payload
		r := ergaWith(t, opts, "capture", "--hook", "claude-code")
		r.wantCode(t, 0)
		r.wantStdout(t)
	}
}
