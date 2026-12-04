package task

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMarshalTask(t *testing.T) {
	want := readValidFixture(t, "task.basic.json")
	model, err := Parse(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := model.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	assertStableJSON(t, got, want)
	model.Status = "typo"
	if _, err := model.Marshal(); err == nil || !strings.HasPrefix(err.Error(), "status:") {
		t.Fatalf("marshal accepted invalid status: %v", err)
	}
}

func TestTaskIDCanonicalization(t *testing.T) {
	canonical := readValidFixture(t, "task.basic.json")
	lowercase := readValidFixture(t, "task.lowercase-id.json")
	const upperID = "t_01JD6X3Q8Y9K2M4N5P6R7S8T9V"
	const lowerID = "t_01jd6x3q8y9k2m4n5p6r7s8t9v"
	mixed := bytes.Replace(lowercase, []byte(lowerID), []byte("t_01Jd6x3Q8y9K2M4n5p6r7s8t9v"), 1)

	for _, input := range [][]byte{canonical, lowercase, mixed} {
		model, err := Parse(input)
		if err != nil {
			t.Fatal(err)
		}
		if model.ID != upperID {
			t.Errorf("parsed id = %q, want %q", model.ID, upperID)
		}
	}

	model, err := Parse(canonical)
	if err != nil {
		t.Fatal(err)
	}
	model.ID = lowerID
	got, err := model.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	assertStableJSON(t, got, canonical)
}

func TestMarshalArtifacts(t *testing.T) {
	for _, name := range []string{"artifacts.external.json", "artifacts.empty.json"} {
		t.Run(name, func(t *testing.T) {
			want := readValidFixture(t, name)
			model, err := ParseArtifacts(want)
			if err != nil {
				t.Fatal(err)
			}
			got, err := model.Marshal()
			if err != nil {
				t.Fatal(err)
			}
			assertStableJSON(t, got, want)
		})
	}
	refs := Artifacts{Version: Version}
	if _, err := refs.Marshal(); err == nil || !strings.HasPrefix(err.Error(), "artifacts:") {
		t.Fatalf("marshal accepted a missing list: %v", err)
	}
}

func TestArtifactSizeIsExact(t *testing.T) {
	model, err := ParseArtifacts(readValidFixture(t, "artifacts.exact-size.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := model.Artifacts[0].Size; got != math.MaxInt64 {
		t.Fatalf("size = %d, want %d", got, int64(math.MaxInt64))
	}
}

func TestTemplate(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 123000000, time.FixedZone("local", 3600))
	model, err := newTask("solve the issue", now, &idGenerator{})
	if err != nil {
		t.Fatal(err)
	}
	if model.Version != Version || model.Status != Open || model.Title != "solve the issue" ||
		model.CreatedAt != "2026-12-04T11:00:00.123Z" || model.UpdatedAt != model.CreatedAt {
		t.Fatalf("unexpected task defaults: %+v", model)
	}
	data, err := model.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := Parse(data)
	if err != nil || reloaded != model {
		t.Fatalf("template round trip: %+v, %v", reloaded, err)
	}
	for _, heading := range []string{"## objective", "## acceptance criteria", "## constraints"} {
		if !strings.HasPrefix(MarkdownTemplate, heading+"\n") && !strings.Contains(MarkdownTemplate, "\n"+heading+"\n") {
			t.Errorf("missing heading %q", heading)
		}
	}
}

func TestNewTask(t *testing.T) {
	model, err := New("solve the issue")
	if err != nil {
		t.Fatal(err)
	}
	if err := model.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := New(""); err == nil || !strings.HasPrefix(err.Error(), "title:") {
		t.Fatalf("new task accepted an empty title: %v", err)
	}
}

func TestParseRejectsExtraJSON(t *testing.T) {
	data := append(readValidFixture(t, "task.basic.json"), []byte("{}")...)
	if _, err := Parse(data); err == nil {
		t.Fatal("accepted multiple JSON values")
	}
}

func assertStableJSON(t *testing.T, got, fixture []byte) {
	t.Helper()
	// Git may check fixtures out with CRLF. Output must always use LF.
	want := bytes.ReplaceAll(fixture, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(got, want) {
		t.Fatalf("marshal got %q, want %q", got, want)
	}
}

func readValidFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "spec", "schemas", "examples", "valid", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestMarshalArtifactsRejectsUserinfo(t *testing.T) {
	doc, err := ParseArtifacts(readValidFixture(t, "artifacts.external.json"))
	if err != nil {
		t.Fatal(err)
	}
	withUserinfo := doc.Artifacts[0]
	withUserinfo.URI = "https://example-user:placeholder@example.invalid/report.pdf"
	doc.Artifacts = append(doc.Artifacts, withUserinfo)

	data, err := doc.Marshal()
	const want = "artifacts[1].uri: must not contain userinfo (username or password)"
	if data != nil || err == nil || err.Error() != want {
		t.Fatalf("marshal got %d bytes and error %v, want no bytes and %q", len(data), err, want)
	}
}
