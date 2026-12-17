package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyInstructionsPreservesACL(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, genericInstructions)
	if err := os.WriteFile(path, []byte("original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ace := "everyone deny execute"
	if output, err := exec.Command("/bin/chmod", "+a", ace, path).CombinedOutput(); err != nil {
		t.Fatalf("set test ACL: %v: %s", err, output)
	}
	original, err := exec.Command("/bin/ls", "-le", path).CombinedOutput()
	if err != nil || !strings.Contains(string(original), "deny execute") {
		t.Fatalf("test ACL was not installed: %v: %s", err, original)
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
	if err := applyInstructions(root, dir, before, []byte("approved update\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("/bin/ls", "-le", path).CombinedOutput()
	if err != nil || !strings.Contains(string(output), "deny execute") {
		t.Fatalf("ACL was not preserved: %v: %s", err, output)
	}
}
