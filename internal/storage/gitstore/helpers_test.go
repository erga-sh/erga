package gitstore

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/erga-sh/erga/internal/storage"
)

var ctx = context.Background()

var testAuthor = storage.Signature{
	Name:  "test author",
	Email: "author@example.com",
	When:  time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC),
}

// newRepo creates a repository in a temporary .erga directory and returns
// it with its default work tree.
func newRepo(t *testing.T) (*Repo, *WorkTree) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), ".erga")
	r, err := Init(ctx, dir)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	w, err := r.DefaultWorkTree()
	if err != nil {
		t.Fatalf("DefaultWorkTree: %v", err)
	}
	return r, w
}

func writeFile(t *testing.T, w *WorkTree, path, content string) {
	t.Helper()
	full := filepath.Join(w.Path(), filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func removeFile(t *testing.T, w *WorkTree, path string) {
	t.Helper()
	if err := os.Remove(filepath.Join(w.Path(), filepath.FromSlash(path))); err != nil {
		t.Fatal(err)
	}
}

func metadata(kind storage.Kind) *storage.Metadata {
	return &storage.Metadata{Version: storage.MetadataVersion, Kind: kind, Task: "t_01JD6X3Q8Y9K2M4N5P6R7S8T9V"}
}

// commitAll stages everything and commits it.
func commitAll(t *testing.T, w *WorkTree, msg string) storage.Commit {
	t.Helper()
	if err := w.StageAll(ctx); err != nil {
		t.Fatalf("StageAll: %v", err)
	}
	c, err := w.Commit(ctx, storage.CommitRequest{Message: msg, Author: testAuthor, Metadata: metadata(storage.KindManual)})
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	return c
}

func statusMap(t *testing.T, w *WorkTree) map[string]storage.FileStatus {
	t.Helper()
	st, err := w.Status(ctx)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	m := map[string]storage.FileStatus{}
	for _, s := range st {
		m[s.Path] = s
	}
	return m
}

// history returns the first-parent chain from id, newest first.
func history(t *testing.T, r *Repo, id storage.ID) []storage.Commit {
	t.Helper()
	var out []storage.Commit
	for id != "" {
		c, err := r.Commit(ctx, id)
		if err != nil {
			t.Fatalf("Commit(%s): %v", id, err)
		}
		out = append(out, c)
		id = ""
		if len(c.Parents) > 0 {
			id = c.Parents[0]
		}
	}
	return out
}

// gitPath returns the path of the git executable. Tests that need it are
// skipped when it is missing, unless ERGA_REQUIRE_GIT=1, which CI sets so
// that interoperability is always tested there.
func gitPath(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		if os.Getenv("ERGA_REQUIRE_GIT") == "1" {
			t.Fatalf("git executable required (ERGA_REQUIRE_GIT=1): %v", err)
		}
		t.Skip("git executable not found")
	}
	return p
}

// runGit runs git with a clean, deterministic environment and returns its
// standard output.
func runGit(t *testing.T, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command(gitPath(t), args...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=git author", "GIT_AUTHOR_EMAIL=git@example.com",
		"GIT_COMMITTER_NAME=git author", "GIT_COMMITTER_EMAIL=git@example.com",
	)
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// fsck runs git fsck --strict on the repository's store.
func fsck(t *testing.T, r *Repo) {
	t.Helper()
	runGit(t, nil, "--git-dir", r.StorePath(), "fsck", "--strict", "--no-dangling")
}
