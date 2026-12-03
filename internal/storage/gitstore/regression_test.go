package gitstore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

// Regression tests for the review of the storage prototype (PR #4).

// TestStageSelectedPathsOnly: staging one path must not stage other
// changes, and staging a path that does not exist must fail.
func TestStageSelectedPathsOnly(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "v1")
	writeFile(t, w, "private.md", "v1")
	writeFile(t, w, "gone.md", "v1")
	writeFile(t, w, "dir/a.md", "v1")
	commitAll(t, w, "base")

	writeFile(t, w, "task.md", "v2")
	writeFile(t, w, "private.md", "v2")
	removeFile(t, w, "gone.md")
	writeFile(t, w, "dir/a.md", "v2")
	writeFile(t, w, "dir/b.md", "new")
	writeFile(t, w, "untracked.md", "x")

	if err := w.Stage(ctx, "task.md", "gone.md", "dir"); err != nil {
		t.Fatalf("Stage: %v", err)
	}
	want := map[string]storage.FileStatus{
		"task.md":      {Path: "task.md", Staged: storage.Modified},
		"gone.md":      {Path: "gone.md", Staged: storage.Deleted},
		"dir/a.md":     {Path: "dir/a.md", Staged: storage.Modified},
		"dir/b.md":     {Path: "dir/b.md", Staged: storage.Added},
		"private.md":   {Path: "private.md", Unstaged: storage.Modified},
		"untracked.md": {Path: "untracked.md", Unstaged: storage.Untracked},
	}
	if got := statusMap(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("status:\n got %v\nwant %v", got, want)
	}

	if err := w.Stage(ctx, "does-not-exist.md"); err == nil {
		t.Error("staging a missing path succeeded")
	}
	if got := statusMap(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("status changed by a failed Stage:\n got %v\nwant %v", got, want)
	}
	fsck(t, r)
}

// TestRejectedCommitLeavesHistory: a commit whose message would not read
// back must be rejected before anything is written.
func TestRejectedCommitLeavesHistory(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "v1")
	base := commitAll(t, w, "base")

	cases := map[string]storage.CommitRequest{
		"message ends with malformed erga trailers": {
			Message: "subject\n\nErga-Version: 1\nErga-Kind: bogus",
		},
		"message ends with valid-looking erga trailers, no metadata": {
			Message: "subject\n\nErga-Version: 1\nErga-Kind: manual\nErga-Task: t_x",
		},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			req.Author = testAuthor
			req.AllowEmpty = true
			if _, err := w.Commit(ctx, req); !errors.Is(err, storage.ErrInvalidMetadata) {
				t.Errorf("Commit: got %v, want ErrInvalidMetadata", err)
			}
			if got, _ := r.Resolve(ctx, storage.Branch("main")); got != base.ID {
				t.Errorf("main moved to %s after a rejected commit", got)
			}
		})
	}
	fsck(t, r)
}

// TestConflictingRefNames: a ref cannot be created when an existing ref is
// a path prefix of it, or the other way round, whether refs are loose or
// packed.
func TestConflictingRefNames(t *testing.T) {
	for _, packed := range []bool{false, true} {
		name := "loose"
		if packed {
			name = "packed"
		}
		t.Run(name, func(t *testing.T) {
			r, w := newRepo(t)
			writeFile(t, w, "task.md", "x")
			c := commitAll(t, w, "base")
			if err := r.UpdateRef(ctx, storage.Branch("topic"), c.ID, ""); err != nil {
				t.Fatal(err)
			}
			if err := r.UpdateRef(ctx, storage.Branch("deep/sub"), c.ID, ""); err != nil {
				t.Fatal(err)
			}
			if packed {
				runGit(t, nil, "--git-dir", r.StorePath(), "pack-refs", "--all")
			}
			for _, conflict := range []storage.RefName{storage.Branch("topic/sub"), storage.Branch("deep")} {
				if err := r.UpdateRef(ctx, conflict, c.ID, ""); !errors.Is(err, storage.ErrRefNameConflict) {
					t.Errorf("UpdateRef(%s): got %v, want ErrRefNameConflict", conflict, err)
				}
				if _, err := r.Resolve(ctx, conflict); !errors.Is(err, storage.ErrNotFound) {
					t.Errorf("%s exists after a rejected update: %v", conflict, err)
				}
			}
			// HEAD cannot be attached to a conflicting unborn branch
			if err := w.AttachHead(ctx, storage.Branch("topic/sub")); !errors.Is(err, storage.ErrRefNameConflict) {
				t.Errorf("AttachHead(topic/sub): got %v, want ErrRefNameConflict", err)
			}
			// an unrelated name that shares a prefix string is fine
			if err := r.UpdateRef(ctx, storage.Branch("topical"), c.ID, ""); err != nil {
				t.Errorf("create topical: %v", err)
			}
			fsck(t, r)
		})
	}
}

