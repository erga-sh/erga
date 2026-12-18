package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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

// claudeCodeProject prepares an erga project with a Claude Code store holding
// the normal fixture as run claudeRunID. It returns the physical project root, the
// transcript path, and the fixture with the given origin substituted.
func claudeCodeProject(t *testing.T) (opts options, project, source string, transcript func(origin string) string) {
	t.Helper()
	opts = agentProject(t)
	var err error
	project, err = filepath.EvalSymlinks(opts.dir)
	if err != nil {
		t.Fatal(err)
	}
	config := t.TempDir()
	folder := regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(project, "-")
	source = filepath.Join(config, "projects", folder, claudeRunID+".jsonl")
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
	template := readFixture(t, filepath.Join("fixtures", "claude-code", "normal", "source", "projects", "PROJECT", claudeRunID+".jsonl"))
	transcript = func(origin string) string {
		return strings.NewReplacer("PROJECT_CHILD", quote(filepath.Join(origin, "child")), "PROJECT", quote(origin)).Replace(template)
	}
	writeFixture(t, source, transcript(project))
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
	return opts, project, source, transcript
}

const claudeRunID = "10000000-0000-4000-8000-000000000001"

func TestClaudeCodeCaptureLatest(t *testing.T) {
	opts, project, source, transcript := claudeCodeProject(t)
	input := transcript(project)
	const vendorID = claudeRunID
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

// A run whose first cwd is not exactly the project root, such as one started
// through a symlink alias, is not associated with the project, so neither
// --latest nor --session captures it. When it is newer than every valid run,
// --latest fails instead of falling back to an older run, and nothing is
// published (#149).
func TestClaudeCodeCaptureLatestSymlinkAlias(t *testing.T) {
	opts, project, source, transcript := claudeCodeProject(t)
	links := t.TempDir()
	alias := filepath.Join(links, "alias")
	if err := os.Symlink(project, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	dir := filepath.Dir(source)
	// run stores a run that opens at start and was last modified at modified.
	run := func(id, origin string, start, modified time.Time) {
		t.Helper()
		path := filepath.Join(dir, id+".jsonl")
		data := strings.ReplaceAll(transcript(origin), claudeRunID, id)
		writeFixture(t, path, strings.ReplaceAll(data, "2026-12-01T10:00:00+01:00", start.Format(time.RFC3339)))
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	// The valid run opens at the fixture's timestamp.
	valid := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	if err := os.Chtimes(source, valid, valid); err != nil {
		t.Fatal(err)
	}
	const aliasID = "20000000-0000-4000-8000-000000000002"
	newer := valid.Add(24 * time.Hour)
	run(aliasID, alias, newer, newer)
	sessions := filepath.Join(project, ".erga", "sessions")
	published := func() []string {
		t.Helper()
		entries, err := os.ReadDir(sessions)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}
	latest := func(args ...string) result {
		return ergaWith(t, opts, append([]string{"capture", "--agent", "claude-code", "--latest"}, args...)...)
	}
	contentFree := func(r result) {
		t.Helper()
		for _, private := range []string{links, project, os.Getenv("HOME"), "demo prompt"} {
			if private != "" && strings.Contains(r.stderr, private) {
				t.Fatalf("diagnostic leaked %q: %q", private, r.stderr)
			}
		}
	}

	// A newer alias run and an older valid run: fail and publish nothing.
	before := published()
	failed := latest("--json")
	failed.wantCode(t, 1)
	failed.wantStdout(t)
	failed.wantStderr(t, "claude-code: newest run did not start at the project root")
	contentFree(failed)
	if got := published(); !slices.Equal(got, before) {
		t.Fatalf("failed capture published %v, had %v", got, before)
	}

	// --session is unchanged: the valid run is captured by id, and the alias
	// run is not an adapter session of the project.
	type revision struct {
		ID, Revision string
		Changed      bool
	}
	named := ergaWith(t, opts, "capture", "--agent", "claude-code", "--session", claudeRunID, "--json")
	named.wantCode(t, 0)
	var byID revision
	named.wantJSON(t, &byID)
	if byID.ID == "" || !byID.Changed {
		t.Fatalf("named capture: %+v", byID)
	}
	byAlias := ergaWith(t, opts, "capture", "--agent", "claude-code", "--session", aliasID)
	byAlias.wantCode(t, 1)
	byAlias.wantStderr(t, "no matching adapter session")
	contentFree(byAlias)
	recorded := published()
	failed = latest()
	failed.wantCode(t, 1)
	if got := published(); !slices.Equal(got, recorded) {
		t.Fatalf("failed capture published %v, had %v", got, recorded)
	}

	// An older alias run does not hide a newer valid run, even when it was
	// written to last: its opening timestamp orders it.
	run(aliasID, alias, valid.Add(-24*time.Hour), valid.Add(96*time.Hour))
	ok := latest("--json")
	ok.wantCode(t, 0)
	var picked revision
	ok.wantJSON(t, &picked)
	if picked.ID != byID.ID || picked.Revision != byID.Revision || picked.Changed {
		t.Fatalf("latest capture: %+v, want %+v", picked, byID)
	}

	// A newer session of an unrelated project lives under its own key and
	// does not block.
	other := t.TempDir()
	otherDir := filepath.Join(filepath.Dir(dir), "-other-project")
	if err := os.MkdirAll(otherDir, 0700); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(otherDir, "30000000-0000-4000-8000-000000000003.jsonl")
	writeFixture(t, unrelated, strings.ReplaceAll(transcript(other), claudeRunID, "30000000-0000-4000-8000-000000000003"))
	if err := os.Chtimes(unrelated, valid.Add(48*time.Hour), valid.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	latest().wantCode(t, 0)

	// A newer run of another directory whose key collides with the project's
	// cannot be told apart from an alias without resolving a transcript path,
	// so --latest fails by design. --session still captures the valid run.
	run("40000000-0000-4000-8000-000000000004", project+"-other", valid.Add(72*time.Hour), valid.Add(72*time.Hour))
	collided := latest()
	collided.wantCode(t, 1)
	collided.wantStderr(t, "claude-code: newest run did not start at the project root")
	contentFree(collided)
	ergaWith(t, opts, "capture", "--agent", "claude-code", "--session", claudeRunID).wantCode(t, 0)
}
