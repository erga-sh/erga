package repository

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/erga-sh/erga/internal/lock"
)

func TestRemoveSessionPreservesInterruptedCapture(t *testing.T) {
	repo := sessionRepo(t)
	ctx := t.Context()
	stored := capture(t, repo, privateText)
	dir := filepath.Join(repo.Dir(), "sessions")
	otherID := "s_00000000000000000000000000"
	orphan := filepath.Join(dir, otherID, "normalized")
	if err := os.MkdirAll(orphan, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		filepath.Join(orphan, "unfinished.jsonl"),
		filepath.Join(dir, ".tmp-earlier-catalog"),
	} {
		if err := os.WriteFile(path, []byte(privateText), 0600); err != nil {
			t.Fatal(err)
		}
	}
	catalogPath := filepath.Join(dir, sessionCatalogName)
	catalog, err := loadSessionCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	const unrelatedTask = "t_00000000000000000000000000"
	catalog.Pending[unrelatedTask] = map[string]string{}
	if _, err := publishSessionCatalog(ctx, dir, catalog, lock.ReplaceFile); err != nil {
		t.Fatal(err)
	}
	before := readFile(t, catalogPath)
	if _, err := repo.RemoveSession(ctx, otherID); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("unknown removal = %v", err)
	}
	if !bytes.Equal(readFile(t, catalogPath), before) {
		t.Fatal("unknown removal changed the catalog")
	}
	if _, err := repo.RemoveSession(ctx, stored.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, stored.ID)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("selected directory remains: %v", err)
	}
	catalog, err = loadSessionCatalog(dir)
	if err != nil || len(catalog.Pending) != 1 || catalog.Pending[unrelatedTask] == nil {
		t.Fatalf("removal changed an unrelated pending entry: %v", err)
	}
	for _, path := range []string{
		filepath.Join(orphan, "unfinished.jsonl"),
		filepath.Join(dir, ".tmp-earlier-catalog"),
	} {
		if string(readFile(t, path)) != privateText {
			t.Fatalf("unrelated file changed: %s", path)
		}
	}
}

func TestRemoveSessionSurvivesProcessExit(t *testing.T) {
	const code = 77
	if dir := os.Getenv("ERGA_TEST_RM_CRASH_DIR"); dir != "" {
		repo, err := Open(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		_, err = repo.removeSession(t.Context(), os.Getenv("ERGA_TEST_RM_CRASH_ID"), func(from, to string) error {
			if os.Getenv("ERGA_TEST_RM_AFTER_RENAME") == "true" {
				if err := lock.ReplaceFile(from, to); err != nil {
					return err
				}
			}
			os.Exit(code)
			return nil
		}, lock.SyncDir)
		t.Fatalf("removal did not reach crash point: %v", err)
	}

	for _, phase := range []string{"before rename", "after rename"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			repo := sessionRepo(t)
			stored := capture(t, repo, privateText)
			dir := filepath.Join(repo.Dir(), "sessions")
			catalogPath := filepath.Join(dir, sessionCatalogName)
			before := readFile(t, catalogPath)
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(ctx, executable, "-test.run=^TestRemoveSessionSurvivesProcessExit$")
			cmd.Env = append(os.Environ(), "ERGA_TEST_RM_CRASH_DIR="+repo.Dir(), "ERGA_TEST_RM_CRASH_ID="+stored.ID)
			if phase == "after rename" {
				cmd.Env = append(cmd.Env, "ERGA_TEST_RM_AFTER_RENAME=true")
			}
			output, err := cmd.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != code {
				t.Fatalf("removal child did not reach crash point: %v\n%s", err, output)
			}
			if err := os.Remove(filepath.Join(repo.Dir(), "lock")); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(dir, stored.ID)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("selected directory remains at rename: %v", err)
			}
			catalog, err := loadSessionCatalog(dir)
			if err != nil {
				t.Fatal(err)
			}
			if phase == "before rename" {
				if !bytes.Equal(readFile(t, catalogPath), before) {
					t.Fatal("catalog changed before rename")
				}
				if _, err := repo.RemoveSession(ctx, stored.ID); err != nil {
					t.Fatalf("retry: %v", err)
				}
				stale, err := filepath.Glob(filepath.Join(dir, ".tmp-*"))
				if err != nil || len(stale) != 1 {
					t.Fatalf("previous command's temporary replacement was not preserved: %v, %v", stale, err)
				}
			} else if catalog.Sessions[stored.ID] != nil || len(catalog.Pending) != 0 {
				t.Fatal("renamed catalog retained the session or its pending links")
			}
			if _, err := repo.RemoveSession(ctx, stored.ID); !errors.Is(err, ErrSessionNotFound) {
				t.Fatalf("repeat: %v", err)
			}
		})
	}
}

