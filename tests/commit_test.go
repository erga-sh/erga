package tests

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const initialTask = `{"version":1,"id":"t_01JD6X3Q8Y9K2M4N5P6R7S8T9V","title":"fixture","status":"in_progress","created_at":"2026-12-04T00:00:00Z","updated_at":"2026-12-04T00:00:00Z"}`

type commitFixture struct {
	opts  options
	work  string
	store string
	git   string
}

func newCommitFixture(t *testing.T) commitFixture {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required for the store fixture")
	}
	root := t.TempDir()
	f := commitFixture{opts: options{dir: root}, git: git,
		work:  filepath.Join(root, ".erga", "work"),
		store: filepath.Join(root, ".erga", "store")}
	if err := os.MkdirAll(f.work, 0o700); err != nil {
		t.Fatal(err)
	}
	f.runGit(t, "init", "--bare", "--initial-branch=main")
	writeCommitFixtureFile(t, filepath.Join(root, ".erga", "config.json"), []byte(`{"user.name":"Fixture Author","user.email":"fixture@example.com"}`))
	f.write(t, "task.json", initialTask)
	f.write(t, "task.md", "# task\n")
	return f
}

func (f commitFixture) write(t *testing.T, path, value string) {
	t.Helper()
	writeCommitFixtureFile(t, filepath.Join(f.work, path), []byte(value))
}

func writeCommitFixtureFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f commitFixture) runGit(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command(f.git, append([]string{"--git-dir=" + f.store}, args...)...)
	return f.gitCommand(t, cmd)
}

func (f commitFixture) gitCommand(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
	cmd.Dir = f.opts.dir
	cmd.Env = environ(t.TempDir(), []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull})
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", cmd.Args[1:], err, out)
	}
	return string(out)
}

func (f commitFixture) add(t *testing.T, args ...string) {
	t.Helper()
	r := ergaWith(t, f.opts, append([]string{"add"}, args...)...)
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
}

func (f commitFixture) commit(t *testing.T, message string, args ...string) result {
	t.Helper()
	return ergaWith(t, f.opts, append([]string{"commit", "-m", message}, args...)...)
}

func TestAddFromWorkTreeSubdirectory(t *testing.T) {
	f := newCommitFixture(t)
	f.add(t, "task.json", "task.md")
	sub := filepath.Join(f.work, "notes")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	f.write(t, "notes/plan.md", "plan")
	f.write(t, "unused.md", "unused")
	r := ergaWith(t, options{dir: sub}, "add", "plan.md")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
	r = f.commit(t, "added from notes")
	r.wantCode(t, 0)
	r.wantStdout(t, "added from notes")
	r.wantStderr(t)
	if got := f.runGit(t, "ls-tree", "-r", "--name-only", "HEAD"); got != "notes/plan.md\ntask.json\ntask.md\n" {
		t.Fatalf("commit contains %q", got)
	}
	if err := os.Remove(filepath.Join(sub, "plan.md")); err != nil {
		t.Fatal(err)
	}
	f.add(t, "-A")
	r = f.commit(t, "add all")
	r.wantCode(t, 0)
	r.wantStdout(t, "add all")
	r.wantStderr(t)
	if got := f.runGit(t, "ls-tree", "-r", "--name-only", "HEAD"); got != "task.json\ntask.md\nunused.md\n" {
		t.Fatalf("commit contains %q", got)
	}
}

