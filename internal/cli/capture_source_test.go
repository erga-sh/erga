package cli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCaptureRootRejectsDirectoryReplacement(t *testing.T) {
	parent := t.TempDir()
	path := filepath.Join(parent, "verified")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "transcript.jsonl"), []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	verified, err := verifyCaptureDirectory(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	root, err := verified.open()
	if root != nil {
		_ = root.Close()
	}
	if !errors.Is(err, errCaptureSourceChanged) {
		t.Fatalf("opening the replaced root returned %v, want source changed", err)
	}
}
