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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/erga-sh/erga/internal/lock"
	"github.com/erga-sh/erga/internal/session"
	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/task"
)

const privateText = "synthetic transcript that must stay local"

func TestSessionCatalogRejectsInvalidPendingTaskID(t *testing.T) {
	repo := sessionRepo(t)
	captured := capture(t, repo, privateText)
	dir := filepath.Join(repo.Dir(), "sessions")
	catalog, err := loadSessionCatalog(dir)
	if err != nil {
		t.Fatal(err)
	}
	catalog.Pending["t_01JD6X3Q8Y9K2M4N5P6R7S8T9U"] = map[string]string{captured.ID: captured.Revision}
	if _, err := publishSessionCatalog(t.Context(), dir, catalog, lock.ReplaceFile); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSessionCatalog(dir); !errors.Is(err, errSessionCatalog) {
		t.Fatalf("load catalog with invalid pending task ID = %v", err)
	}
}

func sessionRepo(t *testing.T) *Repository {
	t.Helper()
	repo, err := Init(t.Context(), t.TempDir(), InitOptions{NoExclude: true})
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func normalize(project, text string, source io.Reader) CaptureSessionFunc {
	return func(_ context.Context, id string, normalized, raw io.Writer) error {
		if raw != nil && source != nil {
			if _, err := io.Copy(raw, source); err != nil {
				return err
			}
		}
		encoder := session.NewEncoder(normalized)
		if err := encoder.WriteHeader(session.Header{
			ID: id, Agent: "codex", VendorFormat: "test/1", Project: project,
		}); err != nil {
			return err
		}
		return encoder.WriteEvent(session.Event{Seq: 1, Kind: session.Message, Role: "user", Text: text})
	}
}

func capture(t *testing.T, repo *Repository, text string) CapturedSession {
	t.Helper()
	result, err := repo.CaptureSession(t.Context(), "codex", "../opaque-key", false, normalize(repo.Root(), text, nil))
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestSessionRevisionsAndRemoval(t *testing.T) {
	repo := sessionRepo(t)
	ctx := t.Context()
	taskPath := filepath.Join(repo.WorkTree().Path(), "task.json")
	firstTask, err := task.Parse(readFile(t, taskPath))
	if err != nil {
		t.Fatal(err)
	}
	first := capture(t, repo, privateText)
	same := capture(t, repo, privateText)
	if !first.Changed || same.Changed || same.ID != first.ID || same.Revision != first.Revision {
		t.Fatalf("first = %+v, unchanged = %+v", first, same)
	}

	secondTask, err := task.New("second task")
	if err != nil {
		t.Fatal(err)
	}
	data, err := secondTask.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(taskPath, data, 0600); err != nil {
		t.Fatal(err)
	}
	second := capture(t, repo, "a newer revision")
	if !second.Changed || second.ID != first.ID || second.Revision == first.Revision {
		t.Fatalf("first = %+v, newer = %+v", first, second)
	}
	entries, err := repo.ListSessions(ctx)
	if err != nil || len(entries) != 1 || entries[0].ID != second.ID || entries[0].Revision != second.Revision || !entries[0].Available {
		t.Fatalf("list = %+v, %v", entries, err)
	}
	for taskID, rev := range map[string]string{firstTask.ID: first.Revision, secondTask.ID: second.Revision} {
		pending, err := repo.PendingSessions(ctx, taskID)
		if err != nil || len(pending) != 1 || pending[0].Revision != rev || !pending[0].Available {
			t.Fatalf("pending = %+v, %v", pending, err)
		}
	}
	checkText := func(_ SessionInfo, transcript *session.Decoder) error {
		if transcript == nil {
			t.Fatal("missing decoder")
		}
		event, err := transcript.ReadEvent()
		if err != nil || event.Text != privateText {
			t.Fatal("historical revision did not round-trip")
		}
		return nil
	}
	if err := repo.ReadSession(ctx, first.ID, first.Revision, checkText); err != nil {
		t.Fatal(err)
	}
	if err := repo.WorkTree().StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	commit, err := repo.Commit(ctx, sessionCommitRequest(secondTask.ID), nil)
	if err != nil || len(commit.Metadata.Sessions) != 1 || commit.Metadata.Sessions[0] != second.ID {
		t.Fatalf("commit second task: %+v, %v", commit, err)
	}
	capture(t, repo, "a newer revision")
	if pending, err := repo.PendingSessions(ctx, secondTask.ID); err != nil || len(pending) != 0 {
		t.Fatalf("unchanged capture requeued a link: %+v, %v", pending, err)
	}
	// Queue a newer revision on the second task while the first task still
	// has its original pending revision.
	capture(t, repo, "revision after commit")
	survivor, err := repo.CaptureSession(ctx, "codex", "other-run", false, normalize(repo.Root(), "separate session", nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, taskID := range []string{firstTask.ID, secondTask.ID} {
		pending, err := repo.PendingSessions(ctx, taskID)
		if err != nil || len(pending) == 0 || !slices.ContainsFunc(pending, func(info SessionInfo) bool {
			return info.ID == first.ID
		}) {
			t.Fatalf("session not queued on %s: %+v, %v", taskID, pending, err)
		}
	}
	if _, err := repo.RemoveSession(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo.Dir(), "sessions", first.ID)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("session files remain: %v", err)
	}
	if pending, err := repo.PendingSessions(ctx, firstTask.ID); err != nil || len(pending) != 0 {
		t.Fatalf("removed session still pending: %+v, %v", pending, err)
	}
	if pending, err := repo.PendingSessions(ctx, secondTask.ID); err != nil || len(pending) != 1 || pending[0].ID != survivor.ID {
		t.Fatalf("remaining pending sessions: %+v, %v", pending, err)
	}
	if entries, err := repo.ListSessions(ctx); err != nil || len(entries) != 1 || entries[0].ID != survivor.ID {
		t.Fatalf("remaining catalog entries: %+v, %v", entries, err)
	}
	if err := repo.ReadSession(ctx, first.ID, "", checkText); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("reading removed session: %v", err)
	}
	if recaptured := capture(t, repo, privateText); recaptured.ID == first.ID {
		t.Fatal("removed id was reused")
	}
	if historical, err := repo.Store().Commit(ctx, commit.ID); err != nil || !slices.Equal(historical.Metadata.Sessions, []string{first.ID}) {
		t.Fatalf("historical links changed: %+v, %v", historical, err)
	}
}

func TestSessionRawOptIn(t *testing.T) {
	repo := sessionRepo(t)
	first := capture(t, repo, privateText)
	sessionDir := filepath.Join(repo.Dir(), "sessions", first.ID)
	if _, err := os.Stat(filepath.Join(sessionDir, "raw")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("created raw storage without opt-in: %v", err)
	}
	source := filepath.Join(t.TempDir(), "vendor")
	raw := []byte{0, '\n', '\r', 0xff, 1}
	if err := os.WriteFile(source, raw, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	result, err := repo.CaptureSession(t.Context(), "codex", "../opaque-key", true, normalize(repo.Root(), privateText, f))
	if err != nil || result.Changed || result != (CapturedSession{ID: first.ID, Revision: first.Revision}) {
		t.Fatalf("raw-only update = %+v, %v", result, err)
	}
	capture(t, repo, privateText)
	entries, err := os.ReadDir(filepath.Join(sessionDir, "raw"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("raw entries = %v, %v", entries, err)
	}
	if got := readFile(t, filepath.Join(sessionDir, "raw", entries[0].Name())); !bytes.Equal(got, raw) {
		t.Fatal("raw bytes changed")
	}
	if _, err := repo.RemoveSession(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(sessionDir); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("local normalized and raw storage remains: %v", err)
	}
	after, err := os.Stat(source)
	if err != nil || !before.ModTime().Equal(after.ModTime()) || !bytes.Equal(readFile(t, source), raw) {
		t.Fatal("vendor file changed")
	}
}

func TestSessionCaptureUsesRepositoryLock(t *testing.T) {
	repo := sessionRepo(t)
	other, err := Open(t.Context(), repo.Dir())
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	resume := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := repo.CaptureSession(t.Context(), "codex", "contended", false, func(ctx context.Context, id string, out, raw io.Writer) error {
			close(started)
			<-resume
			return normalize(repo.Root(), privateText, nil)(ctx, id, out, raw)
		})
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("initial capture did not start: %v", err)
	}
	_, contention := other.CaptureSession(t.Context(), "codex", "contended", false, func(context.Context, string, io.Writer, io.Writer) error {
		return errors.New("competing callback ran")
	})
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !errors.Is(contention, storage.ErrLocked) {
		t.Fatalf("competing capture = %v, want repository lock contention", contention)
	}
	if _, err := other.CaptureSession(t.Context(), "codex", "contended", false, normalize(repo.Root(), "retry", nil)); err != nil {
		t.Fatal(err)
	}
	if entries, err := repo.ListSessions(t.Context()); err != nil || len(entries) != 1 {
		t.Fatalf("list after contention = %+v, %v", entries, err)
	}
}

func TestSessionCaptureRedactsErrors(t *testing.T) {
	repo := sessionRepo(t)
	_, err := repo.CaptureSession(t.Context(), "codex", privateText, true, func(_ context.Context, _ string, out, raw io.Writer) error {
		_, _ = io.WriteString(out, privateText)
		_, _ = io.WriteString(raw, privateText)
		return errors.New(privateText)
	})
	if err == nil || strings.Contains(err.Error(), privateText) {
		t.Fatal("capture did not return a safe error")
	}
	if entries, err := os.ReadDir(filepath.Join(repo.Dir(), "sessions")); err != nil || len(entries) != 0 {
		t.Fatalf("failed capture left files: %v, %v", entries, err)
	}
}

func TestSessionPublicationSurvivesProcessExit(t *testing.T) {
	const code = 45
	if dir := os.Getenv("ERGA_TEST_SESSION_CRASH_DIR"); dir != "" {
		repo, err := Open(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		_, err = repo.captureSession(t.Context(), sessionIdentity{Agent: "codex", Key: "../opaque-key"}, true,
			normalize(repo.Root(), "replacement after interruption", strings.NewReader("raw replacement")),
			func(from, to string) error {
				if filepath.Base(to) == sessionCatalogName {
					if os.Getenv("ERGA_TEST_SESSION_AFTER_CATALOG") == "1" {
						if err := lock.ReplaceFile(from, to); err != nil {
							return err
						}
					}
					os.Exit(code) // simulate termination before deferred cleanup
				}
				return lock.ReplaceFile(from, to)
			})
		t.Fatalf("capture did not reach publication: %v", err)
	}

	for _, phase := range []string{"before catalog replacement", "after catalog replacement"} {
		t.Run(phase, func(t *testing.T) {
			repo := sessionRepo(t)
			first := capture(t, repo, privateText)
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestSessionPublicationSurvivesProcessExit$")
			cmd.Env = append(os.Environ(), "ERGA_TEST_SESSION_CRASH_DIR="+repo.Dir())
			after := phase == "after catalog replacement"
			if after {
				cmd.Env = append(cmd.Env, "ERGA_TEST_SESSION_AFTER_CATALOG=1")
			}
			output, err := cmd.CombinedOutput()
			var exited *exec.ExitError
			if !errors.As(err, &exited) || exited.ExitCode() != code {
				t.Fatalf("capture child did not reach crash point: %v\n%s", err, output)
			}
			// A terminated writer may leave the existing repository lock stale.
			if err := os.Remove(filepath.Join(repo.Dir(), "lock")); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			entries, err := repo.ListSessions(t.Context())
			if err != nil || len(entries) != 1 || entries[0].ID != first.ID || !entries[0].Available ||
				(entries[0].Revision != first.Revision) != after || entries[0].RawRetained != after {
				t.Fatalf("catalog after process exit = %+v, %v", entries, err)
			}
			current := entries[0].Revision
			if err := repo.ReadSession(t.Context(), first.ID, "", func(_ SessionInfo, decoder *session.Decoder) error {
				event, err := decoder.ReadEvent()
				want := privateText
				if after {
					want = "replacement after interruption"
				}
				if err != nil || event.Text != want {
					t.Fatal("catalog did not point to a complete revision")
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			taskID, err := repo.captureTask(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			pending, err := repo.PendingSessions(t.Context(), taskID)
			if err != nil || len(pending) != 1 || pending[0].Revision != current {
				t.Fatalf("pending after process exit = %+v, %v", pending, err)
			}
			text := privateText
			if after {
				text = "replacement after interruption"
			}
			if _, err := repo.CaptureSession(t.Context(), "codex", "../opaque-key", false,
				normalize(repo.Root(), text, nil)); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(repo.Dir(), "sessions")
			if temps, err := filepath.Glob(filepath.Join(dir, ".tmp-*")); err != nil || len(temps) != 0 {
				t.Fatalf("crash left temporary files after the next mutation: %v, %v", temps, err)
			}
			files, err := os.ReadDir(filepath.Join(dir, first.ID, "normalized"))
			want := 1
			if after {
				want = 2
			}
			if err != nil || len(files) != want {
				t.Fatalf("normalized files after recovery = %v, %v", files, err)
			}
			raw, err := os.ReadDir(filepath.Join(dir, first.ID, "raw"))
			if err != nil || (len(raw) == 1) != after {
				t.Fatalf("raw files after recovery = %v, %v", raw, err)
			}
		})
	}
}

func TestSessionContentsStayOutsideWorkTreeAndCommit(t *testing.T) {
	repo := sessionRepo(t)
	ctx := t.Context()
	stored := capture(t, repo, privateText)
	work := repo.WorkTree()
	if err := work.StageAll(ctx); err != nil {
		t.Fatal(err)
	}
	sig := storage.Signature{Name: "test", Email: "test@example.com", When: time.Now()}
	commit, err := work.Commit(ctx, storage.CommitRequest{Author: sig, Committer: sig, Message: "checkpoint"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(ctx, "git", "--git-dir", filepath.Join(repo.Dir(), "store"),
		"ls-tree", "-r", "--name-only", string(commit.ID)).Output()
	if err != nil || string(out) != "task.json\ntask.md\n" {
		t.Fatalf("unexpected files in commit: %q, %v", out, err)
	}
	workFiles, err := os.ReadDir(work.Path())
	if err != nil || len(workFiles) != 2 || workFiles[0].Name() != "task.json" || workFiles[1].Name() != "task.md" {
		t.Fatalf("unexpected work-tree files: %v, %v", workFiles, err)
	}
	if err := os.Remove(sessionRevisionPath(filepath.Join(repo.Dir(), "sessions"), stored.ID, stored.Revision, false)); err != nil {
		t.Fatal(err)
	}
	if err := repo.ReadSession(ctx, stored.ID, "", func(info SessionInfo, decoder *session.Decoder) error {
		if info.Available || decoder != nil || info.Agent != "codex" {
			t.Fatalf("missing contents did not return metadata: %+v", info)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.RemoveSession(ctx, stored.ID); err != nil {
		t.Fatal(err)
	}
}

func TestSessionStorageProtection(t *testing.T) {
	repo := sessionRepo(t)
	first := capture(t, repo, privateText)
	_, err := repo.CaptureSession(t.Context(), "codex", "../opaque-key", true,
		normalize(repo.Root(), privateText, strings.NewReader("raw private data")))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(repo.Dir(), "sessions")
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return verifySessionPath(path, entry.IsDir())
	})
	if err != nil {
		t.Fatal(err)
	}

	// Simulate failure to establish required protection on a replacement
	// after the new normalized revision has already been installed.
	_, err = repo.captureSession(t.Context(), sessionIdentity{Agent: "codex", Key: "../opaque-key"}, true,
		normalize(repo.Root(), "unpublished replacement", strings.NewReader("new raw")),
		func(from, to string) error {
			if filepath.Base(filepath.Dir(to)) == "normalized" {
				return lock.ReplaceFile(from, to)
			}
			return fs.ErrPermission
		})
	if err == nil {
		t.Fatal("publication succeeded despite denied replacement")
	}
	entries, err := repo.ListSessions(t.Context())
	if err != nil || len(entries) != 1 || entries[0].Revision != first.Revision || !entries[0].RawRetained {
		t.Fatalf("previous capture was not preserved: %+v, %v", entries, err)
	}
	files, err := os.ReadDir(filepath.Join(dir, first.ID, "normalized"))
	if err != nil || len(files) != 1 {
		t.Fatalf("failed capture left a partial revision: %v, %v", files, err)
	}
}

func TestSessionCaptureSerializesHandlesSharingLockContext(t *testing.T) {
	repo := sessionRepo(t)
	other, err := Open(t.Context(), repo.Dir())
	if err != nil {
		t.Fatal(err)
	}
	err = repo.Locked(t.Context(), func(ctx context.Context) error {
		firstEntered, releaseFirst := make(chan struct{}), make(chan struct{})
		secondEntered := make(chan struct{})
		firstDone, secondDone := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := repo.CaptureSession(ctx, "codex", "one", false, func(ctx context.Context, id string, out, raw io.Writer) error {
				close(firstEntered)
				<-releaseFirst
				return normalize(repo.Root(), privateText, nil)(ctx, id, out, raw)
			})
			firstDone <- err
		}()
		select {
		case <-firstEntered:
		case err := <-firstDone:
			return err
		}
		go func() {
			_, err := other.CaptureSession(ctx, "codex", "two", false, func(ctx context.Context, id string, out, raw io.Writer) error {
				close(secondEntered)
				return normalize(other.Root(), privateText, nil)(ctx, id, out, raw)
			})
			secondDone <- err
		}()
		select {
		case <-secondEntered:
			t.Error("second writer started before the first was released")
		case <-time.After(100 * time.Millisecond):
		}
		close(releaseFirst)
		return errors.Join(<-firstDone, <-secondDone)
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := repo.ListSessions(t.Context())
	if err != nil || len(entries) != 2 {
		t.Fatalf("concurrent writers lost a capture: %+v, %v", entries, err)
	}
}
