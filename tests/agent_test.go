package tests

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const beginProtocol = "<!-- erga:protocol begin version=1 -->"
const endProtocol = "<!-- erga:protocol end -->"
const protocolSeparator = "<!-- erga:separator -->"

func specifiedProtocol(t *testing.T) string {
	t.Helper()
	_, section, ok := strings.Cut(strings.ReplaceAll(readFixture(t, "../spec/AGENT.md"), "\r\n", "\n"), "````markdown\n"+beginProtocol+"\n")
	section, _, closed := strings.Cut(section, "````\n")
	if !ok || !closed || !strings.HasSuffix(section, endProtocol+"\n") {
		t.Fatal("cannot read the protocol v1 fixture in spec/AGENT.md")
	}
	return beginProtocol + "\n" + section
}

func agentProject(t *testing.T) options {
	t.Helper()
	opts := options{dir: t.TempDir()}
	ergaWith(t, opts, "init", "--no-exclude").wantCode(t, 0)
	return opts
}

func setupAgent(t *testing.T, opts options, flags ...string) result {
	t.Helper()
	return ergaWith(t, opts, append([]string{"agent", "setup", "generic"}, flags...)...)
}

func TestAgentList(t *testing.T) {
	t.Parallel()
	opts := options{env: []string{"ERGA_DIR=", "PATH=" + t.TempDir()}}
	r := ergaWith(t, opts, "agent", "list")
	r.wantCode(t, 0)
	r.wantStdout(t, "claude-code", "codex", "generic", "installed", "-", "protocol")
	r.wantStderr(t)
	r = ergaWith(t, opts, "agent", "list", "--json")
	r.wantCode(t, 0)
	var rows []struct {
		Name         string   `json:"name"`
		Installed    bool     `json:"installed"`
		Version      string   `json:"version"`
		SessionStore string   `json:"session_store"`
		Capabilities []string `json:"capabilities"`
	}
	r.wantJSON(t, &rows)
	if len(rows) != 3 || rows[0].Name != "claude-code" || rows[0].Installed || len(rows[0].Capabilities) != 0 ||
		rows[1].Name != "codex" || rows[1].Installed ||
		rows[2].Name != "generic" || !rows[2].Installed || rows[2].Version != "" || rows[2].SessionStore != "" || strings.Join(rows[2].Capabilities, ",") != "protocol" {
		t.Fatalf("unexpected detection: %+v", rows)
	}
}

func TestAgentSetupApproval(t *testing.T) {
	t.Parallel()
	opts := agentProject(t)
	opts.stdin = "yes\n"
	target := filepath.Join(opts.dir, "AGENTS.md")
	before := initSnapshot(t, opts.dir)
	dry := setupAgent(t, opts, "--dry-run")
	dry.wantCode(t, 0)
	dry.wantStdout(t, "--- /dev/null", "+++ b/AGENTS.md", "+"+beginProtocol)
	dry.wantStderr(t, "AGENTS.md", "create", "project", "not in Git")
	refusal := setupAgent(t, opts)
	refusal.wantCode(t, 2)
	refusal.wantStderr(t, "--yes", "--dry-run")
	if !maps.Equal(before, initSnapshot(t, opts.dir)) {
		t.Fatal("dry run or refusal wrote files")
	}
	if refusal.stdout != dry.stdout {
		t.Fatal("refusal and dry run showed different patches")
	}
	approved := setupAgent(t, opts, "--yes")
	approved.wantCode(t, 0)
	if approved.stdout != dry.stdout {
		t.Fatal("approval and dry run showed different patches")
	}
	if got := readFixture(t, target); got != specifiedProtocol(t) {
		t.Fatalf("installed protocol = %q", got)
	}
	for _, flags := range [][]string{nil, {"--yes"}, {"--dry-run"}} {
		r := setupAgent(t, opts, flags...)
		r.wantCode(t, 0)
		r.wantStdout(t)
		r.wantStderr(t, "unchanged")
	}
	r := setupAgent(t, opts, "--remove")
	r.wantCode(t, 2)
	r.wantStdout(t, "+++ /dev/null")
	if got := readFixture(t, target); got != specifiedProtocol(t) {
		t.Fatal("removal refusal changed file")
	}
	setupAgent(t, opts, "--remove", "--yes").wantCode(t, 0)
	if !maps.Equal(before, initSnapshot(t, opts.dir)) {
		t.Fatal("approved removal left changes in project")
	}
	r = setupAgent(t, opts, "--remove")
	r.wantCode(t, 0)
	r.wantStdout(t)
}

