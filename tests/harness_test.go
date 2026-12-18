// Package tests holds erga's end-to-end tests. they build the erga binary
// once and run it as a separate process against temporary directories.
// see README.md and docs/adr/0006-cli-end-to-end-tests.md.
package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// defaultTimeout bounds every erga process. a command that hangs, for
// example because it waits for input, fails the test instead of blocking it.
const defaultTimeout = time.Minute

// helperEnv makes the test binary act as a helper program for the harness's
// own tests instead of running tests. see runHelper.
const helperEnv = "ERGA_TEST_HELPER"

// ergaPath is the binary built by TestMain.
var ergaPath string

func TestMain(m *testing.M) {
	if name := filepath.Base(os.Args[0]); name == "claude" || name == "claude.exe" {
		if len(os.Args) != 2 || os.Args[1] != "--version" {
			os.Exit(3)
		}
		version := os.Getenv("ERGA_TEST_CLAUDE_VERSION")
		if version == "" {
			version = "2.1.332"
		}
		fmt.Println(version + " (Claude Code)")
		os.Exit(0)
	}
	if name := filepath.Base(os.Args[0]); name == "codex" || name == "codex.exe" {
		if len(os.Args) != 2 || os.Args[1] != "--version" {
			os.Exit(3)
		}
		version := os.Getenv("ERGA_TEST_CODEX_VERSION")
		if version == "" {
			version = "0.174.0"
		}
		fmt.Println("codex-cli " + version)
		os.Exit(0)
	}
	if name := filepath.Base(os.Args[0]); name == "git" || name == "git.exe" {
		os.Exit(runCommitGitHelper())
	}
	if name := os.Getenv(helperEnv); name != "" {
		os.Exit(runHelper(name))
	}
	os.Exit(runTests(m))
}

// runTests builds erga and runs the tests. go test caches results by the
// test binary, which does not contain erga, so these tests run uncached:
// make test and CI use -count=1 (ADR-0006).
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

// runHelper runs a misbehaving program for TestHarnessFailures.
func runHelper(name string) int {
	switch name {
	case "exit3":
		return 3
	case "hang":
		time.Sleep(time.Hour)
	case "kill":
		if p, err := os.FindProcess(os.Getpid()); err == nil {
			_ = p.Kill()
		}
		time.Sleep(time.Hour)
	}
	fmt.Fprintf(os.Stderr, "unknown helper %q\n", name)
	return 100
}

// options configure one erga process. the zero value runs erga in a new
// temporary directory with standard input connected to the null device.
type options struct {
	// dir is the working directory. default: a new temporary directory.
	dir string
	// env holds extra KEY=value entries. they override inherited ones.
	env []string
	// stdin is data for standard input, followed by end of file.
	stdin string
	// stdinFile is connected directly to standard input, for input that
	// streams or never ends, such as the read end of os.Pipe. set at most
	// one of stdin and stdinFile. without either, standard input is the null
	// device, never a terminal.
	//
	// stdin input is deliberately not an arbitrary io.Reader: os/exec copies
	// such a reader in a goroutine that Cmd.Wait waits for, and a read that
	// blocks would stall the test after erga exits.
	stdinFile *os.File
	// timeout bounds the process. default: defaultTimeout.
	timeout time.Duration
}

// result is the outcome of one erga process that exited normally.
type result struct {
	args   []string
	code   int
	stdout string
	stderr string
}

// process is a running program, started by launch.
type process struct {
	name    string
	args    []string
	timeout time.Duration
	cmd     *exec.Cmd
	ctx     context.Context
	cancel  context.CancelFunc
	stdout  bytes.Buffer
	stderr  bytes.Buffer
	// killed is set when the timeout killed the process.
	killed atomic.Bool
	// done is closed when the process has exited and err is set.
	done chan struct{}
	err  error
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
	p, err := launch(t, ergaPath, opts, args)
	if err != nil {
		t.Fatalf("harness failure: %v", err)
	}
	return p
}

// wait waits for erga to exit and returns its result. a timeout or an
// abnormal termination is a harness failure, not an exit code.
func (p *process) wait(t testing.TB) result {
	t.Helper()
	r, err := p.finish()
	if err != nil {
		t.Fatalf("harness failure: %v", err)
	}
	return r
}

