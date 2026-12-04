package gitstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/erga-sh/erga/internal/storage"
)

var errTest = errors.New("test error")

// lockExists reports whether the lock file of r exists.
func lockExists(t *testing.T, r *Repo) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(filepath.Dir(r.StorePath()), lockFile))
	if err == nil {
		return true
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return false
}

// otherHandle opens a second handle of r's repository, as another command
// would, and returns its default work tree.
func otherHandle(t *testing.T, r *Repo) *WorkTree {
	t.Helper()
	r2, err := Open(ctx, filepath.Dir(r.StorePath()))
	if err != nil {
		t.Fatal(err)
	}
	w2, err := r2.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}
	return w2
}

// runLockedHelper runs TestHelperLockedWriter in another process against
// the repository in dir and returns the outcome of each write it tried:
// "OK", "LOCKED", or an error message.
func runLockedHelper(t *testing.T, dir string) map[string]string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperLockedWriter$", "-test.count=1")
	cmd.Env = append(os.Environ(), "ERGA_LOCKED_HELPER_DIR="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper: %v\n%s", err, out)
	}
	got := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if rest, ok := strings.CutPrefix(line, "RESULT "); ok {
			op, outcome, _ := strings.Cut(rest, " ")
			got[op] = outcome
		}
	}
	if len(got) != 4 {
		t.Fatalf("helper reported %d outcomes, want 4:\n%s", len(got), out)
	}
	return got
}

// TestHelperLockedWriter is not a test: runLockedHelper runs it in a child
// process. It tries one write of each kind and reports each outcome.
func TestHelperLockedWriter(t *testing.T) {
	dir := os.Getenv("ERGA_LOCKED_HELPER_DIR")
	if dir == "" {
		t.Skip("helper process only")
	}
	r, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}
	main, err := r.Resolve(ctx, storage.Branch("main"))
	if err != nil {
		t.Fatal(err)
	}
	ops := []struct {
		name string
		fn   func() error
	}{
		{"Locked", func() error { return r.Locked(ctx, func(context.Context) error { return nil }) }},
		{"StageAll", func() error { return w.StageAll(ctx) }},
		{"Commit", func() error {
			_, err := w.Commit(ctx, storage.CommitRequest{Message: "from the helper", Author: testAuthor, AllowEmpty: true})
			return err
		}},
		{"UpdateRef", func() error { return r.UpdateRef(ctx, storage.Tag("helper"), main, "") }},
	}
	for _, op := range ops {
		err := op.fn()
		switch {
		case err == nil:
			fmt.Printf("RESULT %s OK\n", op.name)
		case errors.Is(err, storage.ErrLocked):
			fmt.Printf("RESULT %s LOCKED\n", op.name)
		default:
			fmt.Printf("RESULT %s %v\n", op.name, err)
		}
	}
}

// TestLockedStageValidateCommit stages, validates, commits, and updates a
// ref under one lock acquisition, while another process tries to write.
func TestLockedStageValidateCommit(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns processes")
	}
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "x")
	base := commitAll(t, w, "base")
	dir := filepath.Dir(r.StorePath())

	var c storage.Commit
	err := r.Locked(ctx, func(ctx context.Context) error {
		writeFile(t, w, "task.md", "y")
		if err := w.StageAll(ctx); err != nil {
			return fmt.Errorf("StageAll: %w", err)
		}
		// validate what is about to be committed
		st, err := w.Status(ctx)
		if err != nil {
			return fmt.Errorf("Status: %w", err)
		}
		want := []storage.FileStatus{{Path: "task.md", Staged: storage.Modified, Unstaged: storage.Unmodified}}
		if fmt.Sprint(st) != fmt.Sprint(want) {
			return fmt.Errorf("status = %v, want %v", st, want)
		}
		for op, outcome := range runLockedHelper(t, dir) {
			if outcome != "LOCKED" {
				t.Errorf("%s in another process while the lock is held: %s, want LOCKED", op, outcome)
			}
		}
		c, err = w.Commit(ctx, storage.CommitRequest{Message: "under one lock", Author: testAuthor, Metadata: metadata(storage.KindManual)})
		if err != nil {
			return fmt.Errorf("Commit: %w", err)
		}
		return r.UpdateRef(ctx, storage.Tag("v1"), c.ID, "")
	})
	if err != nil {
		t.Fatalf("Locked: %v", err)
	}
	if len(c.Parents) != 1 || c.Parents[0] != base.ID {
		t.Errorf("commit parents = %v, want [%s]", c.Parents, base.ID)
	}
	if got, err := r.Resolve(ctx, storage.Tag("v1")); err != nil || got != c.ID {
		t.Errorf("v1 = %s, %v, want %s", got, err, c.ID)
	}
	if lockExists(t, r) {
		t.Error("lock file exists after Locked returned")
	}
	for op, outcome := range runLockedHelper(t, dir) {
		if outcome != "OK" {
			t.Errorf("%s in another process after the lock was released: %s, want OK", op, outcome)
		}
	}
	fsck(t, r)
}

