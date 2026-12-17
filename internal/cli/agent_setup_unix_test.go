//go:build darwin || linux

package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestApplyInstructionsPreservesSpecialModeBits(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, genericInstructions)
	if err := os.WriteFile(path, []byte("original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mode := os.FileMode(0o750) | os.ModeSetuid | os.ModeSetgid
	if err := os.Chmod(path, mode); err != nil {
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
	if before.info.Mode() != mode {
		t.Skipf("filesystem did not retain the fixture mode: %v", before.info.Mode())
	}
	if err := applyInstructions(root, dir, before, []byte("approved update\n"), mode.Perm()); err != nil {
		t.Fatal(err)
	}
	info, err := root.Stat(genericInstructions)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode() != mode {
		t.Fatalf("mode = %v, want %v", info.Mode(), mode)
	}
}
