package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/erga-sh/erga/internal/repository"
	"github.com/erga-sh/erga/internal/session"
	"github.com/erga-sh/erga/internal/storage"
	"github.com/erga-sh/erga/internal/task"
)

func openSessionRepo(t *testing.T) *repository.Repository {
	t.Helper()
	if value, ok := os.LookupEnv("ERGA_DIR"); ok {
		t.Cleanup(func() { _ = os.Setenv("ERGA_DIR", value) })
		if err := os.Unsetenv("ERGA_DIR"); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	repo, err := repository.Init(t.Context(), dir, repository.InitOptions{NoExclude: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	return repo
}

func captureCLISession(t *testing.T, repo *repository.Repository, key string, keepRaw bool, header session.Header, events []session.Event) repository.CapturedSession {
	t.Helper()
	result, err := repo.CaptureSession(t.Context(), "codex", key, keepRaw, func(_ context.Context, id string, normalized, raw io.Writer) error {
		if raw != nil {
			if _, err := io.WriteString(raw, "RAW-SECRET-BYTES"); err != nil {
				return err
			}
		}
		header.ID = id
		header.Agent = "codex"
		if header.VendorFormat == "" {
			header.VendorFormat = "test/1"
		}
		if header.Project == "" {
			header.Project = "project-data"
		}
		enc := session.NewEncoder(normalized)
		if err := enc.WriteHeader(header); err != nil {
			return err
		}
		if len(events) == 0 {
			events = []session.Event{{Seq: 1, Kind: session.Message, Role: "user", Text: "hello"}}
		}
		for _, event := range events {
			if err := enc.WriteEvent(event); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func commitSessionLink(t *testing.T, repo *repository.Repository, ids ...string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repo.WorkTree().Path(), "task.json"))
	if err != nil {
		t.Fatal(err)
	}
	current, err := task.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.WorkTree().Stage(t.Context(), "task.json", "task.md"); err != nil {
		t.Fatal(err)
	}
	sig := storage.Signature{Name: "Session Tester", Email: "session@example.com", When: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)}
	if _, err := repo.WorkTree().Commit(t.Context(), storage.CommitRequest{
		Message: "link sessions", Author: sig, Committer: sig, AllowEmpty: true,
		Metadata: &storage.Metadata{
			Version: storage.MetadataVersion, Kind: storage.KindManual, Task: current.ID, Sessions: ids,
		},
	}); err != nil {
		t.Fatal(err)
	}
}

func removeRevision(t *testing.T, repo *repository.Repository, id, revision string) {
	t.Helper()
	path := filepath.Join(repo.Dir(), "sessions", id, "normalized", revision+".jsonl")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func TestSessionListAndShow(t *testing.T) {
	repo := openSessionRepo(t)
	early := captureCLISession(t, repo, "early", false, session.Header{StartedAt: "2026-01-01T00:00:00Z"}, nil)
	sameA := captureCLISession(t, repo, "same-a", false, session.Header{StartedAt: "2026-03-01T00:00:00Z"}, nil)
	sameB := captureCLISession(t, repo, "same-b", true, session.Header{StartedAt: "2026-03-01T00:00:00Z"}, nil)
	late := captureCLISession(t, repo, "late", false, session.Header{StartedAt: "2026-06-01T00:00:00Z"}, nil)
	unknown := captureCLISession(t, repo, "unknown", false, session.Header{}, nil)
	march := []string{sameA.ID, sameB.ID}
	slices.Sort(march)
	wantOrder := []string{late.ID, march[0], march[1], early.ID, unknown.ID}

	code, stdout, stderr := run("session", "list")
	if code != ExitOK || stderr != "" {
		t.Fatalf("list: exit %d\nstdout %q\nstderr %q", code, stdout, stderr)
	}
	rows := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
	if len(rows) != len(wantOrder) {
		t.Fatalf("rows = %q", rows)
	}
	for i, id := range wantOrder {
		if !strings.HasPrefix(rows[i], id+" ") {
			t.Fatalf("row %d = %q, want %s", i, rows[i], id)
		}
	}
	if !strings.Contains(stdout, sameB.ID+" codex 2026-03-01T00:00:00Z raw\n") ||
		!strings.Contains(stdout, unknown.ID+" codex - -\n") {
		t.Fatalf("list columns = %q", stdout)
	}

	code, stdout, stderr = run("session", "list", "--json")
	if code != ExitOK || stderr != "" {
		t.Fatalf("json list: exit %d stderr %q", code, stderr)
	}
	var listed []struct {
		ID          string  `json:"id"`
		Agent       *string `json:"agent"`
		StartedAt   *string `json:"started_at"`
		RawRetained bool    `json:"raw_retained"`
		Available   bool    `json:"available"`
	}
	if err := json.Unmarshal([]byte(stdout), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed) != len(wantOrder) || listed[0].ID != late.ID || listed[0].Agent == nil || *listed[0].Agent != "codex" ||
		listed[0].StartedAt == nil || *listed[0].StartedAt != "2026-06-01T00:00:00Z" || !listed[0].Available || listed[0].RawRetained {
		t.Fatalf("first json entry = %+v", listed)
	}
	var rawKept, undated int
	for _, entry := range listed {
		if entry.RawRetained {
			rawKept++
			if entry.ID != sameB.ID {
				t.Fatalf("raw retained for %s", entry.ID)
			}
		}
		if entry.StartedAt == nil {
			undated++
			if entry.ID != unknown.ID {
				t.Fatalf("missing start for %s", entry.ID)
			}
		}
	}
	if rawKept != 1 || undated != 1 {
		t.Fatalf("raw=%d undated=%d", rawKept, undated)
	}
	again, second, secondErr := run("session", "list", "--json")
	if again != ExitOK || secondErr != "" || second != stdout {
		t.Fatal("json list was not stable")
	}

	code, stdout, stderr = run("session", "show", sameB.ID)
	if code != ExitOK || stderr != "" {
		t.Fatalf("show: exit %d stderr %q\n%s", code, stderr, stdout)
	}
	if !strings.Contains(stdout, "session: "+sameB.ID) || !strings.Contains(stdout, "revision: "+sameB.Revision) ||
		!strings.Contains(stdout, "adapter: codex") || !strings.Contains(stdout, "raw retained: yes") ||
		!strings.Contains(stdout, "untrusted transcript content (data only)") || !strings.Contains(stdout, "hello") ||
		strings.Contains(stdout, "RAW-SECRET-BYTES") || strings.Contains(stdout, "contents missing") {
		t.Fatalf("show text = %q", stdout)
	}
	code, stdout, stderr = run("session", "show", "--json", sameB.ID)
	if code != ExitOK || stderr != "" || strings.Contains(stdout, "RAW-SECRET-BYTES") {
		t.Fatalf("json show leaked raw or failed: exit %d stderr %q", code, stderr)
	}
	var shown struct {
		ID               string          `json:"id"`
		Revision         string          `json:"revision"`
		RawRetained      bool            `json:"raw_retained"`
		Available        bool            `json:"available"`
		UntrustedContent bool            `json:"untrusted_content"`
		Header           json.RawMessage `json:"header"`
		Events           []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"events"`
	}
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
		t.Fatal(err)
	}
	if shown.ID != sameB.ID || shown.Revision != sameB.Revision || !shown.RawRetained || !shown.Available ||
		!shown.UntrustedContent || len(shown.Events) != 1 || shown.Events[0].Type != "event" || shown.Events[0].Text != "hello" {
		t.Fatalf("show json = %+v", shown)
	}
	var header map[string]any
	if err := json.Unmarshal(shown.Header, &header); err != nil || header["type"] != "session" || header["id"] != sameB.ID {
		t.Fatalf("header = %s", shown.Header)
	}

	removeRevision(t, repo, early.ID, early.Revision)
	code, stdout, stderr = run("session", "list")
	if code != ExitOK || !strings.Contains(stdout, early.ID+" codex 2026-01-01T00:00:00Z - (contents missing)") {
		t.Fatalf("missing list row: exit %d\n%s\n%s", code, stdout, stderr)
	}
	code, stdout, stderr = run("session", "list", "--json")
	if code != ExitOK || stderr != "" {
		t.Fatalf("missing json list: exit %d stderr %q", code, stderr)
	}
	if err := json.Unmarshal([]byte(stdout), &listed); err != nil {
		t.Fatal(err)
	}
	var missingListed bool
	for _, entry := range listed {
		if entry.ID != early.ID {
			continue
		}
		missingListed = true
		if entry.Available || entry.StartedAt == nil || *entry.StartedAt != "2026-01-01T00:00:00Z" {
			t.Fatalf("missing catalog entry = %+v", entry)
		}
	}
	if !missingListed {
		t.Fatal("list omitted a catalog entry whose normalized file is missing")
	}
	code, stdout, stderr = run("session", "show", early.ID)
	if code != ExitOK || stderr != "" || !strings.Contains(stdout, "contents missing") ||
		strings.Contains(stdout, "untrusted transcript content") || strings.Contains(stdout, "hello") {
		t.Fatalf("missing show = %q stderr %q", stdout, stderr)
	}
	code, stdout, stderr = run("session", "show", "--json", early.ID)
	if code != ExitOK || stderr != "" {
		t.Fatalf("missing json show: %d %q", code, stderr)
	}
	var missing struct {
		Available        bool            `json:"available"`
		UntrustedContent bool            `json:"untrusted_content"`
		Revision         string          `json:"revision"`
		Header           json.RawMessage `json:"header"`
		Events           []any           `json:"events"`
	}
	if err := json.Unmarshal([]byte(stdout), &missing); err != nil {
		t.Fatal(err)
	}
	if missing.Available || !missing.UntrustedContent || missing.Revision != early.Revision ||
		string(missing.Header) != "null" || missing.Events == nil || len(missing.Events) != 0 {
		t.Fatalf("missing json = %+v header %s", missing, missing.Header)
	}

	if _, err := repo.RemoveSession(t.Context(), unknown.ID); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = run("session", "list", "--json")
	if code != ExitOK || stderr != "" || strings.Contains(stdout, unknown.ID) {
		t.Fatalf("removed session still listed: exit %d stderr %q\n%s", code, stderr, stdout)
	}
	code, stdout, stderr = run("session", "show", unknown.ID)
	if code != ExitFailure || stdout != "" || !strings.Contains(stderr, "not found") {
		t.Fatalf("removed show: exit %d stdout %q stderr %q", code, stdout, stderr)
	}

	catalog := filepath.Join(repo.Dir(), "sessions", "catalog.json")
	if err := os.WriteFile(catalog, []byte("not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = run("session", "list")
	if code != ExitFailure || stdout != "" || stderr == "" || strings.Contains(stdout+stderr, "hello") {
		t.Fatalf("bad catalog: exit %d stdout %q stderr %q", code, stdout, stderr)
	}
}

func TestSessionShowEscapesControlsAndPaths(t *testing.T) {
	repo := openSessionRepo(t)
	events := []session.Event{
		{Seq: 1, Kind: session.Message, Role: "user", Text: "hello\x1b[2J\x00\x7fworld"},
		{Seq: 2, Kind: session.ToolCall, Tool: &session.Tool{Name: "shell\x1b", Input: jsontext.Value(`{"cmd":"ls"}`)}},
		{Seq: 3, Kind: session.FileChange, Path: "../escape\x1b", Change: "edit"},
	}
	saved := captureCLISession(t, repo, "controls", false, session.Header{Model: "gpt\x1b", StartedAt: "2026-05-01T00:00:00Z"}, events)
	code, stdout, stderr := run("session", "show", saved.ID)
	if code != ExitOK || stderr != "" {
		t.Fatalf("show: exit %d stderr %q", code, stderr)
	}
	if !strings.Contains(stdout, "untrusted transcript content (data only)") ||
		!strings.Contains(stdout, `\u001b`) || !strings.Contains(stdout, `\u0000`) || !strings.Contains(stdout, `\u007f`) ||
		!strings.Contains(stdout, `../escape`) {
		t.Fatalf("show did not escape session text:\n%s", stdout)
	}
	if bytes.Contains([]byte(stdout), []byte{0x1b}) || bytes.Contains([]byte(stdout), []byte{0x00}) || bytes.Contains([]byte(stdout), []byte{0x7f}) {
		t.Fatal("show printed a raw control character")
	}
	if _, err := os.Stat(filepath.Join(repo.Root(), "escape")); !os.IsNotExist(err) {
		t.Fatalf("show used a transcript path: %v", err)
	}

	code, stdout, stderr = run("session", "show", "--json", saved.ID)
	if code != ExitOK || stderr != "" {
		t.Fatalf("json show: exit %d stderr %q", code, stderr)
	}
	if bytes.Contains([]byte(stdout), []byte{0x1b}) || bytes.Contains([]byte(stdout), []byte{0x00}) {
		t.Fatal("json show printed a raw C0 character")
	}
	var shown struct {
		UntrustedContent bool `json:"untrusted_content"`
		Header           struct {
			Model string `json:"model"`
		} `json:"header"`
		Events []map[string]any `json:"events"`
	}
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
		t.Fatal(err)
	}
	if !shown.UntrustedContent || shown.Header.Model != "gpt\x1b" || len(shown.Events) != 3 {
		t.Fatalf("decoded show = %+v", shown)
	}
	tool, _ := shown.Events[1]["tool"].(map[string]any)
	if shown.Events[0]["text"] != "hello\x1b[2J\x00\x7fworld" || tool["name"] != "shell\x1b" || shown.Events[2]["path"] != "../escape\x1b" {
		t.Fatalf("json changed session data: %#v", shown.Events)
	}
}

func TestHistoryAvailabilityIsCurrentContents(t *testing.T) {
	repo := openSessionRepo(t)
	const oldText = "revision-a-secret"
	const currentText = "revision-b-secret"
	first := captureCLISession(t, repo, "run", false, session.Header{StartedAt: "2026-04-01T00:00:00Z"},
		[]session.Event{{Seq: 1, Kind: session.Message, Role: "user", Text: oldText}})
	second := captureCLISession(t, repo, "run", false, session.Header{StartedAt: "2026-04-02T00:00:00Z"},
		[]session.Event{{Seq: 1, Kind: session.Message, Role: "user", Text: currentText}})
	if first.ID != second.ID || first.Revision == second.Revision {
		t.Fatalf("recapture = %+v %+v", first, second)
	}
	absent := "s_01JD6X4A1B2C3D4E5F6G7H8J9K"
	hostile := "s_demo\x1b[31m"
	commitSessionLink(t, repo, second.ID, absent, hostile)

	assertHistory := func(available bool) {
		t.Helper()
		code, stdout, stderr := run("log")
		if code != ExitOK || stderr != "" || strings.Contains(stdout, oldText) || strings.Contains(stdout, currentText) {
			t.Fatalf("log: exit %d stderr %q\n%s", code, stderr, stdout)
		}
		marker := ""
		if !available {
			marker = " (contents missing)"
		}
		if !strings.Contains(stdout, "session: "+second.ID+marker) || !strings.Contains(stdout, "session: "+absent+" (contents missing)") ||
			!strings.Contains(stdout, `session: s_demo\u001b[31m (contents missing)`) || bytes.Contains([]byte(stdout), []byte{0x1b}) {
			t.Fatalf("log text = %q", stdout)
		}
		code, stdout, stderr = run("log", "--oneline")
		if code != ExitOK || !strings.Contains(stdout, "[session: "+second.ID+marker+"]") || bytes.Contains([]byte(stdout), []byte{0x1b}) {
			t.Fatalf("oneline = %q stderr %q", stdout, stderr)
		}
		code, stdout, stderr = run("show")
		if code != ExitOK || stderr != "" || strings.Contains(stdout, currentText) || !strings.Contains(stdout, "session: "+second.ID+marker) {
			t.Fatalf("show: exit %d\n%s\n%s", code, stdout, stderr)
		}
		code, stdout, stderr = run("log", "--json")
		if code != ExitOK || stderr != "" || strings.Contains(stdout, currentText) || bytes.Contains([]byte(stdout), []byte{0x1b}) {
			t.Fatalf("json log: exit %d stderr %q", code, stderr)
		}
		var entries []struct {
			SessionIDs []string `json:"session_ids"`
			Sessions   []struct {
				ID        string `json:"id"`
				Available bool   `json:"available"`
			} `json:"sessions"`
		}
		if err := json.Unmarshal([]byte(stdout), &entries); err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || strings.Join(entries[0].SessionIDs, ",") != second.ID+","+absent+","+hostile ||
			len(entries[0].Sessions) != 3 || entries[0].Sessions[0].Available != available ||
			entries[0].Sessions[1].Available || entries[0].Sessions[2].ID != hostile || entries[0].Sessions[2].Available {
			t.Fatalf("history sessions = %+v", entries)
		}
	}

	removeRevision(t, repo, first.ID, first.Revision)
	assertHistory(true)
	removeRevision(t, repo, second.ID, second.Revision)
	assertHistory(false)

	code, stdout, stderr := run("session", "show", second.ID)
	if code != ExitOK || !strings.Contains(stdout, "contents missing") || strings.Contains(stdout, currentText) || strings.Contains(stdout, oldText) {
		t.Fatalf("current file missing: exit %d\n%s\n%s", code, stdout, stderr)
	}
}

func TestHistoryChecksOnlySelectedNormalizedRevisions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission modes")
	}
	repo := openSessionRepo(t)
	older := captureCLISession(t, repo, "older", false, session.Header{}, nil)
	selected := captureCLISession(t, repo, "selected", true, session.Header{}, nil)
	unlinked := captureCLISession(t, repo, "unlinked", false, session.Header{}, nil)
	commitSessionLink(t, repo, older.ID)
	commitSessionLink(t, repo, selected.ID)

	setMode := func(saved repository.CapturedSession, mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(filepath.Join(repo.Dir(), "sessions", saved.ID, "normalized", saved.Revision+".jsonl"), mode); err != nil {
			t.Fatal(err)
		}
	}
	setMode(older, 0o644)
	setMode(unlinked, 0o644)
	sum := sha256.Sum256([]byte("RAW-SECRET-BYTES"))
	if err := os.Chmod(filepath.Join(repo.Dir(), "sessions", selected.ID, "raw", hex.EncodeToString(sum[:])), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{"log", "-n", "1"}, {"show"}} {
		code, stdout, stderr := run(args...)
		if code != ExitOK || stderr != "" || !strings.Contains(stdout, "session: "+selected.ID+"\n") || strings.Contains(stdout, older.ID) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
	if code, _, stderr := run("log"); code != ExitFailure || !strings.Contains(stderr, repository.ErrSessionProtection.Error()) {
		t.Errorf("log including the older commit: exit %d, stderr %q", code, stderr)
	}
	setMode(selected, 0o644)
	if code, _, stderr := run("show"); code != ExitFailure || !strings.Contains(stderr, repository.ErrSessionProtection.Error()) {
		t.Errorf("show with an unprotected linked revision: exit %d, stderr %q", code, stderr)
	}
}

func TestSessionShowStreamsLargeCapture(t *testing.T) {
	repo := openSessionRepo(t)
	const eventCount = 128
	payload := strings.Repeat("x", 32<<10)
	events := make([]session.Event, eventCount)
	for i := range events {
		events[i] = session.Event{Seq: int64(i + 1), Kind: session.Message, Role: "user", Text: payload}
	}
	saved := captureCLISession(t, repo, "large", false, session.Header{}, events)
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			args := []string{"session", "show", saved.ID}
			if format == "json" {
				args = append(args, "--json")
			}
			var stderr bytes.Buffer
			output := &sessionWriteProbe{payload: []byte(payload)}
			if code := Run(args, nil, output, &stderr); code != ExitOK || output.events != eventCount {
				t.Fatalf("exit %d, saw %d events, stderr %q", code, output.events, stderr.String())
			}
		})
	}

	// A malformed later record must fail before any record reaches stdout,
	// so --json never leaves a partial document.
	path := filepath.Join(repo.Dir(), "sessions", saved.ID, "normalized", saved.Revision+".jsonl")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := io.WriteString(f, "invalid trailer record\n")
	if err := errors.Join(writeErr, f.Close()); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"session", "show", saved.ID}, {"session", "show", saved.ID, "--json"}} {
		var stderr bytes.Buffer
		output := &sessionWriteProbe{payload: []byte(payload)}
		if code := Run(args, nil, output, &stderr); code != ExitFailure || output.events != 0 || output.bytes != 0 ||
			!strings.Contains(stderr.String(), session.ErrRecord.Error()) || strings.Contains(stderr.String(), "invalid trailer record") {
			t.Errorf("%v: exit %d, saw %d events, stderr %q", args, code, output.events, stderr.String())
		}
	}
}

type sessionWriteProbe struct {
	payload []byte
	events  int
	bytes   int
}

func (w *sessionWriteProbe) Write(p []byte) (int, error) {
	if len(p) > 2*len(w.payload) {
		return 0, errors.New("stdout write exceeds the size of one event")
	}
	w.events += bytes.Count(p, w.payload)
	w.bytes += len(p)
	return len(p), nil
}

func TestSessionShowWritesWithoutRepositoryLock(t *testing.T) {
	repo := openSessionRepo(t)
	saved := captureCLISession(t, repo, "lock", false, session.Header{},
		[]session.Event{{Seq: 1, Kind: session.Message, Role: "user", Text: "hello"}})
	for _, args := range [][]string{{"session", "show", saved.ID}, {"session", "show", saved.ID, "--json"}} {
		probe := &lockProbe{repo: repo}
		var stderr bytes.Buffer
		if code := Run(args, nil, probe, &stderr); code != ExitOK || probe.writes == 0 || probe.err != nil {
			t.Fatalf("%v: exit %d, %d writes, lock error %v, stderr %q", args, code, probe.writes, probe.err, stderr.String())
		}
	}

	// A reader that closes early must not leave the repository locked.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	code := Run([]string{"session", "show", saved.ID}, nil, w, &stderr)
	_ = w.Close()
	if runtime.GOOS != "windows" && (code != ExitOK || stderr.Len() != 0) {
		t.Errorf("closed stdout: exit %d, stderr %q", code, stderr.String())
	}
	if _, err := repo.ListSessions(t.Context()); err != nil {
		t.Fatalf("lock after closed stdout: %v", err)
	}
}

// lockProbe records whether the repository lock is free during each write.
type lockProbe struct {
	repo   *repository.Repository
	writes int
	err    error
}

func (p *lockProbe) Write(b []byte) (int, error) {
	p.writes++
	if _, err := p.repo.ListSessions(context.Background()); err != nil && p.err == nil {
		p.err = err
	}
	return len(b), nil
}

func TestSessionRawFileIsNotDisplayed(t *testing.T) {
	repo := openSessionRepo(t)
	saved := captureCLISession(t, repo, "raw", true, session.Header{StartedAt: "2026-07-01T00:00:00Z"}, nil)
	sum := sha256.Sum256([]byte("RAW-SECRET-BYTES"))
	rawPath := filepath.Join(repo.Dir(), "sessions", saved.ID, "raw", hex.EncodeToString(sum[:]))
	if err := os.Remove(rawPath); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := run("session", "show", saved.ID)
	if code != ExitOK || stderr != "" || !strings.Contains(stdout, "raw retained: no") ||
		!strings.Contains(stdout, "untrusted transcript content (data only)") || strings.Contains(stdout, "RAW-SECRET-BYTES") {
		t.Fatalf("show = %q stderr %q", stdout, stderr)
	}
	code, stdout, stderr = run("session", "list")
	if code != ExitOK || !strings.Contains(stdout, saved.ID+" codex 2026-07-01T00:00:00Z -") || strings.Contains(stdout, " raw") {
		t.Fatalf("list = %q stderr %q", stdout, stderr)
	}
}
