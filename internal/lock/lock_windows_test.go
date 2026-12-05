package lock

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestAcquireDeletePending(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := windows.CloseHandle(h); err != nil {
			t.Error(err)
		}
	}()

	// DeleteFile leaves the name pending deletion until h is closed.
	if err := windows.DeleteFile(name); err != nil {
		t.Fatal(err)
	}
	requireExclusiveCreateDenied(t, path)
	if _, err := Acquire(path); !errors.Is(err, ErrLocked) {
		t.Fatalf("Acquire on delete-pending lock: got %v, want ErrLocked", err)
	}
}

func TestAcquireAccessDenied(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "restricted")
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Deny FILE_ADD_FILE (0x2) to everyone on this directory.
	sd, err := windows.SecurityDescriptorFromString("D:P(D;;0x2;;;WD)(A;;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err := windows.CreateDirectory(name, &sa); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(dir, "lock")
	requireExclusiveCreateDenied(t, path)
	if _, err := Acquire(path); !errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, ErrLocked) {
		t.Fatalf("Acquire in restricted directory: got %v, want ERROR_ACCESS_DENIED", err)
	}
}

func requireExclusiveCreateDenied(t *testing.T, path string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("test setup: exclusive create got %v, want ERROR_ACCESS_DENIED", err)
	}
}
