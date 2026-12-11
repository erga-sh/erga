//go:build unix

package cli

import (
	"os/exec"
	"os/signal"
	"syscall"
)

func detachCaptureWorker(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// The hook exits successfully even if its caller stops reading fd 1 or 2.
func ignoreHookBrokenPipe() {
	signal.Ignore(syscall.SIGPIPE)
}