func TestCommitStagedSnapshot(t *testing.T) {
	f := newCommitFixture(t)
	const artifacts = `{"version":1,"artifacts":[]}`
	f.write(t, "artifacts.json", artifacts)
	f.add(t, "task.json", "task.md", "artifacts.json")
	f.write(t, "task.json", "{bad")
	f.write(t, "artifacts.json", "{bad")
	if err := os.Remove(filepath.Join(f.work, "task.md")); err != nil {
		t.Fatal(err)
	}
	r := f.commit(t, "first", "--kind", "checkpoint")
	r.wantCode(t, 0)
	r.wantStdout(t, "first")
	r.wantStderr(t)
	if got := f.runGit(t, "show", "HEAD:task.json"); got != initialTask {
		t.Fatalf("committed task.json = %q", got)
	}
	if got := f.runGit(t, "show", "HEAD:task.md"); got != "# task\n" {
		t.Fatalf("committed task.md = %q", got)
	}
	if got := f.runGit(t, "show", "HEAD:artifacts.json"); got != artifacts {
		t.Fatalf("committed artifacts.json = %q", got)
	}
	trailers := f.runGit(t, "log", "-1", "--format=%(trailers)")
	for _, want := range []string{"Erga-Version: 1", "Erga-Kind: checkpoint", "Erga-Task: t_01JD6X3Q8Y9K2M4N5P6R7S8T9V"} {
		if !strings.Contains(trailers, want) {
			t.Errorf("trailers %q missing %q", trailers, want)
		}
	}
}

func TestCommitRejectsInvalidSnapshot(t *testing.T) {
	for _, tt := range []struct {
		name, path, staged, work, diagnostic string
	}{
		{"invalid task", "task.json", "{bad", initialTask, "task.json"},
		{"changed id", "task.json", strings.Replace(initialTask, "9V", "9W", 1), initialTask, "task id"},
		{"invalid artifacts", "artifacts.json", "{bad", `{"version":1,"artifacts":[]}`, "artifacts.json"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newCommitFixture(t)
			f.add(t, "-A")
			r := f.commit(t, "first")
			r.wantCode(t, 0)
			r.wantStdout(t, "first")
			r.wantStderr(t)
			head := f.runGit(t, "rev-parse", "HEAD")
			f.write(t, tt.path, tt.staged)
			f.add(t, tt.path)
			f.write(t, tt.path, tt.work)
			r = f.commit(t, "rejected")
			r.wantCode(t, 1)
			r.wantStdout(t)
			r.wantStderr(t, tt.diagnostic)
			if f.runGit(t, "rev-parse", "HEAD") != head || f.runGit(t, "rev-list", "--all", "--count") != "1\n" {
				t.Fatal("validation failure changed reachable history")
			}
		})
	}
}

func TestCommitTrackedAndEmpty(t *testing.T) {
	f := newCommitFixture(t)
	f.write(t, "old.txt", "old")
	f.add(t, "--all")
	r := f.commit(t, "first")
	r.wantCode(t, 0)
	r.wantStdout(t, "first")
	r.wantStderr(t)
	if err := os.Remove(filepath.Join(f.work, "old.txt")); err != nil {
		t.Fatal(err)
	}
	f.write(t, "task.md", "updated")
	f.write(t, "new.txt", "new")
	r = f.commit(t, "tracked", "-a")
	r.wantCode(t, 0)
	r.wantStdout(t, "tracked")
	r.wantStderr(t)
	if got := f.runGit(t, "ls-tree", "--name-only", "HEAD"); got != "task.json\ntask.md\n" {
		t.Fatalf("tracked commit contains %q", got)
	}
	if got := f.runGit(t, "show", "HEAD:task.md"); got != "updated" {
		t.Fatalf("tracked commit task.md = %q", got)
	}
	r = f.commit(t, "empty")
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "nothing to commit")
	r = f.commit(t, "marker", "--allow-empty")
	r.wantCode(t, 0)
	r.wantStdout(t, "marker")
	r.wantStderr(t)
	r = ergaWith(t, f.opts, "commit")
	r.wantCode(t, 2)
	r.wantStdout(t)
	r.wantStderr(t, "-m")
	r = ergaWith(t, f.opts, "commit", "--help")
	r.wantCode(t, 0)
	r.wantStdout(t, "--session", "M2")
	r.wantStderr(t)
}

