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
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// timeout bounds every erga process. a command that hangs, for example
// because it waits for input, fails the test instead of blocking it.
const timeout = time.Minute

// ergaPkg is the package of the erga binary under test.
const ergaPkg = "github.com/erga-sh/erga/cmd/erga"

var (
	// binDir is the temporary directory for the binary, created by TestMain.
	binDir string

	buildOnce sync.Once
	ergaPath  string
	buildErr  error
)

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
	binDir = dir
	return m.Run()
}

// binary returns the erga binary, building it once on first use.
//
// go test caches a result by the test binary and by the files the test
// opens while it runs. this package does not import the CLI, and the build
// runs in a separate process, so the build happens inside m.Run, where
// opened files are recorded, and opens the build inputs itself. a change to
// the CLI then invalidates cached results.
func binary(t testing.TB) string {
	t.Helper()
	buildOnce.Do(func() { ergaPath, buildErr = build(binDir) })
	if buildErr != nil {
		t.Fatalf("building erga: %v", buildErr)
	}
	return ergaPath
}

func build(dir string) (string, error) {
	name := "erga"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	// go test puts its own go command first in PATH.
	if out, err := exec.Command("go", "build", "-o", path, ergaPkg).CombinedOutput(); err != nil {
		return "", fmt.Errorf("%w\n%s", err, out)
	}
	inputs, err := buildInputs()
	if err != nil {
		return "", err
	}
	for _, in := range inputs {
		// opening is enough: go test records the path and hashes its
		// metadata, or a directory's listing. a missing file is recorded too.
		if f, err := os.Open(in); err == nil {
			_ = f.Close()
		}
	}
	return path, nil
}

// buildInputs lists what the erga binary is built from in erga's own module:
// the directory of each package, embedded files, go.mod, and go.sum.
// go.mod and go.sum pin the standard library's and dependencies' versions.
func buildInputs() ([]string, error) {
	out, err := exec.Command("go", "list", "-deps", "-json=Dir,EmbedFiles,Module", ergaPkg).Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, fmt.Errorf("go list: %w\n%s", err, exitErr.Stderr)
		}
		return nil, fmt.Errorf("go list: %w", err)
	}
	type module struct {
		Main  bool
		Dir   string
		GoMod string
	}
	var inputs []string
	var mod *module
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var pkg struct {
			Dir        string
			EmbedFiles []string
			Module     *module
		}
		if err := dec.Decode(&pkg); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}
		if pkg.Module == nil || !pkg.Module.Main {
			continue
		}
		mod = pkg.Module
		inputs = append(inputs, pkg.Dir)
		for _, f := range pkg.EmbedFiles {
			inputs = append(inputs, filepath.Join(pkg.Dir, f))
		}
	}
	if mod == nil {
		return nil, fmt.Errorf("go list: no package of the main module in %s", ergaPkg)
	}
	return append(inputs, mod.GoMod, filepath.Join(mod.Dir, "go.sum")), nil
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
	// build first: the timeout bounds erga, not the one-time build, which
	// parallel tests may also wait for.
	path := binary(t)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	p := &process{args: args, ctx: ctx, cancel: cancel}
	p.cmd = exec.CommandContext(ctx, path, args...)
	p.cmd.Dir = dir
	p.cmd.Env = environ(t.TempDir(), opts.env)
	switch {
	case opts.stdin != "" && opts.stdinFile != nil:
		cancel()
		t.Fatalf("erga %s: options set both stdin and stdinFile", strings.Join(args, " "))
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
