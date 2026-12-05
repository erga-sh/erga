// Package lock implements the repository lock: a file whose existence means
// that a command is writing to the repository. See spec/CORE.md#concurrency.
package lock

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// ErrLocked reports that the lock is held by someone else.
var ErrLocked = errors.New("repository is locked")

// Lock is a held lock.
type Lock struct {
	path string
}

// Acquire takes the lock at path without waiting. If the lock is held, it
// returns an error wrapping ErrLocked that describes the holder. A lock left
// behind by a process that died is never removed automatically.
func Acquire(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		f, err = retryLockCreate(path, err)
	}
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil, heldError(path)
		}
		return nil, fmt.Errorf("acquire lock: %w", err)
	}
	_, werr := fmt.Fprintf(f, "pid %d\ncreated %s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("acquire lock: %w", err)
	}
	return &Lock{path: path}, nil
}

// Release removes the lock.
func (l *Lock) Release() error {
	if err := Retry(func() error { return os.Remove(l.path) }); err != nil {
		return fmt.Errorf("release lock: %w", err)
	}
	return nil
}

// Retry runs fn until it succeeds or about one second has passed. On
// Windows, removing or replacing a file fails while another process has it
// open, for example while a concurrent command reads the lock to report its
// holder. Such failures are transient; on other systems fn succeeds at once.
func Retry(fn func() error) error {
	var err error
	for delay := time.Millisecond; ; delay *= 2 {
		if err = fn(); err == nil || errors.Is(err, os.ErrNotExist) {
			return err
		}
		if delay > 512*time.Millisecond {
			return err
		}
		time.Sleep(delay)
	}
}

func heldError(path string) error {
	holder := "another process"
	if b, err := os.ReadFile(path); err == nil {
		var pid, created string
		for _, line := range strings.Split(string(b), "\n") {
			if v, ok := strings.CutPrefix(line, "pid "); ok {
				pid = v
			}
			if v, ok := strings.CutPrefix(line, "created "); ok {
				created = v
			}
		}
		if pid != "" {
			holder = "process " + pid
		}
		if created != "" {
			holder += " since " + created
		}
	}
	return fmt.Errorf("%w: %s is held by %s. if no erga command is running, the lock is stale: remove the file and try again", ErrLocked, path, holder)
}
