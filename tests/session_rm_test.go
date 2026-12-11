package tests

import (
	"maps"
	"path/filepath"
	"strings"
	"testing"
)

func TestSessionRemoveExitCodes(t *testing.T) {
	f := newStatusFixture(t, false)
	session := f.session(t, 1, "1", "test", true)
	jsonSession := f.session(t, 2, "1", "test", true)
	for _, args := range [][]string{
		{"session", "rm"},
		{"session", "rm", "bad/id"},
		{"session", "rm", session.ID, "extra"},
		{"session", "rm", session.ID, "--unknown"},
	} {
		ergaWith(t, f.opts, args...).wantCode(t, 2)
	}
	jsonResult := ergaWith(t, f.opts, "session", "rm", jsonSession.ID, "--json")
	jsonResult.wantCode(t, 0)
	var payload map[string]any
	if err := decodeJSON(jsonResult.stdout, &payload); err != nil ||
		len(payload) != 2 || payload["id"] != jsonSession.ID || payload["removed"] != true ||
		jsonResult.stderr != "" {
		t.Fatalf("stdout = %q, stderr = %q", jsonResult.stdout, jsonResult.stderr)
	}
	humanResult := ergaWith(t, f.opts, "session", "rm", session.ID)
	humanResult.wantCode(t, 0)
	if humanResult.stdout != "removed "+session.ID+"\n" || humanResult.stderr != "" {
		t.Fatalf("stdout = %q, stderr = %q", humanResult.stdout, humanResult.stderr)
	}
	f.wantPending(t, 0)

	for _, id := range []string{"s_00000000000000000000000000", session.ID, session.ID} {
		result := ergaWith(t, f.opts, "session", "rm", id, "--json")
		result.wantCode(t, 1)
		result.wantStderr(t, id, "not found")
		if result.stdout != "" || strings.Contains(result.stderr, "session text stays local") ||
			strings.Contains(result.stderr, "already removed") {
			t.Fatalf("stdout = %q, stderr = %q", result.stdout, result.stderr)
		}
	}
	ergaWith(t, options{dir: t.TempDir()}, "session", "rm", session.ID).wantCode(t, 3)
}

func TestSessionRemovePreservesGitAndWorkTree(t *testing.T) {
	f := newStatusFixture(t, true)
	stored := f.session(t, 1, "1", "test", true)
	f.add(t, "-A")
	f.commit(t, "record the session").wantCode(t, 0)
	commit := f.runGit(t, "cat-file", "commit", "HEAD")
	if !strings.Contains(commit, "Erga-Session: "+stored.ID+"\n") {
		t.Fatal("fixture commit has no session trailer")
	}
	store := initSnapshot(t, f.store)
	code := initSnapshot(t, filepath.Join(f.opts.dir, ".git"))
	work := initSnapshot(t, f.work)
	index := filepath.Join(f.opts.dir, ".erga", "index")
	indexBefore := readFixture(t, index)

	ergaWith(t, f.opts, "session", "rm", stored.ID).wantCode(t, 0)
	if !maps.Equal(initSnapshot(t, f.store), store) || !maps.Equal(initSnapshot(t, filepath.Join(f.opts.dir, ".git")), code) {
		t.Fatal("removal changed Git storage")
	}
	if readFixture(t, index) != indexBefore || !maps.Equal(initSnapshot(t, f.work), work) {
		t.Fatal("removal changed the index or work tree")
	}
}
