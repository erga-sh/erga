//go:build unix

package tests

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCodexSetupPreparesHookBeforePublishing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can create files in a read-only directory")
	}
	f := newCommitFixture(t)
	installCodexProbe(t, &f.opts)
	hook := filepath.Join(f.opts.dir, codexHookFile)
	dir := filepath.Dir(hook)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, hook, "{}\n")
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0700); err != nil {
			t.Error(err)
		}
	})
	before, err := filepath.Glob(filepath.Join(f.opts.dir, ".*"))
	if err != nil {
		t.Fatal(err)
	}
	r := ergaWith(t, f.opts, "agent", "setup", "codex", "--yes")
	r.wantCode(t, 1)
	r.wantStderr(t, codexHookFile)
	if _, err := os.Stat(filepath.Join(f.opts.dir, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("setup published instructions before preparing the hook: %v", err)
	}
	if readFixture(t, hook) != "{}\n" {
		t.Fatal("setup changed the original hook file")
	}
	after, err := filepath.Glob(filepath.Join(f.opts.dir, ".*"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("setup left temporary files: %v", after)
	}
}