// launch starts the program at path. an error is a harness failure.
func launch(t testing.TB, path string, opts options, args []string) (*process, error) {
	dir := opts.dir
	if dir == "" {
		dir = t.TempDir()
	}
	timeout := opts.timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	name := strings.Join(append([]string{"erga"}, args...), " ")
	if path != ergaPath {
		name = filepath.Base(path)
	}
	if opts.stdin != "" && opts.stdinFile != nil {
		return nil, fmt.Errorf("%s: options set both stdin and stdinFile", name)
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	p := &process{name: name, args: args, timeout: timeout, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	p.cmd = exec.CommandContext(ctx, path, args...)
	p.cmd.Cancel = func() error {
		err := p.cmd.Process.Kill()
		if err == nil {
			p.killed.Store(true)
		}
		return err
	}
	p.cmd.Dir = dir
	p.cmd.Env = environ(t.TempDir(), opts.env)
	switch {
	case opts.stdinFile != nil:
		p.cmd.Stdin = opts.stdinFile
	case opts.stdin != "":
		p.cmd.Stdin = strings.NewReader(opts.stdin)
	}
	p.cmd.Stdout = &p.stdout
	p.cmd.Stderr = &p.stderr
	p.cmd.WaitDelay = 5 * time.Second
	if err := p.cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("%s: cannot start: %w", name, err)
	}
	// collect the result as soon as the process exits, so that a test that
	// waits for several processes in order cannot turn an exit within the
	// timeout into a timeout.
	go func() {
		p.err = p.cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		p.cancel()
		<-p.done
	})
	return p, nil
}

// finish waits for the process and returns its result. the exit code of a
// process that exited on its own is a result. a timeout, a termination by a
// signal, and an I/O error are harness failures, returned as an error.
func (p *process) finish() (result, error) {
	<-p.done
	p.cancel()
	err := p.err
	r := result{args: p.args, stdout: p.stdout.String(), stderr: p.stderr.String()}
	streams := fmt.Sprintf("\nstdout: %q\nstderr: %q", r.stdout, r.stderr)
	if p.killed.Load() {
		return r, fmt.Errorf("%s: did not exit within %v%s", p.name, p.timeout, streams)
	}
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		r.code = exitErr.ExitCode()
		if r.code < 0 {
			return r, fmt.Errorf("%s: did not exit normally: %w%s", p.name, err, streams)
		}
	case err != nil:
		return r, fmt.Errorf("%s: %w%s", p.name, err, streams)
	}
	return r, nil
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

// decodeJSON decodes stdout into v. stdout must be exactly one JSON value,
// optionally surrounded by white space, with nothing else before or after.
func decodeJSON(stdout string, v any) error {
	// json.Unmarshal rejects empty input and anything after the first value.
	return json.Unmarshal([]byte(stdout), v)
}

// errorf reports a failed expectation with the command and its output.
func (r result) errorf(t testing.TB, format string, args ...any) {
	t.Helper()
	t.Errorf("erga %s: %s\nexit code: %d\nstdout: %q\nstderr: %q",
		strings.Join(r.args, " "), fmt.Sprintf(format, args...), r.code, r.stdout, r.stderr)
}

func (r result) wantCode(t testing.TB, want int) {
	t.Helper()
	if r.code != want {
		r.errorf(t, "exit code = %d, want %d", r.code, want)
	}
}

// wantStdout checks that standard output contains each of want. with no
// want, standard output must be empty.
func (r result) wantStdout(t testing.TB, want ...string) {
	t.Helper()
	wantOutput(t, r, "stdout", r.stdout, want)
}

// wantStderr checks that standard error contains each of want. with no want,
// standard error must be empty.
func (r result) wantStderr(t testing.TB, want ...string) {
	t.Helper()
	wantOutput(t, r, "stderr", r.stderr, want)
}

func wantOutput(t testing.TB, r result, stream, got string, want []string) {
	t.Helper()
	if len(want) == 0 && got != "" {
		r.errorf(t, "%s is not empty", stream)
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			r.errorf(t, "%s does not contain %q", stream, w)
		}
	}
}

// wantJSON decodes standard output into v. it fails the test unless
// standard output is exactly one JSON value.
func (r result) wantJSON(t testing.TB, v any) {
	t.Helper()
	if err := decodeJSON(r.stdout, v); err != nil {
		r.errorf(t, "stdout is not exactly one JSON value: %v", err)
	}
}
