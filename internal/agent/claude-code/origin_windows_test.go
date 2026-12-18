package claudecode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A transcript-supplied origin that names a network location is never probed.
func TestRemoteOrigins(t *testing.T) {
	for _, path := range []string{
		`\\server\share\project`,
		`\\?\UNC\server\share\project`,
		`\\?\C:\project`,
		`\\.\C:\project`,
	} {
		if !remote(path) {
			t.Errorf("remote(%q) = false", path)
		}
		if _, ok := resolveLocal(path); ok {
			t.Errorf("resolveLocal(%q) succeeded", path)
		}
	}
	local := makeDir(t, t.TempDir())
	if remote(local) {
		t.Fatalf("remote(%q) = true", local)
	}
}

// A local link to a network share is not followed past its target.
func TestResolveLocalStopsAtRemoteLinks(t *testing.T) {
	base := makeDir(t, t.TempDir())
	for name, target := range map[string]string{"unc": `\\server\share\project`, "device": `\\?\UNC\server\share\project`} {
		path := filepath.Join(base, name)
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if got, ok := resolveLocal(filepath.Join(path, "child")); ok {
			t.Errorf("resolveLocal through %s link = %q", name, got)
		}
	}
}

// An origin on a reachable administrative share that names another existing
// directory would otherwise be skipped as another project after an SMB probe.
func TestSessionsDoesNotProbeShares(t *testing.T) {
	other := makeDir(t, t.TempDir())
	volume := filepath.VolumeName(other)
	if len(volume) != 2 {
		t.Skip("no drive letter")
	}
	share := `\\localhost\` + strings.ToUpper(volume[:1]) + `$` + other[len(volume):]
	if info, err := os.Stat(share); err != nil || !info.IsDir() {
		t.Skipf("administrative share unavailable: %v", err)
	}
	project := makeDir(t, t.TempDir())
	if otherDirectory(share, project) {
		t.Fatal("classified a share origin as another directory")
	}
}
