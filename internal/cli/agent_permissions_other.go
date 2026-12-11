//go:build !darwin && !linux && !windows

package cli

import (
	"io/fs"
	"os"
)

func copyInstructionPermissions(_ *os.File, dest *os.File, mode fs.FileMode) error {
	return dest.Chmod(mode)
}
