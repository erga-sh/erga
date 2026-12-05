package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type historyEntry struct {
	ID     string  `json:"id"`
	Kind   *string `json:"kind"`
	Author struct {
		Name, Email string
	} `json:"author"`
	Date    time.Time `json:"date"`
	Agents  []string  `json:"agents"`
	Message string    `json:"message"`
}

func TestHistoryEmptyAndMissingRevisions(t *testing.T) {
	opts := options{dir: t.TempDir()}
	ergaWith(t, opts, "init", "--no-exclude").wantCode(t, 0)
	r := ergaWith(t, opts, "log")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
	r = ergaWith(t, opts, "log", "--json")
	var entries []historyEntry
	r.wantJSON(t, &entries)
	if entries == nil || len(entries) != 0 {
		r.errorf(t, "want an empty array")
	}
	r.wantCode(t, 0)
	r.wantStderr(t)

	for _, args := range [][]string{{"show", "--json"}, {"show", "missing"}, {"log", "--json", "missing"}, {"log", "HEAD"}} {
		r := ergaWith(t, opts, args...)
		r.wantCode(t, 1)
		r.wantStdout(t)
		r.wantStderr(t, "revision")
	}
	for _, args := range [][]string{{"log", "-n", "-1"}, {"log", "-n"}, {"show", "HEAD", "main"}, {"log", "HEAD", "main"}} {
		r := ergaWith(t, opts, args...)
		r.wantCode(t, 2)
		r.wantStdout(t)
		r.wantStderr(t, "usage:")
	}
}

func TestHistoryLogAndShow(t *testing.T) {
	f := newCommitFixture(t)
	f.write(t, "old.txt", "move me\n")
	f.add(t, "-A")
	f.commit(t, "first\n\nroot body", "--agent", "Local Assistant").wantCode(t, 0)
	root := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD"))
	f.runGit(t, "-c", "user.name=Tagger", "-c", "user.email=tag@example.com", "tag", "-a", "initial", "-m", "root")
	if err := os.Rename(filepath.Join(f.work, "old.txt"), filepath.Join(f.work, "new.txt")); err != nil {
		t.Fatal(err)
	}
	writeCommitFixtureFile(t, filepath.Join(f.work, "binary"), []byte{0, 1, 2})
	f.add(t, "-A")
	f.commit(t, "second", "--kind", "checkpoint").wantCode(t, 0)
	head := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD"))
	r := ergaWith(t, f.opts, "log", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t)
	var entries []historyEntry
	r.wantJSON(t, &entries)
	if len(entries) != 2 || entries[0].ID != head || entries[1].ID != root {
		r.errorf(t, "want newest-first history")
		t.FailNow()
	}
	first, second := entries[1], entries[0]
	if first.Kind == nil || *first.Kind != "manual" || first.Author.Name != "Fixture Author" ||
		first.Author.Email != "fixture@example.com" || first.Date.IsZero() ||
		len(first.Agents) != 1 || first.Agents[0] != "Local Assistant" || first.Message != "first\n\nroot body" ||
		second.Kind == nil || *second.Kind != "checkpoint" || second.Agents == nil || len(second.Agents) != 0 {
		r.errorf(t, "unexpected log metadata")
	}
	r = ergaWith(t, f.opts, "log", "-n", "1", "--oneline")
	r.wantCode(t, 0)
	r.wantStderr(t)
	id, subject, _ := strings.Cut(strings.TrimSuffix(r.stdout, "\n"), " ")
	if len(id) >= len(head) || len(id) < 4 || !strings.HasPrefix(head, id) || subject != "second" {
		r.errorf(t, "want one abbreviated id and subject")
	}
	r = ergaWith(t, f.opts, "log", "HEAD~1")
	r.wantCode(t, 0)
	r.wantStderr(t)
	r.wantStdout(t, root, "Fixture Author", "Local Assistant", "manual", "root body")
	r = ergaWith(t, f.opts, "log", "-n0", "--oneline", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t)
	r.wantJSON(t, &entries)
	if entries == nil || len(entries) != 0 {
		r.errorf(t, "want no entries")
	}

	for _, rev := range []string{"initial", "HEAD~1", "HEAD"} {
		r := ergaWith(t, f.opts, "show", rev, "--json")
		r.wantCode(t, 0)
		r.wantStderr(t)
		var show struct {
			historyEntry
			Tree       string          `json:"tree"`
			Parents    []string        `json:"parents"`
			Committer  json.RawMessage `json:"committer"`
			Version    int             `json:"metadata_version"`
			TaskID     string          `json:"task_id"`
			Models     []string        `json:"models"`
			SessionIDs []string        `json:"session_ids"`
			HandoffTo  json.RawMessage `json:"handoff_to"`
			Code       json.RawMessage `json:"code"`
			Diff       string          `json:"diff"`
		}
		r.wantJSON(t, &show)
		wantID := head
		if rev != "HEAD" {
			wantID = root
		}
		wantPatch := f.runGit(t, "-c", "core.abbrev=7", "show", "--root", "--format=", "--no-color", wantID)
		if show.ID != wantID || show.Tree == "" || len(show.Committer) == 0 || show.Version != 1 ||
			show.TaskID != "t_01JD6X3Q8Y9K2M4N5P6R7S8T9V" || show.Models == nil || len(show.Models) != 0 || show.SessionIDs == nil ||
			len(show.SessionIDs) != 0 || string(show.HandoffTo) != "null" || string(show.Code) != "null" ||
			show.Parents == nil || show.Diff != wantPatch {
			r.errorf(t, "unexpected show metadata or patch; Git patch:\n%s", wantPatch)
		}
		if wantID == root && len(show.Parents) != 0 || wantID == head && (len(show.Parents) != 1 || show.Parents[0] != root) {
			r.errorf(t, "unexpected parents %v", show.Parents)
		}
	}
	r = ergaWith(t, f.opts, "show")
	r.wantCode(t, 0)
	r.wantStderr(t)
	r.wantStdout(t, "checkpoint", "Binary files", "rename from old.txt", "rename to new.txt", "new file mode")
}

