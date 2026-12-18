package privacy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

// jsonString encodes s as a JSON string for building documents.
func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func redactJSONString(t *testing.T, doc string) (string, []Finding) {
	t.Helper()
	out, found, err := RedactJSON([]byte(doc))
	if err != nil {
		t.Fatalf("RedactJSON: %v", err)
	}
	if !json.Valid(out) {
		t.Fatalf("redacted document is not valid JSON")
	}
	_, again, err := RedactJSON(out)
	if err != nil || len(again) != 0 {
		t.Fatalf("rescan: %v %v", err, again)
	}
	return string(out), found
}

func TestJSONRedactsOnlyAffectedStrings(t *testing.T) {
	doc := "{\n  \"title\": \"plain\",\n  \"note\": " + jsonString(t, "see "+githubToken()) + ",\n  \"n\": 1.50, \"ok\": true, \"none\": null\n}\n"
	got, found := redactJSONString(t, doc)
	assertNoLeak(t, "redacted document", []byte(got))
	want := "{\n  \"title\": \"plain\",\n  \"note\": \"see [REDACTED:github-token]\",\n  \"n\": 1.50, \"ok\": true, \"none\": null\n}\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if len(found) != 1 || found[0] != (Finding{Rule: "github-token", Line: 3}) {
		t.Fatalf("findings %+v", found)
	}
}

func TestJSONDecodesEscapes(t *testing.T) {
	escapedAWS := `"AKIA` + awsKey()[4:] + `"`
	block := keyBlock("RSA PRIVATE KEY", keyMaterial())
	escapedBlock := strings.ReplaceAll(jsonString(t, block), "-", `-`)
	doc := `{"a":` + escapedAWS + `,"b":` + escapedBlock + `}`
	got, found := redactJSONString(t, doc)
	if got != `{"a":"[REDACTED:aws-access-key-id]","b":"[REDACTED:private-key-block]"}` {
		t.Fatalf("got %q", got)
	}
	if strings.Join(ruleIDs(found), " ") != "aws-access-key-id private-key-block" {
		t.Fatalf("findings %v", ruleIDs(found))
	}
}

func TestJSONForm(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want []string
	}{
		{"kelvin sign key is not a name", `{"TO\u212aEN":"` + password() + `"}`, nil},
		{"member whose key is a name", `{"db_password":"` + password() + `"}`, []string{"secret-assignment"}},
		{"case-insensitive name", `{"GitHub.Token":"` + password() + `"}`, []string{"secret-assignment"}},
		{"low entropy value", `{"password":"aaaaaaaaaaaa"}`, nil},
		{"short value", `{"password":"Zq8Wm3X"}`, nil},
		{"placeholder value", `{"password":"${DB_PASSWORD_VALUE}"}`, nil},
		{"key is not a whole name", `{"password hint":"` + password() + `"}`, nil},
		{"non-string value", `{"password":12345678901234}`, nil},
		{"string inside an array", `{"password":["` + password() + `"]}`, nil},
		{"value of only markers", `{"password":"[REDACTED:github-token][REDACTED:secret-assignment]"}`, nil},
		{"text form inside a value", `{"cmd":"export TOKEN=` + password() + `"}`, []string{"secret-assignment"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := redactJSONString(t, tt.doc)
			if len(tt.want) > 0 {
				assertNoLeak(t, "redacted document", []byte(got))
			}
			if strings.Join(ruleIDs(found), " ") != strings.Join(tt.want, " ") {
				t.Fatalf("got %v, want %v", ruleIDs(found), tt.want)
			}
		})
	}
}

func TestJSONWholeValueIsRedacted(t *testing.T) {
	got, _ := redactJSONString(t, `{"api_key":"has space `+password()+`"}`)
	if got != `{"api_key":"[REDACTED:secret-assignment]"}` {
		t.Fatalf("got %q", got)
	}
}

func TestJSONKeyFindingsAreReportedNotRedacted(t *testing.T) {
	doc := "{\n" + jsonString(t, "id "+githubToken()) + ": 1}"
	out, found, err := RedactJSON([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != doc {
		t.Fatal("a key was changed")
	}
	if len(found) != 1 || found[0] != (Finding{Rule: "github-token", Line: 2, Key: true}) {
		t.Fatalf("findings %+v", found)
	}
}

func TestJSONRejectsInvalidAndUnscannable(t *testing.T) {
	secret := githubToken()
	tests := []struct {
		name   string
		doc    string
		reason Reason
	}{
		{"syntax error", `{"a": ` + secret + `}`, ""},
		{"two documents", `{} {}`, ""},
		{"empty", ``, ""},
		{"duplicate names", `{"a":"` + secret + `","a":1}`, ""},
		{"NUL byte", "{\"a\":\"\x00" + secret + "\"}", NotText},
		{"invalid UTF-8", "{\"a\":\"\xff" + secret + "\"}", NotText},
		{"over the bound", `{"a":"` + strings.Repeat("a", maxLine) + `"}`, LineTooLong},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := RedactJSON([]byte(tt.doc))
			if err == nil {
				t.Fatal("expected an error")
			}
			var u *UnscannableError
			switch {
			case tt.reason != "" && (!errors.As(err, &u) || u.Reason != tt.reason):
				t.Fatalf("error %v, want %s", err, tt.reason)
			case tt.reason == "" && !errors.Is(err, ErrInvalidJSON):
				t.Fatalf("error %v, want ErrInvalidJSON", err)
			}
			assertNoLeak(t, "error", []byte(err.Error()))
		})
	}
}

