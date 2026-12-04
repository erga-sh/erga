package gitstore

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

var (
	indexState    = storage.State{Kind: storage.IndexState}
	workTreeState = storage.State{Kind: storage.WorkTreeState}
)

func commitState(c storage.Commit) storage.State {
	return storage.State{Kind: storage.CommitState, Commit: c.ID}
}

// symlink creates a symbolic link at path in the work tree, or skips the
// test where the system does not allow it, as on Windows without the
// privilege to create symbolic links.
func symlink(t *testing.T, w *WorkTree, target, path string) {
	t.Helper()
	full := filepath.Join(w.Path(), filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Skipf("cannot create symbolic links: %v", err)
	}
}

func readFile(t *testing.T, w *WorkTree, s storage.State, path string) string {
	t.Helper()
	b, err := w.ReadFile(ctx, s, path)
	if err != nil {
		t.Fatalf("ReadFile(%s, %s): %v", s.Kind, path, err)
	}
	return string(b)
}

func TestReadFileFromEachState(t *testing.T) {
	_, w := newRepo(t)
	writeFile(t, w, "task.md", "committed\n")
	writeFile(t, w, "notes/plan.md", "plan\n")
	c := commitAll(t, w, "base")
	writeFile(t, w, "task.md", "staged\n")
	if err := w.Stage(ctx, "task.md"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, w, "task.md", "edited\n")

	for _, tc := range []struct {
		state storage.State
		want  string
	}{
		{commitState(c), "committed\n"},
		{indexState, "staged\n"},
		{workTreeState, "edited\n"},
	} {
		if got := readFile(t, w, tc.state, "task.md"); got != tc.want {
			t.Errorf("ReadFile(%s, task.md) = %q, want %q", tc.state.Kind, got, tc.want)
		}
		if got := readFile(t, w, tc.state, "notes/plan.md"); got != "plan\n" {
			t.Errorf("ReadFile(%s, notes/plan.md) = %q", tc.state.Kind, got)
		}
	}
}

// TestReadFileReadsUntrackedFiles checks that a file not yet staged, such as
// a new task.json, can be read from the work tree only.
func TestReadFileReadsUntrackedFiles(t *testing.T) {
	_, w := newRepo(t)
	writeFile(t, w, "task.json", "{}\n")
	if got := readFile(t, w, workTreeState, "task.json"); got != "{}\n" {
		t.Errorf("ReadFile(work tree, task.json) = %q", got)
	}
	if _, err := w.ReadFile(ctx, indexState, "task.json"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("ReadFile(index, task.json) = %v, want ErrNotFound", err)
	}
}

func TestReadFileNotFound(t *testing.T) {
	_, w := newRepo(t)
	writeFile(t, w, "notes/plan.md", "plan\n")
	c := commitAll(t, w, "base")
	unborn := storage.State{Kind: storage.CommitState}

	for _, s := range []storage.State{commitState(c), indexState, workTreeState, unborn} {
		for _, path := range []string{"missing.md", "notes", "notes/missing.md", "notes/plan.md/x"} {
			_, err := w.ReadFile(ctx, s, path)
			if !errors.Is(err, storage.ErrNotFound) {
				t.Errorf("ReadFile(%s, %s) = %v, want ErrNotFound", s.Kind, path, err)
			}
		}
	}
}