func TestHistoryPlainGitCommit(t *testing.T) {
	f := newCommitFixture(t)
	tree := strings.TrimSpace(f.runGit(t, "mktree"))
	id := strings.TrimSpace(f.runGit(t, "-c", "user.name=External Author", "-c", "user.email=external@example.com", "commit-tree", tree, "-m", "from git"))
	f.runGit(t, "update-ref", "refs/heads/main", id)
	for _, command := range []string{"log", "show"} {
		r := ergaWith(t, f.opts, command, "--json")
		r.wantCode(t, 0)
		r.wantStderr(t)
		var entries []historyEntry
		if command == "show" {
			var entry historyEntry
			r.wantJSON(t, &entry)
			entries = []historyEntry{entry}
		} else {
			r.wantJSON(t, &entries)
		}
		if len(entries) != 1 || entries[0].ID != id || entries[0].Kind != nil || entries[0].Agents == nil ||
			len(entries[0].Agents) != 0 || entries[0].Author.Name != "External Author" ||
			strings.TrimSpace(entries[0].Message) != "from git" {
			r.errorf(t, "unexpected history entry from Git")
		}
	}
}

func TestHistoryCodeAvailability(t *testing.T) {
	f := newCommitFixture(t)
	source := func(args ...string) string {
		t.Helper()
		return f.gitCommand(t, exec.Command(f.git, args...))
	}
	source("init", "--initial-branch=source")
	writeCommitFixtureFile(t, filepath.Join(f.opts.dir, ".git", "info", "exclude"), []byte(".erga/\n"))
	writeCommitFixtureFile(t, filepath.Join(f.opts.dir, "source.txt"), []byte("code\n"))
	source("add", "source.txt")
	source("-c", "user.name=Code Author", "-c", "user.email=code@example.com", "commit", "-m", "source")
	source("remote", "add", "origin", "https://user:token@example.com/project")
	base := strings.TrimSpace(source("rev-parse", "HEAD"))
	f.add(t, "-A")
	f.commit(t, "clean source").wantCode(t, 0)

	check := func(rev string, dirty, recoverable, available bool) {
		t.Helper()
		r := ergaWith(t, f.opts, "show", "--json", rev)
		r.wantCode(t, 0)
		r.wantStderr(t)
		var show struct {
			Code *struct {
				Commit, Branch, Path          string
				Snapshot                      json.RawMessage
				Dirty, Recoverable, Available bool
				Remotes, Roots                []string
			}
		}
		r.wantJSON(t, &show)
		c := show.Code
		if c == nil || c.Commit != base || c.Branch != "source" || c.Path != "." || string(c.Snapshot) != "null" ||
			c.Dirty != dirty || c.Recoverable != recoverable || c.Available != available ||
			len(c.Remotes) != 1 || c.Remotes[0] != "https://example.com/project" ||
			len(c.Roots) != 1 || c.Roots[0] != base {
			r.errorf(t, "unexpected code reference")
		}
	}
	check("HEAD", false, true, true)
	writeCommitFixtureFile(t, filepath.Join(f.opts.dir, "dirty.txt"), []byte("dirty\n"))
	f.commit(t, "dirty source", "--allow-empty").wantCode(t, 0)
	// the uncommitted change is not recoverable, but the base commit is available.
	check("HEAD", true, false, true)
	blob := strings.TrimSpace(source("rev-parse", "HEAD:source.txt"))
	blobPath := filepath.Join(f.opts.dir, ".git", "objects", blob[:2], blob[2:])
	savedBlob := filepath.Join(t.TempDir(), "saved-blob")
	if err := os.Rename(blobPath, savedBlob); err != nil {
		t.Fatal(err)
	}
	check("HEAD~1", false, true, false)
	if err := os.Rename(savedBlob, blobPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(f.opts.dir, ".git"), filepath.Join(t.TempDir(), "saved-git")); err != nil {
		t.Fatal(err)
	}
	check("HEAD~1", false, true, false)
	// A different Git repository at the same path does not provide the base.
	source("init", "--initial-branch=source")
	check("HEAD~1", false, true, false)
}

