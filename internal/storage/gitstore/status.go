package gitstore

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/erga-sh/erga/internal/storage"
)

// Status implements storage.WorkTree.
func (w *WorkTree) Status(ctx context.Context) ([]storage.FileStatus, error) {
	head, err := w.Head(ctx)
	if err != nil {
		return nil, err
	}
	tree, err := w.repo.commitTree(head.Commit)
	if err != nil {
		return nil, err
	}
	base := make(map[string]storage.FileEntry)
	if tree != nil {
		if err := w.repo.addTreeFiles(base, tree, "", 0); err != nil {
			return nil, err
		}
	}
	staged, err := w.stateFiles(ctx, storage.State{Kind: storage.IndexState}, w.git.Storer.Index)
	if err != nil {
		return nil, err
	}
	working, err := w.workFiles(ctx, staged, true)
	if err != nil {
		return nil, err
	}

	changes := make(map[string]storage.FileStatus)
	var renameCandidates object.Changes
	for name, before := range base {
		after := staged[name]
		if after == (storage.FileEntry{}) {
			renameCandidates = append(renameCandidates, &object.Change{From: renameEntry(tree, name, before)})
			continue
		}
		if change := compareStatus(before, after); change != storage.Unmodified {
			changes[name] = storage.FileStatus{Path: name, Staged: change}
		}
	}
	for name, after := range staged {
		if _, ok := base[name]; !ok {
			renameCandidates = append(renameCandidates, &object.Change{To: renameEntry(tree, name, after)})
		}
	}
	if err := stagedRenames(renameCandidates, changes); err != nil {
		return nil, err
	}

	for name, before := range staged {
		if change := compareStatus(before, working[name]); change != storage.Unmodified {
			entry := changes[name]
			entry.Path, entry.Unstaged = name, change
			changes[name] = entry
		}
	}
	if err := w.untrackedStatus(ctx, staged, changes); err != nil {
		return nil, err
	}

	out := make([]storage.FileStatus, 0, len(changes))
	for _, entry := range changes {
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func compareStatus(before, after storage.FileEntry) storage.Change {
	switch {
	case before == after:
		return storage.Unmodified
	case after == (storage.FileEntry{}):
		return storage.Deleted
	case (before.Mode == storage.ModeSymlink) != (after.Mode == storage.ModeSymlink):
		return storage.TypeChanged
	default:
		return storage.Modified
	}
}

func renameEntry(tree *object.Tree, name string, entry storage.FileEntry) object.ChangeEntry {
	// The tree provides the object store for both sides. The index's blobs
	// are already in that store, even though its tree has not been written.
	return object.ChangeEntry{
		Name: name,
		Tree: tree,
		TreeEntry: object.TreeEntry{
			Name: path.Base(name),
			Mode: filemode.FileMode(entry.Mode),
			Hash: plumbing.NewHash(string(entry.ID)),
		},
	}
}

func stagedRenames(candidates object.Changes, out map[string]storage.FileStatus) error {
	sort.Sort(candidates)
	changes, err := object.DetectRenames(candidates, &object.DiffTreeOptions{
		DetectRenames: true,
		RenameScore:   50,
		RenameLimit:   1000,
	})
	if err != nil {
		return fmt.Errorf("detect staged renames: %w", err)
	}
	for _, change := range changes {
		from, to := change.From.Name, change.To.Name
		switch {
		case from == "":
			out[to] = storage.FileStatus{Path: to, Staged: storage.Added}
		case to == "":
			out[from] = storage.FileStatus{Path: from, Staged: storage.Deleted}
		default:
			out[to] = storage.FileStatus{Path: to, OldPath: from, Staged: storage.Renamed}
		}
	}
	return nil
}

func (w *WorkTree) untrackedStatus(ctx context.Context, staged map[string]storage.FileEntry, out map[string]storage.FileStatus) error {
	patterns, err := gitignore.ReadPatterns(w.files.Filesystem, nil)
	if err != nil {
		return fmt.Errorf("read work tree ignore patterns: %w", err)
	}
	ignored := gitignore.NewMatcher(patterns)
	trackedDirs := make(map[string]bool)
	for name := range staged {
		for dir := path.Dir(name); dir != "." && !trackedDirs[dir]; dir = path.Dir(dir) {
			trackedDirs[dir] = true
		}
	}

	return filepath.WalkDir(w.path, func(local string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if local == w.path {
			return nil
		}
		name := filepath.ToSlash(local[len(w.path)+1:])
		if strings.EqualFold(entry.Name(), ".git") || ignored.Match(strings.Split(name, "/"), entry.IsDir()) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if _, tracked := staged[name]; tracked || (!entry.Type().IsRegular() && entry.Type()&fs.ModeSymlink == 0) {
			return nil
		}
		change := out[name]
		change.Path, change.Unstaged = name, storage.Untracked
		for dir := path.Dir(name); dir != "." && !trackedDirs[dir]; dir = path.Dir(dir) {
			change.UntrackedDir = dir + "/"
		}
		out[name] = change
		return nil
	})
}

// CI validation probe for an ordinary storage file.
