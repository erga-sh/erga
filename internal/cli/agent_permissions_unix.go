//go:build darwin || linux

package cli

import (
	"os"
	"syscall"
)

func copyInstructionPermissions(source, dest *os.File) error {
	var src, dst syscall.Stat_t
	if err := syscall.Fstat(int(source.Fd()), &src); err != nil {
		return err
	}
	if err := syscall.Fstat(int(dest.Fd()), &dst); err != nil {
		return err
	}
	if src.Uid != dst.Uid || src.Gid != dst.Gid {
		if err := dest.Chown(int(src.Uid), int(src.Gid)); err != nil {
			return err
		}
	}
	return copyInstructionACL(int(source.Fd()), int(dest.Fd()))
}
