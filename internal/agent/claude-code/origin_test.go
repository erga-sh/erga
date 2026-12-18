package claudecode

import (
	"os"
	"path/filepath"
	"testing"
)

// resolveLocal agrees with the platform's symlink resolution on local paths,
// including relative, absolute, chained and parent-relative links.
func TestResolveLocalFollowsLocalLinks(t *testing.T) {
	base := makeDir(t, t.TempDir())
	project := makeDir(t, filepath.Join(base, "a", "project"))
	makeDir(t, filepath.Join(base, "b"))
	link := func(target, name string) string {
		t.Helper()
		path := filepath.Join(base, name)
		if err := os.Symlink(target, path); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		return path
	}
	absolute := link(project, "absolute")
	relative := link(filepath.Join("a", "project"), "relative")
	chained := link("relative", "chained")
	parent := link(filepath.Join("b", "..", "absolute"), "parent")
	up := link(filepath.Join("a", "project", ".."), "up")
	link(filepath.Join(base, "loop2"), "loop1")
	link(filepath.Join(base, "loop1"), "loop2")
	// Join would clean away the parent step before the link is resolved.
	sep := string(filepath.Separator)
	for _, path := range []string{project, absolute, relative, chained, parent, up, filepath.Join(up, "project"), chained + sep + ".." + sep + "project"} {
		want, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := resolveLocal(path); !ok || got != want {
			t.Errorf("resolveLocal(%q) = %q, %v; want %q", path, got, ok, want)
		}
	}
	for _, path := range []string{filepath.Join(base, "missing"), filepath.Join(base, "loop1"), filepath.Join(absolute, "missing")} {
		if got, ok := resolveLocal(path); ok {
			t.Errorf("resolveLocal(%q) = %q, want failure", path, got)
		}
	}
}
