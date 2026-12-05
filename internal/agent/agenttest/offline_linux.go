//go:build linux && (amd64 || arm64)

package agenttest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const networkEnforced = true
const offlineChild = "ERGA_AGENTTEST_OFFLINE"

func offlineTest(t *testing.T, run func(), label string) error {
	t.Helper()
	key := t.Name() + ":" + label
	if os.Getenv(offlineChild) == key {
		if err := denyNetwork(); err != nil {
			t.Fatalf("install network filter: %v", err)
		}
		run()
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	parts := strings.Split(t.Name(), "/")
	for i, part := range parts {
		parts[i] = "^" + regexp.QuoteMeta(part) + "$"
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run", strings.Join(parts, "/"), "-test.v")
	cmd.Env = append(os.Environ(), offlineChild+"="+key)
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		status, ok := exit.Sys().(syscall.WaitStatus)
		if ok && status.Signal() == syscall.SIGSYS {
			return errors.New("network violation: adapter attempted a forbidden socket syscall")
		}
	}
	if err != nil {
		return fmt.Errorf("offline test: %w\n%s", err, output)
	}
	return nil
}

func denyNetwork() error {
	// Load the syscall number, then kill the child on socket creation or
	// connection, even if the adapter would swallow a network error. Deny
	// io_uring setup as it can also submit socket operations.
	filter := []unix.SockFilter{{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS}}
	for _, number := range []uint32{unix.SYS_SOCKET, unix.SYS_SOCKETPAIR, unix.SYS_CONNECT, unix.SYS_IO_URING_SETUP} {
		filter = append(filter,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, Jf: 1, K: number},
			unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS},
		)
	}
	filter = append(filter, unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW})
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	// TSYNC covers existing Go runtime threads. The filter is inherited by
	// future threads and any subprocesses.
	result, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&program)))
	if errno != 0 {
		return errno
	}
	if result != 0 {
		return fmt.Errorf("seccomp could not synchronize thread %d", result)
	}
	return nil
}
