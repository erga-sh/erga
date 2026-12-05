package repository

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/erga-sh/erga/internal/lock"
)

var (
	// ErrSessionProtection indicates that private storage could not be verified.
	ErrSessionProtection = errors.New("session storage must be accessible only to its owner")
	errSessionIO         = errors.New("could not access local session storage")
)

func verifySessionPath(path string, dir bool) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return fs.ErrNotExist
	}
	if err != nil {
		return errSessionIO
	}
	if dir && !info.IsDir() || !dir && !info.Mode().IsRegular() {
		return ErrSessionProtection
	}
	return verifySessionProtection(path, info, dir)
}

func ensureSessionDir(path string) error {
	err := verifySessionPath(path, true)
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := makeSessionDir(path); err != nil {
		if errors.Is(err, ErrSessionProtection) {
			return err
		}
		return errSessionIO
	}
	if err := lock.SyncDir(filepath.Dir(path)); err != nil {
		return errSessionIO
	}
	return nil
}

func tempSessionFile(dir string) (*os.File, error) {
	path := filepath.Join(dir, ".tmp-"+rand.Text())
	file, err := createSessionFile(path)
	if err != nil {
		if errors.Is(err, ErrSessionProtection) {
			return nil, err
		}
		return nil, errSessionIO
	}
	// Windows verifies the creation handle before returning it. On Unix
	// verify the effective mode and owner before the first write.
	if err := verifyCreatedSessionFile(file); err != nil {
		discardSessionFile(file)
		return nil, err
	}
	return file, nil
}

func discardSessionFile(file *os.File) {
	_ = file.Close()
	_ = os.Remove(file.Name())
}

func finishSessionFile(file *os.File) error {
	if err := file.Sync(); err != nil {
		return errSessionIO
	}
	if err := file.Close(); err != nil {
		return errSessionIO
	}
	return verifySessionPath(file.Name(), false)
}
