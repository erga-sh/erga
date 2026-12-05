package tests

import (
	"bytes"
	"strings"
	"testing"
)

func TestSessionCommandUsage(t *testing.T) {
	absent := "s_01JD6X4A1B2C3D4E5F6G7H8J9K"
	for _, args := range [][]string{
		{"session"},
		{"session", "list", "extra"},
		{"session", "show"},
		{"session", "show", absent, "extra"},
		{"session", "nope"},
		{"session", "show", "nope"},
		{"session", "show", "s_01"},
		{"session", "show", "s_81JD6X4A1B2C3D4E5F6G7H8J9K"},
		{"session", "show", "s_01jd6x4a1b2c3d4e5f6g7h8j9k"},
		{"session", "show", "s_\x1b[31m"},
	} {
		r := erga(t, args...)
		r.wantCode(t, 2)
		r.wantStdout(t)
		r.wantStderr(t, "usage:")
		if bytes.Contains([]byte(r.stderr), []byte{0x1b}) || bytes.Contains([]byte(r.stdout), []byte{0x1b}) {
			r.errorf(t, "usage output contains a raw escape")
		}
	}

	r := erga(t, "session", "list")
	r.wantCode(t, 3)
	r.wantStdout(t)
	r.wantStderr(t, "repository")
	r = erga(t, "session", "show", absent)
	r.wantCode(t, 3)
	r.wantStdout(t)
	r.wantStderr(t, "repository")
	r = erga(t, "help", "session")
	r.wantCode(t, 0)
	r.wantStdout(t, "session list", "session show")
	r.wantStderr(t)
}

func TestSessionListEmptyAndUnknown(t *testing.T) {
	opts := options{dir: t.TempDir()}
	ergaWith(t, opts, "init", "--no-exclude").wantCode(t, 0)
	r := ergaWith(t, opts, "session", "list")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
	r = ergaWith(t, opts, "session", "list", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t)
	var listed []map[string]any
	r.wantJSON(t, &listed)
	if listed == nil || len(listed) != 0 {
		r.errorf(t, "want an empty array")
	}
	again := ergaWith(t, opts, "session", "list", "--json")
	if again.stdout != r.stdout {
		again.errorf(t, "json output changed between runs")
	}

	r = ergaWith(t, opts, "session", "show", "s_01JD6X4A1B2C3D4E5F6G7H8J9K")
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "not found")
	r = ergaWith(t, opts, "session", "show", "--json", "s_01JD6X4A1B2C3D4E5F6G7H8J9K")
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "not found")
}

func TestStatusReportsNoPendingSessions(t *testing.T) {
	opts := options{dir: t.TempDir()}
	ergaWith(t, opts, "init", "--title", "pending").wantCode(t, 0)
	r := ergaWith(t, opts, "status")
	r.wantCode(t, 0)
	r.wantStderr(t)
	r.wantStdout(t, "pending sessions: 0")
	if strings.Contains(r.stdout, "contents missing") {
		r.errorf(t, "an empty pending set printed a missing id")
	}
	got := statusJSON(t, opts)
	wantStatusField(t, got, "pending_session_count", float64(0))
	wantStatusField(t, got, "missing_pending_session_ids", []any{})
	short := ergaWith(t, opts, "status", "--short")
	short.wantCode(t, 0)
	short.wantStderr(t)
	if strings.Contains(short.stdout, "pending") {
		short.errorf(t, "short status included pending sessions")
	}
}

func TestHistoryMissingSessionLinks(t *testing.T) {
	f := newCommitFixture(t)
	tree := strings.TrimSpace(f.runGit(t, "mktree"))
	known := "s_01JD6X4A1B2C3D4E5F6G7H8J9K"
	hostile := "s_demo\x1b[31m"
	message := "linked\n\nErga-Version: 1\nErga-Kind: manual\nErga-Task: t_01JD6X3Q8Y9K2M4N5P6R7S8T9V\n" +
		"Erga-Session: " + known + "\nErga-Session: " + hostile + "\n"
	id := strings.TrimSpace(f.runGit(t, "-c", "user.name=External Author", "-c", "user.email=external@example.com",
		"commit-tree", tree, "-m", message))
	f.runGit(t, "update-ref", "refs/heads/main", id)

	wantText := []string{
		"session: " + known + " (contents missing)",
		`session: s_demo\u001b[31m (contents missing)`,
	}
	r := ergaWith(t, f.opts, "log")
	r.wantCode(t, 0)
	r.wantStderr(t)
	r.wantStdout(t, wantText...)
	if bytes.Contains([]byte(r.stdout), []byte{0x1b}) {
		r.errorf(t, "log printed a raw escape")
	}
	r = ergaWith(t, f.opts, "log", "--oneline")
	r.wantCode(t, 0)
	r.wantStderr(t)
	r.wantStdout(t, "linked",
		"[session: "+known+" (contents missing)]",
		`[session: s_demo\u001b[31m (contents missing)]`)
	if bytes.Contains([]byte(r.stdout), []byte{0x1b}) {
		r.errorf(t, "oneline printed a raw escape")
	}
	r = ergaWith(t, f.opts, "show")
	r.wantCode(t, 0)
	r.wantStderr(t)
	r.wantStdout(t, wantText...)

	r = ergaWith(t, f.opts, "log", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t)
	if bytes.Contains([]byte(r.stdout), []byte{0x1b}) {
		r.errorf(t, "json log printed a raw escape")
	}
	var entries []struct {
		SessionIDs []string `json:"session_ids"`
		Sessions   []struct {
			ID        string `json:"id"`
			Available bool   `json:"available"`
		} `json:"sessions"`
	}
	r.wantJSON(t, &entries)
	if len(entries) != 1 || strings.Join(entries[0].SessionIDs, ",") != known+","+hostile ||
		len(entries[0].Sessions) != 2 || entries[0].Sessions[0].ID != known || entries[0].Sessions[0].Available ||
		entries[0].Sessions[1].ID != hostile || entries[0].Sessions[1].Available {
		r.errorf(t, "want both trailer ids unavailable, in trailer order")
	}
	shown := ergaWith(t, f.opts, "show", "--json")
	shown.wantCode(t, 0)
	shown.wantStderr(t)
	var show struct {
		SessionIDs []string `json:"session_ids"`
		Sessions   []struct {
			ID        string `json:"id"`
			Available bool   `json:"available"`
		} `json:"sessions"`
	}
	shown.wantJSON(t, &show)
	if strings.Join(show.SessionIDs, ",") != known+","+hostile || len(show.Sessions) != 2 || show.Sessions[1].Available {
		shown.errorf(t, "show dropped a historical session link")
	}
}
