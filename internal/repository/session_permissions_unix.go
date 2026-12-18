//go:build !windows

package repository

import (
	"io/fs"
	"os"
	"syscall"
)

func makeSessionDir(path string) error {
	if err := os.Mkdir(path, 0700); err != nil {
		return err
	}
	// Restore owner bits masked at creation, before creating anything inside.
	if err := os.Chmod(path, 0700); err != nil {
		_ = os.Remove(path)
		return ErrSessionProtection
	}
	if err := verifySessionPath(path, true); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func createSessionFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Chmod(0600); err != nil {
		discardSessionFile(file)
		return nil, ErrSessionProtection
	}
	return file, nil
}

func verifySessionProtection(_ string, info fs.FileInfo, dir bool) error {
	mode := fs.FileMode(0600)
	if dir {
		mode = 0700
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || info.Mode().Perm() != mode {
		return ErrSessionProtection
	}
	return nil
}

func verifyCreatedSessionFile(file *os.File) error {
	info, err := file.Stat()
	if err != nil {
		return ErrSessionProtection
	}
	return verifySessionProtection(file.Name(), info, false)
}

func prepareSessionStorage(dir string) error { return ensureSessionDir(dir) }
