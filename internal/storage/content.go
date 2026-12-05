package storage

import "errors"

// ErrInvalidPath reports an invalid repository or work-tree path: an empty
// path, a NUL byte, a leading "/", empty, ".", or ".." components, a name
// the local work tree cannot represent, or a symbolic link traversal or
// escape.
var ErrInvalidPath = errors.New("invalid path")

// StateKind selects where a State's files come from.
type StateKind int

// State kinds.
const (
	// CommitState is the tree of a commit.
	CommitState StateKind = iota
	// IndexState is the work tree's index.
	IndexState
	// WorkTreeState is the work tree's files. ReadFile reads any of them;
	// Diff compares only the paths the index tracks and leaves untracked
	// files out, as git diff does.
	WorkTreeState
)

func (k StateKind) String() string {
	switch k {
	case CommitState:
		return "commit"
	case IndexState:
		return "index"
	case WorkTreeState:
		return "work tree"
	}
	return "unknown"
}

// State names a set of files that can be read and compared: a commit, the
// index, or the work tree.
type State struct {
	Kind StateKind
	// Commit is the commit of a CommitState. Empty means a state with no
	// files, such as that of a branch with no commits yet.
	Commit ID
}

// FileMode is the kind and permission of a file, with the values Git uses.
type FileMode uint32

// File modes.
const (
	ModeRegular    FileMode = 0o100644
	ModeExecutable FileMode = 0o100755
	// ModeSymlink is a symbolic link. Its content is the link target.
	ModeSymlink FileMode = 0o120000
)

// FileEntry is one version of a file.
type FileEntry struct {
	Mode FileMode
	// ID identifies the content: it is the id the content has, or would
	// have, as an object in the store. Equal contents have equal ids.
	ID ID
}

// FileChange describes how one file differs between two states.
type FileChange struct {
	// Path is relative to the work tree root and uses "/" as separator.
	// For a rename, it is the destination.
	Path string
	// Change is Added, Modified, Deleted, or Renamed. A file whose mode or kind
	// changed, such as a regular file that became a symbolic link, is
	// Modified.
	Change Change
	// Old is the version in the first state. It is zero when Change is
	// Added.
	Old FileEntry
	// New is the version in the second state. It is zero when Change is
	// Deleted.
	New FileEntry
	// OldPath and Similarity are set for renames. Similarity is a percentage.
	OldPath    string
	Similarity int
}

// SourcePath is the path in the first state.
func (c FileChange) SourcePath() string {
	if c.Change == Renamed {
		return c.OldPath
	}
	return c.Path
}
