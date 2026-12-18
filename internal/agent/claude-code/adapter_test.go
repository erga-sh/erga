package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/agent/agenttest"
)

const fixtureUUID = "10000000-0000-4000-8000-000000000001"
const fixtureID = "s_01JD6X4A1B2C3D4E5F6G7H8J9K"

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func makeDir(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func putFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestMain(m *testing.M) {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") == "claude" {
		if len(os.Args) != 2 || os.Args[1] != "--version" {
			os.Exit(3)
		}
		fmt.Println(os.Getenv("ERGA_TEST_CLAUDE_VERSION"))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func installProbe(t *testing.T, version string) {
	t.Helper()
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	probe := filepath.Join(dir, name)
	if err := os.WriteFile(probe, readFixture(t, exe), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("GORACE", strings.TrimSpace(os.Getenv("GORACE")+" atexit_sleep_ms=0"))
	t.Setenv("ERGA_TEST_CLAUDE_VERSION", version)
}

func TestConformance(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"normal", nil}, {"unknown-format", errFormat}, {"relocated", errOrigin},
		{"missing-origin", errOrigin}, {"outside-project", errOrigin}, {"rewritten", errOrigin},
		{"incomplete", errRecord}, {"malformed", errRecord},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agenttest.Run(t, func(t *testing.T) agenttest.Suite {
				project := makeDir(t, filepath.Join(t.TempDir(), "work"))
				child := makeDir(t, filepath.Join(project, "child"))
				outside := makeDir(t, filepath.Join(t.TempDir(), "outside"))
				config := t.TempDir()
				t.Setenv("CLAUDE_CONFIG_DIR", config)
				version := "2.1.332 (Claude Code)"
				if tc.name == "normal" {
					version = "9.9.9 (Claude Code)"
				}
				installProbe(t, version)
				store := makeDir(t, filepath.Join(config, "projects"))
				projectDir := makeDir(t, filepath.Join(store, projectFolder(project)))
				source := filepath.Join(projectDir, fixtureUUID+".jsonl")
				dir := filepath.Join("..", "..", "..", "tests", "fixtures", "claude-code", tc.name)
				vendor := readFixture(t, filepath.Join(dir, "source", "projects", "PROJECT", fixtureUUID+".jsonl"))
				quote := func(path string) string { s := fmt.Sprintf("%q", path); return s[1 : len(s)-1] }
				prefix := strings.Repeat("x", 65535)
				replace := strings.NewReplacer("PROJECT_CHILD", quote(child), "PROJECT", quote(project), "OUTSIDE", quote(outside),
					"UTF8_LIMIT_INPUT", prefix+"é", "UTF8_LIMIT_EXPECTED", prefix)
				data := []byte(replace.Replace(string(vendor)))
				putFixture(t, source, data)
				f := agenttest.Fixture{Name: tc.name, ID: fixtureID, Ref: reference(store, project, source, fixtureUUID), ExpectedError: tc.err}
				f.Ref.StartedAt = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
				if tc.err == nil {
					f.Expected = []byte(replace.Replace(string(readFixture(t, filepath.Join(dir, "expected.jsonl")))))
					f.UnknownFieldSource = bytes.Replace(data, []byte(`"type":"user"`), []byte(`"type":"user","extra":{"foo":true}`), 1)
				} else if strings.TrimSpace(string(readFixture(t, filepath.Join(dir, "expected-error.txt")))) != strings.TrimPrefix(tc.err.Error(), "claude-code: ") {
					t.Fatal("wrong fixture class")
				}
				// A rejected transcript stays listed. The suite checks that
				// capture rejects it with the fixture's class.
				return agenttest.Suite{Adapter: Adapter{}, Project: project, VendorRoot: store, Fixtures: []agenttest.Fixture{f}}
			})
		})
	}
}

func TestDetect(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	d, err := (Adapter{}).Detect(t.Context())
	if err != nil || d.Installed || d.Version != "" || d.SessionStore != "" || len(d.Capabilities) != 0 {
		t.Fatalf("missing probe: %+v %v", d, err)
	}
	installProbe(t, "unrecognized output")
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	d, err = (Adapter{}).Detect(t.Context())
	if err != nil || !d.Installed || d.Version != "" || d.SessionStore != "" || len(d.Capabilities) != 0 ||
		!slices.Equal(d.Unverified, []string{"protocol", "capture.hook"}) {
		t.Fatalf("unknown probe: %+v %v", d, err)
	}
}