func TestJSONDocumentAtTheBound(t *testing.T) {
	doc := `{"a":"` + strings.Repeat("a", maxLine-8) + `"}`
	if _, _, err := RedactJSON([]byte(doc)); err != nil {
		t.Fatalf("document at the bound: %v", err)
	}
}

func redactLines(t *testing.T, in string) (string, []Finding, []int64) {
	t.Helper()
	var out bytes.Buffer
	found, over, err := RedactJSONLines(&out, strings.NewReader(in))
	if err != nil {
		t.Fatalf("RedactJSONLines: %v", err)
	}
	return out.String(), found, over
}

func TestJSONLines(t *testing.T) {
	header := `{"type":"session","version":"0.1","id":"s_1"}`
	clean := `{"type":"event","seq":1,"kind":"tool_result","tool":{"name":"Bash","output":"ok"}}`
	dirty := `{"type":"event","seq":2,"tool":{"input":{"command":"curl -H 'Authorization: Bearer ` + bearerValue() + `'"}}}`
	in := header + "\n" + clean + "\r\n" + dirty + "\n" + clean
	got, found, over := redactLines(t, in)
	records := strings.Split(got, "\n")
	if len(records) != 4 || records[0] != header || records[1] != clean+"\r" || records[3] != clean {
		t.Fatalf("records without findings changed or lines moved: %q", got)
	}
	for i, r := range records {
		if !json.Valid([]byte(strings.TrimSuffix(r, "\r"))) {
			t.Fatalf("record %d is not valid JSON: %q", i+1, r)
		}
	}
	if !strings.Contains(records[2], "Bearer [REDACTED:bearer-token]'") {
		t.Fatalf("record not redacted: %q", records[2])
	}
	if len(found) != 1 || found[0] != (Finding{Rule: "bearer-token", Line: 3}) || len(over) != 0 {
		t.Fatalf("findings %+v, over %v", found, over)
	}
	assertNoLeak(t, "redacted session", []byte(got))
	rescan, err := ScanJSONLines(strings.NewReader(got))
	if err != nil || len(rescan) != 0 {
		t.Fatalf("rescan: %v %v", err, rescan)
	}
}

func TestJSONLinesGrowthOverTheBound(t *testing.T) {
	// Short tokens whose markers are longer than they are.
	token := "AKIA" + strings.Repeat("ABCDEFGHIJKLMNOP", 1)
	unit := token + " "
	fill := strings.Repeat(unit, (maxLine-100)/len(unit))
	record := `{"a":"` + fill + `"}`
	in := `{"type":"session"}` + "\n" + record + "\n" + `{"ok":"` + githubToken() + `"}` + "\n"
	var out bytes.Buffer
	found, over, err := RedactJSONLines(&out, strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(over) != 1 || over[0] != 2 {
		t.Fatalf("over = %v, want [2]", over)
	}
	// The run still reports every finding, including those after the refusal.
	if last := found[len(found)-1]; last.Rule != "github-token" || last.Line != 3 {
		t.Fatalf("last finding %+v", last)
	}
}

func TestJSONLinesRecordAtTheBoundIsAccepted(t *testing.T) {
	record := `{"a":"` + strings.Repeat("a", maxLine-8) + `"}`
	_, _, over := redactLines(t, record+"\n")
	if len(over) != 0 {
		t.Fatalf("over = %v", over)
	}
}

func TestJSONLinesInvalidRecord(t *testing.T) {
	_, _, err := RedactJSONLines(io.Discard, strings.NewReader("{}\n\n{}\n"))
	if !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("blank record: %v", err)
	}
	_, _, err = RedactJSONLines(io.Discard, strings.NewReader("{}\n"+githubToken()+"\n"))
	if !errors.Is(err, ErrInvalidJSON) {
		t.Fatalf("bare token: %v", err)
	}
	assertNoLeak(t, "error", []byte(err.Error()))
}

func TestJSONIsDeterministic(t *testing.T) {
	doc := `{"password":"` + password() + `","x":[` + jsonString(t, "Bearer "+bearerValue()) + `]}`
	a, fa, _ := RedactJSON([]byte(doc))
	b, fb, _ := RedactJSON([]byte(doc))
	if !bytes.Equal(a, b) || len(fa) != len(fb) {
		t.Fatal("not deterministic")
	}
}
