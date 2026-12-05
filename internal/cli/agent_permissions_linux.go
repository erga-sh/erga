package cli

import (
	"errors"

	"golang.org/x/sys/unix"
)

func copyInstructionACL(source, dest int) error {
	const name = "system.posix_acl_access"
	size, err := unix.Fgetxattr(source, name, nil)
	switch {
	case errors.Is(err, unix.ENOTSUP):
		return nil
	case errors.Is(err, unix.ENODATA):
		// The replacement may have received a default ACL from its parent.
		err = unix.Fremovexattr(dest, name)
		if errors.Is(err, unix.ENODATA) {
			return nil
		}
		return err
	case err != nil:
		return err
	}
	value := make([]byte, size)
	n, err := unix.Fgetxattr(source, name, value)
	if err != nil {
		return err
	}
	return unix.Fsetxattr(dest, name, value[:n], 0)
}