func TestHistoryWithoutGit(t *testing.T) {
	f := newCommitFixture(t)
	f.gitCommand(t, exec.Command(f.git, "init", "--initial-branch=source"))
	writeCommitFixtureFile(t, filepath.Join(f.opts.dir, ".git", "info", "exclude"), []byte(".erga/\n"))
	f.gitCommand(t, exec.Command(f.git, "-c", "user.name=Code Author", "-c", "user.email=code@example.com", "commit", "--allow-empty", "-m", "source"))
	f.add(t, "-A")
	f.commit(t, "first checkpoint").wantCode(t, 0)
	f.commit(t, "second checkpoint", "--allow-empty").wantCode(t, 0)

	noGit := f.opts
	noGit.env = append(append([]string{}, noGit.env...), "PATH="+t.TempDir())
	status := ergaWith(t, noGit, "status", "--json")
	status.wantCode(t, 0)
	status.wantStderr(t, "git executable not available")

	check := func(t *testing.T, args ...string) result {
		t.Helper()
		r := ergaWith(t, noGit, args...)
		r.wantCode(t, 0)
		if r.stderr != status.stderr {
			r.errorf(t, "want the same warning as status: %q, got %q", status.stderr, r.stderr)
		}
		return r
	}
	check(t, "show").wantStdout(t, "second checkpoint", "recoverable=true, available=false")
	check(t, "log").wantStdout(t, "second checkpoint", "first checkpoint")
	check(t, "log", "--oneline").wantStdout(t, "second checkpoint", "first checkpoint")

	for _, command := range []string{"show", "log"} {
		t.Run(command+" --json", func(t *testing.T) {
			withGit := ergaWith(t, f.opts, command, "--json")
			withGit.wantCode(t, 0)
			withGit.wantStderr(t)
			want := historyJSONEntries(t, command, withGit)
			withoutGit := check(t, command, "--json")
			got := historyJSONEntries(t, command, withoutGit)
			for _, entry := range want {
				ref, ok := entry["code"].(map[string]any)
				if !ok || ref["available"] != true {
					withGit.errorf(t, "expected an available code reference")
					return
				}
				ref["available"] = false
			}
			if !reflect.DeepEqual(got, want) {
				withoutGit.errorf(t, "expected only code availability to change")
			}
		})
	}
	empty := ergaWith(t, noGit, "log", "-n", "0")
	empty.wantCode(t, 0)
	empty.wantStderr(t)
}

