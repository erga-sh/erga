package gitstore

import (
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestSweepCommitRefTempsRetriesSharingViolation(t *testing.T) {
	repo, _ := newRepo(t)
	err := repo.WithWriteLock(t.Context(), func() error {
		// Go opens files on Windows without FILE_SHARE_DELETE.
		file, err := os.CreateTemp(repo.StorePath(), commitRefTempPrefix+"*")
		if err != nil {
			return err
		}
		path := file.Name()
		if err := os.Remove(path); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			_ = file.Close()
			t.Fatalf("remove open ref temp = %v, want sharing violation", err)
		}

		closed := make(chan error, 1)
		time.AfterFunc(100*time.Millisecond, func() { closed <- file.Close() })
		err = errors.Join(repo.sweepCommitRefTemps(), <-closed)
		if err != nil {
			return err
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("stat swept ref temp = %v, want not exist", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
