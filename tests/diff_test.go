package tests

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDiffAgainstGit(t *testing.T) {
	f := newCommitFixture(t)
	f.runGit(t, "config", "core.autocrlf", "false")
	f.runGit(t, "config", "core.filemode", "false")
	gitOpts := options{dir: f.opts.dir, env: []string{
		"GIT_INDEX_FILE=" + filepath.Join(f.opts.dir, ".erga", "index"),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"COLUMNS=80", "LC_ALL=C",
	}}
	gitDiff := func(args ...string) string {
		t.Helper()
		args = append([]string{"--git-dir=" + f.store, "--work-tree=" + f.work, "diff", "--no-color", "--no-ext-diff", "--no-renames", "--abbrev=7"}, args...)
		p, err := launch(t, f.git, gitOpts, args)
		if err != nil {
			t.Fatal(err)
		}
		r := p.wait(t)
		r.wantCode(t, 0)
		r.wantStderr(t)
		return r.stdout
	}
	check := func(args, gitArgs []string, status string, code int) {
		t.Helper()
		r := ergaWith(t, f.opts, append([]string{"diff"}, args...)...)
		r.wantCode(t, code)
		r.wantStderr(t)
		if want := status + gitDiff(gitArgs...); r.stdout != want {
			r.errorf(t, "diff output mismatch, want:\n%s", want)
		}
	}
	f.write(t, "deleted.md", "old line\n")
	oldNotes := strings.Repeat("before\n", 50)
	f.write(t, "notes.md", oldNotes)
	f.write(t, "binary.dat", "\x00old")
	f.add(t, "-A")
	check([]string{"--staged", "--exit-code"}, []string{"--staged"}, "", 1)

	first := f.commit(t, "first")
	first.wantCode(t, 0)
	check([]string{"--staged", "--exit-code"}, []string{"--staged"}, "", 0)
	f.write(t, "task.json", strings.Replace(initialTask, "in_progress", "done", 1))
	f.write(t, "binary.dat", "\x00new")
	f.write(t, "added.md", "new line\n")
	if err := os.Remove(filepath.Join(f.work, "deleted.md")); err != nil {
		t.Fatal(err)
	}
	check(nil, nil, "status: in_progress → done\n", 0)
	f.add(t, "-A")
	f.write(t, "ignored.md", "untracked\n")
	check([]string{"HEAD", "--exit-code"}, []string{"HEAD"}, "status: in_progress → done\n", 1)
	check([]string{"--staged"}, []string{"--staged"}, "status: in_progress → done\n", 0)
	for _, args := range [][]string{{"--stat"}, {"--name-only"}, {"--stat", "--name-only"}, {"--name-only", "--stat"}} {
		check(append([]string{"--staged", "--exit-code"}, args...), append([]string{"--staged"}, args...), "status: in_progress → done\n", 1)
	}
	second := f.commit(t, "second")
	second.wantCode(t, 0)
	check([]string{"HEAD~1", "main"}, []string{"HEAD~1", "main"}, "status: in_progress → done\n", 0)
	check([]string{"--exit-code"}, nil, "", 0)

	if runtime.GOOS != "windows" {
		f.runGit(t, "config", "core.filemode", "true")
		if err := os.Chmod(filepath.Join(f.work, "binary.dat"), 0o700); err != nil {
			t.Fatal(err)
		}
		check([]string{"--stat"}, []string{"--stat"}, "", 0)
		f.add(t, "binary.dat")
		check([]string{"--staged", "--stat"}, []string{"--staged", "--stat"}, "", 0)
		f.commit(t, "change binary mode").wantCode(t, 0)
		check([]string{"--stat", "HEAD~1", "HEAD"}, []string{"--stat", "HEAD~1", "HEAD"}, "", 0)
	}

	// A balanced replacement exercises rounding on both sides of the stat bar.
	f.write(t, "notes.md", strings.Repeat("after\n", 50))
	check([]string{"--stat"}, []string{"--stat"}, "", 0)
	f.write(t, "notes.md", oldNotes)

	f.write(t, strings.Repeat("x", 70)+".md", strings.Repeat("large change\n", 1000))
	f.write(t, "small.md", strings.Repeat("small change\n", 75))
	f.write(t, "binary.dat", "\x00more")
	f.add(t, "-A")
	check([]string{"--staged", "--stat"}, []string{"--staged", "--stat"}, "", 0)
}

