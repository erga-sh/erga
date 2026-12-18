package tests

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestM2Workflow(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required for the workflow")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := commitFixture{
		opts: options{dir: root}, git: git,
		work: filepath.Join(root, ".erga", "work"), store: filepath.Join(root, ".erga", "store"),
	}
	claudeHome := installClaudeProbe(t, &f.opts)
	for i, entry := range f.opts.env {
		if path, ok := strings.CutPrefix(entry, "PATH="); ok {
			f.opts.env[i] = "PATH=" + filepath.Dir(ergaPath) + string(os.PathListSeparator) + path
		}
	}
	home := t.TempDir()
	codexHome := filepath.Join(home, ".codex")
	f.opts.env = append(f.opts.env,
		"HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
		"CODEX_HOME="+codexHome, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
	)

	// These are message and tool-output excerpts from both vendor fixtures.
	markers := []string{"demo prompt", "demo response", "second block", "make a sample", "sample complete",
		"sample input", "recorded name", "recorded without an ID", "Codex compacted context"}
	checkPrivate := func(command, output string) {
		t.Helper()
		for _, marker := range markers {
			if strings.Contains(output, marker) {
				t.Errorf("%s exposed fixture transcript text", command)
			}
		}
	}
	runWith := func(opts options, args ...string) result {
		t.Helper()
		r := ergaWith(t, opts, args...)
		checkPrivate(strings.Join(args, " ")+" stdout", r.stdout)
		checkPrivate(strings.Join(args, " ")+" stderr", r.stderr)
		r.wantCode(t, 0)
		if args[0] != "agent" {
			r.wantStderr(t)
		}
		return r
	}
	run := func(args ...string) result {
		t.Helper()
		return runWith(f.opts, args...)
	}
	projectGit := func(args ...string) string {
		t.Helper()
		out := f.gitCommand(t, exec.Command(git, args...))
		checkPrivate("project git "+strings.Join(args, " "), out)
		return out
	}
	storeGit := func(args ...string) string {
		t.Helper()
		out := f.runGit(t, args...)
		checkPrivate("store git "+strings.Join(args, " "), out)
		return out
	}

	projectGit("init", "--initial-branch=main")
	writeFixture(t, filepath.Join(root, "source.txt"), "project source\n")
	projectGit("add", "source.txt")
	projectGit("-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "source baseline")
	run("init", "--title", "m2 workflow")
	run("config", "user.name", "Workflow Author")
	run("config", "user.email", "workflow@example.invalid")

	type localSession struct {
		ID          string `json:"id"`
		Agent       string `json:"agent"`
		RawRetained bool   `json:"raw_retained"`
		Available   bool   `json:"available"`
	}
	list := func() []localSession {
		t.Helper()
		var sessions []localSession
		run("session", "list", "--json").wantJSON(t, &sessions)
		return sessions
	}
	sessionRoot := filepath.Join(root, ".erga", "sessions")
	noRaw := func(id string) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(sessionRoot, id, "raw")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("raw directory before opt-in: %v", err)
		}
	}
	withoutSessions := func() map[string]string {
		t.Helper()
		snapshot := initSnapshot(t, root)
		maps.DeleteFunc(snapshot, func(path, _ string) bool { return strings.HasPrefix(path, ".erga/sessions/") })
		return snapshot
	}
	checkpoint := func(summary string) {
		t.Helper()
		run("add", "-A")
		run("commit", "--kind", "checkpoint", "-m", summary)
	}
	quote := func(path string) string {
		t.Helper()
		data, err := json.Marshal(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	folder := regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(root, "-")
	claudeRel := filepath.Join("projects", "PROJECT", claudeVendorID+".jsonl")
	codexRel := filepath.Join("sessions", "2026", "12", "05", "rollout-2026-12-05T10-00-00-00000000-0000-4000-8000-000000000083.jsonl")
	adapters := []struct {
		name, attribution, instructions, settings, fixture, rel, source, hookReply string
		events                                                                     []string
	}{
		{
			name: "claude-code", attribution: "claude-code/2.1.332",
			instructions: claudeInstructions, settings: claudeSettings,
			fixture: "normal", rel: claudeRel,
			source: filepath.Join(claudeHome, "projects", folder, claudeVendorID+".jsonl"),
			events: []string{"SessionEnd"},
		},
		{
			name: "codex", attribution: "codex",
			instructions: "AGENTS.md", settings: codexHookFile,
			fixture: "legacy", rel: codexRel, source: filepath.Join(codexHome, codexRel),
			hookReply: "{}", events: []string{"Stop", "SessionEnd"},
		},
	}
	type linkedCheckpoint struct{ commit, session, agent string }
	var linked []linkedCheckpoint
	var wantHistory []string
	runCapture := hookCaptureFixture(t, root)
	for _, adapter := range adapters {
		t.Logf("simulate %s", adapter.name)
		run("agent", "setup", adapter.name, "--yes")
		installed := initSnapshot(t, root)
		targets := []string{adapter.instructions, adapter.settings, ".git/info/exclude"}
		stamp := time.Unix(1_000_000_000, 0)
		for _, path := range targets {
			if err := os.Chtimes(filepath.Join(root, path), stamp, stamp); err != nil {
				t.Fatal(err)
			}
		}
		run("agent", "setup", adapter.name, "--yes").wantStderr(t, "unchanged")
		if !maps.Equal(installed, initSnapshot(t, root)) {
			t.Fatalf("%s setup changed bytes on its second run", adapter.name)
		}
		for _, path := range targets {
			info, err := os.Stat(filepath.Join(root, path))
			if err != nil {
				t.Fatal(err)
			}
			if !info.ModTime().Equal(stamp) {
				t.Fatalf("%s setup rewrote %s on its second run", adapter.name, path)
			}
		}
		instructions := readFixture(t, filepath.Join(root, adapter.instructions))
		if !strings.Contains(instructions, "<!-- erga:protocol begin version=1 -->\n") ||
			!strings.Contains(instructions, "erga commit --kind checkpoint") {
			t.Fatalf("%s work protocol missing", adapter.name)
		}
		var config struct {
			Hooks map[string][]struct {
				Hooks []struct{ Type, Command string }
			}
		}
		if err := json.Unmarshal([]byte(readFixture(t, filepath.Join(root, adapter.settings))), &config); err != nil {
			t.Fatal(err)
		}
		if len(config.Hooks) != len(adapter.events) {
			t.Fatalf("%s hook events = %v", adapter.name, config.Hooks)
		}
		for _, event := range adapter.events {
			groups := config.Hooks[event]
			if len(groups) != 1 || len(groups[0].Hooks) != 1 ||
				groups[0].Hooks[0].Type != "command" || groups[0].Hooks[0].Command != "erga capture --hook "+adapter.name {
				t.Fatalf("%s %s hook = %v", adapter.name, event, groups)
			}
		}

		fixture := filepath.Join("fixtures", adapter.name, adapter.fixture)
		source := readFixture(t, filepath.Join(fixture, "source", adapter.rel))
		payload := readFixture(t, filepath.Join(fixture, "hook.json"))
		paths := strings.NewReplacer(
			`"PROJECT_CHILD"`, quote(root), `"PROJECT"`, quote(root), `"SOURCE"`, quote(adapter.source),
			`"@PROJECT@"`, quote(root), `"@SOURCE@"`, quote(adapter.source),
		)
		// The Claude source uses a child working directory within the same project.
		source = strings.ReplaceAll(source, `"PROJECT_CHILD"`, quote(filepath.Join(root, "child")))
		if err := os.MkdirAll(filepath.Dir(adapter.source), 0o700); err != nil {
			t.Fatal(err)
		}
		source = paths.Replace(source)
		writeFixture(t, adapter.source, source)
		protectSessionFixture(t, adapter.source)

		f.write(t, "plan.md", "- [ ] finish "+adapter.name+" step\n")
		checkpoint(adapter.name + " starts work")
		wantHistory = append(wantHistory, strings.TrimSpace(storeGit("rev-parse", "HEAD")))
		// Leave this edit unstaged so an implicit add by a hook is observable.
		f.write(t, "plan.md", "- [x] finish "+adapter.name+" step\n")
		before := withoutSessions()
		opts := f.opts
		opts.stdin = paths.Replace(payload)
		var captured []localSession
		for range 2 {
			r := runCapture(func() result {
				r := ergaWith(t, opts, "capture", "--hook", adapter.name)
				command := strings.Join(r.args, " ")
				checkPrivate(command+" stdout", r.stdout)
				checkPrivate(command+" stderr", r.stderr)
				if strings.TrimSpace(r.stdout) != adapter.hookReply {
					t.Fatalf("%s hook response = %q", adapter.name, r.stdout)
				}
				return r
			})
			r.wantCode(t, 0)
			r.wantStderr(t)
			if !maps.Equal(before, withoutSessions()) {
				t.Fatalf("%s hook changed project files, an index or Git history", adapter.name)
			}
			current := list()
			if len(current) != len(linked)+1 || captured != nil && !reflect.DeepEqual(captured, current) {
				t.Fatalf("%s hook session list = %+v, previous capture = %+v", adapter.name, current, captured)
			}
			captured = current
		}
		var session localSession
		for _, candidate := range captured {
			if candidate.Agent == adapter.name {
				session = candidate
			}
		}
		if session.ID == "" || !session.Available || session.RawRetained {
			t.Fatalf("%s normalized session = %+v", adapter.name, session)
		}
		noRaw(session.ID)
		if readFixture(t, adapter.source) != source {
			t.Fatalf("%s hook modified the vendor transcript", adapter.name)
		}

		checkpoint(adapter.name + " finishes work")
		head := strings.TrimSpace(storeGit("rev-parse", "HEAD"))
		wantHistory = append(wantHistory, head)
		linked = append(linked, linkedCheckpoint{head, session.ID, adapter.attribution})
	}

	type sessionLink struct {
		ID        string `json:"id"`
		Available bool   `json:"available"`
	}
	type m2HistoryEntry struct {
		historyEntry
		SessionIDs []string      `json:"session_ids"`
		Sessions   []sessionLink `json:"sessions"`
	}
	checkHistory := func(missing string) {
		t.Helper()
		var entries []m2HistoryEntry
		run("log", "--json").wantJSON(t, &entries)
		if len(entries) != len(wantHistory) {
			t.Fatalf("got %d commits, want %d", len(entries), len(wantHistory))
		}
		for i, entry := range entries {
			if entry.ID != wantHistory[len(wantHistory)-1-i] || entry.Kind == nil || *entry.Kind != "checkpoint" {
				t.Fatalf("unexpected checkpoint at log position %d: %+v", i, entry)
			}
			if i%2 == 1 && len(entry.SessionIDs) != 0 {
				t.Fatalf("checkpoint before capture linked sessions: %v", entry.SessionIDs)
			}
		}
		for _, link := range linked {
			want := []sessionLink{{ID: link.session, Available: link.session != missing}}
			i := slices.Index(wantHistory, link.commit)
			entry := entries[len(entries)-1-i]
			if !slices.Equal(entry.SessionIDs, []string{link.session}) ||
				!slices.Equal(entry.Agents, []string{link.agent}) || !slices.Equal(entry.Sessions, want) {
				t.Fatalf("checkpoint %s has agents %v and sessions %v", link.commit, entry.Agents, entry.Sessions)
			}
			var shown m2HistoryEntry
			run("show", "--json", link.commit).wantJSON(t, &shown)
			if shown.ID != link.commit || !slices.Equal(shown.Sessions, want) {
				t.Fatalf("show %s has sessions %v, want %v", link.commit, shown.Sessions, want)
			}
		}
	}
	checkHistory("")
	for _, link := range linked {
		run("log").wantStdout(t, "session: "+link.session)
		run("show", link.commit).wantStdout(t, "session: "+link.session)
	}
	for _, link := range linked {
		trailers := "\n" + storeGit("show", "-s", "--format=%B", link.commit)
		for _, trailer := range []string{"Erga-Session: " + link.session, "Erga-Agent: " + link.agent} {
			if !strings.Contains(trailers, "\n"+trailer+"\n") {
				t.Fatalf("checkpoint %s missing exact trailer %q", link.commit, trailer)
			}
		}
	}

	removed := linked[0]
	history := storeGit("log", "--format=raw")
	run("session", "rm", removed.session)
	checkHistory(removed.session)
	run("log").wantStdout(t, "session: "+removed.session+" (contents missing)")
	run("show", removed.commit).wantStdout(t, "session: "+removed.session+" (contents missing)")
	if storeGit("log", "--format=raw") != history {
		t.Fatal("session removal rewrote history or trailers")
	}
	if _, err := os.Stat(filepath.Join(sessionRoot, removed.session)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed session directory still accessible: %v", err)
	}

	// With the hook removed, the existing vendor run can still be imported.
	run("agent", "setup", "claude-code", "--remove", "--yes")
	var manual struct {
		ID      string `json:"id"`
		Changed bool   `json:"changed"`
	}
	run("capture", "--agent", "claude-code", "--latest", "--json").wantJSON(t, &manual)
	if manual.ID == "" || manual.ID == removed.session || !manual.Changed {
		t.Fatalf("manual fallback did not import the vendor session: %+v", manual)
	}
	noRaw(manual.ID)
	original := readFixture(t, adapters[0].source)
	var retained struct{ ID string }
	run("capture", "--agent", "claude-code", "--latest", "--keep-raw", "--json").wantJSON(t, &retained)
	if retained.ID != manual.ID {
		t.Fatalf("raw opt-in changed session id from %s to %s", manual.ID, retained.ID)
	}
	rawDir := filepath.Join(sessionRoot, manual.ID, "raw")
	raw, err := os.ReadDir(rawDir)
	if err != nil || len(raw) != 1 {
		t.Fatalf("retained raw files = %v, err = %v", raw, err)
	}
	if readFixture(t, filepath.Join(rawDir, raw[0].Name())) != original ||
		readFixture(t, adapters[0].source) != original {
		t.Fatal("raw opt-in failed to preserve the exact vendor bytes")
	}

	// Exercise staging and committing while the linked session has a raw copy.
	f.write(t, "decisions.md", "- verified the manual capture fallback.\n")
	checkpoint("checkpoint the raw-retained session")
	trailers := "\n" + storeGit("show", "-s", "--format=%B", "HEAD")
	if !strings.Contains(trailers, "\nErga-Session: "+manual.ID+"\n") {
		t.Fatalf("checkpoint missing exact Erga-Session trailer for %s", manual.ID)
	}

	checkM2SessionsNeverInPushableHistory(t, projectGit, storeGit, original)
}

func checkM2SessionsNeverInPushableHistory(t *testing.T, projectGit, storeGit func(...string) string, original string) {
	t.Helper()
	// erga push arrives in M5. Mirroring every ref verifies the storage
	// invariant it relies on, using a local bare remote and no network.
	remoteDir := t.TempDir()
	remoteGit := func(args ...string) string {
		t.Helper()
		return projectGit(append([]string{"--git-dir=" + remoteDir}, args...)...)
	}
	remoteGit("init", "--bare")
	storeGit("-c", "protocol.file.allow=always", "push", "--mirror", remoteDir)
	refs := []string{"for-each-ref", "--format=%(objectname) %(refname)"}
	if local, remote := storeGit(refs...), remoteGit(refs...); local == "" || remote != local {
		t.Fatalf("mirror refs = %q, want %q", remote, local)
	}
	checkObjects := func(git func(...string) string) {
		t.Helper()
		for _, ref := range strings.Split(git(refs...), "\n") {
			if strings.Contains(ref, "/sessions/") || strings.HasSuffix(ref, "/sessions") {
				t.Fatalf("session ref in Git: %q", ref)
			}
		}
		objects := git("cat-file", "--batch-all-objects", "--batch-check=%(objectname) %(objecttype)")
		for _, object := range strings.Split(strings.TrimSpace(objects), "\n") {
			id, kind, ok := strings.Cut(object, " ")
			if !ok {
				t.Fatalf("unexpected object inventory entry: %q", object)
			}
			contents := git("cat-file", "-p", id)
			if kind == "tree" {
				for _, entry := range strings.Split(contents, "\n") {
					_, name, _ := strings.Cut(entry, "\t")
					if name == "sessions" || strings.HasSuffix(name, ".jsonl") {
						t.Fatalf("session file or directory in Git tree: %q", name)
					}
				}
			}
			if contents == original || strings.Contains(contents, `"type":"session_meta"`) ||
				strings.Contains(contents, `"vendor_session_id":`) || strings.Contains(contents, claudeVendorID) {
				t.Fatalf("session data in Git object %s", id)
			}
		}
	}
	checkObjects(storeGit)
	checkObjects(remoteGit)
	projectGit("add", "-A")
	if staged := projectGit("ls-files", "--", ".erga/sessions"); staged != "" {
		t.Fatalf("Git staged session paths: %q", staged)
	}
	checkObjects(projectGit)
}
