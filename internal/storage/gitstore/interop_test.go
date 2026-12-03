package gitstore

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

// TestGitReadsErgaHistory checks that the git executable reads what
// gitstore writes, including the metadata trailers.
func TestGitReadsErgaHistory(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "objective")
	if err := w.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	m := fullMetadata()
	c, err := w.Commit(ctx, storage.CommitRequest{Message: "handoff to codex", Author: testAuthor, Metadata: m})
	if err != nil {
		t.Fatal(err)
	}
	fsck(t, r)

	store := r.StorePath()
	if got := strings.TrimSpace(runGit(t, nil, "--git-dir", store, "rev-parse", "main")); got != string(c.ID) {
		t.Errorf("git rev-parse main = %s, want %s", got, c.ID)
	}
	if got := runGit(t, nil, "--git-dir", store, "cat-file", "-p", string(c.ID)+":task.md"); got != "objective" {
		t.Errorf("git cat-file task.md = %q", got)
	}

	// git's own trailer parser sees the same metadata, in the same order
	trailers := runGit(t, nil, "--git-dir", store, "log", "-1", "--format=%(trailers:only,unfold)", "main")
	want, err := encodeMessage("x", m)
	if err != nil {
		t.Fatal(err)
	}
	wantTrailers := strings.TrimPrefix(want, "x\n\n")
	if strings.TrimSpace(trailers) != strings.TrimSpace(wantTrailers) {
		t.Errorf("git trailers:\n%s\nwant:\n%s", trailers, wantTrailers)
	}
	subject := strings.TrimSpace(runGit(t, nil, "--git-dir", store, "log", "-1", "--format=%s", "main"))
	if subject != "handoff to codex" {
		t.Errorf("git subject = %q", subject)
	}
}

// TestErgaReadsGitHistory checks that gitstore reads commits and an index
// written by the git executable.
func TestErgaReadsGitHistory(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "from erga")
	base := commitAll(t, w, "base")

	// git writes a commit through the same store, work tree, and index
	dir := filepath.Dir(r.StorePath())
	env := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "index")}
	gitArgs := []string{"--git-dir", r.StorePath(), "--work-tree", w.Path()}
	writeFile(t, w, "plan.md", "- [ ] step one\n")
	writeFile(t, w, "task.md", "edited by git")
	runGit(t, env, append(gitArgs, "add", "-A")...)
	msg := "written by git\n\nErga-Version: 1\nErga-Kind: checkpoint\nErga-Task: t_01JD6X3Q8Y9K2M4N5P6R7S8T9V\n"
	runGit(t, env, append(gitArgs, "commit", "-q", "-m", msg)...)

	head, err := w.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Commit(ctx, head.Commit)
	if err != nil {
		t.Fatalf("read git commit: %v", err)
	}
	if c.Message != "written by git" || !reflect.DeepEqual(c.Parents, []storage.ID{base.ID}) {
		t.Errorf("commit = %+v", c)
	}
	if c.Metadata == nil || c.Metadata.Kind != storage.KindCheckpoint {
		t.Errorf("metadata = %+v", c.Metadata)
	}
	// the index git wrote is the one gitstore reads: nothing is pending
	if st := statusMap(t, w); len(st) != 0 {
		t.Errorf("status after git commit = %v", st)
	}

	// a commit without erga metadata reads with nil metadata
	runGit(t, env, append(gitArgs, "commit", "-q", "--allow-empty", "-m", "plain git commit")...)
	head, _ = w.Head(ctx)
	c, err = r.Commit(ctx, head.Commit)
	if err != nil || c.Metadata != nil || c.Message != "plain git commit" {
		t.Errorf("plain commit = %+v, %v", c, err)
	}

	// and gitstore can continue the history git wrote
	writeFile(t, w, "decisions.md", "chose X")
	next := commitAll(t, w, "after git")
	if !reflect.DeepEqual(next.Parents, []storage.ID{head.Commit}) {
		t.Errorf("parents = %v, want [%s]", next.Parents, head.Commit)
	}
	fsck(t, r)
}

// TestReadAfterGitGC checks that gitstore reads packed objects and packed
// refs produced by git gc.
func TestReadAfterGitGC(t *testing.T) {
	r, w := newRepo(t)
	var ids []storage.ID
	for i := range 20 {
		writeFile(t, w, "plan.md", strings.Repeat("- [x] step\n", i+1))
		ids = append(ids, commitAll(t, w, "step").ID)
	}
	if err := r.UpdateRef(ctx, storage.Tag("v1"), ids[5], ""); err != nil {
		t.Fatal(err)
	}
	runGit(t, nil, "--git-dir", r.StorePath(), "gc", "--aggressive", "--prune=now", "-q")

	fresh, err := Open(ctx, filepath.Dir(r.StorePath()))
	if err != nil {
		t.Fatal(err)
	}
	head, err := fresh.Resolve(ctx, storage.Branch("main"))
	if err != nil || head != ids[len(ids)-1] {
		t.Fatalf("main after gc = %s, %v", head, err)
	}
	if h := history(t, fresh, head); len(h) != len(ids) {
		t.Errorf("history after gc has %d commits, want %d", len(h), len(ids))
	}
	if tag, err := fresh.Resolve(ctx, storage.Tag("v1")); err != nil || tag != ids[5] {
		t.Errorf("packed tag = %s, %v", tag, err)
	}
	fw, err := fresh.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}
	if st := statusMap(t, fw); len(st) != 0 {
		t.Errorf("status after gc = %v", st)
	}
	// refs moved after gc are written loose next to packed refs
	if err := fresh.UpdateRef(ctx, storage.Tag("v1"), ids[6], ids[5]); err != nil {
		t.Errorf("move packed tag: %v", err)
	}
	if err := fresh.DeleteRef(ctx, storage.Tag("v1"), ids[6]); err != nil {
		t.Errorf("delete packed tag: %v", err)
	}
	fsck(t, fresh)
}
