package cli

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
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
