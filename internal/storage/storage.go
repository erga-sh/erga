// Package storage defines erga's history store in erga's own terms: commits
// with erga metadata, refs, and work trees with their HEAD and index.
//
// Implementations live in subpackages. See docs/adr/0003-storage-architecture.md.
// Nothing in this package depends on a particular storage format.
package storage

import (
	"context"
	"errors"
	"time"

	"github.com/erga-sh/erga/internal/lock"
)

// Errors that callers are expected to handle. Implementations wrap them with
// context, so compare with errors.Is.
var (
	// ErrRepositoryNotFound reports that no erga repository was found.
	ErrRepositoryNotFound = errors.New("no erga repository found")
	// ErrNotFound reports a missing ref, object, or file.
	ErrNotFound = errors.New("not found")
	// ErrNotCommit reports an object that does not peel to a commit.
	ErrNotCommit = errors.New("not a commit")
	// ErrRefChanged reports that a ref did not have the expected value, so a
	// compare-and-swap update was not applied.
	ErrRefChanged = errors.New("ref changed concurrently")
	// ErrRefNameConflict reports a ref name that cannot coexist with an
	// existing ref, such as refs/heads/topic/sub next to refs/heads/topic.
	ErrRefNameConflict = errors.New("ref name conflicts with an existing ref")
	// ErrLocked reports that another process holds the repository lock.
	ErrLocked = lock.ErrLocked
	// ErrLockNotHeld reports a write given the context of a Locked section
	// whose lock it cannot use: the section has ended, or it holds the lock
	// of another repository.
	ErrLockNotHeld = errors.New("repository lock is not held")
	// ErrEmptyCommit reports a commit that would not change anything.
	ErrEmptyCommit = errors.New("nothing to commit")
	// ErrInvalidMetadata reports commit metadata that cannot be encoded or
	// decoded.
	ErrInvalidMetadata = errors.New("invalid commit metadata")
)

// ID identifies an immutable object, such as a commit or a tree. It is
// lowercase hexadecimal. The zero value means "no object".
type ID string

// RefName is a full ref name, such as "refs/heads/main" or "refs/tags/v1".
type RefName string

// Ref name prefixes.
const (
	BranchPrefix = "refs/heads/"
	TagPrefix    = "refs/tags/"
)

// Branch returns the ref name of the branch with the given short name.
func Branch(name string) RefName { return RefName(BranchPrefix + name) }

// Tag returns the ref name of the tag with the given short name.
func Tag(name string) RefName { return RefName(TagPrefix + name) }

// Ref is a named pointer to a commit.
type Ref struct {
	Name RefName
	// Target is the commit, after following annotated tags.
	Target ID
}

// Signature identifies a person and a point in time.
type Signature struct {
	Name  string
	Email string
	When  time.Time
}

// Commit is a recorded snapshot of a work tree.
type Commit struct {
	ID        ID
	Tree      ID
	Parents   []ID
	Author    Signature
	Committer Signature
	// Message is the commit message without the metadata block.
	Message string
	// Metadata is nil for commits that carry no erga metadata, such as
	// commits written by other tools.
	Metadata *Metadata
}

// Head is the state of a work tree's HEAD.
type Head struct {
	// Branch is the checked-out branch, or empty when HEAD is detached.
	Branch RefName
	// Commit is the commit HEAD resolves to, or empty when the branch has no
	// commits yet.
	Commit ID
}

// Detached reports whether HEAD points directly at a commit.
func (h Head) Detached() bool { return h.Branch == "" }

// Change describes how a path differs between two states.
type Change int

// Changes, in the sense of git status.
const (
	Unmodified Change = iota
	Added
	Modified
	Deleted
	Untracked
	TypeChanged
	Renamed
)

func (c Change) String() string {
	switch c {
	case Unmodified:
		return "unmodified"
	case Added:
		return "added"
	case Modified:
		return "modified"
	case Deleted:
		return "deleted"
	case Untracked:
		return "untracked"
	case TypeChanged:
		return "type_changed"
	case Renamed:
		return "renamed"
	}
	return "unknown"
}

// FileStatus is the status of one path in a work tree.
type FileStatus struct {
	// Path is relative to the work tree root and uses "/" as separator.
	Path string
	// OldPath is the source of a staged rename.
	OldPath string
	// UntrackedDir is the collapsed directory shown in short status, if any.
	UntrackedDir string
	// Staged compares HEAD with the index.
	Staged Change
	// Unstaged compares the index with the work tree.
	Unstaged Change
}

// CommitRequest describes a commit to create from a work tree's index.
type CommitRequest struct {
	Message   string
	Author    Signature
	Committer Signature
	Metadata  *Metadata
	// AllowEmpty permits a commit whose tree equals its parent's.
	AllowEmpty bool
}

