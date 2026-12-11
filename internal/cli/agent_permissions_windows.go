package cli

import (
	"fmt"
	"io/fs"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func createInstructionTemp(root *os.Root, name string, mode fs.FileMode, replacing bool) (*os.File, error) {
	if !replacing {
		return root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	}
	// The relative NT open must receive one literal filename, never a path
	// or an alternate data stream.
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `\/: `) {
		return nil, fmt.Errorf("invalid replacement filename %q", name)
	}
	dir, err := root.Open(".")
	if err != nil {
		return nil, fmt.Errorf("open replacement directory: %w", err)
	}
	defer func() { _ = dir.Close() }()
	filename, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(dir.Fd()),
		ObjectName:    filename,
		Attributes:    windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var handle windows.Handle
	// File.Chmod reads the existing attributes before changing them.
	const access = windows.FILE_GENERIC_WRITE | windows.FILE_READ_ATTRIBUTES | windows.READ_CONTROL | windows.WRITE_DAC
	err = windows.NtCreateFile(&handle, access,
		&attrs, &windows.IO_STATUS_BLOCK{}, nil, windows.FILE_ATTRIBUTE_NORMAL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		windows.FILE_CREATE, windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return nil, fmt.Errorf("create replacement with ACL access: %w", err)
	}
	return os.NewFile(uintptr(handle), name), nil
}

func copyInstructionPermissions(source, dest *os.File, mode fs.FileMode) error {
	const object = windows.SE_FILE_OBJECT
	const dacl = windows.DACL_SECURITY_INFORMATION
	sd, err := windows.GetSecurityInfo(windows.Handle(source.Fd()), object, dacl)
	if err != nil {
		return fmt.Errorf("read source DACL: %w", err)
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
	if err := dest.Chmod(mode); err != nil {
		return err
	}
	if err := windows.SetSecurityInfo(windows.Handle(dest.Fd()), object, mask, nil, nil, acl, nil); err != nil {
		return fmt.Errorf("write replacement DACL: %w", err)
	}
	return nil
}
