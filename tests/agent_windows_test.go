package tests

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestAgentSetupApprovedUpdatePreservesDACL(t *testing.T) {
	t.Parallel()
	opts := agentProject(t)
	path := filepath.Join(opts.dir, "AGENTS.md")
	const original = "local instructions\n"
	writeFixture(t, path, original)
	if output, err := exec.Command("icacls", path, "/grant", "*S-1-1-0:(R)").CombinedOutput(); err != nil {
		t.Fatalf("set test DACL: %v: %s", err, output)
	}
	dacl := func() string {
		t.Helper()
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		return sd.String()
	}
	before := dacl()
	result := setupAgent(t, opts, "--yes")
	result.wantCode(t, 0)
	result.wantStderr(t, "update")
	got := readFixture(t, path)
	if !strings.HasPrefix(got, original) || !strings.HasSuffix(got, specifiedProtocol(t)) {
		t.Fatalf("approved update wrote %q", got)
	}
	if after := dacl(); before != after {
		t.Fatalf("DACL = %s, want %s", after, before)
	}
}

func TestCodexSetupChecksDeleteSharingBeforeRemoval(t *testing.T) {
	opts := agentProject(t)
	installCodexProbe(t, &opts)
	ergaWith(t, opts, "agent", "setup", "codex", "--yes").wantCode(t, 0)
	hooks := filepath.Join(opts.dir, codexHookFile)
	instructions := filepath.Join(opts.dir, "AGENTS.md")
	beforeHooks, beforeInstructions := readFixture(t, hooks), readFixture(t, instructions)

	path, err := windows.UTF16PtrFromString(hooks)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if err := windows.CloseHandle(handle); err != nil {
				t.Error(err)
			}
		}()
		r := ergaWith(t, opts, "agent", "setup", "codex", "--remove", "--yes")
		r.wantCode(t, 1)
		r.wantStderr(t, codexHookFile)
		if got := readFixture(t, instructions); got != beforeInstructions {
			t.Fatal("removal changed the protocol while the hook file could not be deleted")
		}
		if got := readFixture(t, hooks); got != beforeHooks {
			t.Fatal("removal changed the open hook file")
		}
	}()
	ergaWith(t, opts, "agent", "setup", "codex", "--remove", "--yes").wantCode(t, 0)
}