func TestAgentSetupBytes(t *testing.T) {
	t.Parallel()
	protocol := specifiedProtocol(t)
	crlfProtocol := strings.ReplaceAll(protocol, "\n", "\r\n")
	edited := beginProtocol + "\nold body\n" + endProtocol
	future := strings.Replace(edited, "version=1", "version=1000000000000000000000000000000", 1)
	for _, tc := range []struct {
		name, before, after, removed string
		delete, reject               bool
	}{
		{name: "empty", after: protocol, delete: true},
		{name: "LF", before: "a\n", after: "a\n" + protocolSeparator + "\n" + protocol, removed: "a\n"},
		{name: "CRLF and mixed", before: "a\r\nb\n", after: "a\r\nb\n" + protocolSeparator + "\r\n" + crlfProtocol, removed: "a\r\nb\n"},
		{name: "missing newline", before: "a", after: "a\n" + protocolSeparator + "\n" + protocol, removed: "a\n"},
		{name: "final CR", before: "a\r", after: "a\r\n" + protocolSeparator + "\r\n" + crlfProtocol, removed: "a\r\n"},
		{name: "final CR after CRLF", before: "a\r\nb\r", after: "a\r\nb\r\r\n" + protocolSeparator + "\r\n" + crlfProtocol, removed: "a\r\nb\r\r\n"},
		{name: "first marker after BOM", before: "\xef\xbb\xbf" + protocol, after: "\xef\xbb\xbf" + protocol, removed: "\xef\xbb\xbf"},
		{name: "BOM and blank line", before: "\xef\xbb\xbftext\r\n\n", after: "\xef\xbb\xbftext\r\n\n" + protocolSeparator + "\r\n" + crlfProtocol, removed: "\xef\xbb\xbftext\r\n\n"},
		{name: "BOM only", before: "\xef\xbb\xbf", after: "\xef\xbb\xbf\n" + protocolSeparator + "\n" + protocol, removed: "\xef\xbb\xbf\n"},
		{name: "replace unterminated", before: "a\n\n" + edited, after: "a\n\n" + protocol, removed: "a\n\n"},
		{name: "replace with suffix", before: "a\r\n" + edited + "\nb", after: "a\r\n" + crlfProtocol + "b", removed: "a\r\nb"},
		{name: "current section", before: protocol, after: protocol, delete: true},
		{name: "owned mixed separator", before: "a\r\nb\n" + protocolSeparator + "\n" + protocol, after: "a\r\nb\n" + protocolSeparator + "\n" + crlfProtocol, removed: "a\r\nb\n"},
		{name: "owned separator at start", before: protocolSeparator + "\n" + protocol, after: protocolSeparator + "\n" + protocol, delete: true},
		{name: "inline separator", before: "a" + protocolSeparator + "\n" + protocol, after: "a" + protocolSeparator + "\n" + protocol, removed: "a" + protocolSeparator + "\n"},
		{name: "indented separator", before: " " + protocolSeparator + "\n" + protocol, after: " " + protocolSeparator + "\n" + protocol, removed: " " + protocolSeparator + "\n"},
		{name: "trailing separator space", before: protocolSeparator + " \n" + protocol, after: protocolSeparator + " \n" + protocol, removed: protocolSeparator + " \n"},
		{name: "nonadjacent separator", before: protocolSeparator + "\n\n" + protocol, after: protocolSeparator + "\n\n" + protocol, removed: protocolSeparator + "\n\n"},
		{name: "future version", before: "a\n" + future, reject: true, removed: "a\n"},
		{name: "newer version 2", before: strings.Replace(edited, "version=1", "version=2", 1), reject: true, delete: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opts := agentProject(t)
			path := filepath.Join(opts.dir, "AGENTS.md")
			writeFixture(t, path, tc.before)
			if tc.reject {
				r := setupAgent(t, opts, "--yes")
				r.wantCode(t, 1)
				r.wantStdout(t)
				if got := readFixture(t, path); got != tc.before {
					t.Fatalf("rejected setup wrote %q", got)
				}
			} else {
				setupAgent(t, opts, "--yes").wantCode(t, 0)
				if got := readFixture(t, path); got != tc.after {
					t.Fatalf("setup wrote %q, want %q", got, tc.after)
				}
				r := setupAgent(t, opts)
				r.wantCode(t, 0)
				r.wantStdout(t)
				if got := readFixture(t, path); got != tc.after {
					t.Fatalf("rerun wrote %q", got)
				}
			}
			setupAgent(t, opts, "--remove", "--yes").wantCode(t, 0)
			if tc.delete {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("target still present: %v", err)
				}
			} else if got := readFixture(t, path); got != tc.removed {
				t.Fatalf("removal wrote %q, want %q", got, tc.removed)
			}
		})
	}
}

