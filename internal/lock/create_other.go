//go:build !windows

package lock

import "os"

func retryLockCreate(_ string, err error) (*os.File, error) {
	return nil, err
}