// TestLockedWritesUseTheHeldLock calls every write inside a section. None
// may take the lock again, which would fail with ErrLocked.
func TestLockedWritesUseTheHeldLock(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "a.md", "a")
	base := commitAll(t, w, "base")
	dir := filepath.Dir(r.StorePath())

	err := r.Locked(ctx, func(ctx context.Context) error {
		steps := []struct {
			name string
			fn   func() error
		}{
			{"Stage", func() error {
				writeFile(t, w, "b.md", "b")
				return w.Stage(ctx, "b.md")
			}},
			{"StageAll", func() error {
				writeFile(t, w, "c.md", "c")
				return w.StageAll(ctx)
			}},
			{"Commit", func() error {
				_, err := w.Commit(ctx, storage.CommitRequest{Message: "second", Author: testAuthor})
				return err
			}},
			{"UpdateRef", func() error { return r.UpdateRef(ctx, storage.Branch("topic"), base.ID, "") }},
			{"DeleteRef", func() error { return r.DeleteRef(ctx, storage.Branch("topic"), base.ID) }},
			{"DetachHead", func() error { return w.DetachHead(ctx, base.ID) }},
			{"AttachHead", func() error { return w.AttachHead(ctx, storage.Branch("main")) }},
			{"nested Locked", func() error {
				return r.Locked(ctx, func(ctx context.Context) error {
					return r.UpdateRef(ctx, storage.Tag("nested"), base.ID, "")
				})
			}},
			{"another handle of the same repository", func() error {
				return otherHandle(t, r).StageAll(ctx)
			}},
			{"another handle opened with a relative path", func() error {
				wd, err := os.Getwd()
				if err != nil {
					return err
				}
				rel, err := filepath.Rel(wd, dir)
				if err != nil {
					t.Log("no relative path to the repository:", err)
					return nil
				}
				r2, err := Open(ctx, rel)
				if err != nil {
					return err
				}
				return r2.UpdateRef(ctx, storage.Tag("relative"), base.ID, "")
			}},
		}
		for _, s := range steps {
			if err := s.fn(); err != nil {
				t.Errorf("%s inside Locked: %v", s.name, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Locked: %v", err)
	}
	head, err := w.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if head.Branch != storage.Branch("main") || head.Commit == base.ID {
		t.Errorf("HEAD = %+v, want main advanced past %s", head, base.ID)
	}
	if lockExists(t, r) {
		t.Error("lock file exists after Locked returned")
	}
}

// TestLockedFetch fetches inside a section. Fetch writes refs, so it must
// use the held lock too.
func TestLockedFetch(t *testing.T) {
	gitPath(t) // go-git's file transport runs git-upload-pack
	a, wa := newRepo(t)
	writeFile(t, wa, "task.md", "x")
	first := commitAll(t, wa, "first")
	remote := filepath.Join(t.TempDir(), "remote.git")
	runGit(t, nil, "init", "-q", "--bare", "--initial-branch=main", remote)
	if err := a.Push(ctx, remote, mainSpec); err != nil {
		t.Fatal(err)
	}

	b, _ := newRepo(t)
	err := b.Locked(ctx, func(ctx context.Context) error {
		return b.Fetch(ctx, remote, "refs/heads/main:refs/heads/fetched")
	})
	if err != nil {
		t.Fatalf("Fetch inside Locked: %v", err)
	}
	if got, err := b.Resolve(ctx, storage.Branch("fetched")); err != nil || got != first.ID {
		t.Errorf("fetched = %s, %v, want %s", got, err, first.ID)
	}
}

// TestLockedExcludesOtherWriters checks that the lock is held for the
// whole section, including after a nested Locked returns.
func TestLockedExcludesOtherWriters(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "x")
	commitAll(t, w, "base")
	other := otherHandle(t, r)

	err := r.Locked(ctx, func(ctx context.Context) error {
		if err := other.StageAll(context.Background()); !errors.Is(err, storage.ErrLocked) {
			t.Errorf("write without the section's context: %v, want ErrLocked", err)
		}
		if err := r.Locked(ctx, func(context.Context) error { return nil }); err != nil {
			return fmt.Errorf("nested Locked: %w", err)
		}
		if !lockExists(t, r) {
			t.Error("nested Locked released the lock")
		}
		if err := other.StageAll(context.Background()); !errors.Is(err, storage.ErrLocked) {
			t.Errorf("write without the section's context after nested Locked: %v, want ErrLocked", err)
		}
		return w.StageAll(ctx)
	})
	if err != nil {
		t.Fatalf("Locked: %v", err)
	}
	if err := other.StageAll(ctx); err != nil {
		t.Errorf("write after the section: %v", err)
	}
}

// TestLockedWaitsForNestedSections starts a nested Locked in a goroutine
// that is still running when the outer function returns. The lock must stay
// held until the nested function returns too, so that its reads and writes
// all happen under the lock.
func TestLockedWaitsForNestedSections(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "x")
	other := otherHandle(t, r)

	started, proceed, checked := make(chan struct{}), make(chan struct{}), make(chan struct{})
	nested := make(chan error, 1)
	err := r.Locked(ctx, func(ctx context.Context) error {
		go func() {
			nested <- r.Locked(ctx, func(ctx context.Context) error {
				close(started)
				<-proceed
				return w.StageAll(ctx)
			})
		}()
		<-started
		go func() {
			defer close(checked)
			defer close(proceed)
			// the outer function returns at once; a release that does not
			// wait for the nested function happens well within this delay
			time.Sleep(100 * time.Millisecond)
			if err := other.StageAll(context.Background()); !errors.Is(err, storage.ErrLocked) {
				t.Errorf("write from another handle while a nested section runs: %v, want ErrLocked", err)
			}
		}()
		return nil
	})
	<-checked
	if err != nil {
		t.Fatalf("Locked: %v", err)
	}
	if err := <-nested; err != nil {
		t.Errorf("nested Locked: %v", err)
	}
	if lockExists(t, r) {
		t.Error("lock file exists after both sections returned")
	}
	if st := statusMap(t, w)["task.md"]; st.Staged != storage.Added {
		t.Errorf("task.md: %+v, want staged by the nested section", st)
	}
}

func TestLockedReleasesOnError(t *testing.T) {
	r, w := newRepo(t)
	err := r.Locked(ctx, func(ctx context.Context) error {
		writeFile(t, w, "task.md", "x")
		if err := w.StageAll(ctx); err != nil {
			return err
		}
		return errTest
	})
	if !errors.Is(err, errTest) {
		t.Fatalf("Locked = %v, want the function's error", err)
	}
	if lockExists(t, r) {
		t.Fatal("lock file exists after the function failed")
	}
	if err := otherHandle(t, r).StageAll(ctx); err != nil {
		t.Errorf("write after the failed section: %v", err)
	}
}

func TestLockedReleasesOnPanic(t *testing.T) {
	r, w := newRepo(t)
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = r.Locked(ctx, func(ctx context.Context) error {
			writeFile(t, w, "task.md", "x")
			if err := w.StageAll(ctx); err != nil {
				return err
			}
			panic("test panic")
		})
	}()
	if recovered != "test panic" {
		t.Fatalf("recovered %v, want the function's panic", recovered)
	}
	if lockExists(t, r) {
		t.Fatal("lock file exists after the function panicked")
	}
	if err := otherHandle(t, r).StageAll(ctx); err != nil {
		t.Errorf("write after the panicking section: %v", err)
	}
}