func TestDetectCapabilityStatus(t *testing.T) {
	config := t.TempDir()
	makeDir(t, filepath.Join(config, "projects"))
	for _, tc := range []struct {
		version, store string
		want           map[string]string
	}{
		{"2.1.332 (Claude Code)", config, map[string]string{"protocol": agent.Supported, "capture.hook": agent.Supported, "capture.import": agent.Supported, "usage": agent.Supported}},
		{"2.1.345 (Claude Code)", config, map[string]string{"protocol": agent.Unverified, "capture.hook": agent.Unverified, "capture.import": agent.Supported, "usage": agent.Supported}},
		{"2.1.332 (Claude Code)", t.TempDir(), map[string]string{"protocol": agent.Supported, "capture.hook": agent.Unsupported, "capture.import": agent.Unsupported, "usage": agent.Unsupported}},
		{"2.1.345 (Claude Code)", t.TempDir(), map[string]string{"protocol": agent.Unverified, "capture.hook": agent.Unverified, "capture.import": agent.Unsupported, "usage": agent.Unsupported}},
	} {
		installProbe(t, tc.version)
		t.Setenv("CLAUDE_CONFIG_DIR", tc.store)
		d, err := (Adapter{}).Detect(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		tc.want["launch"] = agent.Unsupported
		for capability, want := range tc.want {
			if got := d.Status(capability); got != want {
				t.Errorf("%s, store %s: %s is %s, want %s", tc.version, tc.store, capability, got, want)
			}
		}
	}
}

func TestCaptureRejectsWrongDirectory(t *testing.T) {
	project := makeDir(t, filepath.Join(t.TempDir(), "work"))
	config := t.TempDir()
	store := makeDir(t, filepath.Join(config, "projects"))
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	source := filepath.Join(store, "wrong", fixtureUUID+".jsonl")
	var out bytes.Buffer
	err := (Adapter{}).Capture(t.Context(), reference(store, project, source, fixtureUUID), fixtureID, strings.NewReader(""), &out)
	if !errors.Is(err, errOrigin) || out.Len() != 0 {
		t.Fatalf("wrong directory: %v", err)
	}
}

func TestProjectFolder(t *testing.T) {
	for path, want := range map[string]string{
		"/work/example.git":            "-work-example-git",
		"C:\\work\\é😀":                 "C--work----",
		"/" + strings.Repeat("a", 200): "-" + strings.Repeat("a", 199) + "-b6ymvl",
	} {
		if got := projectFolder(path); got != want {
			t.Errorf("wrong project key: got %q want %q", got, want)
		}
	}
}

func TestCaptureSnapshotMetadata(t *testing.T) {
	project := makeDir(t, filepath.Join(t.TempDir(), "work"))
	config := t.TempDir()
	store := makeDir(t, filepath.Join(config, "projects"))
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	source := filepath.Join(store, projectFolder(project), fixtureUUID+".jsonl")
	ref := reference(store, project, source, fixtureUUID)
	template := readFixture(t, filepath.Join("..", "..", "..", "tests", "fixtures", "claude-code", "normal", "source", "projects", "PROJECT", fixtureUUID+".jsonl"))
	quoted := func(path string) string { s := fmt.Sprintf("%q", path); return s[1 : len(s)-1] }
	original := strings.NewReplacer("PROJECT_CHILD", quoted(filepath.Join(project, "child")), "PROJECT", quoted(project)).Replace(string(template))
	mixed := strings.Replace(original, `"model":"example-model"`, `"model":"different-model"`, 1)
	var out bytes.Buffer
	if err := (Adapter{}).Capture(t.Context(), ref, fixtureID, strings.NewReader(mixed), &out); err != nil {
		t.Fatal(err)
	}
	header, _, _ := strings.Cut(out.String(), "\n")
	if strings.Contains(header, `"model"`) {
		t.Fatal("mixed models were attributed to the whole session")
	}
	out.Reset()
	changed := struct {
		io.Reader
		io.ReaderAt
	}{Reader: strings.NewReader(mixed), ReaderAt: strings.NewReader(original)}
	if err := (Adapter{}).Capture(t.Context(), ref, fixtureID, changed, &out); !errors.Is(err, errSource) {
		t.Fatalf("changed selected prefix: %v", err)
	}
}

func TestRecordLimit(t *testing.T) {
	p := parser{}
	source := strings.NewReader(`{"type":"future","large":"` + strings.Repeat("x", maxRecord) + `"}` + "\n")
	if err := p.read(t.Context(), source); !errors.Is(err, errSize) {
		t.Fatalf("oversized input: %v", err)
	}
}

func normalTranscript(t *testing.T, project string) string {
	t.Helper()
	template := readFixture(t, filepath.Join("..", "..", "..", "tests", "fixtures", "claude-code", "normal", "source", "projects", "PROJECT", fixtureUUID+".jsonl"))
	quoted := func(path string) string { s := fmt.Sprintf("%q", path); return s[1 : len(s)-1] }
	return strings.NewReplacer("PROJECT_CHILD", quoted(filepath.Join(project, "child")), "PROJECT", quoted(project)).Replace(string(template))
}

func TestSessionsKeepsRejectedCandidates(t *testing.T) {
	project := makeDir(t, filepath.Join(t.TempDir(), "work"))
	makeDir(t, filepath.Join(project, "child"))
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	installProbe(t, "2.1.332 (Claude Code)")
	store := makeDir(t, filepath.Join(config, "projects"))
	dir := makeDir(t, filepath.Join(store, projectFolder(project)))
	normal := normalTranscript(t, project)
	const otherRelease = "30000000-0000-4000-8000-000000000003"
	const live = "40000000-0000-4000-8000-000000000004"
	write := func(id, data string) { putFixture(t, filepath.Join(dir, id+".jsonl"), []byte(data)) }
	write(fixtureUUID, normal)
	write(otherRelease, strings.ReplaceAll(strings.ReplaceAll(normal, fixtureUUID, otherRelease), `"version":"2.1.332"`, `"version":"2.1.400"`))
	// A live transcript whose newest record is still being written.
	write(live, strings.ReplaceAll(strings.ReplaceAll(normal, fixtureUUID, live), "2026-12-01T10:00:00", "2026-12-02T10:00:00")+`{"type":"assistant"`)
	// A newer run that started in a directory whose key collides with the
	// project's belongs to another project and is skipped.
	const foreign = "50000000-0000-4000-8000-000000000005"
	elsewhere := makeDir(t, project+"-elsewhere")
	quoted := func(path string) string { s := fmt.Sprintf("%q", path); return s[1 : len(s)-1] }
	write(foreign, strings.ReplaceAll(strings.ReplaceAll(normalTranscript(t, elsewhere), fixtureUUID, foreign), "2026-12-01T10:00:00", "2026-12-03T10:00:00"))
	// A run that started at the root and then left the project is listed.
	const left = "60000000-0000-4000-8000-000000000006"
	lines := strings.SplitAfter(strings.ReplaceAll(normal, fixtureUUID, left), "\n")
	lines[1] = strings.Replace(lines[1], `"cwd":"`+quoted(project)+`"`, `"cwd":"`+quoted(elsewhere)+`"`, 1)
	write(left, strings.ReplaceAll(strings.Join(lines, ""), "2026-12-01T10:00:00", "2026-11-30T10:00:00"))
	older := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(dir, otherRelease+".jsonl"), older, older); err != nil {
		t.Fatal(err)
	}

	list := func() []string {
		t.Helper()
		refs, err := Adapter{}.Sessions(t.Context(), project)
		if err != nil {
			t.Fatalf("one rejected transcript hid the others: %v", err)
		}
		var ids []string
		for _, ref := range refs {
			ids = append(ids, ref.VendorID)
			data := readFixture(t, ref.Source)
			err := Adapter{}.Capture(t.Context(), ref, fixtureID, bytes.NewReader(data), io.Discard)
			var want error
			switch ref.VendorID {
			case otherRelease:
				want = errFormat
			case live:
				want = errRecord
			case left:
				want = errOrigin
			}
			if !errors.Is(err, want) && (want != nil || err != nil) {
				t.Fatalf("capture %s: got %v, want %v", ref.VendorID, err, want)
			}
		}
		return ids
	}
	// The run from another release has no readable start. Its modification
	// time orders it, so it cannot hide behind older verified runs.
	if got := list(); !slices.Equal(got, []string{live, fixtureUUID, left, otherRelease}) {
		t.Fatalf("order: %v", got)
	}
	newer := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(dir, otherRelease+".jsonl"), newer, newer); err != nil {
		t.Fatal(err)
	}
	if got := list(); !slices.Equal(got, []string{otherRelease, live, fixtureUUID, left}) {
		t.Fatalf("order: %v", got)
	}
}

