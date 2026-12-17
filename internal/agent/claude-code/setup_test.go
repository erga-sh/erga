package claudecode

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/agent"
)

func reader(files map[string][]byte) func(string) ([]byte, error) {
	return func(path string) ([]byte, error) { return files[path], nil }
}

func TestPlanProjectSetupRequiresVerifiedRelease(t *testing.T) {
	for _, version := range []string{"9.9.9 (Claude Code)", "unrecognized"} {
		installProbe(t, version)
		if _, err := (Adapter{}).PlanProjectSetup(reader(nil), false); err == nil {
			t.Fatalf("setup accepted release %q", version)
		}
	}
	// Removal works whatever is installed.
	installProbe(t, "9.9.9 (Claude Code)")
	edits, err := Adapter{}.PlanProjectSetup(reader(nil), true)
	if err != nil || len(edits) != 2 || edits[0].After != nil || edits[1].After != nil {
		t.Fatalf("removal from an empty project = %+v, %v", edits, err)
	}
}

func TestPlanProjectSetupTargets(t *testing.T) {
	installProbe(t, "2.1.332 (Claude Code)")
	edits, err := Adapter{}.PlanProjectSetup(reader(nil), false)
	if err != nil || len(edits) != 2 {
		t.Fatalf("setup = %+v, %v", edits, err)
	}
	protocol, hooks := edits[0], edits[1]
	if protocol.Path != "CLAUDE.local.md" || !protocol.Exclude || !bytes.Contains(protocol.After, []byte("<!-- erga:protocol begin version=1 -->")) {
		t.Fatalf("protocol edit %s %q", protocol.Path, protocol.After)
	}
	if hooks.Path != ".claude/settings.local.json" || !hooks.Exclude || !bytes.Contains(hooks.After, []byte(`"SessionEnd"`)) ||
		bytes.Contains(hooks.After, []byte(`"Stop"`)) {
		t.Fatalf("hook edit %+v %s", hooks, hooks.After)
	}
	// A pre-existing tracked instruction file is edited in place without an
	// exclusion; the hook target is always local.
	edits, err = Adapter{}.PlanProjectSetup(reader(map[string][]byte{"CLAUDE.local.md": []byte("notes\n")}), false)
	if err != nil || edits[0].Exclude || !edits[1].Exclude {
		t.Fatalf("setup with existing instructions = %+v, %v", edits, err)
	}
	removed, err := Adapter{}.PlanProjectSetup(reader(map[string][]byte{"CLAUDE.local.md": protocol.After, ".claude/settings.local.json": hooks.After}), true)
	// Deleting an existing settings file keeps the local-file check, so the
	// shared planner rejects a tracked hook target before removal deletes it.
	if err != nil || removed[0].After != nil || removed[1].After != nil || removed[0].Exclude || !removed[1].Exclude {
		t.Fatalf("removal = %+v, %v", removed, err)
	}
	if _, err := (Adapter{}).PlanProjectSetup(reader(map[string][]byte{".claude/settings.local.json": []byte("{")}), false); err == nil {
		t.Fatal("malformed settings accepted")
	}
	failing := func(string) ([]byte, error) { return nil, fs.ErrPermission }
	if _, err := (Adapter{}).PlanProjectSetup(failing, false); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("read error = %v", err)
	}
}

func TestPlanProjectSetupRejectsSettingsHookAuthorizationCannotRead(t *testing.T) {
	installProbe(t, "2.1.332 (Claude Code)")
	for name, size := range map[string]int{"already too large": maxSettingsSize, "crosses the limit": maxSettingsSize - 20} {
		settings := []byte(`{"model":"` + strings.Repeat("x", size) + `"}`)
		if _, err := (Adapter{}).PlanProjectSetup(reader(map[string][]byte{".claude/settings.local.json": settings}), false); err == nil {
			t.Errorf("%s: setup accepted settings that authorization cannot read", name)
		}
	}
}

func TestAuthorizeProjectHookRequiresLocalGroup(t *testing.T) {
	project := t.TempDir()
	payload := []byte(`{"hook_event_name":"SessionEnd"}`)
	authorize := func(data []byte) bool { return Adapter{}.AuthorizeProjectHook(t.Context(), project, data) }
	if authorize(payload) {
		t.Fatal("a project without local settings authorized the hook")
	}
	installed, err := editSettings(nil, false)
	if err != nil {
		t.Fatal(err)
	}
	settings := filepath.Join(makeDir(t, filepath.Join(project, ".claude")), "settings.local.json")
	for name, data := range map[string][]byte{
		"other command": bytes.Replace(installed, []byte("claude-code"), []byte("codex"), 1),
		"malformed":     []byte("{"),
	} {
		putFixture(t, settings, data)
		if authorize(payload) {
			t.Fatalf("%s authorized the hook", name)
		}
	}
	putFixture(t, settings, installed)
	if !authorize(payload) {
		t.Fatal("the installed local group did not authorize SessionEnd")
	}
	for _, data := range []string{`{"hook_event_name":"Stop"}`, `{"hook_event_name":"PreCompact"}`, `[]`} {
		if authorize([]byte(data)) {
			t.Fatalf("%s was authorized by the SessionEnd group", data)
		}
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if authorize(payload) {
		t.Fatal("removed settings authorized the hook")
	}
}

var _ agent.ProjectSetup = Adapter{}
var _ agent.ProjectHookAuthorizer = Adapter{}
