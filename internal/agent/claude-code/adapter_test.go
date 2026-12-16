package claudecode

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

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
				var discoveryError error
				if tc.err == nil {
					f.Expected = []byte(replace.Replace(string(readFixture(t, filepath.Join(dir, "expected.jsonl")))))
					f.UnknownFieldSource = bytes.Replace(data, []byte(`"type":"user"`), []byte(`"type":"user","extra":{"foo":true}`), 1)
				} else {
					if strings.TrimSpace(string(readFixture(t, filepath.Join(dir, "expected-error.txt")))) != strings.TrimPrefix(tc.err.Error(), "claude-code: ") {
						t.Fatal("wrong fixture class")
					}
					discoveryError = tc.err
				}
				return agenttest.Suite{Adapter: Adapter{}, Project: project, VendorRoot: store, DiscoveryError: discoveryError, Fixtures: []agenttest.Fixture{f}}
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
	if err != nil || !d.Installed || d.Version != "" || d.SessionStore != "" || len(d.Capabilities) != 0 {
		t.Fatalf("unknown probe: %+v %v", d, err)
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
