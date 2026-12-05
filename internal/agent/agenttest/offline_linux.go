//go:build linux && (amd64 || arm64)

package agenttest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const networkEnforced = true
const offlineChild = "ERGA_AGENTTEST_OFFLINE"

// The first exec.Cmd.ExtraFiles entry is descriptor 3 in the child.
const offlineProofFD = 3
const offlineComplete = 1

func offlineTest(t *testing.T, run func(), label string) error {
	t.Helper()
	key := t.Name() + ":" + label
	if os.Getenv(offlineChild) == key {
		// Vendor subprocesses inherit the filter, but not the completion pipe.
		unix.CloseOnExec(offlineProofFD)
		proof := os.NewFile(offlineProofFD, "offline-proof")
		defer func() { _ = proof.Close() }()
		auditArch := uint32(unix.AUDIT_ARCH_X86_64)
		if runtime.GOARCH == "arm64" {
			auditArch = unix.AUDIT_ARCH_AARCH64
		}
		if err := installNetworkFilter(auditArch); err != nil {
			t.Fatalf("install network filter: %v", err)
		}
		run()
		if _, err := proof.Write([]byte{offlineComplete}); err != nil {
			t.Fatalf("signal offline completion: %v", err)
		}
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
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	deadline, _ := ctx.Deadline()
	if err := reader.SetReadDeadline(deadline); err != nil {
		_ = writer.Close()
		return err
	}
	cmd.ExtraFiles = []*os.File{writer}
	output, err := cmd.CombinedOutput()
	_ = writer.Close()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		status, ok := exit.Sys().(syscall.WaitStatus)
		if ok && status.Signal() == syscall.SIGSYS {
			return errors.New("network violation: offline child attempted a forbidden syscall")
		}
	}
	if err != nil {
		return fmt.Errorf("offline test: %w\n%s", err, output)
	}
	var proof [1]byte
	if _, err := io.ReadFull(reader, proof[:]); err != nil || proof[0] != offlineComplete {
		return errors.New("offline child did not complete the adapter check")
	}
	return nil
}

func installNetworkFilter(auditArch uint32) error {
	kill := unix.SockFilter{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_KILL_PROCESS}
	load := uint16(unix.BPF_LD | unix.BPF_W | unix.BPF_ABS)
	equal := uint16(unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K)
	// seccomp_data starts with the syscall number at offset 0 and audit
	// architecture at offset 4. Only interpret syscall numbers for our ABI.
	filter := []unix.SockFilter{
		{Code: load, K: 4},
		{Code: equal, Jt: 1, K: auditArch},
		kill,
		{Code: load, K: 0},
	}
	if runtime.GOARCH == "amd64" {
		// x32 shares the x86-64 audit architecture. Reject its syscall flag
		// and the legacy unmarked x32 syscall numbers accepted before Linux 5.4.
		filter = append(filter,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, Jf: 1, K: 0x40000000},
			kill,
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K, Jf: 2, K: 512},
			unix.SockFilter{Code: unix.BPF_JMP | unix.BPF_JGT | unix.BPF_K, Jt: 1, K: 547},
			kill,
		)
	}
	// Kill on socket creation or connection even if the adapter would swallow
	// a network error. Deny io_uring setup as it can submit socket operations.
	for _, number := range []uint32{unix.SYS_SOCKET, unix.SYS_SOCKETPAIR, unix.SYS_CONNECT, unix.SYS_IO_URING_SETUP} {
		filter = append(filter,
			unix.SockFilter{Code: equal, Jf: 1, K: number},
			kill,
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
