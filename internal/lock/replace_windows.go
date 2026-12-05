package lock

import "golang.org/x/sys/windows"

// ReplaceFile atomically installs from at to on the same filesystem.
func ReplaceFile(from, to string) error {
	oldName, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	newName, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	// The files are on the same volume. Do not allow a copy-and-delete fallback.
	return windows.MoveFileEx(oldName, newName, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

// SyncDir is unnecessary on Windows because ReplaceFile uses write-through.
func SyncDir(string) error { return nil }
