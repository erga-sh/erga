package gitstore

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/erga-sh/erga/internal/storage"
)

const mainSpec = "refs/heads/main:refs/heads/main"

// TestLocalRemote moves history between stores through a bare repository
// on the local file system (ADR-0003, prototype item 5).
func TestLocalRemote(t *testing.T) {
	gitPath(t) // go-git's file transport runs git-upload-pack and git-receive-pack

	a, wa := newRepo(t)
	writeFile(t, wa, "task.md", "shared task")
	if err := wa.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	first, err := wa.Commit(ctx, storage.CommitRequest{Message: "first", Author: testAuthor, Metadata: fullMetadata()})
	if err != nil {
		t.Fatal(err)
	}

	remote := filepath.Join(t.TempDir(), "remote.git")
	runGit(t, nil, "init", "-q", "--bare", "--initial-branch=main", remote)

	// push
	if err := a.Push(ctx, remote, mainSpec); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if got := runGit(t, nil, "--git-dir", remote, "rev-parse", "main"); got != string(first.ID)+"\n" {
		t.Errorf("remote main = %q, want %s", got, first.ID)
	}

	// clone
	b, err := Clone(ctx, remote, filepath.Join(t.TempDir(), ".erga"))
	if err != nil {
		t.Fatalf("Clone: %v", err)
	}
	got, err := b.Resolve(ctx, storage.Branch("main"))
	if err != nil || got != first.ID {
		t.Fatalf("cloned main = %s, %v", got, err)
	}
	c, err := b.Commit(ctx, first.ID)
	if err != nil || !reflect.DeepEqual(c.Metadata, fullMetadata()) {
		t.Errorf("cloned commit metadata = %+v, %v", c.Metadata, err)
	}

	// a second push, then fetch into the clone
	writeFile(t, wa, "plan.md", "- [ ] next\n")
	second := commitAll(t, wa, "second")
	if err := a.Push(ctx, remote, mainSpec); err != nil {
		t.Fatalf("second Push: %v", err)
	}
	if err := b.Fetch(ctx, remote, "refs/heads/main:refs/remotes/origin/main"); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got, err := b.Resolve(ctx, "refs/remotes/origin/main"); err != nil || got != second.ID {
		t.Errorf("fetched ref = %s, %v; want %s", got, err, second.ID)
	}
	// pushing and fetching with nothing new succeeds
	if err := a.Push(ctx, remote, mainSpec); err != nil {
		t.Errorf("up-to-date Push: %v", err)
	}
	if err := b.Fetch(ctx, remote, "refs/heads/main:refs/remotes/origin/main"); err != nil {
		t.Errorf("up-to-date Fetch: %v", err)
	}

	// the clone's default work tree is usable
	wb, err := b.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}
	if head, err := wb.Head(ctx); err != nil || head.Commit != first.ID {
		t.Errorf("clone HEAD = %+v, %v", head, err)
	}
	fsck(t, a)
	fsck(t, b)
	runGit(t, nil, "--git-dir", remote, "fsck", "--strict", "--no-dangling")
}

// TestSSHRemote pushes to and fetches from a real SSH remote. It runs only
// when ERGA_TEST_SSH_REMOTE is set, for example to
// git@github.com:<owner>/<scratch-repo>.git, and authenticates with the SSH
// agent. It creates a uniquely named branch and deletes it afterwards.
func TestSSHRemote(t *testing.T) {
	url := os.Getenv("ERGA_TEST_SSH_REMOTE")
	if url == "" {
		t.Skip("set ERGA_TEST_SSH_REMOTE to run")
	}
	a, wa := newRepo(t)
	writeFile(t, wa, "task.md", "ssh test")
	c := commitAll(t, wa, "ssh test")

	branch := fmt.Sprintf("refs/heads/erga-prototype-%d", time.Now().UnixNano())
	if err := a.Push(ctx, url, "refs/heads/main:"+branch); err != nil {
		t.Fatalf("Push: %v", err)
	}
	t.Cleanup(func() {
		if err := a.Push(ctx, url, ":"+branch); err != nil {
			t.Errorf("delete remote branch %s: %v", branch, err)
		}
	})

	b, _ := newRepo(t)
	if err := b.Fetch(ctx, url, branch+":refs/remotes/test/main"); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got, err := b.Resolve(ctx, "refs/remotes/test/main"); err != nil || got != c.ID {
		t.Errorf("fetched = %s, %v; want %s", got, err, c.ID)
	}
	t.Logf("pushed and fetched %s via %s", c.ID, url)
}
