package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
)

func run(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, nil, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"no arguments shows overview", nil, ExitOK, "commands:", ""},
		{"--help shows overview", []string{"--help"}, ExitOK, "commands:", ""},
		{"help shows overview", []string{"help"}, ExitOK, "commands:", ""},
		{"help for a command", []string{"help", "version"}, ExitOK, "usage: erga version", ""},
		{"command --help", []string{"version", "--help"}, ExitOK, "usage: erga version", ""},
		{"help for unknown command", []string{"help", "nope"}, ExitUsage, "", "not an erga command"},
		{"help with too many arguments", []string{"help", "a", "b"}, ExitUsage, "", "usage: erga help"},
		{"version", []string{"version"}, ExitOK, "erga dev\n", ""},
		{"--version", []string{"--version"}, ExitOK, "erga dev\n", ""},
		{"version with extra argument", []string{"version", "extra"}, ExitUsage, "", "usage: erga version"},
		{"version with unknown flag", []string{"version", "--nope"}, ExitUsage, "", "usage: erga version [--json]"},
		{"version rejects a flag after an argument", []string{"version", "extra", "--nope"}, ExitUsage, "", "unknown flag"},
		{"help rejects unknown flags", []string{"help", "--nope"}, ExitUsage, "", "usage: erga help [<command>]"},
		{"help after positional", []string{"help", "version", "--help"}, ExitOK, "usage: erga help", ""},
		{"help after separator is positional", []string{"version", "--", "--help"}, ExitUsage, "", "usage: erga version [--json]"},
		{"missing -C value", []string{"-C"}, ExitUsage, "", "usage: erga [-C <path>]"},
		{"unknown command", []string{"nope"}, ExitUsage, "", `"nope" is not an erga command`},
		{"unknown option", []string{"--nope"}, ExitUsage, "", `unknown option "--nope"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := run(tt.args...)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d (stderr: %q)", code, tt.wantCode, stderr)
			}
			if !strings.Contains(stdout, tt.wantStdout) {
				t.Errorf("stdout = %q, want it to contain %q", stdout, tt.wantStdout)
			}
			if tt.wantStdout == "" && stdout != "" {
				t.Errorf("stdout = %q, want empty", stdout)
			}
			if !strings.Contains(stderr, tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr, tt.wantStderr)
			}
			if tt.wantStderr == "" && stderr != "" {
				t.Errorf("stderr = %q, want empty", stderr)
			}
		})
	}
}

func TestVersionJSON(t *testing.T) {
	code, stdout, stderr := run("version", "--json=false", "--json")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %q)", code, ExitOK, stderr)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, stdout)
	}
	for _, key := range []string{"version", "commit", "go"} {
		if _, ok := got[key]; !ok {
			t.Errorf("JSON output has no %q field: %s", key, stdout)
		}
	}
	if got["version"] != Version {
		t.Errorf("version = %q, want %q", got["version"], Version)
	}
}

func TestRunChangeDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ERGA_DIR", "absent-erga-dir")
	code, stdout, stderr := run("-C", dir, "version")
	if code != ExitOK || stdout != "erga "+Version+"\n" || stderr != "" {
		t.Fatalf("version: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, "missing"), file} {
		code, stdout, stderr := run("-C", path, "version")
		if code != ExitFailure || stdout != "" || !strings.Contains(stderr, "-C") {
			t.Errorf("-C %q: exit %d, stdout %q, stderr %q", path, code, stdout, stderr)
		}
	}
}

func TestParseInvocationWithoutWorkingDirectory(t *testing.T) {
	target := t.TempDir()
	t.Setenv("ERGA_DIR", "relative")
	getwd := func() (string, error) { return "", os.ErrNotExist }
	for _, args := range [][]string{
		{"version"}, {"help"}, {"--help"}, {"-C", target, "version"},
	} {
		if _, _, err := parseInvocation(args, getwd); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
	_, _, err := parseInvocation([]string{"-C", "relative", "version"}, getwd)
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("relative -C: got %v, want missing working directory error", err)
	}
}

func TestParseInvocation(t *testing.T) {
	dir := t.TempDir()
	next := filepath.Join(dir, "next")
	if err := os.Mkdir(next, 0o700); err != nil {
		t.Fatal(err)
	}
	before, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("NO_COLOR", "")
	for _, tt := range []struct {
		name, env string
		set       bool
	}{
		{"relative override", "custom", true},
		{"absolute override", dir, true},
		{"empty override", "", true},
		{"no override", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("ERGA_DIR", tt.env)
			if !tt.set {
				if err := os.Unsetenv("ERGA_DIR"); err != nil {
					t.Fatal(err)
				}
			}
			in, rest, err := parseInvocation([]string{"-C", dir, "-C", "next", "version"}, os.Getwd)
			if err != nil {
				t.Fatal(err)
			}
			startDir, ergaDir, err := in.repositoryPaths()
			if err != nil {
				t.Fatal(err)
			}
			// Compare paths using SameFile because the temporary directory can
			// be reached through a symlink on macOS.
			got, err := os.Stat(startDir)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.Stat(next)
			if err != nil {
				t.Fatal(err)
			}
			if !os.SameFile(got, want) || strings.Join(rest, " ") != "version" {
				t.Fatalf("directory = %q, remaining args = %q", startDir, rest)
			}
			wantErgaDir := tt.env
			if tt.name == "relative override" {
				wantErgaDir = filepath.Join(startDir, tt.env)
			}
			if ergaDir != wantErgaDir || in.ergaDirSet != tt.set {
				t.Errorf("ERGA_DIR = %q, %t; want %q, %t", ergaDir, in.ergaDirSet, wantErgaDir, tt.set)
			}
			if !in.noColor {
				t.Error("NO_COLOR is set but color is enabled")
			}
		})
	}
	after, err := os.Getwd()
	if err != nil || after != before {
		t.Errorf("current directory changed from %q to %q (%v)", before, after, err)
	}
}

func TestParseCommandFlags(t *testing.T) {
	flags := newCommandFlags("log")
	count := flags.IntP("max-count", "n", 0, "number of commits")
	sessions := flags.StringArray("session", nil, "linked session")
	args := []string{"main", "-n", "3", "--session", "a,b", "-n5", "--session=c", "--", "--path", "-h"}
	if err := parseCommandFlags(flags, args); err != nil {
		t.Fatal(err)
	}
	if *count != 5 || strings.Join(*sessions, "|") != "a,b|c" || strings.Join(flags.Args(), " ") != "main --path -h" {
		t.Errorf("count = %d, sessions = %q, args = %q", *count, *sessions, flags.Args())
	}

	flags = newCommandFlags("log")
	flags.IntP("max-count", "n", 0, "number of commits")
	if got := exitCode(parseCommandFlags(flags, []string{"main", "-n"})); got != ExitUsage {
		t.Errorf("missing value exit code = %d, want %d", got, ExitUsage)
	}
}

func TestExitCode(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want int
	}{
		{"success", nil, 0},
		{"locked", fmt.Errorf("commit: %w", storage.ErrLocked), 1},
		{"missing commit", fmt.Errorf("commit: %w", storage.ErrNotFound), 1},
		{"missing ref", fmt.Errorf("ref: %w", storage.ErrNotFound), 1},
		{"missing file", fmt.Errorf("read: %w", os.ErrNotExist), 1},
		{"usage", fmt.Errorf("flag: %w", usageError("missing argument")), 2},
		{"missing repository", fmt.Errorf("open: %w", storage.ErrRepositoryNotFound), 3},
		{"other failure", errors.New("failed"), 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := exitCode(tt.err); got != tt.want {
				t.Errorf("exit code = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestStdinIsTerminal(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := errors.Join(reader.Close(), writer.Close()); err != nil {
			t.Error(err)
		}
	})
	if (invocation{stdin: reader}).stdinIsTerminal() || (invocation{}).stdinIsTerminal() {
		t.Fatal("pipe or absent stdin detected as a terminal")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestJSONWriteFailure(t *testing.T) {
	var stderr bytes.Buffer
	code := Run([]string{"version", "--json"}, nil, failingWriter{}, &stderr)
	if code != ExitFailure || !strings.Contains(stderr.String(), io.ErrClosedPipe.Error()) {
		t.Fatalf("exit %d, stderr %q", code, stderr.String())
	}
}
