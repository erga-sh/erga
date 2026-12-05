//go:build unix

package cli

import "golang.org/x/sys/unix"

// Avoid blocking if a regular source is replaced with a FIFO before open.
const captureReadFlags = unix.O_RDONLY | unix.O_NONBLOCK
