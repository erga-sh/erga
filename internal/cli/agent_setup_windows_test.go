package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestApplyInstructionsPreservesACL(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, genericInstructions)
	if err := os.WriteFile(path, []byte("original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("icacls", path, "/grant", "*S-1-1-0:(R)").CombinedOutput(); err != nil {
		t.Fatalf("set test ACL: %v: %s", err, output)
	}
	readACL := func() string {
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		return sd.String()
	}
	want := readACL()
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
	if got := readACL(); got != want {
		t.Fatalf("ACL = %s, want %s", got, want)
	}
}

func TestInstructionOwnerMustMatch(t *testing.T) {
	t.Parallel()
	original, err := windows.SecurityDescriptorFromString("O:SY")
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := windows.SecurityDescriptorFromString("O:BA")
	if err != nil {
		t.Fatal(err)
	}
	if err := checkInstructionOwner(original, replacement); err == nil {
		t.Fatal("accepted a replacement with a different owner")
	}
	if err := checkInstructionOwner(original, original); err != nil {
		t.Fatalf("rejected a matching owner: %v", err)
	}
}