// TestAnnotatedTags: refs to annotated tag objects resolve to the commit
// they tag.
func TestAnnotatedTags(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "x")
	c := commitAll(t, w, "base")
	runGit(t, nil, "--git-dir", r.StorePath(), "tag", "-a", "v1", "-m", "release", "main")
	// a tag of a tag
	runGit(t, nil, "--git-dir", r.StorePath(), "tag", "-a", "v1-signed-off", "-m", "again", "v1")

	for _, tag := range []storage.RefName{storage.Tag("v1"), storage.Tag("v1-signed-off")} {
		if got, err := r.Resolve(ctx, tag); err != nil || got != c.ID {
			t.Errorf("Resolve(%s) = %s, %v; want commit %s", tag, got, err, c.ID)
		}
	}
	refs, err := r.Refs(ctx, storage.TagPrefix)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range refs {
		if ref.Target != c.ID {
			t.Errorf("Refs: %s -> %s, want commit %s", ref.Name, ref.Target, c.ID)
		}
	}
	if err := r.DeleteRef(ctx, storage.Tag("v1-signed-off"), c.ID); err != nil {
		t.Errorf("DeleteRef with the tagged commit as old value: %v", err)
	}
	if err := w.DetachHead(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	fsck(t, r)
}

// Regression tests for the second review of PR #4.

// TestStageRejectsEmptyPath: an empty path is an error, not "everything".
func TestStageRejectsEmptyPath(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "v1")
	commitAll(t, w, "base")
	writeFile(t, w, "task.md", "v2")
	writeFile(t, w, "private.md", "secret")

	for _, p := range []string{"", "   "} {
		if err := w.Stage(ctx, p); err == nil {
			t.Errorf("Stage(%q) succeeded", p)
		}
	}
	if err := w.Stage(ctx, "task.md", ""); err == nil {
		t.Error("Stage with one empty path among others succeeded")
	}
	want := map[string]storage.FileStatus{
		"task.md":    {Path: "task.md", Unstaged: storage.Modified},
		"private.md": {Path: "private.md", Unstaged: storage.Untracked},
	}
	if got := statusMap(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("status after rejected Stage:\n got %v\nwant %v", got, want)
	}
	fsck(t, r)
}

// TestStageDirectories: staging a directory stages deletions inside it,
// a file replaced by a directory, and skips ignored files.
func TestStageDirectories(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, ".gitignore", "*.tmp\n")
	writeFile(t, w, "gone/a.md", "a")
	writeFile(t, w, "gone/sub/b.md", "b")
	writeFile(t, w, "becomes-dir", "a file")
	writeFile(t, w, "keep.md", "k")
	commitAll(t, w, "base")

	// a tracked directory deleted entirely
	if err := os.RemoveAll(filepath.Join(w.Path(), "gone")); err != nil {
		t.Fatal(err)
	}
	// a tracked file replaced by a directory of the same name
	removeFile(t, w, "becomes-dir")
	writeFile(t, w, "becomes-dir/inner.md", "now a directory")
	writeFile(t, w, "becomes-dir/scratch.tmp", "ignored")
	writeFile(t, w, "keep.md", "changed, not staged")

	if err := w.Stage(ctx, "gone", "becomes-dir"); err != nil {
		t.Fatalf("Stage: %v", err)
	}
	want := map[string]storage.FileStatus{
		"gone/a.md":            {Path: "gone/a.md", Staged: storage.Deleted},
		"gone/sub/b.md":        {Path: "gone/sub/b.md", Staged: storage.Deleted},
		"becomes-dir":          {Path: "becomes-dir", Staged: storage.Deleted},
		"becomes-dir/inner.md": {Path: "becomes-dir/inner.md", Staged: storage.Added},
		"keep.md":              {Path: "keep.md", Unstaged: storage.Modified},
	}
	if got := statusMap(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("status:\n got %v\nwant %v", got, want)
	}
	if _, err := w.Commit(ctx, storage.CommitRequest{Message: "restructure", Author: testAuthor}); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	fsck(t, r)
}

