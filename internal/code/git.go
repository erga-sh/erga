package code

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// ErrGitUnavailable reports that no Git executable could be found.
var ErrGitUnavailable = errors.New("git executable not available")

type gitCommand struct {
	binary string
	dir    string
}

type configValue struct {
	key   string
	value string
}

func (g gitCommand) run(ctx context.Context, args ...string) ([]byte, error) {
	return g.runWithConfig(ctx, nil, args...)
}

func (g gitCommand) runWithConfig(ctx context.Context, config []configValue, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, g.binary, append([]string{"--no-pager"}, args...)...)
	cmd.Dir = g.dir
	// A fresh environment avoids inherited repository paths, config, and tracing.
	// os/exec supplies SystemRoot on Windows.
	cmd.Env = []string{
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_ALLOW_PROTOCOL=",
		"GIT_NO_REPLACE_OBJECTS=1",
	}
	if len(config) > 0 {
		cmd.Env = append(cmd.Env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(config)))
		for i, entry := range config {
			n := strconv.Itoa(i)
			cmd.Env = append(cmd.Env, "GIT_CONFIG_KEY_"+n+"="+entry.key, "GIT_CONFIG_VALUE_"+n+"="+entry.value)
		}
	}
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Avoid echoing Git output, which can include configuration values.
		return nil, fmt.Errorf("git %s: %w", args[0], err)
	}
	return out, nil
}

func gitExit(err error, status int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == status
}

func outsideWorkTree(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 128 {
		return false
	}
	for line := range bytes.SplitSeq(exit.Stderr, []byte("\n")) {
		if bytes.HasPrefix(line, []byte("fatal: not a git repository")) ||
			bytes.HasPrefix(line, []byte("fatal: this operation must be run in a work tree")) {
			return true
		}
	}
	return false
}

// config reads NUL-delimited entries. Git exits 1 if none match.
func (g gitCommand) config(ctx context.Context, pattern string, namesOnly bool) ([]string, error) {
	args := []string{"config", "--null"}
	if namesOnly {
		args = append(args, "--name-only")
	}
	out, err := g.run(ctx, append(args, "--get-regexp", pattern)...)
	if gitExit(err, 1) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), nil
}
