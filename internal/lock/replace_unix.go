//go:build !windows

package lock

import "os"

// ReplaceFile atomically installs from at to on the same filesystem.
func ReplaceFile(from, to string) error {
	return os.Rename(from, to)
}

// SyncDir persists changes to the directory entries at path.
func SyncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	return dir.Sync()
}
