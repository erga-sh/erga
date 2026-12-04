package gitstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/erga-sh/erga/internal/storage"
)

// stageMerged is the stage of an index entry without a conflict. go-git's
// index.Merged is 1, but entries decoded from an index have stage 0.
const stageMerged index.Stage = 0

// ReadFile implements storage.WorkTree.
func (w *WorkTree) ReadFile(ctx context.Context, s storage.State, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkPath(path); err != nil {
		return nil, err
	}
	switch s.Kind {
	case storage.CommitState:
		tree, err := w.repo.commitTree(s.Commit)
		if err != nil {
			return nil, err
		}
		e, err := findInTree(tree, path)
		if err != nil {
			return nil, err
		}
		return w.repo.readBlob(e.Hash)
	case storage.IndexState:
		idx, err := w.git.Storer.Index()
		if err != nil {
			return nil, fmt.Errorf("read index: %w", err)
		}
		for _, e := range idx.Entries {
			if e.Name == path && e.Stage == stageMerged {
				return w.repo.readBlob(e.Hash)
			}
		}
		return nil, fmt.Errorf("%w: %s in the index", storage.ErrNotFound, path)
	case storage.WorkTreeState:
		root, err := os.OpenRoot(w.path)
		if err != nil {
			return nil, fmt.Errorf("open work tree: %w", err)
		}
		defer func() { _ = root.Close() }()
		b, _, err := readWorkFile(root, path)
		return b, err
	}
	return nil, fmt.Errorf("unknown state kind %d", s.Kind)
}

// Diff implements storage.WorkTree.
func (w *WorkTree) Diff(ctx context.Context, from, to storage.State) ([]storage.FileChange, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	old, err := w.stateFiles(ctx, from)
	if err != nil {
		return nil, fmt.Errorf("diff: %w", err)
	}
	cur, err := w.stateFiles(ctx, to)
	if err != nil {
		return nil, fmt.Errorf("diff: %w", err)
	}
	var out []storage.FileChange
	for path, o := range old {
		n, ok := cur[path]
		switch {
		case !ok:
			out = append(out, storage.FileChange{Path: path, Change: storage.Deleted, Old: o})
		case n != o:
			out = append(out, storage.FileChange{Path: path, Change: storage.Modified, Old: o, New: n})
		}
	}
	for path, n := range cur {
		if _, ok := old[path]; !ok {
			out = append(out, storage.FileChange{Path: path, Change: storage.Added, New: n})
		}
	}
	// byte order of the full paths is also Git's order of the entries
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// stateFiles returns the files of state s by path.
func (w *WorkTree) stateFiles(ctx context.Context, s storage.State) (map[string]storage.FileEntry, error) {
	switch s.Kind {
	case storage.CommitState:
		return w.repo.commitFiles(s.Commit)
	case storage.IndexState, storage.WorkTreeState:
		idx, err := w.git.Storer.Index()
		if err != nil {
			return nil, fmt.Errorf("read index: %w", err)
		}
		out := make(map[string]storage.FileEntry, len(idx.Entries))
		for _, e := range idx.Entries {
			if e.Stage == stageMerged && e.Mode.IsFile() {
				out[e.Name] = storage.FileEntry{Mode: fromFileMode(e.Mode), ID: storage.ID(e.Hash.String())}
			}
		}
		if s.Kind == storage.WorkTreeState {
			return w.workFiles(ctx, out)
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown state kind %d", s.Kind)
}

// commitFiles returns the files of commit id by path. An empty id has none.
func (r *Repo) commitFiles(id storage.ID) (map[string]storage.FileEntry, error) {
	tree, err := r.commitTree(id)
	if err != nil || tree == nil {
		return map[string]storage.FileEntry{}, err
	}
	out := map[string]storage.FileEntry{}
	walker := object.NewTreeWalker(tree, true, nil)
	defer walker.Close()
	for {
		path, e, err := walker.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read tree of commit %s: %w", id, err)
		}
		if e.Mode.IsFile() {
			out[path] = storage.FileEntry{Mode: fromFileMode(e.Mode), ID: storage.ID(e.Hash.String())}
		}
	}
}

// workFiles returns the work tree files at the paths of tracked, which maps
// the index's paths to their entries. A path that is missing, is a
// directory, or leads through a symbolic link is left out, as Git does.
func (w *WorkTree) workFiles(ctx context.Context, tracked map[string]storage.FileEntry) (map[string]storage.FileEntry, error) {
	root, err := os.OpenRoot(w.path)
	if err != nil {
		return nil, fmt.Errorf("open work tree: %w", err)
	}
	defer func() { _ = root.Close() }()
	out := make(map[string]storage.FileEntry, len(tracked))
	for path, e := range tracked {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := checkPath(path); err != nil {
			return nil, fmt.Errorf("index entry: %w", err)
		}
		b, fi, err := readWorkFile(root, path)
		if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrInvalidPath) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[path] = storage.FileEntry{
			Mode: workFileMode(fi, e.Mode),
			ID:   storage.ID(plumbing.ComputeHash(plumbing.BlobObject, b).String()),
		}
	}
	return out, nil
}

// workFileMode returns the mode of a work tree file, given the mode the index
// records for it. Windows has no executable bit, and Git for Windows checks
// out symbolic links as plain files by default, so there the index decides
// between those modes, as Git's core.fileMode and core.symlinks do.
func workFileMode(fi fs.FileInfo, indexed storage.FileMode) storage.FileMode {
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		return storage.ModeSymlink
	case runtime.GOOS == "windows":
		if indexed == storage.ModeExecutable || indexed == storage.ModeSymlink {
			return indexed
		}
		return storage.ModeRegular
	case fi.Mode()&0o100 != 0:
		return storage.ModeExecutable
	}
	return storage.ModeRegular
}

