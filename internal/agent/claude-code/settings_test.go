package claudecode

import (
	"errors"
	"strings"
	"testing"
)

const newSettings = `{
  "hooks": {
    "SessionEnd": [
      {			
        "hooks": [
          {
            "type": "command",
            "command": "erga capture --hook claude-code"
          }
        ]
      }
    ]
  }
}
`

func TestEditSettingsInstallAndRemove(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, before, after string
	}{
		{name: "missing", after: newSettings},
		{
			name:   "unrelated settings",
			before: "{\n  \"permissions\": {\n    \"allow\": [\"Bash(ls)\"]\n  }\n}\n",
			after: "{\n  \"permissions\": {\n    \"allow\": [\"Bash(ls)\"]\n  },\n  \"hooks\": {\n    \"SessionEnd\": [\n      {\t\t\n" +
				"        \"hooks\": [\n          {\n            \"type\": \"command\",\n            \"command\": \"erga capture --hook claude-code\"\n" +
				"          }\n        ]\n      }\n    ]\n  }\n}\n",
		},
		{
			name:   "other events, tabs and CRLF",
			before: "{\r\n\t\"hooks\": {\r\n\t\t\"Stop\": []\r\n\t}\r\n}",
			after: "{\r\n\t\"hooks\": {\r\n\t\t\"Stop\": [],\r\n\t\t\"SessionEnd\": [\r\n\t\t\t{\t\r\n\t\t\t\t\"hooks\": [\r\n\t\t\t\t\t{\r\n" +
				"\t\t\t\t\t\t\"type\": \"command\",\r\n\t\t\t\t\t\t\"command\": \"erga capture --hook claude-code\"\r\n\t\t\t\t\t}\r\n" +
				"\t\t\t\t]\r\n\t\t\t}\r\n\t\t]\r\n\t}\r\n}",
		},
		{
			name:   "existing SessionEnd groups",
			before: `{"hooks":{"SessionEnd":[{"matcher":"","hooks":[{"type":"command","command":"other"}]}]},"model":"x"}`,
			after: `{"hooks":{"SessionEnd":[{"matcher":"","hooks":[{"type":"command","command":"other"}]},` +
				`{"hooks":[{"type":"command","command":"erga capture --hook claude-code"}]}]},"model":"x"}`,
		},
		{
			name:   "empty object",
			before: "{}\n",
			after: "{\n  \"hooks\": {\n    \"SessionEnd\": [\n      {\t\t\n        \"hooks\": [\n          {\n" +
				"            \"type\": \"command\",\n            \"command\": \"erga capture --hook claude-code\"\n          }\n        ]\n      }\n    ]\n  }\n}\n",
		},
		{
			name:   "existing empty SessionEnd array",
			before: `{"model":"x","hooks":{"SessionEnd":[]}}`,
			after: "{\"model\":\"x\",\"hooks\":{\"SessionEnd\":[\n  {\n    \"hooks\": [\n      {\n        \"type\": \"command\",\n" +
				"        \"command\": \"erga capture --hook claude-code\"\n      }\n    ]\n  }\n]}}",
		},
		{
			name:   "existing empty hooks object with inner space",
			before: "{\"model\":\"x\",\"hooks\":{ }}",
			after: "{\"model\":\"x\",\"hooks\":{\n  \"SessionEnd\": [\n    {\t\n      \"hooks\": [\n        {\n          \"type\": \"command\",\n" +
				"          \"command\": \"erga capture --hook claude-code\"\n        }\n      ]\n    }\n  ]\n }}",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before []byte
			if tc.name != "missing" {
				before = []byte(tc.before)
			}
			after, err := editSettings(before, false)
			if err != nil || string(after) != tc.after {
				t.Fatalf("install = %q, %v\nwant %q", after, err, tc.after)
			}
			again, err := editSettings(after, false)
			if err != nil || string(again) != string(after) {
				t.Fatalf("second install changed bytes: %q, %v", again, err)
			}
			removed, err := editSettings(after, true)
			if err != nil {
				t.Fatal(err)
			}
			want := before
			if string(removed) != string(want) || (removed == nil) != (want == nil) {
				t.Fatalf("remove = %q, want %q", removed, want)
			}
			if again, err := editSettings(removed, true); err != nil || string(again) != string(removed) {
				t.Fatalf("second removal changed bytes: %q, %v", again, err)
			}
		})
	}
}

