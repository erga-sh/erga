package repository

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/erga-sh/erga/internal/lock"
	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/task"
)

func sessionCommitRequest(taskID string) storage.CommitRequest {
	sig := storage.Signature{Name: "test", Email: "test@example.com"}
	return storage.CommitRequest{
		Message: "checkpoint", Author: sig, Committer: sig, AllowEmpty: true,
		Metadata: &storage.Metadata{Version: storage.MetadataVersion, Task: taskID, Kind: storage.KindCheckpoint},
	}
}

func TestCommitSweepsAbandonedRefTempUnderLock(t *testing.T) {
	repo := sessionRepo(t)
	ctx := t.Context()
	taskID, err := repo.captureTask(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.WorkTree().StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	other, err := Open(ctx, repo.Dir())
	if err != nil {
		t.Fatal(err)
	}
	var path string
	if err := repo.Locked(ctx, func(context.Context) error {
		f, err := os.CreateTemp(repo.store.StorePath(), ".commit-ref-*")
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		path = f.Name()
		// Use a separate handle and context while the first writer still owns
		// the lock and its open temp file.
		if _, err := other.Commit(ctx, sessionCommitRequest(taskID), nil); !errors.Is(err, storage.ErrLocked) {
			t.Fatalf("contending commit = %v, want repository lock contention", err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("live ref temp was removed: %v", err)
		}
		// Leave the file behind, as an interrupted publication would.
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Commit(ctx, sessionCommitRequest(taskID), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("abandoned ref temp still present: stat returned %v", err)
	}
}

func TestCommitReceiptSurvivesProcessExit(t *testing.T) {
	const code = 46
	if dir := os.Getenv("ERGA_TEST_COMMIT_CRASH_DIR"); dir != "" {
		ctx := t.Context()
		repo, err := Open(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		taskID, err := repo.captureTask(ctx)
		if err != nil {
			t.Fatal(err)
		}
		replacements := 0
		_, err = repo.commit(ctx, sessionCommitRequest(taskID), nil, func(from, to string) error {
			replacements++
			if replacements == 1 {
				if err := lock.ReplaceFile(from, to); err != nil {
					return err
				}
				if os.Getenv("ERGA_TEST_COMMIT_CRASH_PHASE") == "before ref" {
					os.Exit(code)
				}
				return nil
			}
			os.Exit(code)
			return nil
		})
		t.Fatalf("commit did not reach receipt crash point: %v", err)
	}

	for _, phase := range []string{"before ref", "after ref"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			repo := sessionRepo(t)
			stored := capture(t, repo, privateText)
			taskID, err := repo.captureTask(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := repo.WorkTree().StageAll(ctx); err != nil {
				t.Fatal(err)
			}
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(ctx, executable, "-test.run=^TestCommitReceiptSurvivesProcessExit$")
			cmd.Env = append(os.Environ(), "ERGA_TEST_COMMIT_CRASH_DIR="+repo.Dir(), "ERGA_TEST_COMMIT_CRASH_PHASE="+phase)
			output, err := cmd.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != code {
				t.Fatalf("commit child did not reach crash point: %v\n%s", err, output)
			}
			// A stopped process leaves the repository lock for the operator
			// to remove after confirming that its owner is gone.
			if err := os.Remove(filepath.Join(repo.Dir(), "lock")); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			head, err := repo.WorkTree().Head(ctx)
			published := phase == "after ref"
			if err != nil || (head.Commit != "") != published {
				t.Fatalf("head after interruption = %+v, %v", head, err)
			}
			if published {
				commit, err := repo.Store().Commit(ctx, head.Commit)
				if err != nil || !slices.Equal(commit.Metadata.Sessions, []string{stored.ID}) {
					t.Fatalf("published commit = %+v, %v", commit, err)
				}
			}
			// An unchanged capture triggers recovery first and cannot requeue a link.
			capture(t, repo, privateText)
			catalog, err := loadSessionCatalog(filepath.Join(repo.Dir(), "sessions"))
			if err != nil || catalog.Receipt != nil || (catalog.Pending[taskID][stored.ID] != "") == published {
				t.Fatalf("catalog after recovery = %+v, %v", catalog, err)
			}
			retry, err := repo.Commit(ctx, sessionCommitRequest(taskID), nil)
			if err != nil || slices.Contains(retry.Metadata.Sessions, stored.ID) == published {
				t.Fatalf("retry = %+v, %v", retry, err)
			}
		})
	}
}

func TestCommitCaptureLockOrdering(t *testing.T) {
	for _, first := range []string{"capture", "commit"} {
		t.Run(first, func(t *testing.T) {
			repo := sessionRepo(t)
			taskID, err := repo.captureTask(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			req := sessionCommitRequest(taskID)
			if err := repo.WorkTree().StageAll(t.Context()); err != nil {
				t.Fatal(err)
			}

			entered, resume := make(chan struct{}), make(chan struct{})
			var committed storage.Commit
			var captured CapturedSession
			done := make(chan error, 2)
			err = repo.Locked(t.Context(), func(ctx context.Context) error {
				doCapture := func() {
					var err error
					captured, err = repo.CaptureSession(ctx, "codex", "concurrent", false, func(ctx context.Context, id string, w, raw io.Writer) error {
						if first == "capture" {
							close(entered)
							<-resume
						}
						return normalize(repo.Root(), privateText, nil)(ctx, id, w, raw)
					})
					done <- err
				}
				doCommit := func() {
					var err error
					waited := false
					committed, err = repo.commit(ctx, req, nil, func(from, to string) error {
						if first == "commit" && !waited {
							waited = true
							close(entered)
							<-resume
						}
						return lock.ReplaceFile(from, to)
					})
					done <- err
				}
				start, contend := doCapture, doCommit
				if first == "commit" {
					start, contend = doCommit, doCapture
				}
				go start()
				select {
				case <-entered:
				case err := <-done:
					return err
				}
				go contend()
				select {
				case err := <-done:
					t.Errorf("second operation finished while the first held the lock: %v", err)
					close(resume)
					return <-done
				case <-time.After(100 * time.Millisecond):
				}
				close(resume)
				return errors.Join(<-done, <-done)
			})
			if err != nil {
				t.Fatal(err)
			}
			next, err := repo.Commit(t.Context(), req, nil)
			if err != nil {
				t.Fatal(err)
			}
			if slices.Contains(committed.Metadata.Sessions, captured.ID) != (first == "capture") ||
				slices.Contains(next.Metadata.Sessions, captured.ID) != (first == "commit") {
				t.Fatalf("capture %s linked to incorrect commit: %v, %v", captured.ID, committed.Metadata.Sessions, next.Metadata.Sessions)
			}
		})
	}
}

func TestCommitKeepsPublishedResultWhenReceiptCleanupFails(t *testing.T) {
	ctx := t.Context()
	repo := sessionRepo(t)
	stored := capture(t, repo, privateText)
	taskID, err := repo.captureTask(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.WorkTree().StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	fault := errors.New("injected cleanup error")
	writes := 0
	commit, err := repo.commit(ctx, sessionCommitRequest(taskID), nil, func(from, to string) error {
		writes++
		if writes == 2 {
			return fault
		}
		return lock.ReplaceFile(from, to)
	})
	if err == nil || commit.ID == "" || !slices.Equal(commit.Metadata.Sessions, []string{stored.ID}) {
		t.Fatalf("commit after cleanup failure = %+v, %v", commit, err)
	}
	if pending, err := repo.CurrentPendingSessions(ctx); err != nil || len(pending) != 0 {
		t.Fatalf("status sees a consumed link as pending: %+v, %v", pending, err)
	}
	retry, err := repo.Commit(ctx, sessionCommitRequest(taskID), nil)
	if err != nil || len(retry.Metadata.Sessions) != 0 {
		t.Fatalf("retry after cleanup failure = %+v, %v", retry, err)
	}
}

func TestCaptureTaskFollowsSwitchLockOrder(t *testing.T) {
	for _, first := range []string{"capture", "switch"} {
		t.Run(first, func(t *testing.T) {
			ctx := t.Context()
			repo := sessionRepo(t)
			mainTask, err := repo.captureTask(ctx)
			if err != nil {
				t.Fatal(err)
			}
			work := repo.WorkTree()
			if err := work.StageAll(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.Commit(ctx, sessionCommitRequest(mainTask), nil); err != nil {
				t.Fatal(err)
			}
			otherBranch := storage.Branch("other")
			if err := work.AttachHead(ctx, otherBranch); err != nil {
				t.Fatal(err)
			}
			otherTask, err := task.New("other task")
			if err != nil {
				t.Fatal(err)
			}
			data, err := otherTask.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(work.Path(), "task.json"), data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := work.StageAll(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.Commit(ctx, sessionCommitRequest(otherTask.ID), nil); err != nil {
				t.Fatal(err)
			}
			if err := work.AttachHead(ctx, storage.Branch("main")); err != nil {
				t.Fatal(err)
			}

			entered, resume := make(chan struct{}), make(chan struct{})
			if first == "capture" {
				done := make(chan error, 1)
				go func() {
					_, err := repo.CaptureSession(ctx, "codex", "racing switch", false, func(ctx context.Context, id string, w, raw io.Writer) error {
						close(entered)
						<-resume
						return normalize(repo.Root(), privateText, nil)(ctx, id, w, raw)
					})
					done <- err
				}()
				select {
				case <-entered:
				case err := <-done:
					t.Fatalf("capture did not reach its barrier: %v", err)
				}
				err := work.AttachHead(ctx, otherBranch)
				close(resume)
				if captureErr := <-done; captureErr != nil || !errors.Is(err, storage.ErrLocked) {
					t.Fatalf("capture = %v, competing switch = %v", captureErr, err)
				}
				if err := work.AttachHead(ctx, otherBranch); err != nil {
					t.Fatal(err)
				}
			} else {
				done := make(chan error, 1)
				go func() {
					done <- repo.Locked(ctx, func(ctx context.Context) error {
						close(entered)
						<-resume
						return work.AttachHead(ctx, otherBranch)
					})
				}()
				select {
				case <-entered:
				case err := <-done:
					t.Fatalf("switch did not reach its barrier: %v", err)
				}
				_, err := repo.CaptureSession(ctx, "codex", "racing switch", false, normalize(repo.Root(), privateText, nil))
				close(resume)
				if switchErr := <-done; switchErr != nil || !errors.Is(err, storage.ErrLocked) {
					t.Fatalf("switch = %v, competing capture = %v", switchErr, err)
				}
				capture(t, repo, privateText)
			}
			for taskID, hasLink := range map[string]bool{mainTask: first == "capture", otherTask.ID: first == "switch"} {
				pending, err := repo.PendingSessions(ctx, taskID)
				if err != nil || len(pending) > 1 || (len(pending) == 1) != hasLink {
					t.Fatalf("pending for %s = %+v, %v", taskID, pending, err)
				}
			}
		})
	}
}
