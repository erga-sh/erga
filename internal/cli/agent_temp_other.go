//go:build !windows

package cli

import (
	"io/fs"
	"os"
)

func createInstructionTemp(root *os.Root, name string, mode fs.FileMode, _ bool) (*os.File, error) {
	return root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
}

// On non-Windows platforms the preparation file checks directory access.
// Windows also checks delete sharing on the target itself.
func checkSetupDeleteAccess(*os.Root, string) error { return nil }