func TestRemoveSessionLockContention(t *testing.T) {
	for _, holder := range []string{"capture", "commit", "remove"} {
		t.Run(holder, func(t *testing.T) {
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
			req := sessionCommitRequest(taskID)
			normalizeOther := normalize(repo.Root(), "another session", nil)
			checkLocked := func(err error) {
				t.Helper()
				if !errors.Is(err, lock.ErrLocked) {
					t.Errorf("contending with %s: %v, want repository locked", holder, err)
				}
			}
			switch holder {
			case "capture":
				_, err = repo.CaptureSession(ctx, "codex", "other", false, func(inner context.Context, id string, w, raw io.Writer) error {
					_, err := repo.RemoveSession(ctx, stored.ID)
					checkLocked(err)
					return normalizeOther(inner, id, w, raw)
				})
			case "commit":
				committed, commitErr := repo.commit(ctx, req, nil, func(from, to string) error {
					_, err := repo.RemoveSession(ctx, stored.ID)
					checkLocked(err)
					return lock.ReplaceFile(from, to)
				})
				if commitErr != nil || !slices.Equal(committed.Metadata.Sessions, []string{stored.ID}) {
					t.Fatalf("commit holding the lock: %+v, %v", committed, commitErr)
				}
			case "remove":
				_, err = repo.removeSession(ctx, stored.ID, func(from, to string) error {
					_, err := repo.CaptureSession(ctx, "codex", "other", false, normalizeOther)
					checkLocked(err)
					_, err = repo.Commit(ctx, req, nil)
					checkLocked(err)
					return lock.ReplaceFile(from, to)
				}, lock.SyncDir)
			}
			if err != nil {
				t.Fatal(err)
			}
			if holder != "remove" {
				dir := filepath.Join(repo.Dir(), "sessions", stored.ID)
				if _, err := os.Stat(dir); err != nil {
					t.Fatalf("contended removal touched the session: %v", err)
				}
			}
		})
	}
}

func TestRemoveSessionFailedReplacement(t *testing.T) {
	repo := sessionRepo(t)
	ctx := t.Context()
	stored := capture(t, repo, privateText)
	dir := filepath.Join(repo.Dir(), "sessions")
	catalogPath := filepath.Join(dir, sessionCatalogName)
	before := readFile(t, catalogPath)
	_, err := repo.removeSession(ctx, stored.ID, func(_, _ string) error {
		return errors.New("injected replacement failure")
	}, lock.SyncDir)
	if !errors.Is(err, errSessionIO) || !bytes.Equal(readFile(t, catalogPath), before) {
		t.Fatalf("replacement failure changed the catalog: %v", err)
	}
	stale, err := filepath.Glob(filepath.Join(dir, ".tmp-*"))
	if err != nil || len(stale) != 0 {
		t.Fatalf("failed removal leaked temporary files: %v, %v", stale, err)
	}
	if _, err := repo.RemoveSession(ctx, stored.ID); err != nil {
		t.Fatalf("retry: %v", err)
	}
}

