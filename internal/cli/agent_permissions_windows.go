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
	// File.Chmod reads the existing attributes before changing them.
	const access = windows.FILE_GENERIC_WRITE | windows.FILE_READ_ATTRIBUTES | windows.READ_CONTROL | windows.WRITE_DAC
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = dir.Close() }()
	handle, err := openInstructionTemp(dir, name, access, windows.FILE_CREATE)
	if err != nil {
		return nil, fmt.Errorf("create replacement with ACL access: %w", err)
	}
	return os.NewFile(uintptr(handle), name), nil
}

func openInstructionTemp(dir *os.File, name string, access, disposition uint32) (windows.Handle, error) {
	// This open is relative to the pinned directory and cannot traverse
	// reparse points, subdirectories, or alternate data streams.
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `\/: `) {
		return windows.InvalidHandle, fmt.Errorf("invalid replacement filename %q", name)
	}
	filename, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return windows.InvalidHandle, err
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(dir.Fd()),
		ObjectName:    filename,
		Attributes:    windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var handle windows.Handle
	err = windows.NtCreateFile(&handle, access|windows.SYNCHRONIZE,
		&attrs, &windows.IO_STATUS_BLOCK{}, nil, windows.FILE_ATTRIBUTE_NORMAL,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		disposition, windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	return handle, err
}

func checkSetupDeleteAccess(root *os.Root, name string) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	handle, err := openInstructionTemp(dir, name, windows.DELETE, windows.FILE_OPEN)
	if err != nil {
		return err
	}
	return windows.CloseHandle(handle)
}

func renameNewInstructions(root *os.Root, name, target string) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	handle, err := openInstructionTemp(dir, name, windows.DELETE, windows.FILE_OPEN)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(handle) }()
	// FILE_RENAME_INFORMATION with ReplaceIfExists set to false. The
	// destination is a basename relative to the same pinned directory.
	encoded, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	encoded = encoded[:len(encoded)-1]
	var info struct {
		ReplaceIfExists uint32
		RootDirectory   windows.Handle
		FileNameLength  uint32
		FileName        [256]uint16
	}
	info.RootDirectory = windows.Handle(dir.Fd())
	if len(encoded) > len(info.FileName) {
		return windows.ERROR_FILENAME_EXCED_RANGE
	}
	info.FileNameLength = uint32(len(encoded) * 2)
	copy(info.FileName[:], encoded)
	return windows.NtSetInformationFile(handle, &windows.IO_STATUS_BLOCK{}, (*byte)(unsafe.Pointer(&info)),
		uint32(unsafe.Offsetof(info.FileName))+info.FileNameLength, windows.FileRenameInformation)
}

func copyInstructionPermissions(source, dest *os.File, mode fs.FileMode) error {
	const object = windows.SE_FILE_OBJECT
	const dacl = windows.DACL_SECURITY_INFORMATION
	const owner = windows.OWNER_SECURITY_INFORMATION
	sd, err := windows.GetSecurityInfo(windows.Handle(source.Fd()), object, dacl|owner)
	if err != nil {
		return fmt.Errorf("read source DACL: %w", err)
	}
	dst, err := windows.GetSecurityInfo(windows.Handle(dest.Fd()), object, owner)
	if err != nil {
		return fmt.Errorf("read replacement owner: %w", err)
	}
	if err := checkInstructionOwner(sd, dst); err != nil {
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
	if err := dest.Chmod(mode); err != nil {
		return err
	}
	if err := windows.SetSecurityInfo(windows.Handle(dest.Fd()), object, mask, nil, nil, acl, nil); err != nil {
		return fmt.Errorf("write replacement DACL: %w", err)
	}
	return nil
}

func checkInstructionOwner(source, dest *windows.SECURITY_DESCRIPTOR) error {
	before, _, err := source.Owner()
	if err != nil {
		return fmt.Errorf("read source owner: %w", err)
	}
	after, _, err := dest.Owner()
	if err != nil {
		return fmt.Errorf("read replacement owner: %w", err)
	}
	if before == nil || after == nil || !before.Equals(after) {
		return fmt.Errorf("replacement would change the target owner")
	}
	return nil
}