func TestAgentSetupRejectedMarkers(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"unpaired begin": beginProtocol + "\n",
		"unpaired end":   endProtocol + "\n",
		"reversed":       endProtocol + "\n" + beginProtocol + "\n",
		"duplicate":      beginProtocol + "\n" + endProtocol + "\n" + beginProtocol + "\n" + endProtocol + "\n",
		"nested":         beginProtocol + "\n" + beginProtocol + "\n" + endProtocol + "\n",
		"zero":           strings.Replace(beginProtocol, "version=1", "version=0", 1),
		"leading zero":   strings.Replace(beginProtocol, "version=1", "version=01", 1),
		"sign":           strings.Replace(beginProtocol, "version=1", "version=+1", 1),
		"indented begin": " " + beginProtocol + "\n" + endProtocol + "\n",
		"indented end":   beginProtocol + "\n\t" + endProtocol + "\n",
		"suffix":         beginProtocol + " \n" + endProtocol + "\n",
		"fenced":         "~~~markdown\n" + beginProtocol + "\n" + endProtocol + "\n~~~\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			opts := agentProject(t)
			path := filepath.Join(opts.dir, "AGENTS.md")
			writeFixture(t, path, body)
			for _, flags := range [][]string{{"--yes"}, {"--dry-run"}, {"--remove", "--yes"}} {
				r := setupAgent(t, opts, flags...)
				r.wantCode(t, 1)
				r.wantStdout(t)
				r.wantStderr(t, "AGENTS.md", "line")
				if readFixture(t, path) != body {
					t.Fatal("validation failure changed file")
				}
			}
		})
	}
}

func TestAgentSetupFences(t *testing.T) {
	t.Parallel()
	opts := agentProject(t)
	path := filepath.Join(opts.dir, "AGENTS.md")
	for _, body := range []string{"```text\n", "  ~~~~\n~~~\n", "\n> ```\n\nplain\n", "- ~~~\n\nplain\n", "- ~~~\n\n~~~\n", ">> ~~~\n> ~~~\n", "- > ~~~\n\nplain\n", "````\n```\n", "```\n``` trailing\n"} {
		writeFixture(t, path, body)
		for _, flags := range [][]string{{"--yes"}, {"--dry-run"}} {
			r := setupAgent(t, opts, flags...)
			r.wantCode(t, 1)
			r.wantStdout(t)
			line := "1"
			if strings.HasPrefix(body, "\n") {
				line = "2"
			}
			r.wantStderr(t, "line "+line)
			if readFixture(t, path) != body {
				t.Fatal("open fence changed file")
			}
		}
	}
	for _, body := range []string{"```text\n~~~\n```` \t\n", "   ~~~info\n  ~~~\n", "12. ~~~\n     ~~~\n", "> - ~~~\n>   ~~~\n", "   > ~~~\n   >  ~~~\n", "   > - ~~~\n   >   ~~~\n", "- > ~~~\n  > ~~~\n", "```bad`info\n"} {
		writeFixture(t, path, body)
		setupAgent(t, opts, "--yes").wantCode(t, 0)
		if got := readFixture(t, path); got != body+protocolSeparator+"\n"+specifiedProtocol(t) {
			t.Fatalf("setup wrote %q", got)
		}
	}
}

func TestAgentSetupTargetSafety(t *testing.T) {
	t.Parallel()
	opts := agentProject(t)
	outside := filepath.Join(t.TempDir(), "outside")
	writeFixture(t, outside, "untouched")
	target := filepath.Join(opts.dir, "AGENTS.md")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	setupAgent(t, opts, "--yes").wantCode(t, 1)
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, target); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	for _, flags := range [][]string{{"--yes"}, {"--dry-run"}, {"--remove", "--yes"}} {
		setupAgent(t, opts, flags...).wantCode(t, 1)
	}
	got, err := os.Readlink(target)
	if err != nil || got != outside || readFixture(t, outside) != "untouched" {
		t.Fatal("symlink or its destination changed")
	}
}