func TestDiffExitCodes(t *testing.T) {
	dir := t.TempDir()
	opts := options{dir: dir}
	r := ergaWith(t, opts, "diff", "--exit-code")
	r.wantCode(t, 3)
	r.wantStdout(t)
	r.wantStderr(t, "repository")

	init := ergaWith(t, opts, "init", "--no-exclude")
	init.wantCode(t, 0)
	for _, args := range [][]string{{"--exit-code"}, {"--staged", "--exit-code"}} {
		r := ergaWith(t, opts, append([]string{"diff"}, args...)...)
		r.wantCode(t, 0)
		r.wantStdout(t)
		r.wantStderr(t)
	}
	for _, rev := range []string{"HEAD", "missing"} {
		r := ergaWith(t, opts, "diff", "--exit-code", rev)
		r.wantCode(t, 1)
		r.wantStdout(t)
		r.wantStderr(t, "unknown revision", rev)
	}
	for _, args := range [][]string{{"--invalid"}, {"--staged", "HEAD"}, {"a", "b", "c"}} {
		r := ergaWith(t, opts, append([]string{"diff"}, args...)...)
		r.wantCode(t, 2)
		r.wantStdout(t)
		r.wantStderr(t, "usage: erga diff")
	}
}

func TestDiffPatchReconstructsTarget(t *testing.T) {
	f := newCommitFixture(t)
	const old = "start\nrepeat\nold\nrepeat\nrepeat\nkeep\nrepeat\nremove\nrepeat\nend\n"
	const next = "start\nrepeat\nrepeat\nnew\nrepeat\nkeep\nrepeat\nrepeat\nend\n"
	const moved = "unchanged content\n"
	f.write(t, "repeated.md", old)
	f.write(t, "old.md", moved)
	f.add(t, "-A")
	f.commit(t, "baseline").wantCode(t, 0)
	f.write(t, "repeated.md", next)
	if err := os.Rename(filepath.Join(f.work, "old.md"), filepath.Join(f.work, "new.md")); err != nil {
		t.Fatal(err)
	}
	f.add(t, "-A")

	// The production diff runs with no Git executable on its PATH.
	opts := options{dir: f.opts.dir, env: []string{"PATH=" + t.TempDir()}}
	r := ergaWith(t, opts, "diff", "--staged")
	r.wantCode(t, 0)
	r.wantStdout(t, "diff --git a/new.md b/new.md\nnew file mode", "diff --git a/old.md b/old.md\ndeleted file mode")
	r.wantStderr(t)

	dir := t.TempDir()
	writeCommitFixtureFile(t, filepath.Join(dir, "repeated.md"), []byte(old))
	writeCommitFixtureFile(t, filepath.Join(dir, "old.md"), []byte(moved))
	applyOpts := options{dir: dir, stdin: r.stdout, env: []string{
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
	}}
	p, err := launch(t, f.git, applyOpts, []string{"apply", "-"})
	if err != nil {
		t.Fatal(err)
	}
	applied := p.wait(t)
	applied.wantCode(t, 0)
	applied.wantStdout(t)
	applied.wantStderr(t)
	for path, want := range map[string]string{"repeated.md": next, "new.md": moved} {
		got, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil || string(got) != want {
			t.Errorf("%s after applying patch = %q, %v, want %q", path, got, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "old.md")); !os.IsNotExist(err) {
		t.Errorf("old.md after applying patch should be absent, stat error = %v", err)
	}
}
