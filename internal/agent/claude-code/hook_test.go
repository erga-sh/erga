package claudecode

import (
	json "encoding/json/v2"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/agent"
)

type hookCase struct {
	project, store, source string
	payload                map[string]any
}

func prepareHook(t *testing.T) hookCase {
	t.Helper()
	project := makeDir(t, filepath.Join(t.TempDir(), "work"))
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	store := makeDir(t, filepath.Join(config, "projects"))
	store, err := filepath.EvalSymlinks(store)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(makeDir(t, filepath.Join(store, projectFolder(project))), fixtureUUID+".jsonl")
	putFixture(t, source, []byte("{}\n"))
	return hookCase{project: project, store: store, source: source, payload: map[string]any{
		"hook_event_name": "SessionEnd", "session_id": fixtureUUID, "transcript_path": source, "cwd": project,
		"reason": "other", "permission_mode": "default",
	}}
}

func (h hookCase) resolve(t *testing.T, change func(map[string]any)) (agent.SessionRef, error) {
	t.Helper()
	payload := map[string]any{}
	for k, v := range h.payload {
		payload[k] = v
	}
	if change != nil {
		change(payload)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return Adapter{}.ResolveHook(t.Context(), h.project, data)
}

func TestResolveHookMatchesManualDiscovery(t *testing.T) {
	h := prepareHook(t)
	want := reference(h.store, h.project, h.source, fixtureUUID)
	for _, event := range []string{"SessionEnd", "Stop"} {
		ref, err := h.resolve(t, func(p map[string]any) { p["hook_event_name"] = event })
		if err != nil || ref != want {
			t.Fatalf("%s resolved %+v, %v; want %+v", event, ref, err, want)
		}
	}
	child := makeDir(t, filepath.Join(h.project, "child"))
	if ref, err := h.resolve(t, func(p map[string]any) { p["cwd"] = child }); err != nil || ref != want {
		t.Fatalf("a cwd inside the project resolved %+v, %v", ref, err)
	}
	store, appendable, err := Adapter{}.SnapshotSource(ref0(t, h))
	if err != nil || store != h.store || !appendable {
		t.Fatalf("SnapshotSource = %q, %v, %v", store, appendable, err)
	}
}

func ref0(t *testing.T, h hookCase) agent.SessionRef {
	t.Helper()
	ref, err := h.resolve(t, nil)
	if err != nil {
		t.Fatal(err)
	}
	return ref
}

func TestResolveHookRejectsUntrustedPayloads(t *testing.T) {
	h := prepareHook(t)
	outside := makeDir(t, filepath.Join(t.TempDir(), "outside"))
	other := filepath.Join(makeDir(t, filepath.Join(h.store, projectFolder(outside))), fixtureUUID+".jsonl")
	putFixture(t, other, []byte("{}\n"))
	sibling := "20000000-0000-4000-8000-000000000002"
	putFixture(t, filepath.Join(filepath.Dir(h.source), sibling+".jsonl"), []byte("{}\n"))
	copied := filepath.Join(t.TempDir(), fixtureUUID+".jsonl")
	putFixture(t, copied, []byte("{}\n"))
	for name, change := range map[string]func(map[string]any){
		"other event":          func(p map[string]any) { p["hook_event_name"] = "PreCompact" },
		"missing event":        func(p map[string]any) { delete(p, "hook_event_name") },
		"missing id":           func(p map[string]any) { delete(p, "session_id") },
		"case-folded id name":  func(p map[string]any) { p["Session_ID"] = p["session_id"]; delete(p, "session_id") },
		"case-folded event":    func(p map[string]any) { p["Hook_Event_Name"] = p["hook_event_name"]; delete(p, "hook_event_name") },
		"non-string id":        func(p map[string]any) { p["session_id"] = 1 },
		"invalid id":           func(p map[string]any) { p["session_id"] = "not-a-uuid" },
		"upper-case id":        func(p map[string]any) { p["session_id"] = "ABCDEF00-0000-4000-8000-000000000001" },
		"different id":         func(p map[string]any) { p["session_id"] = sibling },
		"relative transcript":  func(p map[string]any) { p["transcript_path"] = fixtureUUID + ".jsonl" },
		"missing transcript":   func(p map[string]any) { delete(p, "transcript_path") },
		"transcript outside":   func(p map[string]any) { p["transcript_path"] = copied },
		"other project folder": func(p map[string]any) { p["transcript_path"] = other },
		"other transcript":     func(p map[string]any) { p["transcript_path"] = filepath.Join(filepath.Dir(h.source), sibling+".jsonl") },
		"unclean transcript": func(p map[string]any) {
			p["transcript_path"] = filepath.Join(h.store, "x") + string(filepath.Separator) + ".." + string(filepath.Separator) + projectFolder(h.project) + string(filepath.Separator) + fixtureUUID + ".jsonl"
		},
		"absent transcript file": func(p map[string]any) {
			p["transcript_path"] = filepath.Join(filepath.Dir(h.source), "30000000-0000-4000-8000-000000000003.jsonl")
			p["session_id"] = "30000000-0000-4000-8000-000000000003"
		},
		"relative cwd":          func(p map[string]any) { p["cwd"] = "work" },
		"missing cwd":           func(p map[string]any) { delete(p, "cwd") },
		"cwd outside project":   func(p map[string]any) { p["cwd"] = outside },
		"cwd parent of project": func(p map[string]any) { p["cwd"] = filepath.Dir(h.project) },
	} {
		t.Run(name, func(t *testing.T) {
			if ref, err := h.resolve(t, change); err == nil || ref != (agent.SessionRef{}) {
				t.Fatalf("resolved %+v, %v", ref, err)
			}
		})
	}
	for name, data := range map[string]string{
		"not an object":   `[]`,
		"duplicate names": `{"session_id":"` + fixtureUUID + `","session_id":"` + fixtureUUID + `"}`,
		"trailing data":   `{} {}`,
		"oversized":       `{"padding":"` + strings.Repeat("x", 64<<10) + `"}`,
	} {
		if ref, err := (Adapter{}).ResolveHook(t.Context(), h.project, []byte(data)); err == nil || ref != (agent.SessionRef{}) {
			t.Errorf("%s resolved %+v, %v", name, ref, err)
		}
	}
	t.Run("payload error carries no payload data", func(t *testing.T) {
		_, err := h.resolve(t, func(p map[string]any) { p["cwd"] = outside })
		if strings.Contains(err.Error(), outside) || !strings.HasPrefix(err.Error(), "claude-code: ") {
			t.Fatalf("diagnostic %q", err)
		}
	})
}

func TestResolveHookRejectsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	h := prepareHook(t)
	target := filepath.Join(t.TempDir(), "elsewhere.jsonl")
	putFixture(t, target, []byte("{}\n"))
	if err := os.Remove(h.source); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, h.source); err != nil {
		t.Fatal(err)
	}
	if ref, err := h.resolve(t, nil); !errors.Is(err, errSource) || ref != (agent.SessionRef{}) {
		t.Fatalf("symlinked primary transcript resolved %+v, %v", ref, err)
	}
	escape := filepath.Join(h.project, "escape")
	if err := os.Symlink(t.TempDir(), escape); err != nil {
		t.Fatal(err)
	}
	if ref, err := h.resolve(t, func(p map[string]any) { p["cwd"] = escape }); !errors.Is(err, errOrigin) || ref != (agent.SessionRef{}) {
		t.Fatalf("cwd escaping through a symlink resolved %+v, %v", ref, err)
	}
}

func TestDetectAdvertisesHookCaptureWithStore(t *testing.T) {
	installProbe(t, "9.9.9 (Claude Code)")
	config := t.TempDir()
	makeDir(t, filepath.Join(config, "projects"))
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	d, err := Adapter{}.Detect(t.Context())
	if err != nil || !slices.Contains(d.Capabilities, "capture.hook") || slices.Contains(d.Capabilities, "protocol") {
		t.Fatalf("detection %+v, %v", d, err)
	}
}

func TestDecodeObjectRejectsTrailingBytes(t *testing.T) {
	t.Parallel()
	for _, data := range []string{`{"a":1} garbage`, `{"a":1} {}`, `{"a":1}]`} {
		var v map[string]any
		if err := decodeObject([]byte(data), &v); err == nil {
			t.Errorf("%q decoded", data)
		}
	}
	var v map[string]any
	if err := decodeObject([]byte("{\"a\":1}\n"), &v); err != nil {
		t.Fatalf("valid payload with a trailing newline: %v", err)
	}
}
