package tests

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type sessionFixture struct {
	ID, Revision string
}

// Capture is not wired into the binary yet. Install synthetic revisions and
// their catalog entries through the filesystem, as an external fixture.
func (f commitFixture) session(t *testing.T, number int, version, model string, pending bool) sessionFixture {
	t.Helper()
	id := fmt.Sprintf("s_%026d", number)
	dir := filepath.Join(filepath.Dir(f.work), "sessions")
	data, err := os.ReadFile(filepath.Join(f.work, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	var task struct{ ID string }
	if err := json.Unmarshal(data, &task); err != nil {
		t.Fatal(err)
	}
	header, err := json.Marshal(map[string]string{
		"type": "session", "version": "0.1", "id": id, "agent": "codex", "vendor_format": "test/1",
		"project": f.opts.dir, "agent_version": version, "model": model,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The codec omits empty optional fields.
	content := string(header) + "\n" + `{"type":"event","seq":1,"kind":"message","role":"user","text":"session text stays local"}` + "\n"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	idDir := filepath.Join(dir, id)
	normalDir := filepath.Join(idDir, "normalized")
	if err := os.MkdirAll(normalDir, 0700); err != nil {
		t.Fatal(err)
	}
	protectSessionFixture(t, idDir, true)
	protectSessionFixture(t, normalDir, true)
	normalized := filepath.Join(normalDir, digest+".jsonl")
	writeCommitFixtureFile(t, normalized, []byte(content))
	protectSessionFixture(t, normalized, false)

	catalogPath := filepath.Join(dir, "catalog.json")
	var catalog struct {
		Sessions map[string]map[string]any    `json:"sessions"`
		Pending  map[string]map[string]string `json:"pending"`
	}
	catalog.Sessions = make(map[string]map[string]any)
	catalog.Pending = make(map[string]map[string]string)
	data, err = os.ReadFile(catalogPath)
	if err == nil {
		if err := json.Unmarshal(data, &catalog); err != nil {
			t.Fatal(err)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	entry := catalog.Sessions[id]
	if entry == nil {
		entry = map[string]any{"agent": "codex", "key": id, "revisions": map[string]any{}}
	}
	entry["current"] = digest
	entry["revisions"].(map[string]any)[digest] = ""
	catalog.Sessions[id] = entry
	if pending {
		if catalog.Pending[task.ID] == nil {
			catalog.Pending[task.ID] = make(map[string]string)
		}
		catalog.Pending[task.ID][id] = digest
	}
	data, err = json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	writeCommitFixtureFile(t, catalogPath, data)
	protectSessionFixture(t, catalogPath, false)
	return sessionFixture{id, digest}
}

func protectSessionFixture(t *testing.T, path string, dir bool) {
	t.Helper()
	if runtime.GOOS != "windows" {
		return
	}
	securityType := "FileSecurity"
	if dir {
		securityType = "DirectorySecurity"
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		`$ErrorActionPreference = 'Stop'; $sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value;
		$acl = New-Object System.Security.AccessControl.`+securityType+`;
		$acl.SetSecurityDescriptorSddlForm("O:${sid}D:P(A;;FA;;;${sid})");
		Set-Acl -LiteralPath $env:ERGA_FIXTURE_PATH -AclObject $acl`)
	cmd.Env = append(os.Environ(), "ERGA_FIXTURE_PATH="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("protect session fixture: %v: %s", err, out)
	}
}

func (f commitFixture) wantPending(t *testing.T, count int, missing ...string) {
	t.Helper()
	text := ergaWith(t, f.opts, "status")
	text.wantCode(t, 0)
	text.wantStdout(t, fmt.Sprintf("pending sessions: %d", count))
	got := statusJSON(t, f.opts)
	wantStatusField(t, got, "pending_session_count", float64(count))
	ids := make([]any, 0, len(missing))
	for _, id := range missing {
		text.wantStdout(t, "pending session: "+id+" (contents missing)")
		ids = append(ids, id)
	}
	wantStatusField(t, got, "missing_pending_session_ids", ids)
}

func (f commitFixture) dropRevision(t *testing.T, s sessionFixture) {
	t.Helper()
	p := filepath.Join(filepath.Dir(f.work), "sessions", s.ID, "normalized", s.Revision+".jsonl")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
}

func TestCommitCapturesInCheckpoint(t *testing.T) {
	f := newStatusFixture(t, false)
	a := f.session(t, 2, "1.2", "model-a", true)
	b := f.session(t, 1, "1\x00\n2", "bad\x1bmodel", true)
	f.wantPending(t, 2)
	wantStatusField(t, statusJSON(t, f.opts), "commit", nil)

	// These are the staging and commit commands the work protocol uses.
	f.add(t, "-A")
	f.commit(t, "checkpoint", "--kind", "checkpoint", "--agent", "aaa", "--session", a.ID, "--session", a.ID).wantCode(t, 0)
	ids := []string{a.ID, b.ID}
	slices.Sort(ids)
	got := f.runGit(t, "show", "-s", "--format=%B", "HEAD")
	want := "Erga-Agent: aaa\nErga-Agent: codex\nErga-Agent: codex/1.2\nErga-Model: model-a\nErga-Session: " + ids[0] + "\nErga-Session: " + ids[1]
	if !strings.Contains(got, want) || strings.Count(got, "Erga-Session:") != 2 ||
		strings.ContainsAny(got, "\x00\x1b") || strings.Contains(got, "session text stays local") {
		t.Fatalf("commit message = %q, want trailers %q", got, want)
	}
	f.runGit(t, "fsck", "--strict")
	f.wantPending(t, 0)
	f.commit(t, "explicit only", "--allow-empty", "--agent", "codex/1.2", "--session", a.ID).wantCode(t, 0)
	got = f.runGit(t, "show", "-s", "--format=%B", "HEAD")
	if strings.Count(got, "Erga-Agent:") != 1 || strings.Count(got, "Erga-Session:") != 1 || !strings.Contains(got, a.ID) {
		t.Fatalf("explicit-only message = %q", got)
	}
	f.wantPending(t, 0)
	f.commit(t, "next", "--allow-empty").wantCode(t, 0)
	if got := f.runGit(t, "show", "-s", "--format=%B", "HEAD"); strings.Contains(got, "Erga-Session:") {
		t.Fatalf("explicit link queued for next commit: %q", got)
	}
}

func TestCommitPreservesPendingSessionsOnFailure(t *testing.T) {
	f := newStatusFixture(t, false)
	old := f.session(t, 1, "1", "model", true)
	f.session(t, 2, "1", "other", true)
	f.commit(t, "invalid staged task").wantCode(t, 1)
	f.wantPending(t, 2)
	f.add(t, "-A")
	f.commit(t, "malformed id", "--session", "bad,id").wantCode(t, 2)
	r := f.commit(t, "unknown id", "--session", "s_00000000000000000000000000")
	r.wantCode(t, 1)
	r.wantStderr(t, "s_00000000000000000000000000")

	lock := filepath.Join(filepath.Dir(f.work), "lock")
	writeCommitFixtureFile(t, lock, nil)
	f.commit(t, "locked").wantCode(t, 1)
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	f.wantPending(t, 2)

	f.dropRevision(t, old)
	for _, args := range [][]string{nil, {"--session", old.ID}} {
		r := f.commit(t, "missing pending", args...)
		r.wantCode(t, 1)
		r.wantStderr(t, old.ID, "missing")
		f.wantPending(t, 1, old.ID)
		wantStatusField(t, statusJSON(t, f.opts), "commit", nil)
	}
}

func TestCommitRejectsMissingExplicitRevision(t *testing.T) {
	f := newStatusFixture(t, false)
	f.session(t, 2, "1", "other", true)
	old := f.session(t, 1, "1", "model", false)
	f.dropRevision(t, old)
	f.add(t, "-A")
	r := f.commit(t, "missing explicit", "--session", old.ID)
	r.wantCode(t, 1)
	r.wantStderr(t, old.ID, "missing")
	f.wantPending(t, 1)
	wantStatusField(t, statusJSON(t, f.opts), "commit", nil)
}

func TestCommitUsesPendingRevisionAfterChangingTask(t *testing.T) {
	f := newStatusFixture(t, false)
	firstTask, err := os.ReadFile(filepath.Join(f.work, "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	first := f.session(t, 1, "1", "first", true)
	f.add(t, "-A")
	f.runGit(t, "symbolic-ref", "HEAD", "refs/heads/same-task")
	f.wantPending(t, 1)
	f.runGit(t, "symbolic-ref", "HEAD", "refs/heads/another-task")
	f.write(t, "task.json", initialTask)
	f.add(t, "-A")
	f.commit(t, "explicit link to another task", "--session", first.ID).wantCode(t, 0)
	if got := f.runGit(t, "show", "-s", "--format=%B", "HEAD"); !strings.Contains(got, "Erga-Model: first") {
		t.Fatalf("explicit selection did not use the current revision: %q", got)
	}
	f.session(t, 1, "2", "current", true)
	f.add(t, "-A")
	f.commit(t, "other task", "--allow-empty").wantCode(t, 0)
	f.wantPending(t, 0)
	f.runGit(t, "symbolic-ref", "HEAD", "refs/heads/same-task")
	f.write(t, "task.json", string(firstTask))
	f.add(t, "-A")
	f.wantPending(t, 1)
	f.dropRevision(t, first)
	f.wantPending(t, 0, first.ID)
	r := f.commit(t, "same id, older missing revision", "--session", first.ID)
	r.wantCode(t, 1)
	r.wantStderr(t, first.ID, "missing")
	f.wantPending(t, 0, first.ID)
	wantStatusField(t, statusJSON(t, f.opts), "commit", nil)
}

func TestCommitReceiptRecoveryBeforeStaging(t *testing.T) {
	for _, outcome := range []string{"published", "unpublished", "unexpected", "repair published", "repair unpublished"} {
		t.Run(outcome, func(t *testing.T) {
			f := newStatusFixture(t, false)
			f.add(t, "-A")
			f.commit(t, "base").wantCode(t, 0)
			old := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD"))
			f.commit(t, "target", "--allow-empty").wantCode(t, 0)
			intended := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD"))
			switch outcome {
			case "unpublished":
				f.runGit(t, "update-ref", "refs/heads/main", old)
			case "unexpected", "repair published":
				f.commit(t, "unexpected", "--allow-empty").wantCode(t, 0)
			case "repair unpublished":
				f.runGit(t, "update-ref", "refs/heads/main", old)
				f.commit(t, "other publication", "--allow-empty").wantCode(t, 0)
			}
			link := f.session(t, 1, "1", "model", true)
			catalogPath := filepath.Join(filepath.Dir(f.work), "sessions", "catalog.json")
			data, err := os.ReadFile(catalogPath)
			if err != nil {
				t.Fatal(err)
			}
			var catalog struct {
				Pending map[string]map[string]string `json:"pending"`
			}
			if err := json.Unmarshal(data, &catalog); err != nil {
				t.Fatal(err)
			}
			for taskID := range catalog.Pending {
				record := fmt.Sprintf(`,"receipt":{"ref":"refs/heads/main","old":"%s","intended":"%s","task":"%s","pending":{"%s":"%s"}}}`, old, intended, taskID, link.ID, link.Revision)
				writeCommitFixtureFile(t, catalogPath, []byte(strings.TrimSuffix(string(data), "}")+record))
			}
			f.write(t, "task.md", "updated")
			r := ergaWith(t, f.opts, "add", "task.md")
			if outcome == "unexpected" || strings.HasPrefix(outcome, "repair ") {
				r.wantCode(t, 1)
				r.wantStderr(t, "refs/heads/main", old, intended, strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD")))
				f.wantGitStatus(t)
				if outcome == "unexpected" {
					return
				}
				// Perform the catalog repair prescribed for a known outcome.
				// The fixture establishes whether the intended tip was published.
				if outcome == "repair published" {
					var repaired map[string]json.RawMessage
					if err := json.Unmarshal(data, &repaired); err != nil {
						t.Fatal(err)
					}
					repaired["pending"] = json.RawMessage("{}")
					data, err = json.Marshal(repaired)
					if err != nil {
						t.Fatal(err)
					}
				}
				publishCatalogRepair(t, f, catalogPath, data)
				before := f.runGit(t, "rev-parse", "HEAD")
				r = ergaWith(t, f.opts, "add", "task.md")
				if got := f.runGit(t, "rev-parse", "HEAD"); got != before {
					t.Fatalf("repair moved HEAD from %s to %s", before, got)
				}
			}
			r.wantCode(t, 0)
			if outcome == "published" || outcome == "repair published" {
				f.wantPending(t, 0)
			} else {
				f.wantPending(t, 1)
			}
		})
	}
}

func publishCatalogRepair(t *testing.T, f commitFixture, catalog string, data []byte) {
	t.Helper()
	lock := filepath.Join(filepath.Dir(f.work), "lock")
	writeCommitFixtureFile(t, lock, nil)
	tmp := filepath.Join(filepath.Dir(catalog), ".manual-repair")
	writeCommitFixtureFile(t, tmp, data)
	protectSessionFixture(t, tmp, false)
	if err := os.Rename(tmp, catalog); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
}
