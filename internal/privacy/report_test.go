package privacy

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRedactName(t *testing.T) {
	tests := []struct {
		name, want string
		rules      []string
	}{
		{"work/notes.md", "work/notes.md", nil},
		{"work/artifacts/" + githubToken() + ".bin", "work/artifacts/[REDACTED:github-token].bin", []string{"github-token"}},
		{"work/" + awsKey() + "/" + gitlabToken(), "work/[REDACTED:aws-access-key-id]/[REDACTED:gitlab-token]", []string{"aws-access-key-id", "gitlab-token"}},
		{"work/artifacts/PASSWORD", "work/artifacts/PASSWORD", nil},
		{"work/PASSWORD=" + password() + ".txt", "work/PASSWORD=[REDACTED:secret-assignment]", []string{"secret-assignment"}},
		{"work/[REDACTED:github-token].bin", "work/[REDACTED:github-token].bin", nil},
	}
	for _, tt := range tests {
		got, found := RedactName(tt.name)
		if got != tt.want || strings.Join(ruleIDs(found), " ") != strings.Join(tt.rules, " ") {
			t.Errorf("RedactName = %q %v, want %q %v", got, ruleIDs(found), tt.want, tt.rules)
		}
		for _, f := range found {
			if f.Line != 0 {
				t.Errorf("name finding has a line: %+v", f)
			}
		}
	}
}

func digest(c byte) string { return strings.Repeat(string(c), 64) }

func TestParseInclusion(t *testing.T) {
	d := "0123456789abcdef" + digest('a')[:48]
	tests := []struct {
		value, path, printed string
	}{
		{"work/artifacts/diagram.png=" + d, "work/artifacts/diagram.png", "work/artifacts/diagram.png"},
		{"work/a=b.bin=" + d, "work/a=b.bin", "work/a=b.bin"},
		// The path is scanned alone: PASSWORD= followed by the digest
		// would be a finding, the path by itself is not.
		{"work/artifacts/PASSWORD=" + d, "work/artifacts/PASSWORD", "work/artifacts/PASSWORD"},
		{"work/artifacts/" + githubToken() + ".bin=" + d, "work/artifacts/" + githubToken() + ".bin", "work/artifacts/[REDACTED:github-token].bin"},
	}
	for _, tt := range tests {
		got, err := ParseInclusion(tt.value, 1)
		if err != nil {
			t.Fatalf("ParseInclusion(%q): %v", tt.value, err)
		}
		if got.Path != tt.path || got.SHA256 != d || got.Printed != tt.printed {
			t.Errorf("ParseInclusion(%q) = %+v", tt.value, got)
		}
	}
}

func TestParseInclusionRejectsMalformedValues(t *testing.T) {
	secret := githubToken()
	d := digest('a')
	bad := []string{
		"",
		secret,
		"=" + d,
		secret + "=" + d[:63],
		secret + "=" + d + "a",
		secret + "=" + strings.ToUpper(d),
		secret + "=" + digest('g'),
		secret + "=" + d + "=",
		secret + "=" + d[:63] + "\n",
	}
	for i, value := range bad {
		_, err := ParseInclusion(value, i+2)
		if err == nil {
			t.Fatalf("value %d accepted", i)
		}
		want := "invalid --include-unscanned value (argument " + string(rune('0'+(i+2)%10)) + ")"
		if i+2 < 10 && err.Error() != want {
			t.Errorf("value %d: error %q, want %q", i, err, want)
		}
		assertNoLeak(t, "diagnostic", []byte(err.Error()))
	}
}

func sampleReport() *Report {
	r := &Report{}
	name, nameFound := RedactName("work/artifacts/" + githubToken() + ".bin")
	r.AddName(name, nameFound)
	r.AddUnit("work/notes.md", []Finding{{Rule: "github-token", Line: 12}}, false)
	r.AddUnit("work/task.json", []Finding{{Rule: "bearer-token", Line: 3, Key: true}}, false)
	r.AddUnit("sessions/s_1.jsonl", []Finding{{Rule: "bearer-token", Line: 40}}, true)
	r.Omitted = append(r.Omitted, Omission{Path: name, Reason: NotText, Size: 1024, SHA256: digest('5')})
	r.Unscanned = append(r.Unscanned, Unscanned{Path: "work/artifacts/diagram.png", Size: 48213, SHA256: digest('9')})
	r.Refusals = append(r.Refusals, Refusal{Session: "s_2", Line: 7, Reason: LimitAfterRedaction})
	return r
}

