package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

var reopenInstructionFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReOpenFile")

func copyInstructionPermissions(source, dest *os.File) error {
	const object = windows.SE_FILE_OBJECT
	const dacl = windows.DACL_SECURITY_INFORMATION
	sd, err := windows.GetSecurityInfo(windows.Handle(source.Fd()), object, dacl)
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	control, _, err := sd.Control()
	if err != nil {
		return err
	}
	mask := windows.SECURITY_INFORMATION(dacl | windows.UNPROTECTED_DACL_SECURITY_INFORMATION)
	if control&windows.SE_DACL_PROTECTED != 0 {
		mask = dacl | windows.PROTECTED_DACL_SECURITY_INFORMATION
	}
	// Reopen the already confined temporary file with permission to set its ACL.
	handle, _, callErr := reopenInstructionFile.Call(dest.Fd(), windows.WRITE_DAC,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, 0)
	if windows.Handle(handle) == windows.InvalidHandle {
		return callErr
	}
	defer func() { _ = windows.CloseHandle(windows.Handle(handle)) }()
	return windows.SetSecurityInfo(windows.Handle(handle), object, mask, nil, nil, acl, nil)
}
