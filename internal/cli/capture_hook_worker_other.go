//go:build !unix && !windows

package cli

import "os/exec"

func detachCaptureWorker(*exec.Cmd) {}

func ignoreHookBrokenPipe() {}
