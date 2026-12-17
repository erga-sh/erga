//go:build !linux && !darwin && !windows

package cli

import (
	"errors"
	"os"
)

func renameNewInstructions(*os.Root, string, string) error {
	return errors.ErrUnsupported
}
