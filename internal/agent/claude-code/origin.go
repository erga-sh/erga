package claudecode

import (
	"os"
	"path/filepath"
	"strings"
)

// maxLinks bounds the links followed while resolving one origin.
const maxLinks = 255

// resolveLocal resolves the symlinks in an absolute transcript-supplied path
// one component at a time. It checks the path and every absolute link target
// for a remote form before touching the filesystem, so it never starts a
// network connection. ok is false for a remote, missing, or unresolvable path.
func resolveLocal(path string) (resolved string, ok bool) {
	if !filepath.IsAbs(path) || remote(path) {
		return "", false
	}
	root := func(p string) string { return filepath.VolumeName(p) + string(filepath.Separator) }
	split := func(p string) []string {
		return strings.FieldsFunc(p[len(filepath.VolumeName(p)):], func(r rune) bool { return r < 0x80 && os.IsPathSeparator(byte(r)) })
	}
	resolved, pending := root(path), split(path)
	for links := 0; len(pending) > 0; {
		part := pending[0]
		pending = pending[1:]
		switch part {
		case ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		next := filepath.Join(resolved, part)
		info, err := os.Lstat(next)
		if err != nil {
			return "", false
		}
		if info.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
			resolved = next
			continue
		}
		if links++; links > maxLinks {
			return "", false
		}
		target, err := os.Readlink(next)
		if err != nil || target == "" {
			return "", false
		}
		switch {
		case filepath.IsAbs(target):
			if remote(target) {
				return "", false
			}
			resolved = root(target)
		case filepath.VolumeName(target) != "":
			// A drive-relative target depends on per-drive state.
			return "", false
		case os.IsPathSeparator(target[0]):
			resolved = root(resolved)
		}
		pending = append(split(target), pending...)
	}
	return resolved, true
}

// otherDirectory reports whether origin is an existing directory that is not
// the project root. It follows local symlinks and compares filesystem
// identity, so an alias or a case variant of the root is not another
// directory. A remote origin is never probed and is not another directory.
func otherDirectory(origin, project string) bool {
	resolved, ok := resolveLocal(origin)
	if !ok {
		return false
	}
	a, err := os.Lstat(resolved)
	if err != nil || !a.IsDir() {
		return false
	}
	b, err := os.Stat(project)
	return err == nil && !os.SameFile(a, b)
}