func TestCommitCodeReference(t *testing.T) {
	f := newCommitFixture(t)
	source := func(args ...string) string {
		t.Helper()
		return f.gitCommand(t, exec.Command(f.git, args...))
	}
	source("init", "--initial-branch=source")
	writeCommitFixtureFile(t, filepath.Join(f.opts.dir, ".git", "info", "exclude"), []byte(".erga/\n"))
	source("-c", "user.name=Code Author", "-c", "user.email=code@example.com", "commit", "--allow-empty", "-m", "source")
	codeHead := strings.TrimSpace(source("rev-parse", "HEAD"))
	f.add(t, "-A")
	r := f.commit(t, "with source")
	r.wantCode(t, 0)
	r.wantStdout(t, "with source")
	r.wantStderr(t)
	trailers := f.runGit(t, "log", "-1", "--format=%(trailers)")
	for _, want := range []string{
		"Erga-Code-Commit: " + codeHead, "Erga-Code-Root: " + codeHead,
		"Erga-Code-Branch: source", "Erga-Code-Dirty: false", "Erga-Code-Path: .",
	} {
		if !strings.Contains(trailers, want) {
			t.Errorf("trailers %q missing %q", trailers, want)
		}
	}
	if author := f.runGit(t, "log", "-1", "--format=%an <%ae>"); author != "Fixture Author <fixture@example.com>\n" {
		t.Errorf("author = %q", author)
	}

	f.opts.env = []string{"PATH=" + t.TempDir()}
	r = f.commit(t, "without git", "--allow-empty")
	r.wantCode(t, 0)
	r.wantStdout(t, "without git")
	r.wantStderr(t, "warning", "git executable not available")
	if trailers := f.runGit(t, "log", "-1", "--format=%(trailers)"); strings.Contains(trailers, "Erga-Code-") {
		t.Errorf("unexpected code reference: %q", trailers)
	}
}

func TestCommitIdentity(t *testing.T) {
	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	osName := current.Name
	if osName == "" {
		osName = current.Username
	}
	username := current.Username
	if _, name, ok := strings.Cut(username, "\\"); ok {
		username = name
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	osIdentity := osName + " <" + username + "@" + host + ">"
	const ergaIdentity = "Fixture Author <fixture@example.com>"
	const gitIdentity = "Git User <git@example.test>"
	for _, tt := range []struct {
		name, config, author, committer string
		env                             []string
		noGitConfig                     bool
	}{
		{
			name:   "both override erga and Git",
			author: "Env Author <author@example.test>", committer: "Env Committer <committer@example.test>",
			env: []string{
				"GIT_AUTHOR_NAME=Env Author", "GIT_AUTHOR_EMAIL=author@example.test",
				"GIT_COMMITTER_NAME=Env Committer", "GIT_COMMITTER_EMAIL=committer@example.test",
			},
		},
		{
			name: "author email only", author: "Fixture Author <author@example.test>", committer: ergaIdentity,
			env: []string{"GIT_AUTHOR_EMAIL=author@example.test"},
		},
		{
			name: "committer email only", author: ergaIdentity, committer: "Fixture Author <committer@example.test>",
			env: []string{"GIT_COMMITTER_EMAIL=committer@example.test"},
		},
		{
			name: "override Git email independently", config: `{}`,
			author: "Git User <noreply@example.test>", committer: gitIdentity,
			env: []string{"GIT_AUTHOR_EMAIL=noreply@example.test"},
		},
		{
			name: "name overrides with Git email fallback", config: `{}`,
			author: "Env Author <git@example.test>", committer: "Env Committer <git@example.test>",
			env: []string{"GIT_AUTHOR_NAME=Env Author", "GIT_COMMITTER_NAME=Env Committer"},
		},
		{name: "missing overrides use erga config", author: ergaIdentity, committer: ergaIdentity},
		{name: "missing erga config uses Git config", config: `{}`, author: gitIdentity, committer: gitIdentity},
		{name: "missing Git config uses OS identity", config: `{}`, author: osIdentity, committer: osIdentity, noGitConfig: true},
		{
			name: "timestamps use local clock", author: ergaIdentity, committer: ergaIdentity,
			env: []string{"GIT_AUTHOR_DATE=invalid", "GIT_COMMITTER_DATE=2000-01-01T00:00:00Z"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newCommitFixture(t)
			if tt.config != "" {
				writeCommitFixtureFile(t, filepath.Join(f.opts.dir, ".erga", "config.json"), []byte(tt.config))
			}
			gitConfig := filepath.Join(t.TempDir(), "gitconfig")
			if !tt.noGitConfig {
				writeCommitFixtureFile(t, gitConfig, []byte("[user]\nname = Git User\nemail = git@example.test\n"))
			}
			f.opts.env = append([]string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + gitConfig}, tt.env...)
			f.add(t, "task.json", "task.md")
			before := time.Now().Unix()
			r := f.commit(t, "record identity")
			r.wantCode(t, 0)
			if r.code != 0 {
				return
			}
			var got struct {
				Author, Committer struct {
					Name, Email string
					Date        time.Time
				}
				Date time.Time
			}
			show := ergaWith(t, f.opts, "show", "--json")
			show.wantCode(t, 0)
			if err := decodeJSON(show.stdout, &got); err != nil {
				t.Fatal(err)
			}
			if author := got.Author.Name + " <" + got.Author.Email + ">"; author != tt.author {
				t.Errorf("author = %q, want %q", author, tt.author)
			}
			if committer := got.Committer.Name + " <" + got.Committer.Email + ">"; committer != tt.committer {
				t.Errorf("committer = %q, want %q", committer, tt.committer)
			}
			if after := time.Now().Unix(); got.Date.Unix() < before || got.Date.Unix() > after || !got.Date.Equal(got.Committer.Date) {
				t.Errorf("expected matching local timestamps, got author %s and committer %s", got.Date, got.Committer.Date)
			}
		})
	}
}