func TestRemoveSessionRecoversCommitReceipt(t *testing.T) {
	for _, ref := range []string{"old", "intended", "inconclusive"} {
		t.Run(ref, func(t *testing.T) {
			ctx := t.Context()
			repo := sessionRepo(t)
			stored := capture(t, repo, privateText)
			other, err := repo.CaptureSession(ctx, "codex", "other", false, normalize(repo.Root(), "another run", nil))
			if err != nil {
				t.Fatal(err)
			}
			taskID, err := repo.captureTask(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := repo.WorkTree().StageAll(ctx); err != nil {
				t.Fatal(err)
			}
			writes := 0
			committed, err := repo.commit(ctx, sessionCommitRequest(taskID), nil, func(from, to string) error {
				writes++
				if writes == 2 {
					return errors.New("injected receipt cleanup failure")
				}
				return lock.ReplaceFile(from, to)
			})
			if err == nil || committed.ID == "" {
				t.Fatalf("commit did not leave a receipt: %v", err)
			}

			dir := filepath.Join(repo.Dir(), "sessions")
			catalog, err := loadSessionCatalog(dir)
			if err != nil || catalog.Receipt == nil {
				t.Fatalf("missing receipt: %v", err)
			}
			refPath := filepath.Join(repo.Dir(), "store", filepath.FromSlash(string(catalog.Receipt.Ref)))
			switch ref {
			case "old":
				// Recreate the state in which the initial branch advance
				// never happened, keeping the prepared receipt.
				if err := os.Remove(refPath); err != nil {
					t.Fatal(err)
				}
			case "inconclusive":
				if err := os.WriteFile(refPath, []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			catalogPath := filepath.Join(dir, sessionCatalogName)
			before := readFile(t, catalogPath)
			if _, err := repo.RemoveSession(ctx, "s_00000000000000000000000000"); !errors.Is(err, ErrSessionNotFound) {
				t.Fatalf("unknown removal with receipt: %v", err)
			}
			if !bytes.Equal(readFile(t, catalogPath), before) {
				t.Fatal("unknown removal recovered a receipt")
			}

			_, err = repo.RemoveSession(ctx, stored.ID)
			if ref == "inconclusive" {
				if err == nil || !bytes.Equal(readFile(t, catalogPath), before) {
					t.Fatalf("removal proceeded with an inconclusive receipt: %v", err)
				}
				if _, err := os.Stat(filepath.Join(dir, stored.ID)); err != nil {
					t.Fatalf("inconclusive receipt changed the selected session: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			catalog, err = loadSessionCatalog(dir)
			if err != nil || catalog.Receipt != nil || catalog.Sessions[stored.ID] != nil ||
				(catalog.Pending[taskID][other.ID] == "") != (ref == "intended") {
				t.Fatalf("incorrect catalog after removal and receipt recovery: %v", err)
			}
		})
	}
}

func TestRemoveSessionUnlinksSymlinks(t *testing.T) {
	for _, topLevel := range []bool{true, false} {
		repo := sessionRepo(t)
		stored := capture(t, repo, privateText)
		dir := filepath.Join(repo.Dir(), "sessions", stored.ID)
		target := t.TempDir()
		outside := filepath.Join(target, "transcript")
		if err := os.WriteFile(outside, []byte(privateText), 0600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, "raw", "linked")
		if topLevel {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			link = dir
		} else if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			if runtime.GOOS == "windows" {
				t.Skipf("symlink privilege unavailable: %v", err)
			}
			t.Fatal(err)
		}
		if _, err := repo.RemoveSession(t.Context(), stored.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) || string(readFile(t, outside)) != privateText {
			t.Fatalf("removal did not keep the symlink target intact: %v", err)
		}
	}
}

func TestRemoveSessionReportsPublicationAfterCatalogSyncFailure(t *testing.T) {
	repo := sessionRepo(t)
	ctx := t.Context()
	stored := capture(t, repo, privateText)
	removed, err := repo.removeSession(ctx, stored.ID, lock.ReplaceFile, func(string) error {
		return errors.New("injected final directory sync failure")
	})
	if !removed || !errors.Is(err, errSessionIO) {
		t.Fatalf("removal after rename: removed=%v, err=%v", removed, err)
	}
	if removed, err := repo.RemoveSession(ctx, stored.ID); removed || !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("retry after rename: removed=%v, err=%v", removed, err)
	}
}
