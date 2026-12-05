package cli

import (
	"encoding/binary"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func copyInstructionACL(source, dest int) error {
	attrs := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	// getattrlist prefixes the attribute buffer with its total length.
	// The ACL itself is addressed relative to its entry in that buffer.
	var buffer [8192]byte
	//nolint:staticcheck // x/sys has no handle-based getattrlist wrapper without cgo.
	_, _, errno := syscall.Syscall6(unix.SYS_FGETATTRLIST, uintptr(source), uintptr(unsafe.Pointer(&attrs)),
		uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)), 0, 0)
	if errno == unix.ENOTSUP {
		// Source and destination are on the same filesystem.
		return nil
	}
	if errno != 0 {
		return fmt.Errorf("read ACL: %w", errno)
	}
	length := binary.NativeEndian.Uint32(buffer[:4])
	if length < 12 || length > uint32(len(buffer)) {
		return fmt.Errorf("invalid access control attribute length %d", length)
	}
	// setattrlist needs an explicit kauth_filesec with KAUTH_FILESEC_NOACL
	// to clear an ACL that the replacement may have inherited.
	if binary.NativeEndian.Uint32(buffer[8:12]) == 0 {
		const filesecHeaderSize = 44
		binary.NativeEndian.PutUint32(buffer[8:12], filesecHeaderSize)
		binary.NativeEndian.PutUint32(buffer[12:16], 0x012cc16d) // KAUTH_FILESEC_MAGIC
		binary.NativeEndian.PutUint32(buffer[48:52], ^uint32(0)) // KAUTH_FILESEC_NOACL
		length = 12 + filesecHeaderSize
	}
	//nolint:staticcheck // x/sys has no handle-based setattrlist wrapper without cgo.
	_, _, errno = syscall.Syscall6(unix.SYS_FSETATTRLIST, uintptr(dest), uintptr(unsafe.Pointer(&attrs)),
		uintptr(unsafe.Pointer(&buffer[4])), uintptr(length-4), 0, 0)
	if errno != 0 {
		return fmt.Errorf("write ACL: %w", errno)
	}
	return nil
}
