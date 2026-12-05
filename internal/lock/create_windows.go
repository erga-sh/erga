package lock

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

var rtlFreeUnicodeString = windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlFreeUnicodeString")

func retryLockCreate(path string, openErr error) (*os.File, error) {
	if !errors.Is(openErr, windows.ERROR_ACCESS_DENIED) {
		return nil, openErr
	}

	// CreateFileW reports ERROR_ACCESS_DENIED for delete-pending files:
	// https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-createfilew#files
	// Retry the exclusive create with NtCreateFile to retain STATUS_DELETE_PENDING
	// and to acquire the lock atomically if deletion has already finished.
	dosName, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, openErr
	}
	var name windows.NTUnicodeString
	if err := windows.RtlDosPathNameToNtPathName(dosName, &name, nil, nil); err != nil {
		return nil, openErr
	}
	defer func() {
		_, _, _ = rtlFreeUnicodeString.Call(uintptr(unsafe.Pointer(&name)))
	}()

	attrs := windows.OBJECT_ATTRIBUTES{ObjectName: &name, Attributes: windows.OBJ_CASE_INSENSITIVE}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var h windows.Handle
	err = windows.NtCreateFile(&h, windows.FILE_GENERIC_WRITE, &attrs, &windows.IO_STATUS_BLOCK{}, nil,
		windows.FILE_ATTRIBUTE_NORMAL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_CREATE,
		windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_NON_DIRECTORY_FILE|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	switch {
	case err == nil:
		return os.NewFile(uintptr(h), path), nil
	case errors.Is(err, windows.STATUS_DELETE_PENDING), errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION):
		// A delete-pending ancestor directory also returns STATUS_DELETE_PENDING
		// and is reported as a held lock. The case is rare.
		return nil, os.ErrExist
	default:
		return nil, openErr
	}
}
