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
	"syscall"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/erga-sh/erga/internal/storage"
)

// stageMerged is the stage of an index entry without a conflict. go-git's
// index.Merged is 1, but entries decoded from an index have stage 0.
const stageMerged index.Stage = 0

// maxTreeDepth bounds the nesting of trees in a commit, as Git's
// core.maxTreeDepth does by default.
const maxTreeDepth = 2048

// errLinkLeaves marks a symbolic link in the work tree that leads outside
// it. Its errors also wrap storage.ErrInvalidPath.
var errLinkLeaves = errors.New("is a symbolic link that leads outside the work tree")

// ReadFile implements storage.WorkTree.
func (w *WorkTree) ReadFile(ctx context.Context, s storage.State, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Check the shared path rules before looking up any state.
	if err := checkPath(path); err != nil {
		return nil, err
	}
	switch s.Kind {
	case storage.CommitState:
		tree, err := w.repo.commitTree(s.Commit)
		if err != nil {
			return nil, err
		}
		e, err := w.repo.findInTree(tree, path)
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
		if err := checkLocalPath(path); err != nil {
			return nil, err
		}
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
	// both sides see the same index, even if it changes meanwhile
	var idx *index.Index
	readIndex := func() (*index.Index, error) {
		if idx == nil {
			var err error
			if idx, err = w.git.Storer.Index(); err != nil {
				return nil, fmt.Errorf("read index: %w", err)
			}
		}
		return idx, nil
	}
	old, err := w.stateFiles(ctx, from, readIndex)
	if err != nil {
		return nil, fmt.Errorf("diff: %w", err)
	}
	cur, err := w.stateFiles(ctx, to, readIndex)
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

// stateFiles returns the files of state s by path, taking the index from
// readIndex.
func (w *WorkTree) stateFiles(ctx context.Context, s storage.State, readIndex func() (*index.Index, error)) (map[string]storage.FileEntry, error) {
	switch s.Kind {
	case storage.CommitState:
		return w.repo.commitFiles(s.Commit)
	case storage.IndexState, storage.WorkTreeState:
		idx, err := readIndex()
		if err != nil {
			return nil, err
		}
		out := make(map[string]storage.FileEntry, len(idx.Entries))
		for _, e := range idx.Entries {
			if e.Stage == stageMerged && e.Mode.IsFile() {
				if err := checkPath(e.Name); err != nil {
					return nil, fmt.Errorf("index entry: %w", err)
				}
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
	if err := r.addTreeFiles(out, tree, "", 0); err != nil {
		return nil, fmt.Errorf("read tree of commit %s: %w", id, err)
	}
	return out, nil
}

// addTreeFiles adds the files of tree, found at dir, to out. Unlike go-git's
// tree walker, it fails when a tree cannot be read, and it checks names with
// erga's path rules, so that names Git accepts, such as names with a tab,
// can be listed.
func (r *Repo) addTreeFiles(out map[string]storage.FileEntry, tree *object.Tree, dir string, depth int) error {
	if depth > maxTreeDepth {
		return fmt.Errorf("trees nested deeper than %d at %s", maxTreeDepth, dir)
	}
	for _, e := range tree.Entries {
		path := e.Name
		if dir != "" {
			path = dir + "/" + e.Name
		}
		if strings.Contains(e.Name, "/") {
			return fmt.Errorf("%w %q: tree entry name contains \"/\"", storage.ErrInvalidPath, path)
		}
		if err := checkPath(path); err != nil {
			return err
		}
		switch {
		case e.Mode == filemode.Dir:
			sub, err := object.GetTree(r.fs, e.Hash)
			if err != nil {
				return fmt.Errorf("read tree %s: %w", path, err)
			}
			if err := r.addTreeFiles(out, sub, path, depth+1); err != nil {
				return err
			}
		case e.Mode.IsFile():
			out[path] = storage.FileEntry{Mode: fromFileMode(e.Mode), ID: storage.ID(e.Hash.String())}
		}
	}
	return nil
}

// workFiles returns the work tree files at the paths of tracked, which maps
// the index's paths to their entries. A path that is missing, is a
// directory, leads through a symbolic link, or cannot exist on this system
// is left out, as Git does. A symbolic link that leads outside the work tree
// is an error: it cannot be read, so it cannot be compared either.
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
		if checkLocalPath(path) != nil {
			// cannot exist in the work tree on this system
			continue
		}
		b, fi, err := readWorkFile(root, path)
		if errors.Is(err, errLinkLeaves) {
			return nil, err
		}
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

// checkPath checks a full path from the work tree root in any state.
// It rejects absolute paths, including Windows roots and drive roots,
// on every host. It checks both separator forms for empty, ".", and ".."
// components without changing the path used for lookup.
func checkPath(p string) error {
	invalid := func(why string) error {
		return fmt.Errorf("%w %q: %s", storage.ErrInvalidPath, p, why)
	}
	slashPath := strings.ReplaceAll(p, `\`, "/")
	switch {
	case p == "":
		return fmt.Errorf("%w: empty path", storage.ErrInvalidPath)
	case strings.ContainsRune(p, 0):
		return invalid("contains a NUL byte")
	case slashPath[0] == '/':
		return invalid("must be relative to the work tree")
	case len(slashPath) >= 3 && slashPath[1:3] == ":/" && ('a' <= p[0] && p[0] <= 'z' || 'A' <= p[0] && p[0] <= 'Z'):
		return invalid("starts at a drive root")
	}
	for c := range strings.SplitSeq(slashPath, "/") {
		if c == "" || c == "." || c == ".." {
			return invalid(`has an empty, ".", or ".." component`)
		}
	}
	return nil
}

// checkLocalPath reports storage.ErrInvalidPath unless p, which passed
// checkPath, also names a place inside the work tree on this system. On
// Windows, a backslash would be a separator, a colon a drive or an
// alternate data stream, and some names are reserved for devices.
//
// It applies to work tree access only. A commit made on another system can
// hold such names, and reading them from a commit or the index touches no
// file, so they can still be listed, compared, and read there.
func checkLocalPath(p string) error {
	if filepath.Separator == '\\' && strings.ContainsAny(p, `\:`) {
		return fmt.Errorf("%w %q: contains \"\\\" or \":\"", storage.ErrInvalidPath, p)
	}
	if !filepath.IsLocal(filepath.FromSlash(p)) {
		return fmt.Errorf("%w %q: not inside the work tree", storage.ErrInvalidPath, p)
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
// Subtrees are loaded from their entries' ids rather than looked up by name
// through go-git, which rejects names Git accepts, such as names with a tab.
func (r *Repo) findInTree(tree *object.Tree, path string) (object.TreeEntry, error) {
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
		sub, err := object.GetTree(r.fs, entry.Hash)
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

// linkLeaves reports whether the symbolic link name in root, whose target
// is target, leads outside root: its target is absolute, climbs out with
// "..", or resolves, possibly through other links, to a place outside. A
// missing target or a non-directory component makes the link dangling.
// Other failures to resolve the link, such as a loop, count as leaving.
func linkLeaves(root *os.Root, name, target string) bool {
	if target == "" || filepath.IsAbs(target) || filepath.VolumeName(target) != "" ||
		strings.HasPrefix(target, "/") || strings.HasPrefix(target, string(filepath.Separator)) {
		return true
	}
	if !filepath.IsLocal(filepath.Join(filepath.Dir(name), target)) {
		return true
	}
	// root follows links but refuses to leave the work tree. A target that
	// is missing, or whose directory became a file, is not outside.
	_, err := root.Stat(name)
	return err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR)
}

// readWorkFile returns the content of the file at path in the work tree
// root, as Git would record it, and its file information. A symbolic link
// is not followed: its content is its target, and one that leads outside
// the work tree is rejected with an error wrapping errLinkLeaves. path must
// have passed checkPath and checkLocalPath. Reads go through root, which
// cannot leave the work tree even if the files change meanwhile.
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
		if linkLeaves(root, name, target) {
			return nil, nil, fmt.Errorf("%w %q: %w", storage.ErrInvalidPath, path, errLinkLeaves)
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
