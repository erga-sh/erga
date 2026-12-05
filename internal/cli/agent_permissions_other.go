//go:build !darwin && !linux && !windows

package cli

import "os"

func copyInstructionPermissions(_, _ *os.File) error { return nil }
