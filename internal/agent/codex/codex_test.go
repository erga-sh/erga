package codex

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/agent/agenttest"
)

const (
	fixtureID   = "s_01JD6X4A1B2C3D4E5F6G7H8J9K"
	fixtureUUID = "00000000-0000-4000-8000-000000000083"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("codex-cli " + cmp.Or(os.Getenv("ERGA_TEST_CODEX_VERSION"), release))
		return
	}
	os.Exit(m.Run())
}

func TestConformance(t *testing.T) {
	for _, name := range []string{"metadata", "legacy", "paginated", "unsupported-history", "unsupported-writer"} {
		t.Run(name, func(t *testing.T) {
			agenttest.Run(t, func(t *testing.T) agenttest.Suite {
				return prepareFixture(t, name)
			})
		})
	}
}

func TestFraming(t *testing.T) {
	s := prepareFixture(t, "metadata")
	f := s.Fixtures[0]
	source := readFixture(t, f.Ref.Source)
	for _, test := range []struct {
		name, tail string
		invalid    bool
	}{
		{"incomplete-object", `{"timestamp":"2026-12-05T10:00:00Z","type":"event_msg","payload":{`, false},
		{"split-code-point", "{\"timestamp\":\"2026-12-05T10:00:00Z\",\"type\":\"event_msg\",\"payload\":{\"message\":\"\xf0\x9f", false},
		{"missing-newline", `{"timestamp":"2026-12-05T10:00:00Z","type":"future","payload":{}}`, false},
		{"impossible-prefix", `{"timestamp":!`, true},
		{"invalid-line", "{broken}\n", true},
		{"invalid-kind", "{\"timestamp\":\"2026-12-05T10:00:00Z\",\"type\":42,\"payload\":{}}\n", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			err := s.Adapter.Capture(context.Background(), f.Ref, fixtureID, bytes.NewReader(append(bytes.Clone(source), test.tail...)), &out)
			if test.invalid != errors.Is(err, errRollout) || !test.invalid && (err != nil || !bytes.Equal(out.Bytes(), bytes.Replace(f.Expected, []byte(`"agent_version":"0.174.0",`), nil, 1))) {
				t.Fatalf("capture framing error = %v, output = %s", err, out.Bytes())
			}
		})
	}
}

