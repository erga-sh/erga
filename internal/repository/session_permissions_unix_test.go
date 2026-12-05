//go:build !windows

package repository

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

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
