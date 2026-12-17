package tests

import (
	"encoding/json"
	"os"
	"os/exec"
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

func TestCaptureCodexSelectsBeforeCheckingFormat(t *testing.T) {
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
	const (
		supported = "00000000-0000-4000-8000-000000000083"
		old       = "00000000-0000-4000-8000-000000000084"
		child     = "00000000-0000-4000-8000-000000000085"
	)
	dir := filepath.Join("sessions", "2026", "12", "05")
	rollout := func(timestamp, id string) string { return "rollout-2026-12-05T" + timestamp + "-" + id + ".jsonl" }
	read := func(name string) string {
		t.Helper()
		path := filepath.Join("fixtures", "codex", name, "source", dir, rollout("10-00-00", supported))
		return strings.ReplaceAll(readFixture(t, path), `"@PROJECT@"`, string(projectJSON))
	}
	if err := os.MkdirAll(filepath.Join(home, dir), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(timestamp, id, data string) {
		t.Helper()
		writeCommitFixtureFile(t, filepath.Join(home, dir, rollout(timestamp, id)), []byte(data))
	}
	write("10-00-00", supported, read("metadata"))
	oldData := strings.ReplaceAll(read("unsupported-writer"), supported, old)
	write("09-00-00", old, strings.ReplaceAll(oldData, "T10:00:00Z", "T09:00:00Z"))
	childData := strings.Replace(read("metadata"), `"id":"`+supported+`"`, `"id":"`+child+`"`, 1)
	childData = strings.ReplaceAll(childData, "T10:00:00Z", "T08:00:00Z")
	childData = strings.Replace(childData, `"source":"cli"`, `"source":{"subagent":{"thread_spawn":{"parent_thread_id":"`+supported+`"}}}`, 1)
	write("08-00-00", child, childData)

	capture := func(args ...string) result {
		t.Helper()
		return ergaWith(t, f.opts, append([]string{"capture", "--agent", "codex"}, args...)...)
	}
	capture("--latest").wantCode(t, 0)
	capture("--session", supported).wantCode(t, 0)
	for _, id := range []string{old, child} {
		r := capture("--session", id)
		r.wantCode(t, 1)
		r.wantStderr(t, "unsupported codex rollout format")
	}

	if err := os.Remove(filepath.Join(home, dir, rollout("09-00-00", old))); err != nil {
		t.Fatal(err)
	}
	write("11-00-00", old, strings.ReplaceAll(oldData, "T10:00:00Z", "T11:00:00Z"))
	r := capture("--latest")
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "unsupported codex rollout format")
	capture("--session", supported).wantCode(t, 0)
}

func TestCaptureCodexLatestRejectsUnidentifiableNewestRollout(t *testing.T) {
	const olderID = "00000000-0000-4000-8000-000000000083"
	for _, id := range []string{`"private-invalid-id"`, `123`, `null`, `{"private":"id"}`, `["private-id"]`} {
		t.Run(id, func(t *testing.T) {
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
			dir := filepath.Join("sessions", "2026", "12", "05")
			if err := os.MkdirAll(filepath.Join(home, dir), 0700); err != nil {
				t.Fatal(err)
			}
			const olderFile = "rollout-2026-12-05T10-00-00-" + olderID + ".jsonl"
			const newerFile = "rollout-2026-12-05T11-00-00-00000000-0000-4000-8000-000000000084.jsonl"
			fixture := readFixture(t, filepath.Join("fixtures", "codex", "metadata", "source", dir, olderFile))
			older := strings.ReplaceAll(fixture, `"@PROJECT@"`, string(projectJSON))
			newer := strings.NewReplacer(`"id":"`+olderID+`"`, `"id":`+id, olderID, "private-invalid-id", "T10:00:00Z", "T11:00:00Z").Replace(older)
			writeCommitFixtureFile(t, filepath.Join(home, dir, olderFile), []byte(older))
			writeCommitFixtureFile(t, filepath.Join(home, dir, newerFile), []byte(newer))

			r := ergaWith(t, f.opts, "capture", "--agent", "codex", "--latest")
			r.wantCode(t, 1)
			r.wantStdout(t)
			r.wantStderr(t, "could not identify codex rollout")
			if strings.Contains(r.stderr, "private") || strings.Contains(r.stderr, newerFile) {
				t.Error("capture diagnostic exposed rollout data")
			}
			catalog := ergaWith(t, f.opts, "session", "list", "--json")
			catalog.wantCode(t, 0)
			catalog.wantStdout(t, "[]")
			ergaWith(t, f.opts, "capture", "--agent", "codex", "--session", olderID).wantCode(t, 0)
		})
	}
}

func TestCaptureCodexSelectsAssociatedUnambiguousRun(t *testing.T) {
	f := newCommitFixture(t)
	project, err := filepath.EvalSymlinks(f.opts.dir)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	f.opts.env = append(f.opts.env, "CODEX_HOME="+home)
	const (
		parentID    = "00000000-0000-4000-8000-000000000083"
		duplicateID = "00000000-0000-4000-8000-000000000084"
		nestedID    = "00000000-0000-4000-8000-000000000085"
		shadowID    = "00000000-0000-4000-8000-000000000086"
	)
	active := filepath.Join("sessions", "2026", "12", "05")
	rollout := func(timestamp, id string) string { return "rollout-2026-12-05T" + timestamp + "-" + id + ".jsonl" }
	fixture := readFixture(t, filepath.Join("fixtures", "codex", "metadata", "source", active, rollout("10-00-00", parentID)))
	write := func(dir, timestamp, id, origin string) {
		t.Helper()
		path := filepath.Join(home, dir, rollout(timestamp, id))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		originJSON, err := json.Marshal(origin)
		if err != nil {
			t.Fatal(err)
		}
		data := strings.NewReplacer(`"@PROJECT@"`, string(originJSON), parentID, id, "10:00:00", strings.ReplaceAll(timestamp, "-", ":")).Replace(fixture)
		writeCommitFixtureFile(t, path, []byte(data))
	}
	capture := func(args ...string) result {
		t.Helper()
		return ergaWith(t, f.opts, append([]string{"capture", "--agent", "codex"}, args...)...)
	}

	write(active, "10-00-00", parentID, project)
	nested := filepath.Join(project, "nested")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	write(active, "12-00-00", nestedID, nested)
	assertParentSelected := func() {
		t.Helper()
		latest := capture("--latest")
		latest.wantCode(t, 0)
		direct := capture("--session", parentID)
		direct.wantCode(t, 0)
		if strings.TrimPrefix(latest.stdout, "captured ") != strings.TrimPrefix(direct.stdout, "unchanged ") && latest.stdout != direct.stdout {
			t.Fatalf("latest selected %q, want %q", latest.stdout, direct.stdout)
		}
	}
	f.gitCommand(t, exec.Command(f.git, "-C", nested, "init"))
	assertParentSelected()
	if err := os.RemoveAll(filepath.Join(nested, ".git")); err != nil {
		t.Fatal(err)
	}
	ergaWith(t, options{dir: nested}, "init", "--no-exclude").wantCode(t, 0)
	assertParentSelected()

	write(active, "09-00-00", duplicateID, project)
	write("archived_sessions", "09-00-00", duplicateID, project)
	assertParentSelected()
	r := capture("--session", duplicateID)
	r.wantCode(t, 1)
	r.wantStderr(t, "ambiguous")
	// A duplicate from a nested repository still makes the identity ambiguous.
	write(active, "08-00-00", shadowID, project)
	write("archived_sessions", "08-00-00", shadowID, nested)
	r = capture("--session", shadowID)
	r.wantCode(t, 1)
	r.wantStderr(t, "ambiguous")

	write("archived_sessions", "11-00-00", duplicateID, project)
	r = capture("--latest")
	r.wantCode(t, 1)
	r.wantStderr(t, "ambiguous")
	capture("--session", parentID).wantCode(t, 0)
}