func prepareFixture(t *testing.T, name string) agenttest.Suite {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, home, bin := filepath.Join(root, "project"), filepath.Join(root, "store"), filepath.Join(root, "bin")
	for _, dir := range []string{project, home, bin} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary := "codex"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if err := os.Link(executable, filepath.Join(bin, binary)); err != nil {
		if err := os.WriteFile(filepath.Join(bin, binary), readFixture(t, executable), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("CODEX_HOME", home)
	base := filepath.Join("..", "..", "..", "tests", "fixtures", "codex", name)
	rel := filepath.Join("sessions", "2026", "12", "05", "rollout-2026-12-05T10-00-00-"+fixtureUUID+".jsonl")
	source := filepath.Join(home, rel)
	if err := os.MkdirAll(filepath.Dir(source), 0700); err != nil {
		t.Fatal(err)
	}
	data := replaceProject(readFixture(t, filepath.Join(base, "source", rel)), project)
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	f := agenttest.Fixture{Name: name, Ref: agent.SessionRef{Key: fixtureUUID, VendorID: fixtureUUID, Project: project, Source: source, StartedAt: start}, ID: fixtureID}
	s := agenttest.Suite{Adapter: Adapter{}, Project: project, VendorRoot: home}
	if strings.HasPrefix(name, "unsupported-") {
		if strings.TrimSpace(string(readFixture(t, filepath.Join(base, "expected-error.txt")))) != "unsupported format" {
			t.Fatal("unknown expected error")
		}
		f.ExpectedError = errFormat
	} else {
		f.Expected = replaceProject(bytes.ReplaceAll(readFixture(t, filepath.Join(base, "expected.jsonl")), []byte("\r\n"), []byte("\n")), project)
		f.UnknownFieldSource = append([]byte(`{"extra_field":"ignored",`), data[1:]...)
	}
	if hook, err := os.ReadFile(filepath.Join(base, "hook.json")); err == nil {
		t.Chdir(project)
		f.Hook = replacePath(replaceProject(hook, project), "@SOURCE@", source)
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	s.Fixtures = []agenttest.Fixture{f}
	return s
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func replaceProject(data []byte, project string) []byte {
	return replacePath(data, "@PROJECT@", project)
}

func replacePath(data []byte, marker, path string) []byte {
	quoted, _ := json.Marshal(path)
	return bytes.ReplaceAll(data, []byte(`"`+marker+`"`), quoted)
}

func TestCaptureRejectsChangedOrigin(t *testing.T) {
	s := prepareFixture(t, "metadata")
	f := s.Fixtures[0]
	source := readFixture(t, f.Ref.Source)
	replacement, _ := json.Marshal(f.Ref.Project)
	other, _ := json.Marshal(t.TempDir())
	source = bytes.ReplaceAll(source, replacement, other)
	err := s.Adapter.Capture(context.Background(), f.Ref, fixtureID, bytes.NewReader(source), new(bytes.Buffer))
	if !errors.Is(err, errSource) {
		t.Fatalf("changed origin: %v", err)
	}
}

func TestCaptureArchiveFraming(t *testing.T) {
	s := prepareFixture(t, "legacy")
	f := s.Fixtures[0]
	source := readFixture(t, f.Ref.Source)
	f.Ref.Source = filepath.Join(s.VendorRoot, "archived_sessions", filepath.Base(f.Ref.Source))
	for _, data := range [][]byte{source[:len(source)-1], source[:bytes.IndexByte(source, '\n')], append(bytes.Clone(source), source...)} {
		err := s.Adapter.Capture(context.Background(), f.Ref, fixtureID, bytes.NewReader(data), new(bytes.Buffer))
		if !errors.Is(err, errRollout) {
			t.Fatalf("invalid archived input: %v", err)
		}
	}
}

func TestToolOutputTruncation(t *testing.T) {
	s := prepareFixture(t, "metadata")
	f := s.Fixtures[0]
	const prefix = `{"timestamp":"2026-12-05T10:00:00Z","type":"response_item","payload":{"type":"function_call_output","call_id":"call","name":"sample","output":"`
	text := strings.Repeat("x", (64<<10)-1) + "é"
	source := append(readFixture(t, f.Ref.Source), prefix+text+"\"}}\n"...)
	var out bytes.Buffer
	if err := s.Adapter.Capture(context.Background(), f.Ref, fixtureID, bytes.NewReader(source), &out); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(&out)
	var header map[string]any
	if err := decoder.Decode(&header); err != nil {
		t.Fatal(err)
	}
	var event struct {
		Truncated bool
		Tool      struct{ Output string }
	}
	if err := decoder.Decode(&event); err != nil {
		t.Fatal(err)
	}
	if len(event.Tool.Output) != (64<<10)-1 || !event.Truncated {
		t.Fatalf("output size %d, truncated %t", len(event.Tool.Output), event.Truncated)
	}
}

func TestDiscoveryRejectsUnsupportedRollouts(t *testing.T) {
	for _, test := range []struct {
		name, addition, version string
		want                    error
	}{
		{name: "unknown version", version: "0.999.0", want: errFormat},
		{name: "old version", version: "0.100.0", want: errFormat},
		{name: "missing version", want: errFormat},
		{name: "malformed version", version: "invalid", want: errFormat},
		{name: "fork", addition: `"forked_from_id":"00000000-0000-4000-8000-000000000001",`, want: errFormat},
		{name: "child", addition: `"subagent_history_start_ordinal":1,`, want: errFormat},
		{name: "history base", addition: `"history_base":{"ordinal":1},`, want: errFormat},
		{name: "missing metadata", want: errRollout},
		{name: "duplicate identity"},
		{name: "alternate name", want: errFormat},
		{name: "compressed only"},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := prepareFixture(t, "metadata")
			path := s.Fixtures[0].Ref.Source
			source := readFixture(t, path)
			switch test.name {
			case "duplicate identity":
				archive := filepath.Join(s.VendorRoot, "archived_sessions")
				if err := os.Mkdir(archive, 0700); err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(archive, filepath.Base(path))
			case "alternate name", "compressed only":
				replacement := strings.TrimSuffix(path, ".jsonl") + "-alt.jsonl"
				if test.name == "compressed only" {
					replacement = path + ".zst"
					source = []byte{0x28, 0xb5, 0x2f, 0xfd}
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				path = replacement
			case "missing metadata":
				source = bytes.Replace(source, []byte(`"type":"session_meta"`), []byte(`"type":"response_item"`), 1)
			default:
				replacement := test.addition
				if test.version != "" {
					replacement = `"cli_version":"` + test.version + `",`
				}
				source = bytes.Replace(source, []byte(`"cli_version":"0.174.0",`), []byte(replacement), 1)
				if test.addition != "" {
					source = bytes.Replace(source, []byte(test.addition), []byte(`"cli_version":"0.174.0",`+test.addition), 1)
				}
			}
			if err := os.WriteFile(path, source, 0600); err != nil {
				t.Fatal(err)
			}
			refs, err := s.Adapter.Sessions(t.Context(), s.Project)
			switch {
			case test.name == "duplicate identity":
				if err != nil || len(refs) != 2 || refs[0].VendorID != refs[1].VendorID || refs[0].Source == refs[1].Source {
					t.Fatalf("Sessions did not retain both candidates: %v, %v", refs, err)
				}
			case errors.Is(test.want, errFormat):
				if err != nil || len(refs) != 1 {
					t.Fatalf("Sessions returned %d refs, error %v", len(refs), err)
				}
				ref := refs[0]
				_, _, err = (Adapter{}).SnapshotSource(ref)
				if err == nil {
					err = s.Adapter.Capture(t.Context(), ref, fixtureID, bytes.NewReader(source), new(bytes.Buffer))
				}
				if !errors.Is(err, errFormat) {
					t.Fatalf("selected unsupported source returned %v", err)
				}
			case !errors.Is(err, test.want) || len(refs) != 0:
				t.Fatalf("Sessions returned %d refs, error %v, want %v", len(refs), err, test.want)
			}
		})
	}
}

func TestResolveHookRejectsUntrustedFields(t *testing.T) {
	s := prepareFixture(t, "legacy")
	payload := s.Fixtures[0].Hook
	for _, test := range []struct{ field, old, replacement string }{
		{"id", fixtureUUID, "00000000-0000-4000-8000-000000000001"},
		{"invocation directory", s.Project, filepath.Dir(s.Project)},
		{"null transcript", s.Fixtures[0].Ref.Source, ""},
		{"outside transcript", s.Fixtures[0].Ref.Source, filepath.Join(t.TempDir(), "outside.jsonl")},
	} {
		t.Run(test.field, func(t *testing.T) {
			old, _ := json.Marshal(test.old)
			replacement, _ := json.Marshal(test.replacement)
			if test.replacement == "" {
				replacement = []byte("null")
			}
			// A UUID is also part of the filename, so match its JSON string.
			input := bytes.Replace(payload, old, replacement, 1)
			ref, err := s.Adapter.ResolveHook(t.Context(), s.Project, input)
			if err == nil || ref != (agent.SessionRef{}) {
				t.Fatalf("untrusted hook resolved: %v", err)
			}
		})
	}
}

func TestResolveHookKeepsUnrelatedHistoryOutsideTheWorkerBudget(t *testing.T) {
	s := prepareFixture(t, "paginated")
	source := s.Fixtures[0].Ref.Source
	history := filepath.Join(s.VendorRoot, "sessions", "2025")
	for day := range 31 {
		dir := filepath.Join(history, "01", fmt.Sprintf("%02d", day+1))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for session := range 96 {
			name := fmt.Sprintf("rollout-2025-01-%02dT10-00-00-00000000-0000-4000-8000-%012d.jsonl", day+1, 1000+session)
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if runtime.GOOS != "windows" && os.Geteuid() > 0 {
		unrelated := filepath.Join(history, "01", "01")
		if err := os.Chmod(unrelated, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(unrelated, 0700); err != nil {
				t.Error(err)
			}
		})
	}
	// The system worker has 150 ms for association and capture together.
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	ref, err := s.Adapter.ResolveHook(ctx, s.Project, s.Fixtures[0].Hook)
	if err != nil || ref.Source != source || ctx.Err() != nil {
		t.Fatalf("hook resolution exceeded its budget or missed the selected source: %v, %v", err, ctx.Err())
	}
}
