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

	if same, err := sameCaptureWorkTree(t.Context(), root, root); !same || err != nil {
		t.Fatalf("identical physical directories without Git: same=%v, err=%v", same, err)
	}
	child := filepath.Join(root, "child")
	if err := os.Mkdir(child, 0700); err != nil {
		t.Fatal(err)
	}
	if same, err := sameCaptureWorkTree(t.Context(), root, child); same || err == nil {
		t.Fatalf("distinct directories with a Git marker but without Git: same=%v, err=%v", same, err)
	}
}