func TestCommitRejectsInvalidIdentity(t *testing.T) {
	for _, tt := range []struct{ key, value string }{
		{"GIT_AUTHOR_NAME", ""},
		{"GIT_AUTHOR_EMAIL", "   "},
		{"GIT_AUTHOR_EMAIL", "<author@example.test"},
		{"GIT_COMMITTER_NAME", "Committer>"},
		{"GIT_COMMITTER_EMAIL", "committer@example.test\nextra"},
		{"GIT_COMMITTER_NAME", "Committer\r"},
	} {
		t.Run(tt.key+"="+tt.value, func(t *testing.T) {
			f := newCommitFixture(t)
			f.add(t, "task.json", "task.md")
			f.opts.env = []string{tt.key + "=" + tt.value}
			r := f.commit(t, "invalid identity")
			r.wantCode(t, 1)
			r.wantStderr(t, tt.key)
			ergaWith(t, f.opts, "show", "--json").wantCode(t, 1)
		})
	}
	t.Run("invalid configured fallback", func(t *testing.T) {
		f := newCommitFixture(t)
		writeCommitFixtureFile(t, filepath.Join(f.opts.dir, ".erga", "config.json"),
			[]byte(`{"user.name":"Fixture Author","user.email":"invalid\u0000@example.test"}`))
		f.add(t, "task.json", "task.md")
		f.opts.env = []string{"GIT_AUTHOR_EMAIL=author@example.test"}
		r := f.commit(t, "invalid committer fallback")
		r.wantCode(t, 1)
		r.wantStderr(t, "user.email")
		ergaWith(t, f.opts, "show", "--json").wantCode(t, 1)
	})
}

func TestCommitRequiresStagedMarkdown(t *testing.T) {
	f := newCommitFixture(t)
	f.add(t, "task.json")
	r := f.commit(t, "missing task.md")
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "task.md", "index")
	if count := f.runGit(t, "rev-list", "--all", "--count"); count != "0\n" {
		t.Fatalf("reachable commit count = %q", count)
	}
}

