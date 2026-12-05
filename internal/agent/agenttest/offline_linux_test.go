//go:build linux && (amd64 || arm64)

package agenttest

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestOfflineRejectsUnmatchedChild(t *testing.T) {
	if os.Getenv(offlineChild) != "" {
		// The requested subtest is intentionally missing in the child.
		return
	}
	t.Run("adapter", func(t *testing.T) {
		err := offlineTest(t, func() { t.Fatal("unexpected adapter run") }, "conformance")
		if err == nil || !strings.Contains(err.Error(), "did not complete the adapter check") {
			t.Fatalf("offline test = %v, want missing completion error", err)
		}
	})
}

func TestOfflineRejectsWrongArchitecture(t *testing.T) {
	err := offlineTest(t, func() {
		if err := installNetworkFilter(unix.AUDIT_ARCH_I386); err != nil {
			t.Fatalf("install mismatched-architecture filter: %v", err)
		}
		unix.Getpid()
	}, "wrong architecture")
	requireViolation(t, err)
}

func TestOfflineRejectsX32Syscalls(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("x32 is an amd64 compatibility ABI")
	}
	for name, syscall := range map[string]uintptr{
		"x32 bit": 0x40000000 | unix.SYS_GETPID,
		"legacy":  521,
	} {
		t.Run(name, func(t *testing.T) {
			err := offlineTest(t, func() {
				// This must trigger the filter even if the kernel lacks x32.
				_, _, _ = unix.RawSyscall(syscall, 0, 0, 0)
			}, "x32")
			requireViolation(t, err)
		})
	}
}

func requireViolation(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "network violation") {
		t.Fatalf("offline test = %v, want network violation", err)
	}
}