func historyJSONEntries(t *testing.T, command string, r result) []map[string]any {
	t.Helper()
	if command == "show" {
		var entry map[string]any
		r.wantJSON(t, &entry)
		return []map[string]any{entry}
	}
	var entries []map[string]any
	r.wantJSON(t, &entries)
	return entries
}

func TestHistoryMergeAndProvenance(t *testing.T) {
	f := newCommitFixture(t)
	f.add(t, "-A")
	f.commit(t, "base").wantCode(t, 0)
	base := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD"))
	baseTree := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD^{tree}"))
	f.write(t, "task.md", "# updated on main\n")
	f.add(t, "-A")
	f.commit(t, "main").wantCode(t, 0)
	main := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD"))
	mainTree := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD^{tree}"))
	gitCommit := func(tree, message string, parents ...string) string {
		t.Helper()
		args := []string{"-c", "user.name=External Author", "-c", "user.email=external@example.com", "commit-tree", tree, "-m", message}
		for _, parent := range parents {
			args = append(args, "-p", parent)
		}
		return strings.TrimSpace(f.runGit(t, args...))
	}
	other := gitCommit(baseTree, "topic", base)
	body := "handoff\n\nErga-Version: 1\nErga-Kind: handoff\nErga-Task: t_01JD6X3Q8Y9K2M4N5P6R7S8T9V\n" +
		"Erga-Agent: adapter/v1\nErga-Agent: Local Assistant\nErga-Model: demo\n" +
		"Erga-Session: s_01JD6X4A1B2C3D4E5F6G7H8J9K\nErga-Handoff-To: teammate"
	merge := gitCommit(mainTree, body, main, other)
	f.runGit(t, "update-ref", "refs/heads/main", merge)

	r := ergaWith(t, f.opts, "log", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t)
	var entries []historyEntry
	r.wantJSON(t, &entries)
	seen := map[string]int{}
	for _, entry := range entries {
		seen[entry.ID]++
	}
	if len(entries) != 4 || entries[0].ID != merge || seen[base] != 1 || seen[main] != 1 || seen[other] != 1 {
		r.errorf(t, "want all reachable commits once, starting at the merge")
	}

	r = ergaWith(t, f.opts, "show", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t)
	var show struct {
		historyEntry
		Parents    []string `json:"parents"`
		Models     []string `json:"models"`
		SessionIDs []string `json:"session_ids"`
		Sessions   []struct {
			ID        string `json:"id"`
			Available bool   `json:"available"`
		} `json:"sessions"`
		HandoffTo string  `json:"handoff_to"`
		Diff      *string `json:"diff"`
	}
	r.wantJSON(t, &show)
	if show.ID != merge || show.Kind == nil || *show.Kind != "handoff" ||
		strings.TrimSpace(show.Message) != "handoff" || strings.Join(show.Agents, ",") != "adapter/v1,Local Assistant" ||
		strings.Join(show.Parents, ",") != main+","+other || strings.Join(show.Models, ",") != "demo" ||
		strings.Join(show.SessionIDs, ",") != "s_01JD6X4A1B2C3D4E5F6G7H8J9K" ||
		len(show.Sessions) != 1 || show.Sessions[0].ID != "s_01JD6X4A1B2C3D4E5F6G7H8J9K" || show.Sessions[0].Available ||
		show.HandoffTo != "teammate" || show.Diff == nil || *show.Diff != "" {
		r.errorf(t, "want linked provenance and an empty first-parent patch")
	}
	r = ergaWith(t, f.opts, "show")
	r.wantCode(t, 0)
	r.wantStderr(t)
	r.wantStdout(t, "agent: adapter/v1", "model: demo", "session: s_01JD6X4A1B2C3D4E5F6G7H8J9K (contents missing)", "handoff to: teammate")
}
