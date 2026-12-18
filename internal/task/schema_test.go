package task

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestSchemaFixtures(t *testing.T) {
	root := filepath.Join("..", "..", "spec", "schemas")
	compiler := jsonschema.NewCompiler()
	compiler.AssertFormat()
	for _, group := range []string{"valid", "invalid"} {
		t.Run(group, func(t *testing.T) {
			dir := filepath.Join(root, "examples", group)
			fixtures, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(fixtures) == 0 {
				t.Fatal("no fixtures found")
			}
			for _, fixture := range fixtures {
				t.Run(fixture.Name(), func(t *testing.T) {
					kind, _, ok := strings.Cut(fixture.Name(), ".")
					if ok && kind == "session" {
						return // The session codec tests validate session fixtures.
					}
					if ok && kind == "config" {
						return // The repository config tests validate config fixtures.
					}
					if !ok || (kind != "task" && kind != "artifacts") {
						t.Fatalf("fixture name must start with task. or artifacts.: %s", fixture.Name())
					}
					schema, err := compiler.Compile(filepath.Join(root, kind+".schema.json"))
					if err != nil {
						t.Fatal(err)
					}
					data, err := os.ReadFile(filepath.Join(dir, fixture.Name()))
					if err != nil {
						t.Fatal(err)
					}
					instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
					if err != nil {
						t.Fatalf("fixtures must be valid JSON: %v", err)
					}
					schemaErr := schema.Validate(instance)
					var goErr error
					if kind == "artifacts" {
						_, goErr = ParseArtifacts(data)
					} else {
						_, goErr = Parse(data)
					}
					wantValid := group == "valid"
					if (goErr == nil) != wantValid || (schemaErr == nil) != wantValid {
						t.Fatalf("Go validation: %v; schema validation: %v; want valid: %t", goErr, schemaErr, wantValid)
					}
					if !wantValid {
						field, ok := invalidFixtureFields[fixture.Name()]
						if !ok || !strings.HasPrefix(goErr.Error(), field+":") {
							t.Errorf("Go error %q should name field %q", goErr, field)
						}
					}
				})
			}
		})
	}
}

var invalidFixtureFields = map[string]string{
	"task.bad-id.json":               "id",
	"task.bad-alphabet.json":         "id",
	"task.bad-status.json":           "status",
	"task.bad-version.json":          "version",
	"task.bad-version-type.json":     "version",
	"task.unknown-field.json":        "Title",
	"task.bad-calendar.json":         "created_at",
	"task.bad-time.json":             "updated_at",
	"task.bad-offset.json":           "updated_at",
	"task.null-title.json":           "title",
	"task.empty-title.json":          "title",
	"task.missing-id.json":           "id",
	"task.missing-updated.json":      "updated_at",
	"artifacts.bad-version.json":     "version",
	"artifacts.null-list.json":       "artifacts",
	"artifacts.missing-uri.json":     "artifacts[0].uri",
	"artifacts.missing-digest.json":  "artifacts[0].sha256",
	"artifacts.missing-size.json":    "artifacts[0].size",
	"artifacts.unknown-field.json":   "artifacts[0].type",
	"artifacts.relative-uri.json":    "artifacts[0].uri",
	"artifacts.bad-uri.json":         "artifacts[0].uri",
	"artifacts.bad-digest.json":      "artifacts[0].sha256",
	"artifacts.bad-size.json":        "artifacts[0].size",
	"artifacts.fractional-size.json": "artifacts[0].size",
	"artifacts.overflow-size.json":   "artifacts[0].size",
	"artifacts.null-size.json":       "artifacts[0].size",

	"artifacts.userinfo.json":         "artifacts[0].uri",
	"artifacts.username-only.json":    "artifacts[0].uri",
	"artifacts.empty-userinfo.json":   "artifacts[0].uri",
	"artifacts.encoded-userinfo.json": "artifacts[0].uri",
}
