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
	_, err = repo.RemoveSession(ctx, stored.ID)
	if closeErr := f.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(err, errSessionIO) || !bytes.Equal(readFile(t, catalogPath), before) {
		t.Fatalf("sharing violation changed the catalog: %v", err)
	}
	if _, err := repo.RemoveSession(ctx, stored.ID); err != nil {
		t.Fatalf("retry after closing file: %v", err)
	}
	if err := verifySessionPath(catalogPath, false); err != nil {
		t.Fatalf("replacement catalog protection: %v", err)
	}
}