// fromFileMode converts a Git file mode. The deprecated group-writable mode
// is a regular file, as Git itself reads it.
func fromFileMode(m filemode.FileMode) storage.FileMode {
	if m == filemode.Deprecated {
		return storage.ModeRegular
	}
	return storage.FileMode(m)
}

// checkPath reports storage.ErrInvalidPath unless p is a relative path in
// the form the index uses: "/" as separator and no empty, ".", or ".."
// components. Other forms are rejected rather than cleaned, so that a path
// means the same in every state.
func checkPath(p string) error {
	invalid := func(why string) error {
		return fmt.Errorf("%w %q: %s", storage.ErrInvalidPath, p, why)
	}
	if p == "" {
		return invalid("empty path")
	}
	if strings.ContainsRune(p, 0) {
		return invalid("contains a NUL byte")
	}
	if filepath.Separator == '\\' && strings.ContainsAny(p, `\:`) {
		// a backslash would be a separator, and a colon a drive or an
		// alternate data stream
		return invalid(`contains "\" or ":"`)
	}
	for c := range strings.SplitSeq(p, "/") {
		if c == "" || c == "." || c == ".." {
			return invalid("must be relative to the work tree, with no empty, \".\", or \"..\" components")
		}
	}
	// rejects what is left, such as reserved names on Windows
	if !filepath.IsLocal(filepath.FromSlash(p)) {
		return invalid("not inside the work tree")
	}
	return nil
}

// commitTree returns the tree of commit id, or nil for an empty id, which
// names a state with no files.
func (r *Repo) commitTree(id storage.ID) (*object.Tree, error) {
	if id == "" {
		return nil, nil
	}
	h, err := toHash(id)
	if err != nil {
		return nil, err
	}
	c, err := object.GetCommit(r.fs, h)
	if err != nil {
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			return nil, fmt.Errorf("%w: commit %s", storage.ErrNotFound, id)
		}
		return nil, fmt.Errorf("read commit %s: %w", id, err)
	}
	tree, err := c.Tree()
	if err != nil {
		return nil, fmt.Errorf("read tree of commit %s: %w", id, err)
	}
	return tree, nil
}

// findInTree returns the file entry at path in tree, which may be nil.
func findInTree(tree *object.Tree, path string) (object.TreeEntry, error) {
	notFound := fmt.Errorf("%w: %s in the commit", storage.ErrNotFound, path)
	parts := strings.Split(path, "/")
	for i, name := range parts {
		if tree == nil {
			return object.TreeEntry{}, notFound
		}
		var entry *object.TreeEntry
		for j := range tree.Entries {
			if tree.Entries[j].Name == name {
				entry = &tree.Entries[j]
				break
			}
		}
		if entry == nil {
			return object.TreeEntry{}, notFound
		}
		if i == len(parts)-1 {
			if !entry.Mode.IsFile() {
				return object.TreeEntry{}, notFound
			}
			return *entry, nil
		}
		if entry.Mode != filemode.Dir {
			return object.TreeEntry{}, notFound
		}
		sub, err := tree.Tree(name)
		if err != nil {
			return object.TreeEntry{}, fmt.Errorf("read tree %s: %w", strings.Join(parts[:i+1], "/"), err)
		}
		tree = sub
	}
	return object.TreeEntry{}, notFound
}

func (r *Repo) readBlob(h plumbing.Hash) ([]byte, error) {
	blob, err := object.GetBlob(r.fs, h)
	if err != nil {
		if errors.Is(err, plumbing.ErrObjectNotFound) {
			return nil, fmt.Errorf("%w: blob %s", storage.ErrNotFound, h)
		}
		return nil, fmt.Errorf("read blob %s: %w", h, err)
	}
	rd, err := blob.Reader()
	if err != nil {
		return nil, fmt.Errorf("read blob %s: %w", h, err)
	}
	defer func() { _ = rd.Close() }()
	b, err := io.ReadAll(rd)
	if err != nil {
		return nil, fmt.Errorf("read blob %s: %w", h, err)
	}
	return b, nil
}

// readWorkFile returns the content of the file at path in the work tree
// root, as Git would record it, and its file information. A symbolic link
// is not followed: its content is its target. path must have passed
// checkPath. Reads go through root, which cannot leave the work tree even
// if the files change meanwhile.
func readWorkFile(root *os.Root, path string) ([]byte, fs.FileInfo, error) {
	notFound := fmt.Errorf("%w: %s in the work tree", storage.ErrNotFound, path)
	parts := strings.Split(path, "/")
	for i := 1; i < len(parts); i++ {
		dir := strings.Join(parts[:i], "/")
		fi, err := root.Lstat(filepath.FromSlash(dir))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil, nil, notFound
		case err != nil:
			return nil, nil, fmt.Errorf("read %s: %w", path, err)
		case fi.Mode()&fs.ModeSymlink != 0:
			return nil, nil, fmt.Errorf("%w %q: %s is a symbolic link", storage.ErrInvalidPath, path, dir)
		case !fi.IsDir():
			return nil, nil, notFound
		}
	}
	name := filepath.FromSlash(path)
	fi, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, notFound
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		target, err := root.Readlink(name)
		if err != nil {
			return nil, nil, fmt.Errorf("read %s: %w", path, err)
		}
		return []byte(target), fi, nil
	case fi.Mode().IsRegular():
		b, err := root.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, notFound
		}
		if err != nil {
			return nil, nil, fmt.Errorf("read %s: %w", path, err)
		}
		return b, fi, nil
	}
	// a directory, or a special file that Git does not track
	return nil, nil, notFound
}
