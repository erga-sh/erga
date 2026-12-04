package code

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const ergaExclude = ".erga/"

// ExcludeErga adds .erga/ to the local exclude file reported by Git.
// It leaves tracked ignore files alone and works with linked worktrees.
func (r *Repository) ExcludeErga(ctx context.Context) error {
	out, err := r.git.run(ctx, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	path := strings.TrimSuffix(string(out), "\n")
	if !filepath.IsAbs(path) {
		path = filepath.Join(r.git.dir, path)
	}

	// Resolve aliases of the common directory before checking whether the
	// destination is tracked. The info directory itself must be a real directory.
	info := filepath.Dir(path)
	common, err := filepath.EvalSymlinks(filepath.Dir(info))
	if err != nil {
		return fmt.Errorf("resolve git directory: %w", err)
	}
	path = filepath.Join(common, filepath.Base(info), filepath.Base(path))

	// Avoid modifying a tracked file if a separate Git directory happens
	// to live inside the working tree.
	if rel, err := filepath.Rel(r.git.dir, path); err == nil && filepath.IsLocal(rel) {
		arg := ":(top,literal)" + filepath.ToSlash(rel)
		tracked, err := r.git.run(ctx, "ls-files", "-z", "--", arg, arg+".lock")
		if err != nil {
			return err
		}
		if len(tracked) > 0 {
			return errors.New("git exclude path is tracked")
		}
	}

	if err := addExclude(path); err != nil {
		return fmt.Errorf("update git exclude: %w", err)
	}
	return nil
}

func addExclude(path string) error {
	// Git reports info/exclude under its common directory. Keep filesystem
	// operations inside that directory, including when it contains symlinks.
	info := filepath.Dir(path)
	root, err := os.OpenRoot(filepath.Dir(info))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	infoName := filepath.Base(info)
	name := filepath.Join(infoName, filepath.Base(path))
	if err := root.Mkdir(infoName, 0o777); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	dir, err := root.Lstat(infoName)
	if err != nil {
		return err
	}
	if !dir.IsDir() {
		return errors.New("git info path is not a directory")
	}
	// Lock and replace the file so concurrent writers cannot lose each
	// other's rules and a hard link cannot redirect writes to a tracked file.
	lockName := name + ".lock"
	lock, err := root.OpenFile(lockName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = root.Remove(lockName)
		}
	}()
	defer func() { _ = lock.Close() }()
	file, err := root.Lstat(name)
	switch {
	case err == nil && !file.Mode().IsRegular():
		return errors.New("git exclude is not a regular file")
	case err == nil:
		if err := lock.Chmod(file.Mode().Perm()); err != nil {
			return err
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	data, err := root.ReadFile(name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text := string(data)
	for line := range strings.SplitSeq(text, "\n") {
		if strings.TrimRight(line, " \r") == ergaExclude {
			return lock.Close()
		}
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	_, writeErr := lock.WriteString(text + ergaExclude + "\n")
	if err := errors.Join(writeErr, lock.Close()); err != nil {
		return err
	}
	if err := root.Rename(lockName, name); err != nil {
		return err
	}
	renamed = true
	return nil
}