func TestUsageMergesRecordsOfOneResponse(t *testing.T) {
	project := makeDir(t, filepath.Join(t.TempDir(), "work"))
	config := t.TempDir()
	store := makeDir(t, filepath.Join(config, "projects"))
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	source := filepath.Join(store, projectFolder(project), fixtureUUID+".jsonl")
	ref := reference(store, project, source, fixtureUUID)
	opening, _, _ := strings.Cut(normalTranscript(t, project), "\n")
	transcript := opening + "\n"
	for i, response := range []struct{ id, usage string }{
		{"msg_a", `{"input_tokens":5}`},
		{"msg_a", `{"output_tokens":11}`},
		{"msg_a", `{"input_tokens":5,"cache_read_input_tokens":3}`},
		{"msg_b", `{"input_tokens":2,"output_tokens":3}`},
		{"msg_b", `{"input_tokens":2,"output_tokens":4}`},
		{"msg_c", `null`},
		{"msg_c", `{"input_tokens":7,"output_tokens":8}`},
	} {
		transcript += fmt.Sprintf(`{"type":"assistant","cwd":%q,"sessionId":%q,"version":"2.1.332","uuid":"20000000-0000-4000-8000-00000000010%d","parentUuid":"20000000-0000-4000-8000-000000000001","isSidechain":false,"timestamp":"2026-12-01T10:00:00+01:00","message":{"role":"assistant","content":[{"type":"text","text":"part"}],"id":%q,"model":"example-model","usage":%s}}`+"\n",
			project, fixtureUUID, i, response.id, response.usage)
	}
	usage := func(source io.Reader) []string {
		t.Helper()
		var out bytes.Buffer
		if err := (Adapter{}).Capture(t.Context(), ref, fixtureID, source, &out); err != nil {
			t.Fatal(err)
		}
		var events []string
		for line := range strings.Lines(out.String()) {
			var e struct {
				Kind   string `json:"kind"`
				Input  *int64 `json:"input_tokens"`
				Output *int64 `json:"output_tokens"`
			}
			if err := json.Unmarshal([]byte(line), &e); err != nil {
				t.Fatal(err)
			}
			if e.Kind == "message" {
				events = append(events, "m")
			}
			if e.Kind == "usage" {
				show := func(n *int64) string {
					if n == nil {
						return "-"
					}
					return fmt.Sprint(*n)
				}
				events = append(events, show(e.Input)+"/"+show(e.Output))
			}
		}
		return events
	}
	// Agreeing and complementary fields merge. A conflicting field is omitted.
	// The event follows the first record of the response that carries usage.
	want := []string{"m", "m", "5/11", "m", "m", "m", "2/-", "m", "m", "m", "7/8"}
	if got := usage(strings.NewReader(transcript)); !slices.Equal(got, want) {
		t.Fatalf("usage events: %q", got)
	}
	// A forward-only stream cannot see later records of a response.
	if got := usage(struct{ io.Reader }{strings.NewReader(transcript)}); slices.ContainsFunc(got, func(e string) bool { return e != "m" }) {
		t.Fatalf("forward-only usage: %q", got)
	}
}

