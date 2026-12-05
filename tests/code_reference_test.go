package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// codeReferences returns the code object that status reports for the current
// state, and the code objects that show and log report for HEAD.
func codeReferences(t *testing.T, opts options) (status, show, log any) {
	t.Helper()
	status = statusJSON(t, opts)["code"]
	r := ergaWith(t, opts, "show", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t)
	var shown map[string]any
	r.wantJSON(t, &shown)
	var ok bool
	if show, ok = shown["code"]; !ok {
		r.errorf(t, "show --json has no code field")
	}
	r = ergaWith(t, opts, "log", "--json", "-n", "1")
	r.wantCode(t, 0)
	r.wantStderr(t)
	var entries []map[string]any
	r.wantJSON(t, &entries)
	if len(entries) != 1 {
		r.errorf(t, "log --json -n 1 returned %d entries", len(entries))
		return status, show, nil
	}
	if log, ok = entries[0]["code"]; !ok {
		r.errorf(t, "log --json entry has no code field")
	}
	return status, show, log
}

// TestCodeReferenceAgreement covers every combination of recoverable and
// available, and requires status, show, and log to report the same code
// reference object for the same code state.
func TestCodeReferenceAgreement(t *testing.T) {
	f := newCommitFixture(t)
	source := func(args ...string) string {
		t.Helper()
		return f.gitCommand(t, exec.Command(f.git, args...))
	}
	source("init", "--initial-branch=source")
	writeCommitFixtureFile(t, filepath.Join(f.opts.dir, ".git", "info", "exclude"), []byte(".erga/\n"))
	f.add(t, "-A")

	var base any
	check := func(name string, dirty, recoverable, available bool) {
		t.Helper()
		f.commit(t, name, "--allow-empty").wantCode(t, 0)
		roots := []any{}
		if base != nil {
			roots = append(roots, base)
		}
		want := map[string]any{
			"commit": base, "branch": "source", "snapshot": nil, "path": ".",
			"remotes": []any{}, "roots": roots,
			"dirty": dirty, "recoverable": recoverable, "available": available,
		}
		status, show, log := codeReferences(t, f.opts)
		for _, got := range []struct {
			command string
			code    any
		}{{"status", status}, {"show", show}, {"log", log}} {
			if !reflect.DeepEqual(got.code, want) {
				t.Errorf("%s: %s code = %#v, want %#v", name, got.command, got.code, want)
			}
		}
	}

	// no code commit yet: nothing is referenced, so nothing is available.
	check("clean unborn", false, true, false)
	dirty := filepath.Join(f.opts.dir, "dirty.txt")
	writeCommitFixtureFile(t, dirty, []byte("dirty\n"))
	check("dirty unborn", true, false, false)

	writeCommitFixtureFile(t, filepath.Join(f.opts.dir, "source.txt"), []byte("code\n"))
	source("add", "source.txt")
	source("-c", "user.name=Code Author", "-c", "user.email=code@example.com", "commit", "-m", "source")
	base = strings.TrimSpace(source("rev-parse", "HEAD"))
	// the base commit exists, but the uncommitted change was not recorded.
	check("dirty with commit", true, false, true)
	if err := os.Remove(dirty); err != nil {
		t.Fatal(err)
	}
	check("clean with commit", false, true, true)
}

// TestLogCodeReferenceAbsent checks that history without a code reference
// needs no Git executable and reports a null reference in JSON.
func TestLogCodeReferenceAbsent(t *testing.T) {
	f := newCommitFixture(t)
	f.add(t, "-A")
	f.commit(t, "no code").wantCode(t, 0)
	f.opts.env = []string{"PATH=" + t.TempDir()}
	for _, command := range []string{"log", "show"} {
		r := ergaWith(t, f.opts, command)
		r.wantCode(t, 0)
		r.wantStdout(t, "no code")
		r.wantStderr(t)
	}
	r := ergaWith(t, f.opts, "log", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t)
	var entries []map[string]any
	r.wantJSON(t, &entries)
	if len(entries) != 1 {
		r.errorf(t, "log --json returned %d entries", len(entries))
		return
	}
	if code, ok := entries[0]["code"]; !ok || code != nil {
		r.errorf(t, "log code = %#v (present %t), want null", code, ok)
	}
	r = ergaWith(t, f.opts, "show", "--json")
	r.wantCode(t, 0)
	var shown map[string]any
	r.wantJSON(t, &shown)
	if code, ok := shown["code"]; !ok || code != nil {
		r.errorf(t, "show code = %#v (present %t), want null", code, ok)
	}
}
