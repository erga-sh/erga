package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"golang.org/x/term"
)

// invocation holds the effective paths and streams for one command.
type invocation struct {
	dir        string
	ergaDir    string
	ergaDirSet bool
	noColor    bool
	stdin      *os.File
	stdout     io.Writer
	stderr     io.Writer
}

// parseInvocation consumes global -C options before the command. The directory
// is carried in the invocation so Run never changes the process working directory.
func parseInvocation(args []string, getwd func() (string, error)) (invocation, []string, error) {
	var in invocation
	for len(args) > 0 && args[0] == "-C" {
		if len(args) < 2 {
			return in, nil, usageError("-C requires a path")
		}
		path := args[1]
		args = args[2:]
		if path == "" {
			continue
		}

		dir := in.dir
		if dir == "" && !filepath.IsAbs(path) {
			var err error
			dir, err = getwd()
			if err != nil {
				return in, nil, fmt.Errorf("-C %q: get working directory: %w", path, err)
			}
		}

		resolved, err := changeDir(dir, path)
		if err != nil {
			return in, nil, fmt.Errorf("-C %q: %w", path, err)
		}
		in.dir = resolved
	}
	in.ergaDir, in.ergaDirSet = os.LookupEnv("ERGA_DIR")
	_, in.noColor = os.LookupEnv("NO_COLOR")
	return in, args, nil
}

// repositoryPaths returns the discovery starting directory and the absolute
// override. ergaDirSet distinguishes an empty override from an unset variable.
func (in invocation) repositoryPaths() (dir, ergaDir string, err error) {
	dir = in.dir
	if dir == "" {
		dir, err = os.Getwd()
		if err != nil {
			return "", "", fmt.Errorf("get working directory: %w", err)
		}
	}
	ergaDir = in.ergaDir
	if ergaDir != "" && !filepath.IsAbs(ergaDir) {
		ergaDir = filepath.Join(dir, ergaDir)
	}
	return dir, ergaDir, nil
}

func changeDir(dir, path string) (string, error) {
	if !filepath.IsAbs(path) {
		// Preserve components like symlink/.. until the filesystem resolves them.
		path = dir + string(os.PathSeparator) + path
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", resolved)
	}
	return resolved, nil
}

func (in invocation) stdinIsTerminal() bool {
	return in.stdin != nil && term.IsTerminal(int(in.stdin.Fd()))
}
