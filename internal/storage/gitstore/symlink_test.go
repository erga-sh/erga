package gitstore

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

// TestStageRecordsLiteralSymlinkTarget checks that staging a symbolic link
// records the target readlink returns, the same bytes and mode git add
// records. An absolute target must not be rewritten relative to the work
// tree. The test skips where the OS cannot create symbolic links.
func TestStageRecordsLiteralSymlinkTarget(t *testing.T) {
	// Creating a symlink on Windows can require a privilege the test
	// runner does not have. Where it does work, the other storage tests
	// already stage relative links. This test checks absolute targets
	// against native git, which is the Unix case from issue #26.
	if runtime.GOOS == "windows" {
		t.Skip("symbolic link staging is verified against git on Unix")
	}
	r, w := newRepo(t)
	probe := filepath.Join(t.TempDir(), "probe")
	if err := os.Symlink("target", probe); err != nil {
		t.Skipf("cannot create symbolic links: %v", err)
	}

	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(outside, "some-target")
	sep := string(filepath.Separator)
	writeFile(t, w, "task.md", "task\n")
	writeFile(t, w, "dir/note.md", "note\n")
	links := []symLink{
		{"link", abs},
		{"dir/abs", abs},
		{"rel", "nested/file"},
		{"climb", ".." + sep + "outside"},
		{"dotdot", abs + sep + ".." + sep + "other"},
		{"trail", abs + sep},
		{"space", filepath.Join(outside, "some target")},
		{"dangling", filepath.Join(outside, "missing")},
		{"dirlink", outside},
		{"empty", ""},
		{"nl", "foo\nbar"},
		{"root", sep},
		{"unicode", sep + "tmp" + sep + "ğüş"},
		{"dbl", sep + sep + "tmp" + sep + "foo"},
		{"inside", filepath.Join(w.Path(), "task.md")},
	}
	links = linksThisOSCanStore(t, links)
	for _, l := range links {
		makeLink(t, w.Path(), l)
	}

	// same links, added by git itself, are the oracle for the staged blobs
	gitDir := t.TempDir()
	runGit(t, nil, "-C", gitDir, "init", "-q", "-b", "main")
	writeTreeFile(t, gitDir, "task.md", "task\n")
	writeTreeFile(t, gitDir, "dir/note.md", "note\n")
	for _, l := range links {
		makeLink(t, gitDir, l)
	}
	runGit(t, nil, "-C", gitDir, "-c", "core.symlinks=true", "add", "-A")

	t.Run("selected path", func(t *testing.T) {
		if err := w.Stage(ctx, "link"); err != nil {
			t.Fatal(err)
		}
		assertStagedLink(t, r, w, gitDir, "link")
		// git status --short collapses the wholly untracked directory to dir/.
		want := map[string]storage.FileStatus{
			"link":        {Path: "link", Staged: storage.Added},
			"task.md":     {Path: "task.md", Unstaged: storage.Untracked},
			"dir/abs":     {Path: "dir/abs", Unstaged: storage.Untracked, UntrackedDir: "dir/"},
			"dir/note.md": {Path: "dir/note.md", Unstaged: storage.Untracked, UntrackedDir: "dir/"},
		}
		for _, l := range links {
			if _, ok := want[l.path]; ok {
				continue
			}
			want[l.path] = storage.FileStatus{Path: l.path, Unstaged: storage.Untracked}
		}
		assertStatus(t, w, want)
	})

	t.Run("directory", func(t *testing.T) {
		if err := w.Stage(ctx, "dir"); err != nil {
			t.Fatal(err)
		}
		assertStagedLink(t, r, w, gitDir, "dir/abs")
		mode, content := stagedBlob(t, r, "dir/note.md")
		if mode != "100644" || content != "note\n" {
			t.Errorf("dir/note.md = %s %q", mode, content)
		}
		// a link to a directory is the link, not the files it points at
		if got := stagedEntry(t, r, "dirlink/secret"); got != "" {
			t.Errorf("dirlink/secret is staged:\n%s", got)
		}
		if _, content := stagedBlob(t, r, "link"); content != abs {
			t.Errorf("staging dir changed link to %q", content)
		}
	})

	t.Run("stage all", func(t *testing.T) {
		if err := w.StageAll(ctx); err != nil {
			t.Fatal(err)
		}
		for _, l := range links {
			assertStagedLink(t, r, w, gitDir, l.path)
		}
		if got := stagedEntry(t, r, "dirlink/secret"); got != "" {
			t.Errorf("dirlink/secret is staged:\n%s", got)
		}
		want := map[string]storage.FileStatus{
			"task.md":     {Path: "task.md", Staged: storage.Added},
			"dir/note.md": {Path: "dir/note.md", Staged: storage.Added},
		}
		for _, l := range links {
			want[l.path] = storage.FileStatus{Path: l.path, Staged: storage.Added}
		}
		assertStatus(t, w, want)

		// staging again must not rewrite a target or mark the link dirty
		if err := w.StageAll(ctx); err != nil {
			t.Fatal(err)
		}
		assertStagedLink(t, r, w, gitDir, "link")
		assertStatus(t, w, want)

		for _, l := range links {
			if got := readFile(t, w, indexState, l.path); got != mustReadlink(t, w, l.path) {
				t.Errorf("ReadFile(index, %s) = %q", l.path, got)
			}
		}
		if _, err := w.ReadFile(ctx, workTreeState, "link"); !errors.Is(err, storage.ErrInvalidPath) {
			t.Fatalf("ReadFile(work tree, link) = %v, want ErrInvalidPath", err)
		}
	})

	var committed storage.Commit
	t.Run("commit", func(t *testing.T) {
		var err error
		committed, err = w.Commit(ctx, storage.CommitRequest{
			Message:  "links",
			Author:   testAuthor,
			Metadata: metadata(storage.KindManual),
		})
		if err != nil {
			t.Fatal(err)
		}
		if st := statusMap(t, w); len(st) != 0 {
			t.Errorf("status after commit = %v", st)
		}
		for _, l := range links {
			got := runGit(t, nil, "--git-dir", r.StorePath(), "cat-file", "-p", string(committed.ID)+":"+l.path)
			if got != mustReadlink(t, w, l.path) {
				t.Errorf("commit:%s = %q, readlink = %q", l.path, got, mustReadlink(t, w, l.path))
			}
		}
		tree := runGit(t, nil, "--git-dir", r.StorePath(), "ls-tree", string(committed.ID), "link", "rel")
		for _, line := range strings.Split(strings.TrimRight(tree, "\n"), "\n") {
			if !strings.HasPrefix(line, "120000 ") {
				t.Errorf("ls-tree = %q, want mode 120000", line)
			}
		}
		if got := diffStates(t, w, commitState(committed), indexState); len(got) != 0 {
			t.Errorf("Diff(commit, index) = %+v", got)
		}
		if _, err := w.Diff(ctx, indexState, workTreeState); !errors.Is(err, storage.ErrInvalidPath) {
			t.Errorf("Diff(index, work tree) = %v, want ErrInvalidPath", err)
		}
		fsck(t, r)
	})

	t.Run("retarget", func(t *testing.T) {
		next := filepath.Join(outside, "other-target")
		replaceLink(t, w.Path(), "link", next)
		replaceLink(t, gitDir, "link", next)
		runGit(t, nil, "-C", gitDir, "-c", "core.symlinks=true", "add", "--", "link")
		st := statusMap(t, w)
		if st["link"] != (storage.FileStatus{Path: "link", Unstaged: storage.Modified}) {
			t.Errorf("status after retarget = %+v", st["link"])
		}
		if err := w.Stage(ctx, "link"); err != nil {
			t.Fatal(err)
		}
		assertStagedLink(t, r, w, gitDir, "link")
		if st := statusMap(t, w); st["link"] != (storage.FileStatus{Path: "link", Staged: storage.Modified}) {
			t.Errorf("status after staging retarget = %+v", st["link"])
		}
	})

	t.Run("file becomes symlink", func(t *testing.T) {
		replaceLink(t, w.Path(), "task.md", abs)
		replaceLink(t, gitDir, "task.md", abs)
		runGit(t, nil, "-C", gitDir, "-c", "core.symlinks=true", "add", "--", "task.md")
		if err := w.Stage(ctx, "task.md"); err != nil {
			t.Fatal(err)
		}
		assertStagedLink(t, r, w, gitDir, "task.md")
	})

	t.Run("symlink becomes file", func(t *testing.T) {
		full := filepath.Join(w.Path(), "rel")
		if err := os.Remove(full); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("now a file\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gfull := filepath.Join(gitDir, "rel")
		if err := os.Remove(gfull); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(gfull, []byte("now a file\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, nil, "-C", gitDir, "-c", "core.symlinks=true", "add", "--", "rel")
		if err := w.Stage(ctx, "rel"); err != nil {
			t.Fatal(err)
		}
		mode, content := stagedBlob(t, r, "rel")
		gmode, gcontent := gitIndexBlob(t, gitDir, "rel")
		if mode != "100644" || content != "now a file\n" || mode != gmode || content != gcontent {
			t.Errorf("rel = %s %q, git = %s %q", mode, content, gmode, gcontent)
		}
	})
}

type symLink struct {
	path   string
	target string
}

// linksThisOSCanStore drops a target the host refuses to create.
// Linux symlink(2) returns ENOENT when the target is empty, so that
// case runs only where the OS allows it. Every other target is required.
func linksThisOSCanStore(t *testing.T, links []symLink) []symLink {
	t.Helper()
	out := make([]symLink, 0, len(links))
	for _, l := range links {
		probe := filepath.Join(t.TempDir(), "probe")
		if err := os.Symlink(l.target, probe); err != nil {
			if l.target != "" {
				t.Fatalf("cannot create symlink %s -> %q: %v", l.path, l.target, err)
			}
			t.Logf("skip empty symlink target: %v", err)
			continue
		}
		out = append(out, l)
	}
	return out
}

func makeLink(t *testing.T, root string, l symLink) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(l.path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(l.target, full); err != nil {
		t.Fatal(err)
	}
}

func replaceLink(t *testing.T, root, path, target string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(path))
	if err := os.Remove(full); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Fatal(err)
	}
}

func writeTreeFile(t *testing.T, root, path, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustReadlink(t *testing.T, w *WorkTree, path string) string {
	t.Helper()
	got, err := os.Readlink(filepath.Join(w.Path(), filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func assertStatus(t *testing.T, w *WorkTree, want map[string]storage.FileStatus) {
	t.Helper()
	if got := statusMap(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("status:\n got %v\nwant %v", got, want)
	}
}

func assertStagedLink(t *testing.T, r *Repo, w *WorkTree, gitDir, path string) {
	t.Helper()
	mode, content := stagedBlob(t, r, path)
	gmode, gcontent := gitIndexBlob(t, gitDir, path)
	want := mustReadlink(t, w, path)
	if mode != "120000" || content != want || mode != gmode || content != gcontent {
		t.Errorf("%s: erga %s %q, readlink %q, git %s %q", path, mode, content, want, gmode, gcontent)
	}
	if rew, ok := chrootRewrittenTarget(w.Path(), want); ok && rew != want && content == rew {
		t.Errorf("%s recorded the chroot-rewritten target %q", path, rew)
	}
}

// chrootRewrittenTarget is the link text billy's chroot filesystem returns
// for an absolute target: a leading separator plus the path relative to the
// work tree. Relative targets are returned unchanged, and ok is false.
func chrootRewrittenTarget(worktree, target string) (string, bool) {
	if !filepath.IsAbs(target) && !strings.HasPrefix(target, string(filepath.Separator)) {
		return "", false
	}
	rel, err := filepath.Rel(worktree, target)
	if err != nil {
		return "", false
	}
	return string(filepath.Separator) + rel, true
}

func stagedBlob(t *testing.T, r *Repo, path string) (mode, content string) {
	t.Helper()
	line := stagedEntry(t, r, path)
	if line == "" {
		t.Fatalf("git ls-files has no entry for %s", path)
	}
	fields := strings.Fields(line)
	if len(fields) < 3 {
		t.Fatalf("git ls-files %s: %q", path, line)
	}
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(filepath.Dir(r.StorePath()), indexFile)}
	content = runGit(t, env, "--git-dir", r.StorePath(), "cat-file", "-p", fields[1])
	return fields[0], content
}

func stagedEntry(t *testing.T, r *Repo, path string) string {
	t.Helper()
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(filepath.Dir(r.StorePath()), indexFile)}
	return strings.TrimSpace(runGit(t, env, "--git-dir", r.StorePath(), "ls-files", "-s", "--", path))
}

func gitIndexBlob(t *testing.T, dir, path string) (mode, content string) {
	t.Helper()
	line := strings.TrimSpace(runGit(t, nil, "-C", dir, "ls-files", "-s", "--", path))
	if line == "" {
		t.Fatalf("git ls-files has no entry for %s", path)
	}
	fields := strings.Fields(line)
	if len(fields) < 3 {
		t.Fatalf("git ls-files %s: %q", path, line)
	}
	content = runGit(t, nil, "-C", dir, "cat-file", "-p", fields[1])
	return fields[0], content
}