// TestLockedRejectsAnotherRepository uses a section's context for writes to
// another repository. They must fail without writing, rather than write
// without that repository's lock.
func TestLockedRejectsAnotherRepository(t *testing.T) {
	a, wa := newRepo(t)
	b, wb := newRepo(t)
	writeFile(t, wb, "task.md", "x")
	base := commitAll(t, wb, "base")
	writeFile(t, wb, "task.md", "y")

	err := a.Locked(ctx, func(ctx context.Context) error {
		writes := []struct {
			name string
			fn   func() error
		}{
			{"StageAll", func() error { return wb.StageAll(ctx) }},
			{"Commit", func() error {
				_, err := wb.Commit(ctx, storage.CommitRequest{Message: "wrong lock", Author: testAuthor, AllowEmpty: true})
				return err
			}},
			{"UpdateRef", func() error { return b.UpdateRef(ctx, storage.Tag("wrong"), base.ID, "") }},
			{"Locked", func() error {
				return b.Locked(ctx, func(context.Context) error {
					t.Error("Locked ran its function with another repository's lock")
					return nil
				})
			}},
		}
		for _, wr := range writes {
			if err := wr.fn(); !errors.Is(err, storage.ErrLockNotHeld) {
				t.Errorf("%s on another repository: %v, want ErrLockNotHeld", wr.name, err)
			}
		}
		if lockExists(t, b) {
			t.Error("the other repository's lock was taken")
		}
		// the section itself is unaffected
		writeFile(t, wa, "task.md", "a")
		return wa.StageAll(ctx)
	})
	if err != nil {
		t.Fatalf("Locked: %v", err)
	}
	if st := statusMap(t, wb)["task.md"]; st.Staged != storage.Unmodified {
		t.Errorf("task.md in the other repository was staged: %+v", st)
	}
	if got, _ := b.Resolve(ctx, storage.Branch("main")); got != base.ID {
		t.Errorf("the other repository's main moved to %s", got)
	}
	if _, err := b.Resolve(ctx, storage.Tag("wrong")); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("tag in the other repository: %v, want ErrNotFound", err)
	}
}

