package gitstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/erga-sh/erga/internal/lock"
	"github.com/erga-sh/erga/internal/storage"
	"github.com/go-git/go-git/v5/plumbing"
)

const commitRefTempPrefix = ".commit-ref-"

// CommitRefUpdate identifies the ref and tips of a commit publication.
// An empty Old tip means the branch does not exist yet.
type CommitRefUpdate struct {
	Ref           storage.RefName
	Old, Intended storage.ID
}

// ValidateCommitRef accepts branches and a detached HEAD.
func ValidateCommitRef(ref storage.RefName) error {
	if ref == "HEAD" {
		return nil
	}
	if !strings.HasPrefix(string(ref), storage.BranchPrefix) {
		return errors.New("commit ref must be a branch or HEAD")
	}
	return validateRefName(ref)
}

// CommitRefTip reads the exact ref, without following symbolic refs or peeling
// tags. The receipt must distinguish an absent branch from other ref changes.
func (r *Repo) CommitRefTip(ctx context.Context, ref storage.RefName) (storage.ID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := ValidateCommitRef(ref); err != nil {
		return "", err
	}
	got, err := r.fs.Reference(plumbing.ReferenceName(ref))
	if errors.Is(err, plumbing.ErrReferenceNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s: %w", ref, err)
	}
	if got.Type() != plumbing.HashReference {
		return "", fmt.Errorf("%s is symbolic to %q", ref, got.Target())
	}
	return storage.ID(got.Hash().String()), nil
}

// replaceCommitRef uses an atomic replacement so interruption leaves a whole
// old or new ref for recovery. The caller already holds the repository lock.
// The loose ref replacement does not write a reflog, so it leaves no reflog
// evidence for receipt recovery.
func (r *Repo) replaceCommitRef(ctx context.Context, update CommitRefUpdate) (bool, error) {
	current, err := r.CommitRefTip(ctx, update.Ref)
	if err != nil {
		return false, err
	}
	if current != update.Old {
		return false, fmt.Errorf("%w: %s changed from %q to %q", storage.ErrRefChanged, update.Ref, update.Old, current)
	}
	path := filepath.Join(r.StorePath(), filepath.FromSlash(string(update.Ref)))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return false, err
	}
	if err := r.sweepCommitRefTemps(); err != nil {
		return false, fmt.Errorf("clean up abandoned commit ref files: %w", err)
	}
	f, err := os.CreateTemp(r.StorePath(), commitRefTempPrefix+"*")
	if err != nil {
		return false, err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = fmt.Fprintln(f, update.Intended)
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := lock.Retry(func() error { return lock.ReplaceFile(f.Name(), path) }); err != nil {
		return false, err
	}
	return true, r.SyncCommitRef(update.Ref)
}

// sweepCommitRefTemps runs under the publication lock before creating a new
// temp file. Every matching file from an earlier writer is abandoned.
func (r *Repo) sweepCommitRefTemps() error {
	root := r.StorePath()
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), commitRefTempPrefix) {
			continue
		}
		path := filepath.Join(root, entry.Name())
		if err := lock.Retry(func() error { return os.Remove(path) }); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// SyncCommitRef persists the loose ref's directory entry and any newly created
// ancestors. Call it before dropping a receipt for a published commit.
func (r *Repo) SyncCommitRef(ref storage.RefName) error {
	root := r.StorePath()
	for dir := filepath.Dir(filepath.Join(root, filepath.FromSlash(string(ref)))); ; dir = filepath.Dir(dir) {
		if err := lock.SyncDir(dir); err != nil {
			return err
		}
		if dir == root {
			return nil
		}
	}
}
