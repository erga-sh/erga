package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func run(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = Run(args, &out, &errOut)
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
		{"version with unknown flag", []string{"version", "--nope"}, ExitUsage, "", "flag provided but not defined"},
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
	code, stdout, stderr := run("version", "--json")
	if code != ExitOK {
		t.Fatalf("exit code = %d, want %d (stderr: %q)", code, ExitOK, stderr)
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
