package repository

import (
	"bytes"
	"errors"
	"path/filepath"
	"testing"
)

func TestRemoveSessionRetriesAfterWindowsSharingViolation(t *testing.T) {
	repo := sessionRepo(t)
	ctx := t.Context()
	stored := capture(t, repo, privateText)
	dir := filepath.Join(repo.Dir(), "sessions")
	catalogPath := filepath.Join(dir, sessionCatalogName)
	before := readFile(t, catalogPath)
	// A concurrent session show holds the revision through OpenSession. Go
	// opens files on Windows without FILE_SHARE_DELETE.
	_, f, err := repo.OpenSession(ctx, stored.ID, "")
	if err != nil || f == nil {
		t.Fatalf("open session: %v", err)
	}
	removed, err := repo.RemoveSession(ctx, stored.ID)
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if removed || !errors.Is(err, errSessionIO) || !bytes.Equal(readFile(t, catalogPath), before) {
		t.Fatalf("sharing violation: removed = %t, error = %v, want I/O error and unchanged catalog", removed, err)
	}
	if removed, err := repo.RemoveSession(ctx, stored.ID); !removed || err != nil {
		t.Fatalf("retry after closing file: removed = %t, error = %v", removed, err)
	}
	if sessions, err := repo.ListSessions(ctx); err != nil || len(sessions) != 0 {
		t.Fatalf("catalog after retry: got %d sessions, error = %v", len(sessions), err)
	}
	if err := verifySessionPath(catalogPath, false); err != nil {
		t.Fatalf("replacement catalog protection: %v", err)
	}
}