// cancelAfterFirstCheck is a context that reports cancellation from its
// second Err call on, to cancel an operation after it has started.
type cancelAfterFirstCheck struct {
	context.Context
	calls atomic.Int32
}

func (c *cancelAfterFirstCheck) Err() error {
	if c.calls.Add(1) > 1 {
		return context.Canceled
	}
	return nil
}

// TestCancellationAfterWrite: once a commit, init, or clone has written,
// its result is returned even if the context is cancelled afterwards.
func TestCancellationAfterWrite(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "x")
	if err := w.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	c, err := w.Commit(&cancelAfterFirstCheck{Context: ctx}, storage.CommitRequest{Message: "x", Author: testAuthor})
	if err != nil {
		t.Fatalf("Commit reported %v after writing", err)
	}
	if got, _ := r.Resolve(ctx, storage.Branch("main")); got != c.ID {
		t.Errorf("main = %s, returned commit %s", got, c.ID)
	}

	if _, err := Init(&cancelAfterFirstCheck{Context: ctx}, filepath.Join(t.TempDir(), ".erga")); err != nil {
		t.Errorf("Init reported %v after creating the repository", err)
	}

	gitPath(t) // local clone uses git-upload-pack
	remote := filepath.Join(t.TempDir(), "remote.git")
	runGit(t, nil, "init", "-q", "--bare", "--initial-branch=main", remote)
	if err := r.Push(ctx, remote, mainSpec); err != nil {
		t.Fatal(err)
	}
	if _, err := Clone(&cancelAfterFirstCheck{Context: ctx}, remote, filepath.Join(t.TempDir(), ".erga")); err != nil {
		t.Errorf("Clone reported %v after cloning", err)
	}
}

// TestEmptyMetadataLists: an empty list means the same as no list.
func TestEmptyMetadataLists(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "x")
	if err := w.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	m := metadata(storage.KindCheckpoint)
	m.Agents, m.Models, m.Sessions = []string{}, []string{}, []string{}
	c, err := w.Commit(ctx, storage.CommitRequest{Message: "x", Author: testAuthor, Metadata: m})
	if err != nil {
		t.Fatalf("Commit with empty lists: %v", err)
	}
	got, err := r.Commit(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Metadata.Agents)+len(got.Metadata.Models)+len(got.Metadata.Sessions) != 0 {
		t.Errorf("metadata lists = %+v, want empty", got.Metadata)
	}
}

// Regression tests for the third review of PR #4.

// TestStageAllReplacements: StageAll stages a file replaced by a directory
// and a directory replaced by a file, and skips ignored files.
func TestStageAllReplacements(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, ".gitignore", "*.tmp\n")
	writeFile(t, w, "was-file", "a file")
	writeFile(t, w, "was-dir/a.md", "a")
	writeFile(t, w, "was-dir/sub/b.md", "b")
	commitAll(t, w, "base")

	removeFile(t, w, "was-file")
	writeFile(t, w, "was-file/inner.md", "now a directory")
	writeFile(t, w, "was-file/scratch.tmp", "ignored")
	if err := os.RemoveAll(filepath.Join(w.Path(), "was-dir")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, w, "was-dir", "now a file")

	if err := w.StageAll(ctx); err != nil {
		t.Fatalf("StageAll: %v", err)
	}
	want := map[string]storage.FileStatus{
		"was-file":          {Path: "was-file", Staged: storage.Deleted},
		"was-file/inner.md": {Path: "was-file/inner.md", Staged: storage.Added},
		"was-dir/a.md":      {Path: "was-dir/a.md", Staged: storage.Deleted},
		"was-dir/sub/b.md":  {Path: "was-dir/sub/b.md", Staged: storage.Deleted},
		"was-dir":           {Path: "was-dir", Staged: storage.Added},
	}
	if got := statusMap(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("status:\n got %v\nwant %v", got, want)
	}
	if _, err := w.Commit(ctx, storage.CommitRequest{Message: "swap", Author: testAuthor}); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if st := statusMap(t, w); len(st) != 0 {
		t.Errorf("status after commit = %v", st)
	}
	fsck(t, r)
}
