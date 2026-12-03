package gitstore

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

func TestStageAndStatus(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "v1")
	writeFile(t, w, "plan.md", "v1")
	commitAll(t, w, "base")

	writeFile(t, w, "new.md", "new")                    // added
	writeFile(t, w, "task.md", "v2")                    // modified
	removeFile(t, w, "plan.md")                         // deleted
	writeFile(t, w, "notes/deep/dir/ğüş dosya.md", "x") // nested, space, non-ASCII
	if err := w.Stage(ctx, "new.md", "task.md", "plan.md", "notes/deep/dir/ğüş dosya.md"); err != nil {
		t.Fatalf("Stage: %v", err)
	}
	writeFile(t, w, "task.md", "v3")         // staged and unstaged
	writeFile(t, w, "untracked.md", "loose") // never staged

	want := map[string]storage.FileStatus{
		"new.md":                      {Path: "new.md", Staged: storage.Added},
		"task.md":                     {Path: "task.md", Staged: storage.Modified, Unstaged: storage.Modified},
		"plan.md":                     {Path: "plan.md", Staged: storage.Deleted},
		"notes/deep/dir/ğüş dosya.md": {Path: "notes/deep/dir/ğüş dosya.md", Staged: storage.Added},
		"untracked.md":                {Path: "untracked.md", Unstaged: storage.Untracked},
	}
	if got := statusMap(t, w); !reflect.DeepEqual(got, want) {
		t.Errorf("status:\n got %v\nwant %v", got, want)
	}

	// the index survives reopening the repository
	r2, err := Open(ctx, filepath.Dir(r.StorePath()))
	if err != nil {
		t.Fatal(err)
	}
	w2, err := r2.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}
	if got := statusMap(t, w2); !reflect.DeepEqual(got, want) {
		t.Errorf("status after reopen:\n got %v\nwant %v", got, want)
	}

	// committing records the index only: the unstaged edit and the
	// untracked file remain
	if _, err := w2.Commit(ctx, storage.CommitRequest{Message: "partial", Author: testAuthor}); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	want = map[string]storage.FileStatus{
		"task.md":      {Path: "task.md", Unstaged: storage.Modified},
		"untracked.md": {Path: "untracked.md", Unstaged: storage.Untracked},
	}
	if got := statusMap(t, w2); !reflect.DeepEqual(got, want) {
		t.Errorf("status after commit:\n got %v\nwant %v", got, want)
	}
	fsck(t, r)
}

func TestCommitReadBack(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "objective")
	if err := w.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	m := fullMetadata()
	committer := testAuthor
	committer.Name = "test committer"
	c, err := w.Commit(ctx, storage.CommitRequest{
		Message:   "start the task\n\nwith a body",
		Author:    testAuthor,
		Committer: committer,
		Metadata:  m,
	})
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}

	got, err := r.Commit(ctx, c.ID)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if got.Message != "start the task\n\nwith a body" {
		t.Errorf("message = %q", got.Message)
	}
	if !reflect.DeepEqual(got.Metadata, m) {
		t.Errorf("metadata = %+v, want %+v", got.Metadata, m)
	}
	if len(got.Parents) != 0 || got.Tree == "" {
		t.Errorf("parents = %v, tree = %q", got.Parents, got.Tree)
	}
	if got.Author.Name != testAuthor.Name || got.Author.Email != testAuthor.Email || !got.Author.When.Equal(testAuthor.When) {
		t.Errorf("author = %+v", got.Author)
	}
	if got.Committer.Name != "test committer" {
		t.Errorf("committer = %+v", got.Committer)
	}

	writeFile(t, w, "task.md", "objective, refined")
	c2 := commitAll(t, w, "refine")
	if !reflect.DeepEqual(c2.Parents, []storage.ID{c.ID}) {
		t.Errorf("second commit parents = %v, want [%s]", c2.Parents, c.ID)
	}
	head, _ := w.Head(ctx)
	if head.Commit != c2.ID {
		t.Errorf("HEAD = %+v, want %s", head, c2.ID)
	}
	fsck(t, r)
}

func TestEmptyAndInvalidCommits(t *testing.T) {
	r, w := newRepo(t)
	if _, err := w.Commit(ctx, storage.CommitRequest{Message: "nothing", Author: testAuthor}); !errors.Is(err, storage.ErrEmptyCommit) {
		t.Errorf("first commit with empty index: got %v, want ErrEmptyCommit", err)
	}
	writeFile(t, w, "task.md", "x")
	base := commitAll(t, w, "base")

	if _, err := w.Commit(ctx, storage.CommitRequest{Message: "again", Author: testAuthor}); !errors.Is(err, storage.ErrEmptyCommit) {
		t.Errorf("commit without changes: got %v, want ErrEmptyCommit", err)
	}
	if _, err := w.Commit(ctx, storage.CommitRequest{Message: "again", Author: testAuthor, AllowEmpty: true}); err != nil {
		t.Errorf("AllowEmpty commit: %v", err)
	}

	bad := metadata(storage.KindCheckpoint)
	bad.Agents = []string{"line one\nline two"}
	before, _ := r.Resolve(ctx, storage.Branch("main"))
	if _, err := w.Commit(ctx, storage.CommitRequest{Message: "bad", Author: testAuthor, Metadata: bad, AllowEmpty: true}); !errors.Is(err, storage.ErrInvalidMetadata) {
		t.Errorf("invalid metadata: got %v, want ErrInvalidMetadata", err)
	}
	if after, _ := r.Resolve(ctx, storage.Branch("main")); after != before {
		t.Errorf("main moved after a rejected commit: %s -> %s", before, after)
	}
	if base.ID == before {
		t.Error("AllowEmpty commit did not advance main")
	}
	fsck(t, r)
}

// TestParentlessTaskBranch creates a second task's first commit: a commit
// without parents on a new branch, next to main's own history (ADR-0005).
func TestParentlessTaskBranch(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "task one")
	one := commitAll(t, w, "task one")

	task2 := storage.Branch("task-two")
	if err := w.AttachHead(ctx, task2); err != nil {
		t.Fatalf("AttachHead: %v", err)
	}
	head, _ := w.Head(ctx)
	if head != (storage.Head{Branch: task2}) {
		t.Fatalf("HEAD on new branch = %+v, want unborn", head)
	}
	writeFile(t, w, "task.md", "task two")
	if err := w.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	m := metadata(storage.KindManual)
	m.Task = "t_01JD6X9Z8Y7X6W5V4U3T2S1R0Q"
	two, err := w.Commit(ctx, storage.CommitRequest{Message: "task two", Author: testAuthor, Metadata: m})
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if len(two.Parents) != 0 {
		t.Errorf("first commit of task two has parents %v", two.Parents)
	}
	if got, _ := r.Resolve(ctx, task2); got != two.ID {
		t.Errorf("task-two = %s, want %s", got, two.ID)
	}
	if got, _ := r.Resolve(ctx, storage.Branch("main")); got != one.ID {
		t.Errorf("main = %s, want %s", got, one.ID)
	}
	if h := history(t, r, two.ID); len(h) != 1 {
		t.Errorf("task two history has %d commits, want 1", len(h))
	}
	fsck(t, r)
}
