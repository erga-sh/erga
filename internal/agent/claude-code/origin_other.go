//go:build !windows

package claudecode

// remote reports whether a path names a network location by its form alone.
// Unix paths have no such form; network mounts are part of the local tree.
func remote(string) bool { return false }