func TestCommitLockContention(t *testing.T) {
	f := newCommitFixture(t)
	f.add(t, "-A")

	// The first commit runs this Git helper during code discovery, after
	// acquiring the repository lock. Files signal that it may continue.
	gate := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	name := "git"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(gate, name), data, 0o700); err != nil {
		t.Fatal(err)
	}
	firstOpts := f.opts
	firstOpts.env = []string{"PATH=" + gate}
	first := start(t, firstOpts, "commit", "-m", "first")
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	if err := waitForCommitSignal(ctx, filepath.Join(gate, "entered")); err != nil {
		t.Fatalf("waiting for first commit to discover Git: %v", err)
	}

	second := start(t, f.opts, "commit", "-m", "second", "--allow-empty")
	r := second.wait(t)
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "repository is locked")
	writeCommitFixtureFile(t, filepath.Join(gate, "release"), nil)
	r = first.wait(t)
	r.wantCode(t, 0)
	r.wantStdout(t, "first")
	r.wantStderr(t)

	if count := f.runGit(t, "rev-list", "--all", "--count"); count != "1\n" {
		t.Fatalf("reachable commit count = %q", count)
	}
	f.runGit(t, "fsck", "--strict")
	if _, err := os.Stat(filepath.Join(f.opts.dir, ".erga", "lock")); !os.IsNotExist(err) {
		t.Errorf("repository lock should be gone, stat error = %v", err)
	}
}

func runCommitGitHelper() int {
	gate := filepath.Dir(os.Args[0])
	if err := os.WriteFile(filepath.Join(gate, "entered"), nil, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 126
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout)
	defer cancel()
	if err := waitForCommitSignal(ctx, filepath.Join(gate, "release")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 126
	}
	fmt.Fprintln(os.Stderr, "fatal: not a git repository")
	return 128
}

func waitForCommitSignal(ctx context.Context, path string) error {
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func TestCommitRejectsMissingStagedArtifactBlob(t *testing.T) {
	f := newCommitFixture(t)
	const artifacts = `{"version":1,"artifacts":[]}`
	f.write(t, "artifacts.json", artifacts)
	f.add(t, "-A")
	hash := strings.TrimSpace(f.runGit(t, "hash-object", filepath.Join(f.work, "artifacts.json")))
	if err := os.Remove(filepath.Join(f.store, "objects", hash[:2], hash[2:])); err != nil {
		t.Fatal(err)
	}
	r := f.commit(t, "missing blob")
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "artifacts.json", "missing blob")
	if count := f.runGit(t, "rev-list", "--all", "--count"); count != "0\n" {
		t.Fatalf("reachable commit count = %q", count)
	}
}

func TestCommitManualAgentAttribution(t *testing.T) {
	f := newCommitFixture(t)
	f.add(t, "-A")
	for _, value := range []string{"", "codex\nErga-Agent: injected", "code\tx", "code\u0085x"} {
		r := f.commit(t, "invalid agent", "--agent", value)
		r.wantCode(t, 2)
		r.wantStdout(t)
		r.wantStderr(t, "--agent")
	}
	if count := f.runGit(t, "rev-list", "--all", "--count"); count != "0\n" {
		t.Fatalf("reachable commit count = %q", count)
	}

	r := f.commit(t, "manual attribution", "--agent", "codex")
	r.wantCode(t, 0)
	r.wantStdout(t, "manual attribution")
	r.wantStderr(t)
	trailers := f.runGit(t, "log", "-1", "--format=%(trailers)")
	if !strings.Contains(trailers, "Erga-Agent: codex\n") || strings.Contains(trailers, "Erga-Model:") || strings.Contains(trailers, "Erga-Session:") {
		t.Fatalf("unexpected attribution trailers: %q", trailers)
	}

	r = f.commit(t, "no attribution", "--allow-empty")
	r.wantCode(t, 0)
	r.wantStdout(t, "no attribution")
	r.wantStderr(t)
	if trailers := f.runGit(t, "log", "-1", "--format=%(trailers)"); strings.Contains(trailers, "Erga-Agent:") {
		t.Fatalf("unexpected attribution trailers: %q", trailers)
	}
}
