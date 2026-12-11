package code

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPathStateHonorsGlobalIgnore(t *testing.T) {
	root := initCode(t)
	config := t.TempDir()
	if err := os.Mkdir(filepath.Join(config, "git"), 0o700); err != nil {
		t.Fatal(err)
	}
	makeFile(t, filepath.Join(config, "git", "ignore"), "AGENTS.md\n")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	got, err := PathState(context.Background(), root, "AGENTS.md")
	if err != nil || got != "ignored" {
		t.Fatalf("state = %q, error = %v", got, err)
	}
}

func TestPathStateUsesActualFilenameCase(t *testing.T) {
	root := initCode(t)
	makeFile(t, filepath.Join(root, "agents.md"), "tracked\n")
	git(t, root, "add", "--", "agents.md")
	want := "tracked"
	if _, err := os.Lstat(filepath.Join(root, "AGENTS.md")); os.IsNotExist(err) {
		// Distinct names on a case-sensitive filesystem can still be hard links.
		if err := os.Link(filepath.Join(root, "agents.md"), filepath.Join(root, "AGENTS.md")); err != nil {
			makeFile(t, filepath.Join(root, "AGENTS.md"), "untracked\n")
		}
		want = "untracked"
	} else if err != nil {
		t.Fatal(err)
	}
	got, err := PathState(context.Background(), root, "AGENTS.md")
	if err != nil || got != want {
		t.Fatalf("state = %q, want %q, error = %v", got, want, err)
	}
}

func TestPathStateDoesNotRunFSMonitor(t *testing.T) {
	root := initCode(t)
	makeFile(t, filepath.Join(root, "AGENTS.md"), "tracked\n")
	git(t, root, "add", "--", "AGENTS.md")
	hook := filepath.Join(root, ".git", "setup-monitor")
	makeFile(t, hook, "#!/bin/sh\necho ran > setup-monitor-ran\nprintf 'token\\\\0'\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, root, "config", "core.fsmonitor", "./.git/setup-monitor")
	git(t, root, "update-index", "--fsmonitor")
	// Prove the fixture can run the hook before testing the safe query.
	git(t, root, "ls-files", "--", "AGENTS.md")
	marker := filepath.Join(root, "setup-monitor-ran")
	if err := os.Remove(marker); err != nil {
		t.Fatalf("Git did not run fixture monitor: %v", err)
	}
	got, err := PathState(context.Background(), root, "AGENTS.md")
	if err != nil || got != "tracked" {
		t.Fatalf("state = %q, error = %v", got, err)
	}
	if _, err := os.Lstat(marker); !os.IsNotExist(err) {
		t.Fatalf("setup ran the monitor or could not check it: %v", err)
	}
}
