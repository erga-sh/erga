package cli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCaptureRootRejectsDirectoryReplacement(t *testing.T) {
	for _, replacement := range []string{"directory", "symlink"} {
		t.Run(replacement, func(t *testing.T) {
			parent := t.TempDir()
			path := filepath.Join(parent, "verified")
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(parent, "outside")
			if err := os.Mkdir(outside, 0700); err != nil {
				t.Fatal(err)
			}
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
			if replacement == "directory" {
				if err := os.Rename(outside, path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Symlink(outside, path); err != nil {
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
		})
	}
}
