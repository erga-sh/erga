package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSameCaptureWorkTreeWithIdenticalPhysicalDirectories(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())

	if !sameCaptureWorkTree(t.Context(), root, root) {
		t.Fatal("an identical physical directory should establish worktree identity without Git")
	}
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if sameCaptureWorkTree(t.Context(), root, child) {
		t.Fatal("without Git, distinct directories with a Git marker cannot establish worktree identity")
	}
}