func TestEditSettingsRecognizesReservedGroupByValue(t *testing.T) {
	t.Parallel()
	installed := "{ \"hooks\" : { \"SessionEnd\" : [ { \"hooks\" : [ { \"command\" : \"erga capture --hook claude-code\" , \"type\" : \"command\" } ] } ] } }"
	if after, err := editSettings([]byte(installed), false); err != nil || string(after) != installed {
		t.Fatalf("reordered reserved group was not recognized: %q, %v", after, err)
	}
	// A hand-installed group carries no creation marker: removal deletes it
	// and keeps every container around it.
	if after, err := editSettings([]byte(installed), true); err != nil || string(after) != "{ \"hooks\" : { \"SessionEnd\" : [ ] } }" {
		t.Fatalf("removal = %q, %v", after, err)
	}
	middle := `{"hooks":{"SessionEnd":[{"hooks":[{"type":"command","command":"a"}]},` +
		`{"hooks":[{"type":"command","command":"erga capture --hook claude-code"}]},` +
		`{"hooks":[{"type":"command","command":"b"}]}]}}`
	want := `{"hooks":{"SessionEnd":[{"hooks":[{"type":"command","command":"a"}]},{"hooks":[{"type":"command","command":"b"}]}]}}`
	if after, err := editSettings([]byte(middle), true); err != nil || string(after) != want {
		t.Fatalf("removal from the middle = %q, %v", after, err)
	}
	first := `{"hooks":{"SessionEnd":[{"hooks":[{"type":"command","command":"erga capture --hook claude-code"}]}, {"hooks":[]}]}}`
	if after, err := editSettings([]byte(first), true); err != nil || string(after) != `{"hooks":{"SessionEnd":[{"hooks":[]}]}}` {
		t.Fatalf("removal of the first group = %q, %v", after, err)
	}
}

func TestEditSettingsRejectsAmbiguousOrMalformed(t *testing.T) {
	t.Parallel()
	group := `{"hooks":[{"type":"command","command":"erga capture --hook claude-code"}]}`
	for name, input := range map[string]string{
		"empty":            "",
		"syntax":           `{"hooks":`,
		"trailing data":    `{} {}`,
		"array":            `[]`,
		"duplicate names":  `{"a":1,"a":2}`,
		"hooks not object": `{"hooks":[]}`,
		"event not array":  `{"hooks":{"SessionEnd":{}}}`,
		"duplicate group":  `{"hooks":{"SessionEnd":[` + group + `,` + group + `]}}`,
		"modified group":   `{"hooks":{"SessionEnd":[{"hooks":[{"type":"command","command":"erga capture --hook claude-code","timeout":5}]}]}}`,
		"matcher group":    `{"hooks":{"SessionEnd":[{"matcher":"x","hooks":[{"type":"command","command":"erga capture --hook claude-code"}]}]}}`,
		"shared group":     `{"hooks":{"SessionEnd":[{"hooks":[{"type":"command","command":"erga capture --hook claude-code"},{"type":"command","command":"x"}]}]}}`,
		"non-object group": `{"hooks":{"SessionEnd":[42]}}`,
		"group sans hooks": `{"hooks":{"SessionEnd":[{"matcher":""}]}}`,
		"hooks not array":  `{"hooks":{"SessionEnd":[{"hooks":{}}]}}`,
		"case-folded name": `{"hooks":{"SessionEnd":[{"Hooks":[]}]}}`,
		"byte order mark":  "\ufeff{}",
		"invalid utf-8":    "{\"a\":\"\xff\"}",
	} {
		for _, remove := range []bool{false, true} {
			if name == "empty" && remove {
				continue
			}
			if after, err := editSettings([]byte(input), remove); !errors.Is(err, errSettings) || after != nil {
				t.Errorf("%s (remove %v): %q, %v", name, remove, after, err)
			}
		}
	}
	if _, err := editSettings([]byte(`{"hooks":{"Stop":[`+group+`]}}`), false); err != nil {
		t.Fatalf("a Stop group in another event is not erga's SessionEnd entry: %v", err)
	}
	if err := errSettings; !strings.HasPrefix(err.Error(), "claude-code: ") {
		t.Fatalf("diagnostic %q does not name the adapter", err)
	}
}