func TestReportJSON(t *testing.T) {
	out, err := json.Marshal(sampleReport())
	if err != nil {
		t.Fatal(err)
	}
	assertNoLeak(t, "JSON report", out)
	want := `{"rules_version":"1","written":false,` +
		`"counts":{"findings":4,"redacted":1,"blocked":3,"omitted":1,"unscanned":1},` +
		`"findings":[` +
		`{"path":"work/artifacts/[REDACTED:github-token].bin","field":"path","rule":"github-token","action":"blocked"},` +
		`{"path":"work/notes.md","line":12,"rule":"github-token","action":"redacted"},` +
		`{"path":"work/task.json","line":3,"field":"key","rule":"bearer-token","action":"blocked"},` +
		`{"path":"sessions/s_1.jsonl","line":40,"rule":"bearer-token","action":"blocked"}],` +
		`"omitted":[{"path":"work/artifacts/[REDACTED:github-token].bin","reason":"not-text","size":1024,"sha256":"` + digest('5') + `"}],` +
		`"unscanned":[{"path":"work/artifacts/diagram.png","size":48213,"sha256":"` + digest('9') + `"}],` +
		`"refusals":[{"session":"s_2","line":7,"reason":"limit-after-redaction"}],` +
		`"notice":"` + Notice + `"}`
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

func TestEmptyReportJSONHasEveryArray(t *testing.T) {
	out, err := json.Marshal(&Report{Written: true})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"rules_version":"1","written":true,"counts":{"findings":0,"redacted":0,"blocked":0,"omitted":0,"unscanned":0},"findings":[],"omitted":[],"unscanned":[],"refusals":[],"notice":"` + Notice + `"}`
	if string(out) != want {
		t.Fatalf("got %s", out)
	}
}

func TestReportText(t *testing.T) {
	var out bytes.Buffer
	if err := sampleReport().WriteText(&out); err != nil {
		t.Fatal(err)
	}
	assertNoLeak(t, "text report", out.Bytes())
	want := "redaction rules 1: 4 findings (1 redacted, 3 blocked), 1 omitted, 1 included without scanning\n" +
		"blocked   work/artifacts/[REDACTED:github-token].bin path  github-token\n" +
		"redacted  work/notes.md:12  github-token\n" +
		"blocked   work/task.json:3 key  bearer-token\n" +
		"blocked   sessions/s_1.jsonl:40  bearer-token\n" +
		"omitted   work/artifacts/[REDACTED:github-token].bin  not-text  1024 bytes  sha256 " + digest('5') + "\n" +
		"unscanned work/artifacts/diagram.png  48213 bytes  sha256 " + digest('9') + "\n" +
		"refused   session s_2:7  limit-after-redaction\n" +
		"notice: " + Notice + "\n"
	if out.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", out.String(), want)
	}
}

func TestReportTextEscapesControls(t *testing.T) {
	r := &Report{}
	r.AddUnit("work/\x1b[31mred\x7f.md", []Finding{{Rule: "github-token", Line: 1}}, false)
	var out bytes.Buffer
	if err := r.WriteText(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `work/\u001b[31mred\u007f.md:1`) {
		t.Fatalf("controls not escaped: %q", out.String())
	}
	if strings.ContainsAny(out.String(), "\x1b\x7f") {
		t.Fatal("raw control in report")
	}
}

func TestSingularSummary(t *testing.T) {
	r := &Report{}
	r.AddUnit("a", []Finding{{Rule: "github-token", Line: 1}}, false)
	var out bytes.Buffer
	_ = r.WriteText(&out)
	if first, _, _ := strings.Cut(out.String(), "\n"); first != "redaction rules 1: 1 finding (1 redacted, 0 blocked), 0 omitted, 0 included without scanning" {
		t.Fatalf("summary %q", first)
	}
}

func TestWarning(t *testing.T) {
	got := Warning(Unscanned{Path: "work/artifacts/[REDACTED:github-token].bin\x1b", Size: 3, SHA256: digest('a')})
	want := `warning: included without scanning: work/artifacts/[REDACTED:github-token].bin\u001b (3 bytes, sha256 ` + digest('a') + `). it may contain secrets.`
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestBlocked(t *testing.T) {
	r := &Report{}
	r.AddUnit("work/a.md", []Finding{{Rule: "github-token", Line: 1}}, false)
	if r.Blocked() {
		t.Fatal("redacted finding blocks")
	}
	r.AddUnit("work/b.md", []Finding{{Rule: "github-token", Line: 1}}, true)
	if !r.Blocked() {
		t.Fatal("blocked finding does not block")
	}
}
