package tests

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// codeState is the code reference object of status --json, log --json, and show --json.
type codeState struct {
	Branch      *string  `json:"branch"`
	Commit      *string  `json:"commit"`
	Path        string   `json:"path"`
	Remotes     []string `json:"remotes"`
	Roots       []string `json:"roots"`
	Dirty       bool     `json:"dirty"`
	Recoverable bool     `json:"recoverable"`
	Available   bool     `json:"available"`
}

// TestM1Workflow runs the whole M1 workflow with the real binary in a project
// that is also a Git repository (issue #18, ROADMAP M1). the individual
// commands have their own tests; this one checks that they fit together.
func TestM1Workflow(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git executable required for the workflow")
	}
	root := t.TempDir()
	f := commitFixture{
		opts: options{dir: root, env: []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}},
		git:  git, work: filepath.Join(root, ".erga", "work"), store: filepath.Join(root, ".erga", "store"),
	}
	project := func(args ...string) string {
		t.Helper()
		return f.gitCommand(t, exec.Command(git, args...))
	}
	codeCommit := func(message string) string {
		t.Helper()
		project("-c", "user.name=Code Author", "-c", "user.email=code@example.com", "commit", "-q", "-a", "-m", message)
		return strings.TrimSpace(project("rev-parse", "HEAD"))
	}
	run := func(args ...string) result {
		t.Helper()
		r := ergaWith(t, f.opts, args...)
		r.wantCode(t, 0)
		r.wantStderr(t)
		return r
	}

	project("init", "--initial-branch=main")
	writeCommitFixtureFile(t, filepath.Join(root, "source.txt"), []byte("code v1\n"))
	project("add", "source.txt")
	base := codeCommit("code: initial")

	// 1. init in the project, with a title.
	run("init", "--title", "m1 workflow").wantStdout(t)
	run("config", "user.name", "Workflow Author").wantStdout(t)
	run("config", "user.email", "workflow@example.com").wantStdout(t)
	var task struct{ ID, Title, Status string }
	if err := json.Unmarshal([]byte(readWork(t, f, "task.json")), &task); err != nil {
		t.Fatal(err)
	}
	if task.Title != "m1 workflow" || task.Status != "open" {
		t.Fatalf("task.json after init = %+v", task)
	}

	// 2. edit task.md and plan.md, add decisions.md. stage the first version
	// of task.md so that status reports staged, unstaged, and untracked files.
	f.write(t, "task.md", "# m1 workflow\n\n## objective\n\nprove the M1 workflow.\n")
	f.add(t, "task.json", "task.md")
	f.write(t, "task.md", "# m1 workflow\n\n## objective\n\nprove the M1 workflow end to end.\n")
	f.write(t, "plan.md", "# plan\n\n- [x] write the test\n- [ ] dogfood\n")
	f.write(t, "decisions.md", "# decisions\n\n- reuse the e2e harness.\n")

	// 3. status, human and JSON.
	run("status").wantStdout(t, "branch: main", "task: "+task.ID+" m1 workflow (open)",
		"code: main at "+base+" (recoverable, available)",
		"staged:   added task.json", "staged:   added task.md", "unstaged: modified task.md",
		"untracked: decisions.md", "untracked: plan.md")
	got := statusJSON(t, f.opts)
	wantStatusField(t, got, "branch", "main")
	wantStatusField(t, got, "commit", nil)
	wantStatusField(t, got, "task", map[string]any{"id": task.ID, "title": "m1 workflow", "status": "open"})
	wantStatusField(t, got, "changes", []any{
		map[string]any{"path": "decisions.md", "staged": "unmodified", "unstaged": "untracked"},
		map[string]any{"path": "plan.md", "staged": "unmodified", "unstaged": "untracked"},
		map[string]any{"path": "task.json", "staged": "added", "unstaged": "unmodified"},
		map[string]any{"path": "task.md", "staged": "added", "unstaged": "modified"},
	})
	wantStatusField(t, got, "git_available", true)
	wantStatusField(t, got, "code", map[string]any{
		"branch": "main", "commit": base, "snapshot": nil, "path": ".", "remotes": []any{}, "roots": []any{base},
		"dirty": false, "recoverable": true, "available": true,
	})

	// 4. stage everything and record a checkpoint with manual attribution.
	f.add(t, "-A")
	r := run("commit", "-m", "first checkpoint", "--kind", "checkpoint", "--agent", "Workflow Agent")
	first := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD"))
	r.wantStdout(t, first, "first checkpoint")
	run("status", "--short").wantStdout(t)

	// 5. change the code (a commit and an uncommitted change) and the task
	// files, then commit all tracked changes.
	writeCommitFixtureFile(t, filepath.Join(root, "source.txt"), []byte("code v2\n"))
	head := codeCommit("code: second")
	writeCommitFixtureFile(t, filepath.Join(root, "source.txt"), []byte("code v3, uncommitted\n"))
	f.write(t, "plan.md", "# plan\n\n- [x] write the test\n- [x] dogfood\n")
	f.write(t, "task.json", strings.Replace(readWork(t, f, "task.json"), `"status": "open"`, `"status": "in_progress"`, 1))
	run("status").wantStdout(t, "task: "+task.ID+" m1 workflow (in_progress)",
		"code: main at "+head+", uncommitted changes (not recoverable",
		"unstaged: modified plan.md", "unstaged: modified task.json")
	var dirty struct{ Code codeState }
	run("status", "--json").wantJSON(t, &dirty)
	// a dirty reference is not recoverable, but its base commit is available.
	wantCode(t, "status --json", dirty.Code, head, base, true, false)
	r = run("commit", "-a", "-m", "record progress")
	second := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD"))
	r.wantStdout(t, second, "record progress")
	if parent := strings.TrimSpace(f.runGit(t, "rev-parse", "HEAD~1")); parent != first {
		t.Fatalf("HEAD~1 = %s, want %s", parent, first)
	}
	run("status", "--short").wantStdout(t)

	// 6. log in all three forms, newest first.
	run("log").wantStdout(t, "commit "+second, "commit "+first, "kind: checkpoint", "kind: manual",
		"agent: Workflow Agent", "author: Workflow Author <workflow@example.com>", "record progress", "first checkpoint")
	r = run("log", "--oneline")
	if want := fmt.Sprintf("%s record progress\n%s first checkpoint\n", second[:7], first[:7]); r.stdout != want {
		r.errorf(t, "want %q", want)
	}
	var entries []historyEntry
	r = run("log", "--json")
	r.wantJSON(t, &entries)
	if len(entries) != 2 || entries[0].ID != second || entries[1].ID != first ||
		entries[0].Kind == nil || *entries[0].Kind != "manual" || entries[1].Kind == nil || *entries[1].Kind != "checkpoint" ||
		entries[0].Agents == nil || len(entries[0].Agents) != 0 || !reflect.DeepEqual(entries[1].Agents, []string{"Workflow Agent"}) ||
		entries[1].Author.Name != "Workflow Author" || entries[1].Author.Email != "workflow@example.com" ||
		entries[0].Message != "record progress" || entries[1].Message != "first checkpoint" {
		r.errorf(t, "unexpected log entries")
	}

	// 7. show a parent revision as text and HEAD as JSON.
	run("show", "HEAD~1").wantStdout(t, "commit "+first, "kind: checkpoint", "agent: Workflow Agent",
		"task: "+task.ID, "code: dirty=false, recoverable=true, available=true", "commit: "+base,
		"diff --git a/decisions.md b/decisions.md", "new file mode", "+- [ ] dogfood", "+prove the M1 workflow end to end.")
	var show struct {
		ID              string    `json:"id"`
		Kind            *string   `json:"kind"`
		Agents          []string  `json:"agents"`
		Parents         []string  `json:"parents"`
		MetadataVersion *int      `json:"metadata_version"`
		TaskID          *string   `json:"task_id"`
		Code            codeState `json:"code"`
		Diff            string    `json:"diff"`
	}
	r = run("show", "--json")
	r.wantJSON(t, &show)
	if show.ID != second || show.Kind == nil || *show.Kind != "manual" || show.Agents == nil || len(show.Agents) != 0 ||
		!reflect.DeepEqual(show.Parents, []string{first}) || show.MetadataVersion == nil || *show.MetadataVersion != 1 ||
		show.TaskID == nil || *show.TaskID != task.ID ||
		!strings.Contains(show.Diff, "-- [ ] dogfood\n+- [x] dogfood\n") || !strings.Contains(show.Diff, `+  "status": "in_progress",`) {
		r.errorf(t, "unexpected show")
	}
	wantCode(t, "show --json", show.Code, head, base, true, false)

	// 8. diff forms: work tree, index, two commits, --stat, --exit-code.
	run("diff", "--exit-code").wantStdout(t)
	f.write(t, "decisions.md", "# decisions\n\n- reuse the e2e harness.\n- run on every platform.\n")
	r = ergaWith(t, f.opts, "diff", "--exit-code")
	r.wantCode(t, 1)
	r.wantStdout(t, "diff --git a/decisions.md b/decisions.md", "+- run on every platform.")
	run("diff", "--staged", "--exit-code").wantStdout(t)
	f.add(t, "decisions.md")
	run("diff").wantStdout(t)
	run("diff", "--staged").wantStdout(t, "diff --git a/decisions.md b/decisions.md", "+- run on every platform.")
	r = run("diff", "HEAD~1", "HEAD")
	r.wantStdout(t, "status: open → in_progress", "diff --git a/plan.md b/plan.md", "+- [x] dogfood")
	if strings.Contains(r.stdout, "decisions.md") {
		r.errorf(t, "diff between commits includes the staged change")
	}
	run("diff", "--stat", "HEAD~1", "HEAD").wantStdout(t, "plan.md", "task.json", "2 files changed, 2 insertions(+), 2 deletions(-)")
	ergaWith(t, f.opts, "diff", "--exit-code", "HEAD~1", "HEAD").wantCode(t, 1)

	// 9. the store is a valid Git repository, and task state stays out of the
	// project's Git status.
	f.runGit(t, "fsck", "--strict")
	if got := project("status", "--porcelain", "--untracked-files=all"); got != " M source.txt\n" {
		t.Errorf("project git status = %q, want only the uncommitted code change", got)
	}
	if got := project("ls-files"); got != "source.txt\n" {
		t.Errorf("project git ls-files = %q", got)
	}
}

func readWork(t *testing.T, f commitFixture, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(f.work, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// wantCode checks a code reference to the project on branch main.
// the referenced commit exists locally, so the reference is always available.
func wantCode(t *testing.T, what string, c codeState, commit, root string, dirty, recoverable bool) {
	t.Helper()
	if c.Branch == nil || *c.Branch != "main" || c.Commit == nil || *c.Commit != commit || c.Path != "." ||
		c.Remotes == nil || len(c.Remotes) != 0 || !reflect.DeepEqual(c.Roots, []string{root}) || c.Dirty != dirty ||
		c.Recoverable != recoverable || !c.Available {
		t.Errorf("%s code = %+v, want commit %s on main, root %s, dirty %t, recoverable %t, available", what, c, commit, root, dirty, recoverable)
	}
}
