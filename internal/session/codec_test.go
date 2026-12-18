package session_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/session"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func examples(t *testing.T) []string {
	t.Helper()
	doc, err := os.ReadFile("../../spec/AGENT.md")
	if err != nil {
		t.Fatal(err)
	}
	markdown := strings.ReplaceAll(string(doc), "\r\n", "\n")
	_, section, found := strings.Cut(markdown, "## normalized session\n")
	_, block, fenced := strings.Cut(section, "```json\n")
	example, _, closed := strings.Cut(block, "\n```")
	if !found || !fenced || !closed {
		t.Fatal("normalized session example missing")
	}
	return strings.Split(example, "\n")
}

func transcode(src string) (string, error) {
	var out bytes.Buffer
	d, e := session.NewDecoder(strings.NewReader(src)), session.NewEncoder(&out)
	h, err := d.ReadHeader()
	if err != nil {
		return "", err
	}
	if err := e.WriteHeader(h); err != nil {
		return "", err
	}
	for {
		event, err := d.ReadEvent()
		if errors.Is(err, io.EOF) {
			return out.String(), nil
		}
		if err != nil {
			return "", err
		}
		if err := e.WriteEvent(event); err != nil {
			return "", err
		}
	}
}

func TestExamplesAndWriterRoundTrip(t *testing.T) {
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	schema, err := compiler.Compile("../../spec/schemas/session.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	source := strings.Join(examples(t), "\n") + "\n"
	first, err := transcode(source)
	if err != nil {
		t.Fatal(err)
	}
	second, err := transcode(first)
	if err != nil || second != first {
		t.Fatalf("writer round trip changed: %v\n%s\n%s", err, first, second)
	}
	if strings.Count(first, "\n") != len(examples(t)) || !strings.HasSuffix(first, "\n") {
		t.Fatal("writer did not emit one LF-terminated line per record")
	}
	var records [2][]any
	for i, doc := range []string{source, first} {
		for line := range strings.SplitSeq(strings.TrimSuffix(doc, "\n"), "\n") {
			record, err := jsonschema.UnmarshalJSON(strings.NewReader(line))
			if err != nil {
				t.Fatal(err)
			}
			records[i] = append(records[i], record)
			if err := schema.Validate(record); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !reflect.DeepEqual(records[0], records[1]) {
		t.Fatalf("documented records changed on decode and encode: %s", first)
	}
}

func TestSchemaRejectsTimestampBoundsWithoutFormatAssertion(t *testing.T) {
	schema, err := jsonschema.NewCompiler().Compile("../../spec/schemas/session.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	path := "../../spec/schemas/examples/invalid/session.bad-timestamp.json"
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	record, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(record); err == nil {
		t.Fatal("schema accepted the out-of-range timestamp example")
	}
	for _, timestamp := range []string{"2026-13-05T10:00:00Z", "2026-12-45T10:00:00Z", "2026-12-05T99:00:00Z", "2026-12-05T10:60:00Z", "2026-12-05T23:59:59Z"} {
		record.(map[string]any)["time"] = timestamp
		if err := schema.Validate(record); (err == nil) != (timestamp == "2026-12-05T23:59:59Z") {
			t.Errorf("schema validation of %s: %v", timestamp, err)
		}
	}
}

func TestReaderCompatibility(t *testing.T) {
	lines := examples(t)
	input := strings.Replace(lines[0], `"type":`, `"New":false,"type":`, 1) + "\r\n" +
		`{"type":"event","seq":1.0,"kind":"tool_call","tool":{"name":"x","input":{"x":1,"x":2},"New":true},"Role":"ignored"}` + "\r\n" +
		`{"type":"event","seq":2e0,"time":"2026-12-05T10:00:02.123456789012Z","role":"system","kind":"secret-kind","tool":false,"text":"secret-payload"}`
	out, err := transcode(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{`"New"`, `"Role"`, "secret"} {
		if strings.Contains(out, forbidden) {
			t.Errorf("output includes discarded %s", forbidden)
		}
	}
	d := session.NewDecoder(strings.NewReader(out))
	if _, err := d.ReadHeader(); err != nil {
		t.Fatal(err)
	}
	call, err := d.ReadEvent()
	if err != nil || call.Tool == nil || string(call.Tool.Input) != `{"x":1,"x":2}` {
		t.Fatalf("opaque input changed: %+v, %v", call, err)
	}
	note, err := d.ReadEvent()
	if err != nil || note.Kind != "note" || note.Seq != 2 || note.Role != "system" ||
		note.Time != "2026-12-05T10:00:02.123456789012Z" || note.Text != "unknown event kind" || note.Data != nil {
		t.Fatalf("unexpected replacement note: %+v, %v", note, err)
	}
}

func TestInvalidRecords(t *testing.T) {
	h := examples(t)[0]
	const prefix = `{"type":"event","seq":1,`
	tests := []struct {
		name, input string
		want        error
	}{
		{"empty", "", session.ErrHeader},
		{"header first", prefix + `"kind":"note","text":""}`, session.ErrHeader},
		{"second header", h + "\n" + h, session.ErrHeader},
		{"wrong event type", h + "\n" + `{"type":"other","seq":1,"kind":"note","text":""}`, session.ErrRecord},
		{"version", strings.Replace(h, "0.1", "secret", 1), session.ErrHeader},
		{"id", strings.Replace(h, "s_01", "s_81", 1), session.ErrRecord},
		{"agent", strings.Replace(h, "claude-code", "claude--code", 1), session.ErrRecord},
		{"vendor format", strings.Replace(h, "example-jsonl/1", "", 1), session.ErrRecord},
		{"project", strings.Replace(h, "/work/project", "", 1), session.ErrRecord},
		{"agent version", strings.Replace(h, `"2.1.0"`, "null", 1), session.ErrRecord},
		{"model", strings.Replace(h, `"example-model"`, "false", 1), session.ErrRecord},
		{"vendor session id", strings.Replace(h, "run-42", "", 1), session.ErrRecord},
		{"started at", strings.Replace(h, "10:00:00Z", "10:00:00+00:00", 1), session.ErrTimestamp},
		{"ended at", h[:len(h)-1] + `,"ended_at":"2026-02-31T10:00:00Z"}`, session.ErrTimestamp},
		{"invalid utf8", h + "\n" + prefix + `"kind":"note","text":"` + string([]byte{0xff}) + `"}`, session.ErrRecord},
		{"non-object", h + "\n[]", session.ErrRecord},
		{"blank line", h + "\n\n", session.ErrRecord},
		{"multiple records", h + " " + h, session.ErrRecord},
		{"pretty record spans lines", h + "\n{\n" + prefix[1:] + `"kind":"note","text":""}`, session.ErrRecord},
		{"missing sequence", h + "\n" + `{"type":"event","kind":"note","text":""}`, session.ErrSequence},
		{"gap", h + "\n" + `{"type":"event","seq":2,"kind":"note","text":""}`, session.ErrSequence},
		{"repeat", h + "\n" + prefix + `"kind":"note","text":""}` + "\n" + prefix + `"kind":"note","text":""}`, session.ErrSequence},
		{"zero sequence", h + "\n" + `{"type":"event","seq":0,"kind":"note","text":""}`, session.ErrSequence},
		{"sequence overflow", h + "\n" + `{"type":"event","seq":9223372036854775808,"kind":"note","text":""}`, session.ErrSequence},
		{"fractional sequence", h + "\n" + `{"type":"event","seq":1.1,"kind":"note","text":""}`, session.ErrSequence},
		{"kind", h + "\n" + prefix + `"kind":""}`, session.ErrRecord},
		{"role", h + "\n" + prefix + `"kind":"future","role":"secret"}`, session.ErrRecord},
		{"leap second", h + "\n" + prefix + `"kind":"future","time":"2016-12-31T23:59:60Z"}`, session.ErrTimestamp},
		{"timestamp null", h + "\n" + prefix + `"kind":"future","time":null}`, session.ErrTimestamp},
		{"timestamp numeric offset", h + "\n" + prefix + `"kind":"future","time":"2026-12-05T10:00:02+00:00"}`, session.ErrTimestamp},
		{"timestamp lowercase zone", h + "\n" + prefix + `"kind":"future","time":"2026-12-05T10:00:02z"}`, session.ErrTimestamp},
		{"timestamp comma fraction", h + "\n" + prefix + `"kind":"future","time":"2026-12-05T10:00:02,1Z"}`, session.ErrTimestamp},
		{"message role missing", h + "\n" + prefix + `"kind":"message","text":""}`, session.ErrRecord},
		{"message text null", h + "\n" + prefix + `"kind":"message","role":"user","text":null}`, session.ErrRecord},
		{"call tool", h + "\n" + prefix + `"kind":"tool_call","tool":null}`, session.ErrRecord},
		{"call name", h + "\n" + prefix + `"kind":"tool_call","tool":{"name":"","input":null}}`, session.ErrRecord},
		{"call input", h + "\n" + prefix + `"kind":"tool_call","tool":{"name":"x"}}`, session.ErrRecord},
		{"result name", h + "\n" + prefix + `"kind":"tool_result","tool":{"output":""}}`, session.ErrRecord},
		{"result output", h + "\n" + prefix + `"kind":"tool_result","tool":{"name":"x"}}`, session.ErrRecord},
		{"result error", h + "\n" + prefix + `"kind":"tool_result","tool":{"name":"x","output":"","error":"false"}}`, session.ErrRecord},
		{"truncated", h + "\n" + prefix + `"kind":"tool_result","tool":{"name":"x","output":""},"truncated":false}`, session.ErrRecord},
		{"file path", h + "\n" + prefix + `"kind":"file_change","change":"edit","path":""}`, session.ErrRecord},
		{"file change", h + "\n" + prefix + `"kind":"file_change","change":"rename","path":"x"}`, session.ErrRecord},
		{"usage missing", h + "\n" + prefix + `"kind":"usage"}`, session.ErrRecord},
		{"usage negative", h + "\n" + prefix + `"kind":"usage","input_tokens":-1}`, session.ErrRecord},
		{"usage overflow", h + "\n" + prefix + `"kind":"usage","output_tokens":9223372036854775808}`, session.ErrRecord},
		{"note text", h + "\n" + prefix + `"kind":"note"}`, session.ErrRecord},
		{"duplicate header key", strings.Replace(h, `"type":`, `"type":"secret","type":`, 1), session.ErrRecord},
		{"duplicate event key", h + "\n" + prefix + `"s\u0065q":1,"kind":"note","text":"secret"}`, session.ErrRecord},
		{"duplicate tool key", h + "\n" + prefix + `"kind":"tool_call","tool":{"secret":1,"secret":2,"name":"x","input":null}}`, session.ErrRecord},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := transcode(tt.input)
			var format *session.FormatError
			if !errors.Is(err, tt.want) || !errors.As(err, &format) || format.Line < 1 {
				t.Fatalf("wanted typed %v, got %v", tt.want, err)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatal("diagnostic disclosed transcript content")
			}
		})
	}
}

func TestOptionalPayloads(t *testing.T) {
	h := strings.Replace(examples(t)[0], "/work/project", "opaque", 1)
	input := h + "\n" + strings.Join([]string{
		`{"type":"event","seq":1,"kind":"tool_call","tool":{"name":"x","input":null,"output":false}}`,
		`{"type":"event","seq":2,"kind":"tool_result","tool":{"name":"x","output":"","error":false,"input":"discard"},"truncated":true}`,
		`{"type":"event","seq":3,"kind":"usage","output_tokens":9223372036854775807.0}`,
		`{"type":"event","seq":4,"kind":"usage","input_tokens":0}`,
		`{"type":"event","seq":5,"kind":"note","text":"","data":null}`,
	}, "\n")
	out, err := transcode(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"input":null`, `"output":""`, `"error":false`, `"truncated":true`, `"output_tokens":9223372036854775807`, `"input_tokens":0`, `"data":null`} {
		if !strings.Contains(out, field) {
			t.Errorf("missing %s in %s", field, out)
		}
	}
	if strings.Contains(out, "discard") || strings.Contains(out, `"output":false`) {
		t.Fatal("output retained fields from other kinds")
	}
}

func TestWriterValidation(t *testing.T) {
	h, err := session.NewDecoder(strings.NewReader(examples(t)[0])).ReadHeader()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	e := session.NewEncoder(&out)
	if err := e.WriteEvent(session.Event{Seq: 1, Kind: "note"}); !errors.Is(err, session.ErrHeader) || out.Len() != 0 {
		t.Fatalf("event before header: %v", err)
	}
	if err := e.WriteHeader(h); err != nil {
		t.Fatal(err)
	}
	size := out.Len()
	if err := e.WriteHeader(h); !errors.Is(err, session.ErrHeader) || out.Len() != size {
		t.Fatalf("second header should return ErrHeader without writing: %v", err)
	}
	for _, tc := range []struct {
		event session.Event
		want  error
	}{
		{session.Event{Seq: 1, Kind: "future"}, session.ErrRecord},
		{session.Event{Seq: 2, Kind: "note"}, session.ErrSequence},
		{session.Event{Seq: 1, Kind: "note", Time: "secret"}, session.ErrTimestamp},
		{session.Event{Seq: 1, Kind: "note", Text: string([]byte{0xff})}, session.ErrRecord},
		{session.Event{Seq: 1, Kind: "note", Data: []byte("secret")}, session.ErrRecord},
		{session.Event{Seq: 1, Kind: "note", Text: strings.Repeat("x", 4<<20)}, session.ErrLineSize},
	} {
		if err := e.WriteEvent(tc.event); !errors.Is(err, tc.want) || out.Len() != size {
			t.Fatalf("wanted %v without a partial record, got %v", tc.want, err)
		}
	}
	if err := e.WriteEvent(session.Event{Seq: 1, Kind: "note"}); err != nil {
		t.Fatal(err)
	}
}

func TestLineLimitAndIO(t *testing.T) {
	h := examples(t)[0]
	prefix := `{"type":"event","seq":1,"kind":"note","text":"`
	const suffix = `"}`
	line := prefix + strings.Repeat("x", (4<<20)-len(prefix)-len(suffix)) + suffix
	for _, end := range []string{"", "\n", "\r\n"} {
		if _, err := transcode(h + "\n" + line + end); err != nil {
			t.Fatalf("exact limit rejected: %v", err)
		}
	}
	if _, err := transcode(h + "\n" + line + " "); !errors.Is(err, session.ErrLineSize) {
		t.Fatalf("wanted line limit, got %v", err)
	}
	if _, err := session.NewDecoder(failingIO{}).ReadHeader(); !errors.Is(err, session.ErrRead) || strings.Contains(err.Error(), "secret") {
		t.Fatalf("invalid read error: %v", err)
	}
	header, err := session.NewDecoder(strings.NewReader(h)).ReadHeader()
	if err != nil {
		t.Fatal(err)
	}
	e := session.NewEncoder(failingIO{})
	for range 2 {
		if err := e.WriteHeader(header); !errors.Is(err, session.ErrWrite) || strings.Contains(err.Error(), "secret") {
			t.Fatalf("invalid write error: %v", err)
		}
	}
}

type failingIO struct{}

func (failingIO) Read([]byte) (int, error)  { return 0, errors.New("secret reader") }
func (failingIO) Write([]byte) (int, error) { return 1, errors.New("secret writer") }
