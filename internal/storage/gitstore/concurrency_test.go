package gitstore

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

// checkLinearHistory verifies that main's history is linear and consists of
// the base commit plus exactly the commits in want, by message.
func checkLinearHistory(t *testing.T, r *Repo, want map[string]bool) {
	t.Helper()
	head, err := r.Resolve(ctx, storage.Branch("main"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, c := range history(t, r, head) {
		if len(c.Parents) > 1 {
			t.Errorf("commit %s has %d parents", c.ID, len(c.Parents))
		}
		if c.Message == "base" {
			continue
		}
		if got[c.Message] {
			t.Errorf("commit %q appears twice", c.Message)
		}
		got[c.Message] = true
	}
	for m := range want {
		if !got[m] {
			t.Errorf("successful commit %q is missing from history", m)
		}
	}
	for m := range got {
		if !want[m] {
			t.Errorf("history contains %q, which was not reported as committed", m)
		}
	}
}

func TestConcurrentGoroutines(t *testing.T) {
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "x")
	commitAll(t, w, "base")
	dir := filepath.Dir(r.StorePath())

	const workers, perWorker = 8, 10
	var (
		mu        sync.Mutex
		committed = map[string]bool{}
		locked    int
		wg        sync.WaitGroup
	)
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// each worker opens its own handle, like a separate command would
			repo, err := Open(ctx, dir)
			if err != nil {
				t.Error(err)
				return
			}
			wt, err := repo.DefaultWorkTree()
			if err != nil {
				t.Error(err)
				return
			}
			for j := range perWorker {
				msg := fmt.Sprintf("worker %d commit %d", i, j)
				_, err := wt.Commit(ctx, storage.CommitRequest{Message: msg, Author: testAuthor, AllowEmpty: true})
				mu.Lock()
				switch {
				case err == nil:
					committed[msg] = true
				case errors.Is(err, storage.ErrLocked):
					locked++
				default:
					t.Errorf("%s: unexpected error: %v", msg, err)
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	t.Logf("%d commits succeeded, %d failed with ErrLocked", len(committed), locked)
	if len(committed)+locked != workers*perWorker {
		t.Errorf("%d outcomes, want %d", len(committed)+locked, workers*perWorker)
	}
	checkLinearHistory(t, r, committed)
	fsck(t, r)
}

// TestConcurrentProcesses runs several copies of the test binary, each
// committing to the same repository, to cover locking across processes.
func TestConcurrentProcesses(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns processes")
	}
	r, w := newRepo(t)
	writeFile(t, w, "task.md", "x")
	commitAll(t, w, "base")
	dir := filepath.Dir(r.StorePath())

	const procs, perProc = 4, 10
	outputs := make([]string, procs)
	var wg sync.WaitGroup
	for i := range procs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelperCommitter$", "-test.count=1")
			cmd.Env = append(os.Environ(),
				"ERGA_HELPER_DIR="+dir,
				"ERGA_HELPER_ID="+strconv.Itoa(i),
				"ERGA_HELPER_COUNT="+strconv.Itoa(perProc),
			)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Errorf("helper %d: %v\n%s", i, err, out)
			}
			outputs[i] = string(out)
		}()
	}
	wg.Wait()

	committed := map[string]bool{}
	locked := 0
	for _, out := range outputs {
		for _, line := range strings.Split(out, "\n") {
			if msg, ok := strings.CutPrefix(line, "COMMITTED "); ok {
				committed[msg] = true
			}
			if strings.HasPrefix(line, "LOCKED ") {
				locked++
			}
		}
	}
	t.Logf("%d commits succeeded, %d failed with ErrLocked", len(committed), locked)
	if len(committed)+locked != procs*perProc {
		t.Errorf("%d outcomes, want %d", len(committed)+locked, procs*perProc)
	}
	checkLinearHistory(t, r, committed)
	fsck(t, r)
}

// TestHelperCommitter is not a test: TestConcurrentProcesses runs it in
// child processes.
func TestHelperCommitter(t *testing.T) {
	dir := os.Getenv("ERGA_HELPER_DIR")
	if dir == "" {
		t.Skip("helper process only")
	}
	id := os.Getenv("ERGA_HELPER_ID")
	n, _ := strconv.Atoi(os.Getenv("ERGA_HELPER_COUNT"))
	r, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	w, err := r.DefaultWorkTree()
	if err != nil {
		t.Fatal(err)
	}
	for j := range n {
		msg := fmt.Sprintf("process %s commit %d", id, j)
		_, err := w.Commit(ctx, storage.CommitRequest{Message: msg, Author: testAuthor, AllowEmpty: true})
		switch {
		case err == nil:
			fmt.Println("COMMITTED " + msg)
		case errors.Is(err, storage.ErrLocked):
			fmt.Println("LOCKED " + msg)
		default:
			t.Fatalf("%s: %v", msg, err)
		}
	}
}
