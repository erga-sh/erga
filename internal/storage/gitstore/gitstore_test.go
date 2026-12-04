package gitstore

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/lock"
	"github.com/erga-sh/erga/internal/storage"
)

func TestLayout(t *testing.T) {
	r, w := newRepo(t)
	dir := filepath.Dir(r.StorePath())

	for _, p := range []string{"store", "work"} {
		if fi, err := os.Stat(filepath.Join(dir, p)); err != nil || !fi.IsDir() {
			t.Errorf("%s is not a directory: %v", p, err)
		}
	}
	if w.Path() != mustAbs(t, filepath.Join(dir, "work")) {
		t.Errorf("work tree path = %s", w.Path())
	}

	// the store is bare: no work tree configured inside it
	cfg, err := os.ReadFile(filepath.Join(r.StorePath(), "config"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfg), "bare = true") {
		t.Errorf("store config is not bare:\n%s", cfg)
	}
	if strings.Contains(string(cfg), "worktree") {
		t.Errorf("store config names a work tree:\n%s", cfg)
	}
	// the work tree holds no Git metadata
	if _, err := os.Stat(filepath.Join(w.Path(), ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("work tree contains .git: %v", err)
	}

	head, err := w.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if head != (storage.Head{Branch: storage.Branch("main")}) {
		t.Errorf("HEAD = %+v, want unborn main", head)
	}

	// committing writes the index next to the store, not inside it
	writeFile(t, w, "task.md", "objective")
	commitAll(t, w, "first")
	if _, err := os.Stat(filepath.Join(dir, "index")); err != nil {
		t.Errorf("index not at .erga/index: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.StorePath(), "index")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("store contains an index: %v", err)
	}

	again, err := Open(ctx, dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if again.StorePath() != r.StorePath() {
		t.Errorf("reopened store path = %s", again.StorePath())
	}
	if _, err := Init(ctx, dir); err == nil {
		t.Error("Init over an existing repository succeeded")
	}
	fsck(t, r)
}

func TestOpenNotARepository(t *testing.T) {
	for name, dir := range map[string]string{
		"missing directory": filepath.Join(t.TempDir(), "nope"),
		"empty directory":   t.TempDir(),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Open(ctx, dir); !errors.Is(err, storage.ErrRepositoryNotFound) {
				t.Errorf("Open: got %v, want ErrRepositoryNotFound", err)
			}
		})
	}
	t.Run("empty store directory", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "store"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(ctx, dir); !errors.Is(err, storage.ErrRepositoryNotFound) {
			t.Errorf("Open: got %v, want ErrRepositoryNotFound", err)
		}
	})
}

func TestWorkTreeElsewhere(t *testing.T) {
	r, _ := newRepo(t)
	other := t.TempDir()
	w, err := r.WorkTree(other, filepath.Join(t.TempDir(), "other-index"))
	if err != nil {
		t.Fatalf("WorkTree: %v", err)
	}
	if w.Path() != mustAbs(t, other) {
		t.Errorf("Path = %s, want %s", w.Path(), other)
	}
	writeFile(t, w, "task.md", "elsewhere")
	c := commitAll(t, w, "from another work tree")
	got, err := r.Resolve(ctx, storage.Branch("main"))
	if err != nil || got != c.ID {
		t.Errorf("main = %s, %v; want %s", got, err, c.ID)
	}
	if st := statusMap(t, w); len(st) != 0 {
		t.Errorf("status after commit = %v", st)
	}

	if _, err := r.WorkTree(filepath.Join(other, "missing"), filepath.Join(other, "idx")); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("WorkTree on a missing directory: got %v, want ErrNotFound", err)
	}
	fsck(t, r)
}