func TestAgentSetupSelection(t *testing.T) {
	t.Parallel()
	opts := agentProject(t)
	project := agentProject(t)
	moved := filepath.Join(project.dir, "state")
	if err := os.Rename(filepath.Join(project.dir, ".erga"), moved); err != nil {
		t.Fatal(err)
	}
	child := filepath.Join(project.dir, "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	opts.env = []string{"ERGA_DIR=" + filepath.Join("..", "state")}
	ergaWith(t, opts, "-C", child, "agent", "setup", "generic", "--yes").wantCode(t, 0)
	if got := readFixture(t, filepath.Join(project.dir, "AGENTS.md")); got != specifiedProtocol(t) {
		t.Fatal("wrong protocol")
	}
	for _, dir := range []string{opts.dir, child, moved} {
		if _, err := os.Lstat(filepath.Join(dir, "AGENTS.md")); !os.IsNotExist(err) {
			t.Fatalf("unexpected target in %s: %v", dir, err)
		}
	}
	for _, args := range [][]string{{"setup", "../generic", "--yes"}, {"setup", "generic", "--scope", "user"}, {"setup", "generic", "--scope", "other"}, {"setup", "generic", "--yes", "--dry-run"}, {"list", "generic"}} {
		ergaWith(t, opts, append([]string{"agent"}, args...)...).wantCode(t, 2)
	}
	for _, dir := range []string{"", "missing"} {
		setupAgent(t, options{dir: opts.dir, env: []string{"ERGA_DIR=" + dir}}, "--yes").wantCode(t, 3)
	}
}

func TestAgentSetupGitState(t *testing.T) {
	t.Parallel()
	opts := agentProject(t)
	gitRun(t, opts.dir, "init", "--template=")
	root := opts.dir
	ignore := filepath.Join(root, ".gitignore")
	writeFixture(t, ignore, "# user's rules\n")
	exclude := filepath.Join(root, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, exclude, "# user's local rules\n")
	path := filepath.Join(root, "AGENTS.md")
	writeFixture(t, path, "tracked instructions\n")
	gitRun(t, root, "add", "--", "AGENTS.md")
	gitBefore := initSnapshot(t, filepath.Join(root, ".git"))
	allBefore := initSnapshot(t, root)
	refusal := setupAgent(t, opts)
	refusal.wantCode(t, 2)
	refusal.wantStderr(t, "AGENTS.md", "update", "project", "tracked")
	if !maps.Equal(allBefore, initSnapshot(t, root)) {
		t.Fatal("refusal changed the project")
	}
	approved := setupAgent(t, opts, "--yes")
	approved.wantCode(t, 0)
	approved.wantStderr(t, "AGENTS.md", "update", "project", "tracked")
	if !maps.Equal(gitBefore, initSnapshot(t, filepath.Join(root, ".git"))) || readFixture(t, ignore) != "# user's rules\n" {
		t.Fatal("setup changed Git metadata or .gitignore")
	}
	gitRun(t, root, "rm", "--cached", "--force", "AGENTS.md")
	setupAgent(t, opts, "--remove", "--yes").wantStderr(t, "untracked")
	writeFixture(t, ignore, "/AGENTS.md\n")
	setupAgent(t, opts, "--dry-run").wantStderr(t, "ignored")
	opts.env = []string{"PATH=" + t.TempDir()}
	setupAgent(t, opts, "--yes").wantStderr(t, "unknown")
}

func TestAgentSetupPermissions(t *testing.T) {
	t.Parallel()
	opts := agentProject(t)
	target := filepath.Join(opts.dir, "AGENTS.md")
	writeFixture(t, target, "local instructions\n")
	if runtime.GOOS != "windows" {
		if err := os.Chmod(target, 0o200); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(target, 0o600) })
		r := setupAgent(t, opts, "--dry-run")
		r.wantCode(t, 1)
		r.wantStdout(t)
		r.wantStderr(t, "not readable")
	}
	if err := os.Chmod(target, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(target, 0o600) })
	dry := setupAgent(t, opts, "--dry-run")
	dry.wantCode(t, 0)
	dry.wantStdout(t, "+"+beginProtocol)
	dry.wantStderr(t, "read-only")
	r := setupAgent(t, opts, "--yes")
	r.wantCode(t, 1)
	r.wantStderr(t, "read-only")
	if got := readFixture(t, target); got != "local instructions\n" {
		t.Fatalf("read-only target changed to %q", got)
	}
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	setupAgent(t, opts, "--yes").wantCode(t, 0)
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o640 {
		t.Fatalf("permissions changed to %o", info.Mode().Perm())
	}
}
