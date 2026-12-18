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

func TestHookSetupRequirement(t *testing.T) {
	if err := (Adapter{}).HookSetupRequirement(agent.Detection{Installed: true, Version: release}); err != nil {
		t.Fatalf("verified release rejected: %v", err)
	}
	for _, version := range []string{"2.1.345", ""} {
		err := (Adapter{}).HookSetupRequirement(agent.Detection{Installed: true, Version: version})
		if err == nil || !strings.Contains(err.Error(), release) {
			t.Fatalf("release %q: %v", version, err)
		}
	}
}

func TestPlanProjectSetupProtocolOnly(t *testing.T) {
	// The settings file is never read: malformed or erga-owned hook
	// configuration neither blocks nor changes protocol-only setup.
	settings := func(string) ([]byte, error) { return nil, fs.ErrPermission }
	read := func(name string) ([]byte, error) {
		if name == settingsFile {
			return settings(name)
		}
		return nil, nil
	}
	edits, err := Adapter{}.PlanProjectSetup(read, agent.SetupRequest{ProtocolOnly: true})
	if err != nil || len(edits) != 1 || edits[0].Path != instructionFile || !edits[0].Exclude ||
		!bytes.Contains(edits[0].After, []byte("<!-- erga:protocol begin version=1 -->")) {
		t.Fatalf("protocol-only setup = %+v, %v", edits, err)
	}
	installed := edits[0].After
	read = func(name string) ([]byte, error) {
		if name == settingsFile {
			return settings(name)
		}
		return installed, nil
	}
	edits, err = Adapter{}.PlanProjectSetup(read, agent.SetupRequest{Remove: true, ProtocolOnly: true})
	if err != nil || len(edits) != 1 || edits[0].Path != instructionFile || edits[0].After != nil {
		t.Fatalf("protocol-only removal = %+v, %v", edits, err)
	}
}

func TestPlanProjectSetupTargets(t *testing.T) {
	installProbe(t, "2.1.332 (Claude Code)")
	edits, err := Adapter{}.PlanProjectSetup(reader(nil), agent.SetupRequest{})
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
	edits, err = Adapter{}.PlanProjectSetup(reader(map[string][]byte{"CLAUDE.local.md": []byte("notes\n")}), agent.SetupRequest{})
	if err != nil || edits[0].Exclude || !edits[1].Exclude {
		t.Fatalf("setup with existing instructions = %+v, %v", edits, err)
	}
	removed, err := Adapter{}.PlanProjectSetup(reader(map[string][]byte{"CLAUDE.local.md": protocol.After, ".claude/settings.local.json": hooks.After}), agent.SetupRequest{Remove: true})
	// Deleting an existing settings file keeps the local-file check, so the
	// shared planner rejects a tracked hook target before removal deletes it.
	if err != nil || removed[0].After != nil || removed[1].After != nil || removed[0].Exclude || !removed[1].Exclude {
		t.Fatalf("removal = %+v, %v", removed, err)
	}
	if _, err := (Adapter{}).PlanProjectSetup(reader(map[string][]byte{".claude/settings.local.json": []byte("{")}), agent.SetupRequest{}); err == nil {
		t.Fatal("malformed settings accepted")
	}
	failing := func(string) ([]byte, error) { return nil, fs.ErrPermission }
	if _, err := (Adapter{}).PlanProjectSetup(failing, agent.SetupRequest{}); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("read error = %v", err)
	}
}

func TestPlanProjectSetupRejectsSettingsHookAuthorizationCannotRead(t *testing.T) {
	installProbe(t, "2.1.332 (Claude Code)")
	for name, size := range map[string]int{"already too large": maxSettingsSize, "crosses the limit": maxSettingsSize - 20} {
		settings := []byte(`{"model":"` + strings.Repeat("x", size) + `"}`)
		if _, err := (Adapter{}).PlanProjectSetup(reader(map[string][]byte{".claude/settings.local.json": settings}), agent.SetupRequest{}); err == nil {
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
