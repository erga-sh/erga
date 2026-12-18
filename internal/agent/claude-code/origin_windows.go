package claudecode

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// remote reports whether an absolute path may name a network location: any
// path without a plain drive letter, such as a UNC or device path, or a drive
// mapped to a network share. It never opens the path.
func remote(path string) bool {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' {
		return true
	}
	root, err := windows.UTF16PtrFromString(volume + `\`)
	return err != nil || windows.GetDriveType(root) == windows.DRIVE_REMOTE
}
