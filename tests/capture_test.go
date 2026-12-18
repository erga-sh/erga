package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCaptureManualCLI(t *testing.T) {
	t.Parallel()
	opts := options{dir: t.TempDir()}
	r := ergaWith(t, opts, "capture", "--agent", "generic", "--latest", "--json")
	r.wantCode(t, 3)
	r.wantStdout(t)
	r.wantStderr(t, "no erga repository found")
	r = ergaWith(t, opts, "capture", "--agent", "unknown", "--latest")
	r.wantCode(t, 2)
	r.wantStdout(t)
	r.wantStderr(t, "unknown adapter")
	r = ergaWith(t, opts, "capture", "--agent", "generic", "--latest", "--session", "run")
	r.wantCode(t, 2)
	r.wantStdout(t)
	r.wantStderr(t, "usage: erga capture")
	initForConfig(t, opts)
	r = ergaWith(t, opts, "capture", "--agent", "generic", "--latest", "--json")
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "does not support capture")
}

func TestClaudeCodeCaptureLatest(t *testing.T) {
	opts := agentProject(t)
	project, err := filepath.EvalSymlinks(opts.dir)
	if err != nil {
		t.Fatal(err)
	}
	config := t.TempDir()
	const vendorID = "10000000-0000-4000-8000-000000000001"
	folder := regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(project, "-")
	source := filepath.Join(config, "projects", folder, vendorID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
		t.Fatal(err)
	}
	quote := func(path string) string {
		b, err := json.Marshal(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b[1 : len(b)-1])
	}
	input := readFixture(t, filepath.Join("fixtures", "claude-code", "normal", "source", "projects", "PROJECT", vendorID+".jsonl"))
	input = strings.NewReplacer("PROJECT_CHILD", quote(filepath.Join(project, "child")), "PROJECT", quote(project)).Replace(input)
	writeFixture(t, source, input)
	bin := t.TempDir()
	probe := "claude"
	if runtime.GOOS == "windows" {
		probe += ".exe"
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, probe), binary, 0700); err != nil {
		t.Fatal(err)
	}
	opts.env = append(opts.env, "CLAUDE_CONFIG_DIR="+config, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	capture := func(args ...string) result {
		return ergaWith(t, opts, append([]string{"capture", "--agent", "claude-code", "--latest"}, args...)...)
	}
	type revision struct {
		ID, Revision string
		Changed      bool
	}
	firstResult := capture("--keep-raw", "--json")
	firstResult.wantCode(t, 0)
	var first revision
	firstResult.wantJSON(t, &first)
	if first.ID == "" || !first.Changed {
		t.Fatalf("first capture: %+v", first)
	}
	current := filepath.Join(project, ".erga", "sessions", first.ID)
	normalized := filepath.Join(current, "normalized", first.Revision+".jsonl")
	before := readFixture(t, normalized)
	if !strings.Contains(before, `"model":"example-model"`) || !strings.Contains(before, `"agent_version":"2.1.332"`) {
		t.Fatal("missing verified-profile attribution")
	}
	raw, err := filepath.Glob(filepath.Join(current, "raw", "*"))
	if err != nil || len(raw) != 1 || readFixture(t, raw[0]) != input {
		t.Fatal("raw capture differs from the vendor prefix")
	}
	if readFixture(t, source) != input {
		t.Fatal("capture changed the vendor file")
	}
	broken := input + `{"type":"relocated","relocatedCwd":"PRIVATE_FIXTURE_MARKER"}` + "\n"
	writeFixture(t, source, broken)
	failure := capture("--json")
	failure.wantCode(t, 1)
	failure.wantStdout(t)
	if !strings.Contains(failure.stderr, "claude-code") || strings.Contains(failure.stderr, "PRIVATE_FIXTURE_MARKER") {
		t.Fatalf("unexpected diagnostic: %q", failure.stderr)
	}
	if readFixture(t, normalized) != before || readFixture(t, source) != broken {
		t.Fatal("failed capture changed a stored or vendor revision")
	}
	writeFixture(t, source, input+`{"type":"future-kind"}`+"\n")
	retry := capture("--json")
	retry.wantCode(t, 0)
	var repeated revision
	retry.wantJSON(t, &repeated)
	if repeated.ID != first.ID || repeated.Revision != first.Revision || repeated.Changed {
		t.Fatalf("repeat capture: %+v", repeated)
	}
	// A newer run from another release is reported, not skipped. Other runs
	// stay selectable by id.
	const otherID = "30000000-0000-4000-8000-000000000003"
	other := filepath.Join(filepath.Dir(source), otherID+".jsonl")
	writeFixture(t, other, strings.ReplaceAll(strings.ReplaceAll(input, vendorID, otherID), `"version":"2.1.332"`, `"version":"2.1.400"`))
	rejected := capture("--json")
	rejected.wantCode(t, 1)
	rejected.wantStdout(t)
	rejected.wantStderr(t, "claude-code: unsupported format")
	named := ergaWith(t, opts, "capture", "--agent", "claude-code", "--session", vendorID, "--json")
	named.wantCode(t, 0)
	var selected revision
	named.wantJSON(t, &selected)
	if selected.ID != first.ID || selected.Changed {
		t.Fatalf("named capture: %+v", selected)
	}
	byID := ergaWith(t, opts, "capture", "--agent", "claude-code", "--session", otherID)
	byID.wantCode(t, 1)
	byID.wantStderr(t, "claude-code: unsupported format")
	older := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(other, older, older); err != nil {
		t.Fatal(err)
	}
	capture().wantCode(t, 0)
	// A newer run whose opening record has no readable timestamp cannot be
	// placed by its start. --latest fails on it instead of picking the older
	// run, and nothing is recorded (#121).
	const undatedID = "40000000-0000-4000-8000-000000000004"
	undated := filepath.Join(filepath.Dir(source), undatedID+".jsonl")
	opening, rest, _ := strings.Cut(strings.ReplaceAll(input, vendorID, undatedID), "\n")
	newer := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	catalog := filepath.Join(project, ".erga", "sessions", "catalog.json")
	recorded := readFixture(t, catalog)
	for _, stamp := range []string{``, `"timestamp":"PRIVATE_FIXTURE_MARKER",`} {
		writeFixture(t, undated, strings.Replace(opening, `"timestamp":"2026-12-01T10:00:00+01:00",`, stamp, 1)+"\n"+rest)
		if err := os.Chtimes(undated, newer, newer); err != nil {
			t.Fatal(err)
		}
		undatedLatest := capture("--json")
		undatedLatest.wantCode(t, 1)
		undatedLatest.wantStdout(t)
		undatedLatest.wantStderr(t, "claude-code: invalid origin")
		if strings.Contains(undatedLatest.stderr, "PRIVATE_FIXTURE_MARKER") {
			t.Fatalf("diagnostic leaked content: %q", undatedLatest.stderr)
		}
		if readFixture(t, normalized) != before || readFixture(t, catalog) != recorded {
			t.Fatal("failed capture changed a stored session")
		}
	}
	ergaWith(t, opts, "capture", "--agent", "claude-code", "--session", vendorID).wantCode(t, 0)
}
