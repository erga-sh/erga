package tests

import (
	"os"
	"testing"
)

func TestCommands(t *testing.T) {
	t.Parallel()
	help := []string{"usage: erga ", "\n  help ", "\n  version ", "\n  init ", "\n  config "}
	tests := []struct {
		name   string
		args   []string
		code   int
		stdout []string // substrings of standard output; none means it is empty
		stderr []string // substrings of standard error; none means it is empty
	}{
		{"version", []string{"version"}, 0, []string{"erga dev\n"}, nil},
		{"--version", []string{"--version"}, 0, []string{"erga dev\n"}, nil},
		{"no arguments shows help", nil, 0, help, nil},
		{"help", []string{"help"}, 0, help, nil},
		{"--help", []string{"--help"}, 0, help, nil},
		{"help for a command", []string{"help", "version"}, 0, []string{"usage: erga version"}, nil},
		{"init help", []string{"help", "init"}, 0, []string{"usage: erga init", "--title", "--no-exclude"}, nil},
		{"config help", []string{"config", "--help"}, 0, []string{"usage: erga config", "--list"}, nil},
		{"init with extra arguments", []string{"init", "one", "two"}, 2, nil, []string{"usage: erga init"}},
		{"init with missing title", []string{"init", "--title"}, 2, nil, []string{"usage: erga init"}},
		{"config without arguments", []string{"config"}, 2, nil, []string{"usage: erga config"}},
		{"config list with a key", []string{"config", "--list", "user.name"}, 2, nil, []string{"usage: erga config"}},
		{"config write with JSON", []string{"config", "user.name", "value", "--json"}, 2, nil, []string{"usage: erga config"}},
		{"unknown command is a usage error", []string{"nope"}, 2, nil, []string{`"nope" is not an erga command`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := erga(t, tt.args...)
			r.wantCode(t, tt.code)
			r.wantStdout(t, tt.stdout...)
			r.wantStderr(t, tt.stderr...)
		})
	}
}

func TestVersionJSON(t *testing.T) {
	t.Parallel()
	r := erga(t, "version", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t)
	var got map[string]any
	r.wantJSON(t, &got)
	for _, key := range []string{"version", "commit", "go"} {
		if _, ok := got[key]; !ok {
			t.Errorf("erga version --json: no %q field\nstdout: %q", key, r.stdout)
		}
	}
	if got["version"] != "dev" {
		t.Errorf("erga version --json: version = %v, want %q", got["version"], "dev")
	}
}

// TestDoesNotReadStandardInput runs erga with standard input connected to a
// pipe that is never closed. a command that waited for input would hang and
// fail with the harness timeout instead of exiting.
func TestDoesNotReadStandardInput(t *testing.T) {
	t.Parallel()
	stdin, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = w.Close()
	})
	r := ergaWith(t, options{stdinFile: stdin}, "version")
	r.wantCode(t, 0)
	r.wantStdout(t, "erga dev\n")
}

// TestStandardInputData runs erga with more data on standard input than a
// pipe holds, which erga does not read. erga must still exit, and the harness
// must not stall.
func TestStandardInputData(t *testing.T) {
	t.Parallel()
	data := make([]byte, 1<<18)
	r := ergaWith(t, options{stdin: string(data)}, "version")
	r.wantCode(t, 0)
	r.wantStdout(t, "erga dev\n")
	r.wantStderr(t)
}

// TestConcurrentProcesses starts several erga processes in one directory
// before waiting for any of them, so that they overlap without sleeps. no
// command takes the repository lock yet, so this checks results and cleanup
// only. tests for commands that write a repository follow the same pattern
// and also check contention: see README.md.
func TestConcurrentProcesses(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	procs := make([]*process, 8)
	for i := range procs {
		procs[i] = start(t, options{dir: dir}, "version")
	}
	for _, p := range procs {
		r := p.wait(t)
		r.wantCode(t, 0)
		r.wantStdout(t, "erga dev\n")
		r.wantStderr(t)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("erga version left %d entries in the working directory, want none", len(entries))
	}
}
