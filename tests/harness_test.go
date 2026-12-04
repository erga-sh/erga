// Package tests holds erga's end-to-end tests. they build the erga binary
// once and run it as a separate process against temporary directories.
// see README.md and docs/adr/0006-cli-end-to-end-tests.md.
package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// timeout bounds every erga process. a command that hangs, for example
// because it waits for input, fails the test instead of blocking it.
const timeout = time.Minute

// ergaPath is the binary built by TestMain.
var ergaPath string

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	dir, err := os.MkdirTemp("", "erga-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	}()

	name := "erga"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	ergaPath = filepath.Join(dir, name)
	// go test puts its own go command first in PATH.
	build := exec.Command("go", "build", "-o", ergaPath, "github.com/erga-sh/erga/cmd/erga")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building erga: %v\n%s", err, out)
		return 1
	}
	return m.Run()
}

// options configure one erga process. the zero value runs erga in a new
// temporary directory with standard input connected to the null device.
type options struct {
	// dir is the working directory. default: a new temporary directory.
	dir string
	// env holds extra KEY=value entries. they override inherited ones.
	env []string
	// stdin is the standard input. default: the null device, never a terminal.
	stdin io.Reader
}

// result is the outcome of one erga process.
type result struct {
	args   []string
	code   int
	stdout string
	stderr string
}

// process is a running erga process, started by start.
type process struct {
	args   []string
	cmd    *exec.Cmd
	ctx    context.Context
	cancel context.CancelFunc
	stdout bytes.Buffer
	stderr bytes.Buffer
	waited bool
}

// erga runs erga with args in a new temporary directory and waits for it.
func erga(t testing.TB, args ...string) result {
	t.Helper()
	return ergaWith(t, options{}, args...)
}

// ergaWith runs erga with args and opts and waits for it.
func ergaWith(t testing.TB, opts options, args ...string) result {
	t.Helper()
	return start(t, opts, args...).wait(t)
}

// start starts erga with args and opts without waiting for it. processes
// started one after another run concurrently until wait is called.
func start(t testing.TB, opts options, args ...string) *process {
	t.Helper()
	dir := opts.dir
	if dir == "" {
		dir = t.TempDir()
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	p := &process{args: args, ctx: ctx, cancel: cancel}
	p.cmd = exec.CommandContext(ctx, ergaPath, args...)
	p.cmd.Dir = dir
	p.cmd.Env = environ(t.TempDir(), opts.env)
	p.cmd.Stdin = opts.stdin
	p.cmd.Stdout = &p.stdout
	p.cmd.Stderr = &p.stderr
	p.cmd.WaitDelay = 5 * time.Second
	if err := p.cmd.Start(); err != nil {
		cancel()
		t.Fatalf("erga %s: %v", strings.Join(args, " "), err)
	}
	t.Cleanup(func() {
		if !p.waited {
			p.cancel()
			_ = p.cmd.Wait()
		}
	})
	return p
}

// wait waits for the process to exit and returns its result. it fails the
// test if the process timed out or did not exit normally.
func (p *process) wait(t testing.TB) result {
	t.Helper()
	err := p.cmd.Wait()
	p.waited = true
	p.cancel()
	name := "erga " + strings.Join(p.args, " ")
	if errors.Is(p.ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("%s: did not exit within %v\nstdout: %q\nstderr: %q", name, timeout, p.stdout.String(), p.stderr.String())
	}
	code := 0
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
		if code < 0 {
			t.Fatalf("%s: did not exit normally: %v", name, err)
		}
	case err != nil:
		t.Fatalf("%s: %v", name, err)
	}
	return result{args: p.args, code: code, stdout: p.stdout.String(), stderr: p.stderr.String()}
}

// environ returns the environment for an erga process: the test process's
// environment without ERGA_ and GIT_ variables, with HOME and the user
// configuration directory set to home, followed by extra.
func environ(home string, extra []string) []string {
	var env []string
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		key = strings.ToUpper(key) // Windows variable names are case-insensitive.
		switch {
		case strings.HasPrefix(key, "ERGA_"), strings.HasPrefix(key, "GIT_"):
			continue
		case key == "HOME", key == "USERPROFILE", key == "XDG_CONFIG_HOME":
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"HOME="+home,
		"USERPROFILE="+home,
		"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
	)
	return append(env, extra...)
}

func (r result) name() string {
	return "erga " + strings.Join(r.args, " ")
}

func (r result) wantCode(t testing.TB, want int) {
	t.Helper()
	if r.code != want {
		t.Errorf("%s: exit code = %d, want %d\nstderr: %q", r.name(), r.code, want, r.stderr)
	}
}

func (r result) wantStdout(t testing.TB, want string) {
	t.Helper()
	if r.stdout != want {
		t.Errorf("%s: stdout = %q, want %q", r.name(), r.stdout, want)
	}
}

func (r result) wantNoStderr(t testing.TB) {
	t.Helper()
	if r.stderr != "" {
		t.Errorf("%s: stderr = %q, want it empty", r.name(), r.stderr)
	}
}

func (r result) wantStdoutContains(t testing.TB, want string) {
	t.Helper()
	if !strings.Contains(r.stdout, want) {
		t.Errorf("%s: stdout = %q, want it to contain %q", r.name(), r.stdout, want)
	}
}

func (r result) wantStderrContains(t testing.TB, want string) {
	t.Helper()
	if !strings.Contains(r.stderr, want) {
		t.Errorf("%s: stderr = %q, want it to contain %q", r.name(), r.stderr, want)
	}
}
