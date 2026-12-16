package tests

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureCodexCLI(t *testing.T) {
	f := newCommitFixture(t)
	project, err := filepath.EvalSymlinks(f.opts.dir)
	if err != nil {
		t.Fatal(err)
	}
	projectJSON, err := json.Marshal(project)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	f.opts.env = append(f.opts.env, "CODEX_HOME="+home)
	const filename = "rollout-2026-12-05T10-00-00-00000000-0000-4000-8000-000000000083.jsonl"
	rel := filepath.Join("sessions", "2026", "12", "05", filename)
	source := filepath.Join(home, rel)
	if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
		t.Fatal(err)
	}
	data := func(name string) string {
		t.Helper()
		return strings.ReplaceAll(readFixture(t, filepath.Join("fixtures", "codex", name, "source", rel)), `"@PROJECT@"`, string(projectJSON))
	}
	capture := func() result {
		t.Helper()
		return ergaWith(t, f.opts, "capture", "--agent", "codex", "--latest", "--json")
	}
	captureID := func() string {
		t.Helper()
		r := capture()
		r.wantCode(t, 0)
		r.wantStderr(t)
		var output struct {
			ID string `json:"id"`
		}
		r.wantJSON(t, &output)
		return output.ID
	}

	writeCommitFixtureFile(t, source, []byte(data("metadata")))
	id := captureID()
	f.add(t, "task.json", "task.md")
	f.commit(t, "metadata checkpoint").wantCode(t, 0)
	if log := f.runGit(t, "log", "-1", "--format=%B"); !strings.Contains(log, "Erga-Agent: codex/0.174.0\n") {
		t.Fatalf("metadata trailer missing from %q", log)
	}

	legacy := data("legacy")
	writeCommitFixtureFile(t, source, []byte(legacy))
	if got := captureID(); got != id {
		t.Fatalf("append changed session id from %q to %q", id, got)
	}
	f.commit(t, "ordinary checkpoint", "--allow-empty").wantCode(t, 0)
	if log := f.runGit(t, "log", "-1", "--format=%B"); !strings.Contains(log, "Erga-Agent: codex\n") {
		t.Fatalf("ordinary trailer missing from %q", log)
	}
	if got := readFixture(t, source); got != legacy {
		t.Fatal("capture changed the vendor file")
	}
	catalog := func() string {
		t.Helper()
		r := ergaWith(t, f.opts, "session", "list", "--json")
		r.wantCode(t, 0)
		return r.stdout
	}
	before := catalog()
	writeCommitFixtureFile(t, source, []byte(legacy+"{invalid}\n"))
	r := capture()
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "codex-rollout-jsonl/1")
	if after := catalog(); after != before {
		t.Fatal("malformed source changed the catalog")
	}

	archive := filepath.Join(home, "archived_sessions", filename)
	if err := os.Mkdir(filepath.Dir(archive), 0700); err != nil {
		t.Fatal(err)
	}
	writeCommitFixtureFile(t, source, []byte(legacy))
	if err := os.Rename(source, archive); err != nil {
		t.Fatal(err)
	}
	if got := captureID(); got != id {
		t.Fatalf("archive changed session id from %q to %q", id, got)
	}
}