// Store is the history database of one erga repository.
type Store interface {
	// Commit reads a commit.
	Commit(ctx context.Context, id ID) (Commit, error)
	// History reads up to limit commits reachable from start in committer
	// date order. A negative limit reads all reachable commits.
	History(ctx context.Context, start ID, limit int) ([]Commit, error)
	// Resolve returns the commit a ref points to. If the ref points to an
	// object that does not peel to a commit, it returns an error wrapping ErrNotCommit.
	Resolve(ctx context.Context, name RefName) (ID, error)
	// Refs lists refs whose names start with prefix, sorted by name.
	Refs(ctx context.Context, prefix string) ([]Ref, error)
	// UpdateRef points name at target if it currently points at old. An
	// empty old means the ref must not exist yet.
	UpdateRef(ctx context.Context, name RefName, target, old ID) error
	// DeleteRef deletes name if it currently points at old.
	DeleteRef(ctx context.Context, name RefName, old ID) error
	// Locked runs fn while holding the repository lock, so that a caller
	// can read, validate, and write as one step that no other writer can
	// interleave with. If another process holds the lock, Locked does not
	// wait: it fails with an error wrapping ErrLocked.
	//
	// fn receives a context that carries the held lock. Every write of this
	// repository, through any handle and including work tree writes, that
	// is given this context or one derived from it uses the held lock
	// instead of taking it again, and such writes run one at a time. A
	// Locked call given it runs its function directly. Writes given another
	// context take the lock themselves, as they do outside a section.
	//
	// The lock is released when fn returns or panics, and the release error,
	// if any, is joined to fn's. If a nested Locked call that started before
	// then is still running, for example in another goroutine, the release
	// waits until its function returns too. After that, and in any other repository, a
	// write given the context fails with an error wrapping ErrLockNotHeld
	// and writes nothing.
	//
	// a nested Locked function that waits for the outer Locked call to
	// return will deadlock because the outer call waits for it to finish.
	Locked(ctx context.Context, fn func(ctx context.Context) error) error
	// ObjectsWithPrefix returns each object whose id begins with prefix once.
	// prefix is hexadecimal, either case, and must not be empty. The result
	// is sorted by id. An annotated tag's Commit is the commit it peels to,
	// when it peels to one.
	ObjectsWithPrefix(ctx context.Context, prefix string) ([]Object, error)
}

// WorkTree is the editable state of one checked-out branch: files, HEAD,
// and index. HEAD and the index belong to the work tree, not to the store.
type WorkTree interface {
	// Path returns the work tree root directory.
	Path() string
	// Head reports the work tree's HEAD.
	Head(ctx context.Context) (Head, error)
	// AttachHead points HEAD at a branch, which may not exist yet. Files and
	// index are not changed.
	AttachHead(ctx context.Context, branch RefName) error
	// DetachHead points HEAD directly at a commit. Files and index are not
	// changed.
	DetachHead(ctx context.Context, id ID) error
	// Stage copies the given paths from the work tree into the index,
	// including deletions.
	Stage(ctx context.Context, paths ...string) error
	// StageAll stages every change in the work tree, including deletions.
	StageAll(ctx context.Context) error
	// StageTracked stages modifications and deletions of files in the index.
	StageTracked(ctx context.Context) error
	// Status lists paths that differ between HEAD, index, and work tree,
	// sorted by path.
	Status(ctx context.Context) ([]FileStatus, error)
	// Commit records the index as a new commit on HEAD and advances the
	// checked-out branch, or HEAD itself when detached.
	Commit(ctx context.Context, req CommitRequest) (Commit, error)
	// ReadFile returns the content of the file at path in state. Repository
	// paths use "/" as the only separator ("\" is an ordinary character in a
	// filename and is never rewritten to "/"); an empty path, a NUL byte, a
	// leading "/", or an empty, ".", or ".." component fails with an error
	// wrapping ErrInvalidPath in every state. A missing file or a directory
	// fails with an error wrapping ErrNotFound.
	//
	// Host filesystem restrictions (such as Windows drives, UNC paths, "\",
	// ":", and reserved device names) apply only to work tree access. On
	// Unix the repository path is the work tree path, including a name that
	// is not valid UTF-8. Literal Git names such as "C:\x", "\notes",
	// "..\secret", or "a:b.md" remain readable from a commit or the index on
	// every system, including Windows.
	//
	// Symbolic links are never followed, so no read can reach a file
	// outside the work tree. The content of a symbolic link is its target,
	// as Git records it. In the work tree, a path that leads through a
	// symbolic link is invalid, and so is a symbolic link that leads
	// outside the work tree: its target is absolute, climbs out with "..",
	// or resolves through other links to a place outside. In a commit or
	// the index, such a link is only text and can be read.
	ReadFile(ctx context.Context, state State, path string) ([]byte, error)
	// Diff lists the files that differ between two states, sorted by path.
	// In the work tree, only the paths the index tracks are compared: a
	// tracked path that is missing, cannot exist in the local work tree, is
	// a directory, or leads through a symbolic link counts as deleted, and
	// untracked files are left out. A tracked symbolic link that leads outside
	// the work tree cannot be read, so the comparison fails with an error
	// wrapping ErrInvalidPath. Renames are reported as a deletion and an
	// addition.
	Diff(ctx context.Context, from, to State) ([]FileChange, error)
}
