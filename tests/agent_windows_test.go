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