func TestReadFileRejectsPathsOutsideTheWorkTree(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "task\n")
	c := commitAll(t, w, "base")
	// a file next to the work tree that no read may reach
	if err := os.WriteFile(filepath.Join(filepath.Dir(w.Path()), "secret"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	abs := filepath.Join(r.dir, "secret")

	// Repository path rules apply in every state, on every system.
	repoInvalid := []string{
		"", ".", "..", "../secret", "../../etc/passwd", "a/../task.md",
		"./task.md", "a/./b", "a//b", "/task.md", "task.md/", "//host/share/x",
		"nul\x00byte",
	}
	if runtime.GOOS != "windows" {
		repoInvalid = append(repoInvalid, abs)
	}
	for _, s := range []storage.State{commitState(c), indexState, workTreeState} {
		for _, p := range repoInvalid {
			b, err := w.ReadFile(ctx, s, p)
			if !errors.Is(err, storage.ErrInvalidPath) {
				t.Errorf("ReadFile(%s, %q) = %q, %v, want ErrInvalidPath", s.Kind, p, b, err)
			}
		}
	}

	// Host restrictions apply only to work tree access. On Windows, drives,
	// UNC paths, backslashes, colons, and reserved device names are rejected
	// in the work tree while remaining valid literal names in stored states.
	hostRestricted := []string{
		`C:\Windows\win.ini`, `C:\x`, `C:task.md`, `c:/task.md`,
		`\notes`, `\task.md`, `..\secret`, `a\b`, `a\..\..\secret`,
		`\\host\share\x`, `a:b.md`, `task.md:stream`, `docs\task.md`,
		`NUL`, `AUX`, `docs/CON`,
	}
	if runtime.GOOS == "windows" {
		for _, p := range append([]string{abs}, hostRestricted...) {
			if b, err := w.ReadFile(ctx, workTreeState, p); !errors.Is(err, storage.ErrInvalidPath) {
				t.Errorf("ReadFile(work tree, %q) = %q, %v, want ErrInvalidPath", p, b, err)
			}
		}
		for _, s := range []storage.State{commitState(c), indexState} {
			for _, p := range append([]string{abs}, hostRestricted...) {
				if b, err := w.ReadFile(ctx, s, p); !errors.Is(err, storage.ErrNotFound) {
					t.Errorf("ReadFile(%s, %q) = %q, %v, want ErrNotFound", s.Kind, p, b, err)
				}
			}
		}
	} else {
		for _, s := range []storage.State{commitState(c), indexState, workTreeState} {
			for _, p := range hostRestricted {
				if b, err := w.ReadFile(ctx, s, p); !errors.Is(err, storage.ErrNotFound) {
					t.Errorf("ReadFile(%s, %q) = %q, %v, want ErrNotFound", s.Kind, p, b, err)
				}
			}
		}
	}
}

// outsideDir creates a directory next to the work tree, with a file that
// no read may reach.
func outsideDir(t *testing.T, w *WorkTree) string {
	t.Helper()
	outside := filepath.Join(filepath.Dir(w.Path()), "outside")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	return outside
}

func TestReadFileRejectsSymlinksThatLeaveTheWorkTree(t *testing.T) {
	_, w := newRepo(t)
	outside := outsideDir(t, w)
	writeFile(t, w, "docs/task.md", "task\n")
	secret := filepath.Join("..", "outside", "secret")
	symlink(t, w, secret, "link")
	symlink(t, w, filepath.Join("..", "outside"), "out")
	symlink(t, w, filepath.Join("..", "..", "outside", "secret"), "docs/deep")
	symlink(t, w, filepath.Join(outside, "secret"), "absolute")
	symlink(t, w, "link", "chain")
	symlink(t, w, filepath.Join("docs", "task.md"), "inside")
	symlink(t, w, "docs", "in")
	symlink(t, w, "missing", "dangling")
	if err := w.Stage(ctx, "link", "inside"); err != nil {
		t.Fatal(err)
	}
	c, err := w.Commit(ctx, storage.CommitRequest{Message: "links", Author: testAuthor, Metadata: metadata(storage.KindManual)})
	if err != nil {
		t.Fatal(err)
	}

	// links that lead outside cannot be read from the work tree, nor can
	// paths through any link
	for _, p := range []string{"link", "out", "docs/deep", "absolute", "chain", "out/secret", "in/task.md"} {
		b, err := w.ReadFile(ctx, workTreeState, p)
		if !errors.Is(err, storage.ErrInvalidPath) {
			t.Errorf("ReadFile(work tree, %s) = %q, %v, want ErrInvalidPath", p, b, err)
		}
	}
	// links that stay inside read as their target, as Git records them
	for p, want := range map[string]string{"inside": filepath.Join("docs", "task.md"), "in": "docs", "dangling": "missing"} {
		if got := readFile(t, w, workTreeState, p); got != want {
			t.Errorf("ReadFile(work tree, %s) = %q, want %q", p, got, want)
		}
	}
	// a commit or the index holds a link's target as text, and reading it
	// touches no file
	for _, s := range []storage.State{commitState(c), indexState} {
		if got := readFile(t, w, s, "link"); got != secret {
			t.Errorf("ReadFile(%s, link) = %q, want the link target %q", s.Kind, got, secret)
		}
		if _, err := w.ReadFile(ctx, s, "in/task.md"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("ReadFile(%s, in/task.md) = %v, want ErrNotFound", s.Kind, err)
		}
	}
}

func TestReadFileRejectsInvalidStates(t *testing.T) {
	_, w := newRepo(t)
	writeFile(t, w, "task.md", "task\n")
	c := commitAll(t, w, "base")
	for _, s := range []storage.State{
		{Kind: storage.CommitState, Commit: "not-an-id"},
		{Kind: storage.CommitState, Commit: c.Tree},
		{Kind: storage.CommitState, Commit: "0123456789012345678901234567890123456789"},
		{Kind: storage.StateKind(42)},
	} {
		if _, err := w.ReadFile(ctx, s, "task.md"); err == nil {
			t.Errorf("ReadFile(%+v) succeeded", s)
		}
	}
}
