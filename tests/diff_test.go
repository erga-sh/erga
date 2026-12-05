package tests

import (
	"fmt"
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
		args = append([]string{"--git-dir=" + f.store, "--work-tree=" + f.work, "diff", "--no-color", "--no-ext-diff", "--abbrev=7"}, args...)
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

func TestDiffRenamesAndHunksAgainstGit(t *testing.T) {
	f := newCommitFixture(t)
	const old = "\n    b\nB\n}\nB\n    b\n    a\n\nA\n    b\n"
	const formFeedOld = "start\n\f\n    body\n\f\nend\n"
	const formFeedNext = "start\n\f\n\f\n    body\n\f\nend\n"
	const next = "\n    b\nB\n}\nB\n\nB\n    b\n    a\n\nA\n    b\n"
	const common = "row 1\nrow 2\nrow 3\nrow 4\nrow 5\nrow 6\n"
	var largeOld, largeNext strings.Builder
	for i := 1; i <= 3000; i++ {
		line := fmt.Sprintf("%d\n", i)
		largeOld.WriteString(line)
		switch i {
		case 10:
			largeNext.WriteString("edited near the start\n")
		case 2990:
			largeNext.WriteString("edited near the end\n")
		default:
			largeNext.WriteString(line)
		}
	}
	var shiftOld, shiftNext strings.Builder
	for i := 1; i <= 10000; i++ {
		line := fmt.Sprintf("%d\n", i)
		shiftOld.WriteString(line)
		if i == 10 {
			shiftNext.WriteString("inserted near the start\n")
		}
		if i != 9990 {
			shiftNext.WriteString(line)
		}
	}
	before := map[string]string{
		"large-sparse.txt":        largeOld.String(),
		"large-shift.txt":         shiftOld.String(),
		"repeat.txt":              old,
		"form-feed.txt":           formFeedOld,
		"old/priority.txt":        common + "row 7\nrow 8\n",
		"old/tiny.txt":            "tiny\n",
		"paths/up/sub/parent.txt": "move to parent\n",
		"paths/down/child.txt":    "move to child\n",
		"old/exact name.txt":      "identical content\n",
		"old/chunk.txt":           strings.Repeat("x", 64) + strings.Repeat("a", 64),
		"old/edited.txt":          "sameaaa\noldbbbb\n",
		"old/unmatched.txt":       "shared\n" + strings.Repeat("before\n", 4),
	}
	after := map[string]string{
		"large-sparse.txt":         largeNext.String(),
		"large-shift.txt":          shiftNext.String(),
		"repeat.txt":               next,
		"form-feed.txt":            formFeedNext,
		"new/priority.txt":         common + "row X\nrow Y\n",
		"new/other.txt":            common + "row 7\nrow Z\n",
		"new/large.txt":            "tiny\n" + strings.Repeat("extra\n", 1024),
		"paths/up/parent.txt":      "move to parent\n",
		"paths/down/sub/child.txt": "move to child\n",
		"new/exact name.txt":       "identical content\n",
		"new/chunk.txt":            strings.Repeat("x", 64) + strings.Repeat("b", 64),
		"new/edited.txt":           "sameaaa\nnewcccc\n",
		"new/unmatched.txt":        "shared\n" + strings.Repeat("differ\n", 4),
	}
	for path, content := range before {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(f.work, path)), 0o700); err != nil {
			t.Fatal(err)
		}
		f.write(t, path, content)
	}
	f.add(t, "-A")
	f.commit(t, "before").wantCode(t, 0)
	for path := range before {
		if _, retained := after[path]; retained {
			continue
		}
		if err := os.Remove(filepath.Join(f.work, path)); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range after {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(f.work, path)), 0o700); err != nil {
			t.Fatal(err)
		}
		f.write(t, path, content)
	}
	f.add(t, "-A")
	opts := options{dir: f.opts.dir, env: []string{
		"GIT_INDEX_FILE=" + filepath.Join(f.opts.dir, ".erga", "index"),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"COLUMNS=80", "LC_ALL=C",
	}}
	gitDiff := func(args ...string) string {
		t.Helper()
		p, err := launch(t, f.git, opts, append([]string{"--git-dir=" + f.store, "--work-tree=" + f.work, "-c", "core.autocrlf=false", "diff", "--no-color"}, args...))
		if err != nil {
			t.Fatal(err)
		}
		g := p.wait(t)
		g.wantCode(t, 0)
		g.wantStderr(t)
		return g.stdout
	}
	check := func(args ...string) string {
		t.Helper()
		r := ergaWith(t, f.opts, append([]string{"diff"}, args...)...)
		r.wantCode(t, 0)
		r.wantStderr(t)
		if want := gitDiff(args...); r.stdout != want {
			r.errorf(t, "diff output mismatch, want:\n%s", want)
		}
		return r.stdout
	}
	staged := check("--staged")
	check("--staged", "--stat")
	check("--staged", "--name-only")
	checkDiffPatch(t, f, staged, before, after)

	f.commit(t, "after").wantCode(t, 0)
	check("HEAD^", "HEAD")
	checkDiffPatch(t, f, check("HEAD", "HEAD^"), after, before)
	shown := ergaWith(t, f.opts, "show", "HEAD")
	shown.wantCode(t, 0)
	shown.wantStdout(t, staged)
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
	r.wantStdout(t, "diff --git a/old.md b/new.md\nsimilarity index 100%\nrename from old.md\nrename to new.md")
	r.wantStderr(t)

	checkDiffPatch(t, f, r.stdout, map[string]string{"repeated.md": old, "old.md": moved}, map[string]string{"repeated.md": next, "new.md": moved})
}

func checkDiffPatch(t *testing.T, f commitFixture, patch string, before, after map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for path, content := range before {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, path)), 0o700); err != nil {
			t.Fatal(err)
		}
		writeCommitFixtureFile(t, filepath.Join(dir, path), []byte(content))
	}
	applyOpts := options{dir: dir, stdin: patch, env: []string{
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
	for path, want := range after {
		got, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil || string(got) != want {
			t.Errorf("%s after applying patch = %q, %v, want %q", path, got, err, want)
		}
	}
	for path := range before {
		if _, retained := after[path]; retained {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, path)); !os.IsNotExist(err) {
			t.Errorf("%s after applying patch should be absent, stat error = %v", path, err)
		}
	}
}

func TestDiffBoundedHunkReconstructsTarget(t *testing.T) {
	f := newCommitFixture(t)
	const prefix = "header\nkeep 1\nkeep 2\nkeep 3\nkeep 4\n"
	const suffix = "keep 5\nkeep 6\nkeep 7\nkeep 8\nfooter\n"
	before := prefix + strings.Repeat("before\n", 3000) + suffix
	after := prefix + strings.Repeat("after\n", 3000) + suffix
	f.write(t, "large.txt", before)
	f.add(t, "-A")
	f.commit(t, "before").wantCode(t, 0)
	f.write(t, "large.txt", after)

	r := ergaWith(t, f.opts, "diff")
	r.wantCode(t, 0)
	r.wantStderr(t)
	r.wantStdout(t, "@@ -3,3006 +3,3006 @@")
	checkDiffPatch(t, f, r.stdout, map[string]string{"large.txt": before}, map[string]string{"large.txt": after})
}
