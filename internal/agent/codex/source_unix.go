//go:build unix

package codex

import "golang.org/x/sys/unix"

const readFlags = unix.O_RDONLY | unix.O_NONBLOCK
