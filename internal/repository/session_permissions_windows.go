package repository

import (
	"errors"
	"io/fs"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func sessionUser() (*windows.SID, error) {
	user, err := windows.GetCurrentThreadEffectiveToken().GetTokenUser()
	if err != nil {
		return nil, ErrSessionProtection
	}
	return user.User.Sid, nil
}

func sessionSecurityAttributes() (*windows.SecurityAttributes, error) {
	owner, err := sessionUser()
	if err != nil {
		return nil, err
	}
	sid := owner.String()
	sd, err := windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;;FA;;;" + sid + ")")
	if err != nil {
		return nil, ErrSessionProtection
	}
	return &windows.SecurityAttributes{
		Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd,
	}, nil
}

func makeSessionDir(path string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	attrs, err := sessionSecurityAttributes()
	if err != nil {
		return err
	}
	if err := windows.CreateDirectory(name, attrs); err != nil {
		return &os.PathError{Op: "mkdir", Path: path, Err: err}
	}
	if err := verifySessionPath(path, true); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

func createSessionFile(path string) (*os.File, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	attrs, err := sessionSecurityAttributes()
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0,
		attrs, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	if err := verifySessionHandle(handle); err != nil {
		_ = windows.CloseHandle(handle)
		_ = os.Remove(path)
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
}

func verifySessionProtection(path string, _ fs.FileInfo, _ bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ErrSessionProtection
	}
	handle, err := windows.CreateFile(name, windows.READ_CONTROL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return ErrSessionProtection
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	return verifySessionHandle(handle)
}

// FILE_ALL_ACCESS includes the nine file-specific access rights.
const sessionFileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff

func verifySessionHandle(handle windows.Handle) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return ErrSessionProtection
	}
	user, err := sessionUser()
	if err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return ErrSessionProtection
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(user) {
		return ErrSessionProtection
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return ErrSessionProtection
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 1 {
		return ErrSessionProtection
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil ||
		ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != 0 ||
		ace.Mask != sessionFileAllAccess || !(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user) {
		return ErrSessionProtection
	}
	return nil
}

func replaceSessionFile(from, to string) error {
	oldName, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	newName, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	// The files are on the same volume. Do not allow a copy-and-delete fallback.
	return windows.MoveFileEx(oldName, newName, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

// Windows installs complete files with MOVEFILE_WRITE_THROUGH.
func syncSessionDir(string) error { return nil }

func verifyCreatedSessionFile(*os.File) error { return nil }

// Older versions of init created an empty sessions directory with inherited
// permissions. Replace only a plain, empty directory. RemoveDirectory checks
// emptiness without reading or changing the permissions of any existing data.
func prepareSessionStorage(dir string) error {
	err := ensureSessionDir(dir)
	if !errors.Is(err, ErrSessionProtection) {
		return err
	}
	info, statErr := os.Lstat(dir)
	if statErr != nil || !info.IsDir() {
		return err
	}
	name, nameErr := windows.UTF16PtrFromString(dir)
	if nameErr != nil {
		return err
	}
	attrs, attrErr := windows.GetFileAttributes(name)
	if attrErr != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return err
	}
	if windows.RemoveDirectory(name) != nil {
		return err
	}
	return ensureSessionDir(dir)
}
