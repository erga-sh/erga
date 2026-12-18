package cli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func applyInstructions(root *os.Root, project string, before instructionSnapshot, after []byte, mode fs.FileMode) error {
	temp, err := prepareSetupFile(root, before, after, mode)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(temp) }()
	return publishSetupFile(root, project, temp, before, after, mode)
}

func TestApplyInstructionsDetectsChangedProposal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, genericInstructions)
	if err := os.WriteFile(path, []byte("original\n"), 0o600); err != nil {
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
	if err := os.WriteFile(path, []byte("edited after proposal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, after := range [][]byte{[]byte("approved update\n"), nil} {
		if err := applyInstructions(root, dir, before, after, 0o600); err == nil || !strings.Contains(err.Error(), "changed") {
			t.Fatalf("applying stale proposal returned %v", err)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "edited after proposal\n" {
		t.Fatalf("stale proposal changed the target to %q (%v)", got, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected project contents: %v (%v)", entries, err)
	}
}

func TestAgentSetupTerminalAnswers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		answer  string
		approve bool
	}{
		{answer: "Y\n", approve: true},
		{answer: "YeS\n", approve: true},
		{answer: "n\n"},
		{answer: ""},
		{answer: "yes"},
		{answer: "yes please\n"},
	} {
		t.Run(tc.answer, func(t *testing.T) {
			file, err := os.CreateTemp(t.TempDir(), "stdin")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = file.Close() }()
			if _, err := file.WriteString(tc.answer); err != nil {
				t.Fatal(err)
			}
			if _, err := file.Seek(0, 0); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			err = approveSetup(invocation{stdin: file, stderr: &stderr})
			if (err == nil) != tc.approve || !strings.Contains(stderr.String(), "[y/N]") {
				t.Fatalf("answer %q returned %v, prompt %q", tc.answer, err, stderr.String())
			}
		})
	}
}

func TestPublishNewInstructionsDoesNotReplace(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	const temp = ".erga-setup-test"
	if err := root.WriteFile(temp, []byte("proposed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile(genericInstructions, []byte("concurrent edit"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishNewSetupFile(root, temp, genericInstructions, []byte("proposed"), 0o600); err == nil {
		t.Fatal("publication overwrote a newly created target")
	}
	if got, err := root.ReadFile(genericInstructions); err != nil || string(got) != "concurrent edit" {
		t.Fatalf("target = %q, error = %v", got, err)
	}
	if err := root.Remove(genericInstructions); err != nil {
		t.Fatal(err)
	}
	if err := publishNewSetupFile(root, temp, genericInstructions, []byte("proposed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := root.ReadFile(genericInstructions); err != nil || string(got) != "proposed" {
		t.Fatalf("target = %q, error = %v", got, err)
	}
}

func unsupportedPublishStep(*os.Root, string, string) error { return errors.ErrUnsupported }

func TestPublishNewInstructionsFallbacks(t *testing.T) {
	t.Parallel()
	// Bytes without a final line ending and with CRLF show the fallbacks do
	// not normalize content.
	proposed := []byte("first\r\nsecond")
	for _, tc := range []struct {
		name string
		link func(*os.Root, string, string) error
	}{
		{name: "link", link: (*os.Root).Link},
		{name: "exclusive create after ErrUnsupported", link: unsupportedPublishStep},
		{name: "exclusive create after ENOTSUP", link: func(*os.Root, string, string) error { return syscall.ENOTSUP }},
		{name: "exclusive create after ENOSYS", link: func(*os.Root, string, string) error { return syscall.ENOSYS }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root, err := os.OpenRoot(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = root.Close() }()
			const temp = ".erga-setup-test"
			if err := root.WriteFile(temp, proposed, 0o600); err != nil {
				t.Fatal(err)
			}
			var renamed, linked int
			publisher := newFilePublisher{
				rename: func(r *os.Root, name, target string) error {
					renamed++
					return unsupportedPublishStep(r, name, target)
				},
				link: func(r *os.Root, name, target string) error {
					linked++
					return tc.link(r, name, target)
				},
				write: (*os.File).Write,
			}
			if err := root.WriteFile(genericInstructions, []byte("concurrent edit"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := publisher.publish(root, temp, genericInstructions, proposed, 0o600); err == nil {
				t.Fatal("publication overwrote a concurrently created target")
			}
			if got, err := root.ReadFile(genericInstructions); err != nil || string(got) != "concurrent edit" {
				t.Fatalf("target = %q, error = %v", got, err)
			}
			if err := root.Remove(genericInstructions); err != nil {
				t.Fatal(err)
			}
			if err := publisher.publish(root, temp, genericInstructions, proposed, 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := root.ReadFile(genericInstructions); err != nil || !bytes.Equal(got, proposed) {
				t.Fatalf("target = %q, error = %v", got, err)
			}
			if renamed != 2 || linked != 2 {
				t.Fatalf("rename called %d times, link %d times, want 2 each", renamed, linked)
			}
		})
	}
}

func TestPublishNewInstructionsStopsOnOtherErrors(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	called := false
	fail := func(*os.Root, string, string) error { return fs.ErrPermission }
	next := func(*os.Root, string, string) error { called = true; return nil }
	for _, publisher := range []newFilePublisher{
		{rename: fail, link: next, write: (*os.File).Write},
		{rename: unsupportedPublishStep, link: fail, write: (*os.File).Write},
	} {
		if err := publisher.publish(root, ".erga-setup-test", genericInstructions, []byte("proposed"), 0o600); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("publish returned %v, want the step's error", err)
		}
	}
	if called {
		t.Fatal("publication fell back after an error other than unsupported")
	}
	if _, err := root.Lstat(genericInstructions); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("target exists after failed publication: %v", err)
	}
}

func TestExclusiveCreateRemovesItsFileAfterWriteFailure(t *testing.T) {
	t.Parallel()
	writeErr := errors.New("disk full")
	partial := func(file *os.File, data []byte) (int, error) {
		n, err := file.Write(data[:len(data)/2])
		return n, errors.Join(writeErr, err)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	publisher := newFilePublisher{rename: unsupportedPublishStep, link: unsupportedPublishStep, write: partial}
	if err := publisher.publish(root, ".erga-setup-test", genericInstructions, []byte("proposed"), 0o600); !errors.Is(err, writeErr) {
		t.Fatalf("publish returned %v, want the write error", err)
	}
	if _, err := root.Lstat(genericInstructions); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("partly written target was not removed: %v", err)
	}
}

func TestExclusiveCreateKeepsReplacedFileAfterWriteFailure(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not let the test replace a file that is still open")
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	writeErr := errors.New("disk full")
	replace := func(*os.File, []byte) (int, error) {
		// Another process replaces the target before the write fails.
		if err := root.Remove(genericInstructions); err != nil {
			return 0, err
		}
		if err := root.WriteFile(genericInstructions, []byte("concurrent edit"), 0o600); err != nil {
			return 0, err
		}
		return 0, writeErr
	}
	publisher := newFilePublisher{rename: unsupportedPublishStep, link: unsupportedPublishStep, write: replace}
	if err := publisher.publish(root, ".erga-setup-test", genericInstructions, []byte("proposed"), 0o600); !errors.Is(err, writeErr) {
		t.Fatalf("publish returned %v, want the write error", err)
	}
	if got, err := root.ReadFile(genericInstructions); err != nil || string(got) != "concurrent edit" {
		t.Fatalf("target = %q, error = %v", got, err)
	}
}
