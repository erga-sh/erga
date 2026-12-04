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
}

// parseInvocation consumes global -C options before the command. The directory
// is carried in the invocation so Run never changes the process working directory.
func parseInvocation(args []string) (invocation, []string, error) {
	var in invocation
	dir, err := os.Getwd()
	if err != nil {
		return in, nil, fmt.Errorf("get working directory: %w", err)
	}

	for len(args) > 0 && args[0] == "-C" {
		if len(args) < 2 {
			return in, nil, usageError("-C requires a path")
		}
		path := args[1]
		args = args[2:]
		if path == "" {
			continue
		}

		dir, err = changeDir(dir, path)
		if err != nil {
			return in, nil, fmt.Errorf("-C %q: %w", path, err)
		}
	}
	in.dir = dir
	in.ergaDir, in.ergaDirSet = os.LookupEnv("ERGA_DIR")
	if in.ergaDir != "" && !filepath.IsAbs(in.ergaDir) {
		in.ergaDir = filepath.Join(dir, in.ergaDir)
	}
	_, in.noColor = os.LookupEnv("NO_COLOR")
	return in, args, nil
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
