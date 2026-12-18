//go:build !windows

package cli

import (
	"errors"
	"syscall"
)

func isSessionOutputClosed(err error) bool {
	return errors.Is(err, syscall.EPIPE)
}