// TestLockedRejectsReleasedLock uses a section's context after the section
// ended. Writes must fail rather than write without the lock.
func TestLockedRejectsReleasedLock(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "x")
	base := commitAll(t, w, "base")
	writeFile(t, w, "task.md", "y")

	var escaped context.Context
	if err := r.Locked(ctx, func(ctx context.Context) error {
		escaped = ctx
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	writes := []struct {
		name string
		fn   func() error
	}{
		{"StageAll", func() error { return w.StageAll(escaped) }},
		{"Commit", func() error {
			_, err := w.Commit(escaped, storage.CommitRequest{Message: "too late", Author: testAuthor, AllowEmpty: true})
			return err
		}},
		{"UpdateRef", func() error { return r.UpdateRef(escaped, storage.Tag("late"), base.ID, "") }},
		{"Locked", func() error {
			return r.Locked(escaped, func(context.Context) error {
				t.Error("Locked ran its function with a released lock")
				return nil
			})
		}},
	}
	for _, wr := range writes {
		if err := wr.fn(); !errors.Is(err, storage.ErrLockNotHeld) {
			t.Errorf("%s after the section ended: %v, want ErrLockNotHeld", wr.name, err)
		}
	}
	if lockExists(t, r) {
		t.Error("lock file exists after the section ended")
	}
	if st := statusMap(t, w)["task.md"]; st.Staged != storage.Unmodified {
		t.Errorf("task.md was staged with a released lock: %+v", st)
	}
	if got, _ := r.Resolve(ctx, storage.Branch("main")); got != base.ID {
		t.Errorf("main moved to %s with a released lock", got)
	}
}

// TestLockedWritesRunOneAtATime commits from several goroutines inside one
// section. The held lock must still let only one write run at a time, or
// commits would be lost.
func TestLockedWritesRunOneAtATime(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "x")
	commitAll(t, w, "base")

	const workers, perWorker = 8, 5
	committed := map[string]bool{}
	err := r.Locked(ctx, func(ctx context.Context) error {
		var (
			mu sync.Mutex
			wg sync.WaitGroup
		)
		for i := range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := range perWorker {
					msg := fmt.Sprintf("worker %d commit %d", i, j)
					if _, err := w.Commit(ctx, storage.CommitRequest{Message: msg, Author: testAuthor, AllowEmpty: true}); err != nil {
						t.Errorf("%s: %v", msg, err)
						continue
					}
					mu.Lock()
					committed[msg] = true
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
		return nil
	})
	if err != nil {
		t.Fatalf("Locked: %v", err)
	}
	if len(committed) != workers*perWorker {
		t.Errorf("%d commits succeeded, want %d", len(committed), workers*perWorker)
	}
	checkLinearHistory(t, r, committed)
}

func TestLockedCancelledContext(t *testing.T) {
	r, _ := newRepo(t)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	err := r.Locked(cancelled, func(context.Context) error {
		t.Error("Locked ran its function with a cancelled context")
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Locked = %v, want context.Canceled", err)
	}
	if lockExists(t, r) {
		t.Error("lock file exists")
	}
}

// TestOpenRelativePathAfterChdir opens a repository through a relative
// path, then changes the working directory to another project. The handle
// must keep writing to the repository it opened, under that repository's
// lock, rather than to whatever the relative path names now.
func TestOpenRelativePathAfterChdir(t *testing.T) {
	a, wa := newRepo(t)
	b, _ := newRepo(t)
	dirA, dirB := filepath.Dir(a.StorePath()), filepath.Dir(b.StorePath())
	indexB := filepath.Join(dirB, indexFile)
	before, err := os.ReadFile(indexB)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, wa, "task.md", "x")

	t.Chdir(filepath.Dir(dirA))
	r, err := Open(ctx, ".erga")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Dir(dirB))
	w, err := r.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}

	// while A is locked, a write through the handle must fail, even though
	// B is not locked
	err = a.Locked(ctx, func(context.Context) error {
		if err := w.StageAll(ctx); !errors.Is(err, storage.ErrLocked) {
			t.Errorf("StageAll while the opened repository is locked: %v, want ErrLocked", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := w.StageAll(ctx); err != nil {
		t.Fatalf("StageAll: %v", err)
	}
	if st := statusMap(t, wa)["task.md"]; st.Staged != storage.Added {
		t.Errorf("task.md in the opened repository: %+v, want staged as added", st)
	}
	after, err := os.ReadFile(indexB)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Error("the other repository's index changed")
	}
}
