package cli

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestApplyInstructionsPreservesACL(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, genericInstructions)
	if err := os.WriteFile(path, []byte("original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const attr = "system.posix_acl_access"
	// Linux xattr format: version 2, followed by user, named user, owning
	// group, mask, and other entries (tag, permissions, id).
	undefined := ^uint32(0)
	named := uint32(65534)
	if uint32(os.Getuid()) == named {
		named--
	}
	acl := binary.LittleEndian.AppendUint32(nil, 2)
	for _, entry := range []struct {
		tag, perm uint16
		id        uint32
	}{
		{1, 6, undefined}, {2, 4, named}, {4, 0, undefined}, {16, 4, undefined}, {32, 0, undefined},
	} {
		acl = binary.LittleEndian.AppendUint16(acl, entry.tag)
		acl = binary.LittleEndian.AppendUint16(acl, entry.perm)
		acl = binary.LittleEndian.AppendUint32(acl, entry.id)
	}
	if err := unix.Setxattr(path, attr, acl, 0); err != nil {
		if errors.Is(err, unix.ENOTSUP) {
			t.Skip("filesystem does not support POSIX ACLs")
		}
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	before, err := readSetupFile(root, genericInstructions)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyInstructions(root, dir, before, []byte("approved update\n"), before.info.Mode().Perm()); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(acl))
	n, err := unix.Getxattr(path, attr, got)
	if err != nil || !bytes.Equal(got[:n], acl) {
		t.Fatalf("ACL was not preserved: %v: %x", err, got)
	}
}
