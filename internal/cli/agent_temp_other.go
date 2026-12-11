//go:build !windows

package cli

import (
	"io/fs"
	"os"
)

func createInstructionTemp(root *os.Root, name string, mode fs.FileMode, _ bool) (*os.File, error) {
	return root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
}
