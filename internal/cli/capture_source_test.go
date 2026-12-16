package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/agent/agenttest"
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

type fixedSnapshotAdapter struct {
	agenttest.Fake
	store      string
	appendable bool
}

func (a fixedSnapshotAdapter) SnapshotSource(agent.SessionRef) (string, bool, error) {
	return a.store, a.appendable, nil
}

func TestCaptureSnapshotByteStability(t *testing.T) {
	for _, test := range []struct {
		name, replacement string
		appendable        bool
		want              error
	}{
		{"rewritten prefix", "other", true, errCaptureSourceChanged},
		{"closed archive growth", "first second", false, errCaptureSourceChanged},
		{"unchanged active prefix", "first second", true, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			project, err := verifyCaptureDirectory(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			ref := agent.SessionRef{Project: project.path, Source: filepath.Join(project.path, "rollout.jsonl")}
			if err := os.WriteFile(ref.Source, []byte("first"), 0600); err != nil {
				t.Fatal(err)
			}
			adapter := fixedSnapshotAdapter{store: project.path, appendable: test.appendable}
			adapter.CaptureFunc = func(_ context.Context, _ agent.SessionRef, _ string, source io.Reader, _ io.Writer) error {
				if _, err := io.Copy(io.Discard, source); err != nil {
					return err
				}
				file, err := os.OpenFile(ref.Source, os.O_WRONLY, 0)
				if err != nil {
					return err
				}
				_, err = file.WriteString(test.replacement)
				return errors.Join(err, file.Close())
			}
			var raw bytes.Buffer
			err = captureSnapshot(t.Context(), adapter, ref, project, "", io.Discard, &raw, 1<<20)
			if !errors.Is(err, test.want) {
				t.Fatalf("snapshot: %v, want %v", err, test.want)
			}
			if raw.String() != "first" {
				t.Fatalf("retained prefix = %q", raw.String())
			}
		})
	}
}