// A run whose first cwd names the project through a symlink, or whose origin
// can no longer be resolved, is not associated with the project. It keeps its
// place without an identity so that --latest cannot fall back past it (#149).
// A run that started in another existing directory is skipped.
func TestSessionsHoldsPlaceOfUnverifiedOrigins(t *testing.T) {
	base := t.TempDir()
	project := makeDir(t, filepath.Join(base, "work"))
	makeDir(t, filepath.Join(project, "child"))
	alias := filepath.Join(makeDir(t, base), "alias")
	if err := os.Symlink(project, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	unrelated := makeDir(t, filepath.Join(base, "unrelated"))
	config := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", config)
	installProbe(t, "2.1.332 (Claude Code)")
	store := makeDir(t, filepath.Join(config, "projects"))
	dir := makeDir(t, filepath.Join(store, projectFolder(project)))
	// write stores a run that opens at start and was last modified at
	// modified.
	write := func(id, origin string, start, modified time.Time) {
		t.Helper()
		path := filepath.Join(dir, id+".jsonl")
		data := strings.ReplaceAll(normalTranscript(t, origin), fixtureUUID, id)
		data = strings.ReplaceAll(data, "2026-12-01T10:00:00+01:00", start.Format(time.RFC3339))
		putFixture(t, path, []byte(data))
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }
	valid := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	write(fixtureUUID, project, valid, valid)
	write("30000000-0000-4000-8000-000000000003", unrelated, day(5), day(5))
	// Each origin below cannot be shown to be another directory, so its run
	// holds a place, ordered by its opening timestamp, not by later writes.
	type place struct {
		start       time.Time
		placeholder bool
	}
	want := []place{{day(4), true}, {day(3), true}, {day(2), true}, {valid, false}, {valid.Add(-3 * time.Hour), true}}
	write("20000000-0000-4000-8000-000000000002", alias, day(4), day(9))
	write("40000000-0000-4000-8000-000000000004", filepath.Join(base, "removed"), day(3), day(3))
	// An alias replaced by a regular file still resolves.
	replaced := filepath.Join(base, "replaced")
	putFixture(t, replaced, nil)
	write("50000000-0000-4000-8000-000000000005", replaced, day(2), day(2))
	// An older alias run that received a later message does not block a
	// newer valid run.
	write("70000000-0000-4000-8000-000000000007", alias, valid.Add(-3*time.Hour), day(10))
	// On a case-insensitive volume, a case variant names the project itself.
	variant := filepath.Join(base, "WORK")
	if a, err := os.Stat(variant); err == nil {
		if b, err := os.Stat(project); err == nil && os.SameFile(a, b) {
			write("60000000-0000-4000-8000-000000000006", variant, day(6), day(6))
			want = append([]place{{day(6), true}}, want...)
		}
	}
	// Without a readable opening timestamp, the modification time orders it.
	write("80000000-0000-4000-8000-000000000008", alias, day(7), day(8))
	untimed := filepath.Join(dir, "80000000-0000-4000-8000-000000000008.jsonl")
	data, err := os.ReadFile(untimed)
	if err != nil {
		t.Fatal(err)
	}
	putFixture(t, untimed, []byte(strings.ReplaceAll(string(data), day(7).Format(time.RFC3339), "")))
	if err := os.Chtimes(untimed, day(8), day(8)); err != nil {
		t.Fatal(err)
	}
	want = append([]place{{day(8), true}}, want...)
	refs, err := Adapter{}.Sessions(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != len(want) {
		t.Fatalf("listed %d runs, want %d: %+v", len(refs), len(want), refs)
	}
	for i, w := range want {
		ref := refs[i]
		if !ref.StartedAt.Equal(w.start) {
			t.Fatalf("run %d starts at %v, want %v: %+v", i, ref.StartedAt, w.start, ref)
		}
		if !w.placeholder {
			if ref.VendorID != fixtureUUID || ref.Diagnostic != "" {
				t.Fatalf("valid run %d: %+v", i, ref)
			}
			continue
		}
		if ref.Key != "" || ref.VendorID != "" || ref.Diagnostic != errUnverifiedOrigin {
			t.Fatalf("placeholder %d: %+v", i, ref)
		}
		if strings.Contains(string(ref.Diagnostic), base) {
			t.Fatalf("diagnostic leaked a path: %q", ref.Diagnostic)
		}
	}
}