func TestRefs(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "one")
	c1 := commitAll(t, w, "one")
	writeFile(t, w, "task.md", "two")
	c2 := commitAll(t, w, "two")

	main := storage.Branch("main")
	feature := storage.Branch("feature")
	tag := storage.Tag("v1")

	// create
	if err := r.UpdateRef(ctx, feature, c1.ID, ""); err != nil {
		t.Fatalf("create branch: %v", err)
	}
	if err := r.UpdateRef(ctx, tag, c1.ID, ""); err != nil {
		t.Fatalf("create tag: %v", err)
	}
	if err := r.UpdateRef(ctx, tag, c2.ID, ""); !errors.Is(err, storage.ErrRefChanged) {
		t.Errorf("create existing tag: got %v, want ErrRefChanged", err)
	}

	// list
	refs, err := r.Refs(ctx, "refs/")
	if err != nil {
		t.Fatal(err)
	}
	want := []storage.Ref{{Name: feature, Target: c1.ID}, {Name: main, Target: c2.ID}, {Name: tag, Target: c1.ID}}
	if !reflect.DeepEqual(refs, want) {
		t.Errorf("Refs = %v, want %v", refs, want)
	}
	if tags, _ := r.Refs(ctx, storage.TagPrefix); len(tags) != 1 || tags[0].Name != tag {
		t.Errorf("tags = %v", tags)
	}

	// move, with and without the expected old value
	if err := r.UpdateRef(ctx, feature, c2.ID, c2.ID); !errors.Is(err, storage.ErrRefChanged) {
		t.Errorf("move with stale old value: got %v, want ErrRefChanged", err)
	}
	if got, _ := r.Resolve(ctx, feature); got != c1.ID {
		t.Errorf("feature moved by a failed update: %s", got)
	}
	if err := r.UpdateRef(ctx, feature, c2.ID, c1.ID); err != nil {
		t.Errorf("move: %v", err)
	}

	// delete
	if err := r.DeleteRef(ctx, feature, c1.ID); !errors.Is(err, storage.ErrRefChanged) {
		t.Errorf("delete with stale old value: got %v, want ErrRefChanged", err)
	}
	if err := r.DeleteRef(ctx, feature, c2.ID); err != nil {
		t.Errorf("delete: %v", err)
	}
	if _, err := r.Resolve(ctx, feature); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("resolve deleted branch: got %v, want ErrNotFound", err)
	}

	// invalid input
	if err := r.UpdateRef(ctx, "HEAD", c1.ID, ""); err == nil {
		t.Error("UpdateRef accepted HEAD")
	}
	if err := r.UpdateRef(ctx, storage.Branch("bad..name"), c1.ID, ""); err == nil {
		t.Error("UpdateRef accepted an invalid name")
	}
	if err := r.UpdateRef(ctx, storage.Branch("x"), "0123456789012345678901234567890123456789", ""); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("UpdateRef to a missing commit: got %v, want ErrNotFound", err)
	}
	if _, err := r.Commit(ctx, "not-a-hash"); err == nil {
		t.Error("Commit accepted an invalid id")
	}

	// detached and attached HEAD
	if err := w.DetachHead(ctx, c1.ID); err != nil {
		t.Fatalf("DetachHead: %v", err)
	}
	head, _ := w.Head(ctx)
	if !head.Detached() || head.Commit != c1.ID {
		t.Errorf("detached HEAD = %+v", head)
	}
	if err := w.AttachHead(ctx, main); err != nil {
		t.Fatalf("AttachHead: %v", err)
	}
	head, _ = w.Head(ctx)
	if head != (storage.Head{Branch: main, Commit: c2.ID}) {
		t.Errorf("attached HEAD = %+v", head)
	}
	if err := w.AttachHead(ctx, tag); err == nil {
		t.Error("AttachHead accepted a tag")
	}
	fsck(t, r)
}

func TestWritesFailWhileLocked(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "x")
	c := commitAll(t, w, "x")

	l, err := lock.Acquire(filepath.Join(filepath.Dir(r.StorePath()), "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Release() }()

	writeFile(t, w, "task.md", "y")
	checks := map[string]error{
		"Stage":      w.Stage(ctx, "task.md"),
		"StageAll":   w.StageAll(ctx),
		"UpdateRef":  r.UpdateRef(ctx, storage.Branch("b"), c.ID, ""),
		"DeleteRef":  r.DeleteRef(ctx, storage.Branch("main"), c.ID),
		"AttachHead": w.AttachHead(ctx, storage.Branch("b")),
		"DetachHead": w.DetachHead(ctx, c.ID),
	}
	_, checks["Commit"] = w.Commit(ctx, storage.CommitRequest{Message: "y", Author: testAuthor, AllowEmpty: true})
	for name, err := range checks {
		if !errors.Is(err, storage.ErrLocked) {
			t.Errorf("%s while locked: got %v, want ErrLocked", name, err)
		}
	}
	if got, _ := r.Resolve(ctx, storage.Branch("main")); got != c.ID {
		t.Errorf("main moved while locked: %s", got)
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
