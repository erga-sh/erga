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
	path, err := r.excludePath(ctx)
	if err != nil {
		return err
	}

	if err := addExclude(path); err != nil {
		return fmt.Errorf("update git exclude: %w", err)
	}
	return nil
}

func (r *Repository) excludePath(ctx context.Context) (string, error) {
	out, err := r.git.run(ctx, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return "", err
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
		return "", fmt.Errorf("resolve git directory: %w", err)
	}
	path = filepath.Join(common, filepath.Base(info), filepath.Base(path))

	// Avoid modifying a tracked file if a separate Git directory happens
	// to live inside the working tree.
	if rel, err := filepath.Rel(r.git.dir, path); err == nil && filepath.IsLocal(rel) {
		arg := ":(top,literal)" + filepath.ToSlash(rel)
		tracked, err := r.git.run(ctx, "ls-files", "-z", "--", arg, arg+".lock")
		if err != nil {
			return "", err
		}
		if len(tracked) > 0 {
			return "", errors.New("git exclude path is tracked")
		}
	}

	return path, nil
}

// SetupExclude returns the destination and an anchored rule for a newly
// generated project file. An empty destination means no edit is needed.
func SetupExclude(ctx context.Context, project, name string) (path, rule string, err error) {
	state, err := PathState(ctx, project, name)
	if err != nil {
		return "", "", err
	}
	switch state {
	case "not in Git", "ignored":
		return "", "", nil
	case "unknown":
		// Native repository discovery requires Git. Recognize an enclosing
		// worktree marker before assuming exclusion is unnecessary.
		for dir := project; ; dir = filepath.Dir(dir) {
			if _, err := os.Lstat(filepath.Join(dir, ".git")); !errors.Is(err, fs.ErrNotExist) {
				return "", "", errors.New("git is unavailable to verify exclusion")
			}
			if filepath.Dir(dir) == dir {
				return "", "", nil
			}
		}
	case "tracked":
		return "", "", errors.New("generated file is tracked")
	}
	r, err := Discover(ctx, project, "")
	if err != nil || r == nil {
		return "", "", errors.New("cannot locate Git worktree for exclusion")
	}
	path, err = r.excludePath(ctx)
	if err != nil {
		return "", "", err
	}
	relative, err := filepath.Rel(r.Root(), filepath.Join(project, name))
	if err != nil || !filepath.IsLocal(relative) || strings.ContainsAny(relative, "\r\n") {
		return "", "", errors.New("cannot express an anchored exclude rule")
	}
	rule = "/" + strings.NewReplacer("\\", "\\\\", "*", "\\*", "?", "\\?", "[", "\\[", " ", "\\ ").Replace(filepath.ToSlash(relative))
	// A per-directory ignore file has precedence over info/exclude. Git
	// reports a negative match in verbose mode, including its source.
	query := r.git
	query.dir = project
	match, err := query.runWithInput(ctx, gitUserConfigEnv(), []byte(filepath.ToSlash(name)+"\x00"),
		"-c", "core.fsmonitor=false", "check-ignore", "-v", "--no-index", "-z", "--stdin")
	if err != nil && !gitNoResult(err) {
		return "", "", err
	}
	fields := strings.Split(string(match), "\x00")
	if len(fields) >= 4 && strings.HasPrefix(fields[2], "!") &&
		!filepath.IsAbs(filepath.FromSlash(fields[0])) && filepath.Base(filepath.FromSlash(fields[0])) == ".gitignore" {
		return "", "", errors.New("a higher-precedence .gitignore rule re-includes the file")
	}
	return path, rule, nil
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
