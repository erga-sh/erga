package lock

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAcquireRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")

	l, err := Acquire(path)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	if _, err := Acquire(path); !errors.Is(err, ErrLocked) {
		t.Fatalf("second Acquire: got %v, want ErrLocked", err)
	}
	if err := l.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	l, err = Acquire(path)
	if err != nil {
		t.Fatalf("Acquire after Release: %v", err)
	}
	if err := l.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
}

func TestStaleLockIsReportedNotRemoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	// a lock file left behind by a process that no longer exists
	if err := os.WriteFile(path, []byte("pid 999999\ncreated 2026-01-01T00:00:00Z\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Acquire(path)
	if !errors.Is(err, ErrLocked) {
		t.Fatalf("Acquire: got %v, want ErrLocked", err)
	}
	for _, want := range []string{"process 999999", "since 2026-01-01T00:00:00Z", "stale"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("stale lock was removed: %v", err)
	}
}
