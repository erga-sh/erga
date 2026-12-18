//go:build !windows

package repository

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestSessionCaptureUnderRestrictiveUmask(t *testing.T) {
	const dirEnv = "ERGA_TEST_SESSION_UMASK_DIR"
	dir := os.Getenv(dirEnv)
	if dir == "" {
		repo := sessionRepo(t)
		// Recreate the session root as well as the per-capture entries.
		if err := os.Remove(filepath.Join(repo.Dir(), "sessions")); err != nil {
			t.Fatal(err)
		}
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestSessionCaptureUnderRestrictiveUmask$")
		cmd.Env = append(os.Environ(), dirEnv+"="+repo.Dir())
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("capture subprocess: %v\n%s", err, out)
		}
		return
	}

	repo, err := Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	old := syscall.Umask(0277)
	defer syscall.Umask(old)
	captured, err := repo.CaptureSession(t.Context(), "codex", "private", true,
		normalize(repo.Root(), privateText, strings.NewReader(privateText)))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "sessions")
	for _, path := range []string{root, filepath.Join(root, captured.ID),
		filepath.Join(root, captured.ID, "normalized"), filepath.Join(root, captured.ID, "raw")} {
		if err := verifySessionPath(path, true); err != nil {
			t.Fatalf("directory protection for %s: %v", path, err)
		}
	}
	rawEntries, err := os.ReadDir(filepath.Join(root, captured.ID, "raw"))
	if err != nil || len(rawEntries) != 1 {
		t.Fatalf("raw entries = %v, %v", rawEntries, err)
	}
	for _, path := range []string{filepath.Join(root, sessionCatalogName),
		sessionRevisionPath(root, captured.ID, captured.Revision, false),
		sessionRevisionPath(root, captured.ID, rawEntries[0].Name(), true)} {
		if err := verifySessionPath(path, false); err != nil {
			t.Fatalf("file protection for %s: %v", path, err)
		}
	}
}

func TestSessionCaptureRejectsInsecureDirectory(t *testing.T) {
	repo := sessionRepo(t)
	capture(t, repo, privateText)
	dir := filepath.Join(repo.Dir(), "sessions")
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	_, err := repo.CaptureSession(t.Context(), "codex", "other", true, normalize(repo.Root(), privateText, nil))
	if !errors.Is(err, ErrSessionProtection) {
		t.Fatalf("capture with publicly searchable session storage = %v", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 2 {
		t.Fatalf("insecure capture left files: %v, %v", files, err)
	}
}

func TestSessionTempFilesHaveOwnerOnlyModeBeforeWriting(t *testing.T) {
	repo := sessionRepo(t)
	_, err := repo.CaptureSession(t.Context(), "codex", "private", true, func(ctx context.Context, id string, normalized, raw io.Writer) error {
		files, err := os.ReadDir(filepath.Join(repo.Dir(), "sessions"))
		if err != nil || len(files) != 2 {
			t.Fatalf("temporary files = %v, %v", files, err)
		}
		for _, file := range files {
			info, err := file.Info()
			if err != nil || info.Mode().Perm() != 0600 || info.Size() != 0 {
				t.Fatalf("unwritten temporary file = %v, %v", info, err)
			}
		}
		return normalize(repo.Root(), privateText, nil)(ctx, id, normalized, raw)
	})
	if err != nil {
		t.Fatal(err)
	}
}
