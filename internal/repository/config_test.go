package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/storage"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

func TestConfigRoundTrip(t *testing.T) {
	root := t.TempDir()
	repo, err := Init(t.Context(), root, InitOptions{NoExclude: true})
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{
		"user.name": "Task User", "user.email": "task@example.test", "code.path": "../source",
	} {
		if err := repo.SetConfig(t.Context(), key, value); err != nil {
			t.Fatal(err)
		}
	}
	reopened, err := Discover(t.Context(), root, "", false)
	if err != nil {
		t.Fatal(err)
	}
	values, err := reopened.Config(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	schema := configSchema(t)
	if err := schema.Validate(map[string]any{
		"user.name": values["user.name"], "user.email": values["user.email"], "code.path": values["code.path"],
	}); err != nil {
		t.Errorf("config fails schema validation: %v", err)
	}
	if len(values) != 3 || values["user.name"] != "Task User" ||
		values["user.email"] != "task@example.test" || values["code.path"] != "../source" {
		t.Errorf("config after reopen = %v, want the three stored settings", values)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(repo.Dir(), "config.json"))
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("config permissions after write = %03o, want 0600", mode)
		}
	}
	err = repo.Locked(t.Context(), func(ctx context.Context) error {
		if err := reopened.SetConfig(t.Context(), "user.name", "unlocked"); !errors.Is(err, storage.ErrLocked) {
			t.Errorf("config write without held context = %v, want ErrLocked", err)
		}
		return reopened.SetConfig(ctx, "user.name", "updated under lock")
	})
	if err != nil {
		t.Fatal(err)
	}
	got, found, err := repo.GetConfig(t.Context(), "user.name")
	if err != nil || !found || got != "updated under lock" {
		t.Errorf("user.name after locked write = %q, %t, %v", got, found, err)
	}
}

func TestConfigValidation(t *testing.T) {
	repo, err := Init(t.Context(), t.TempDir(), InitOptions{NoExclude: true})
	if err != nil {
		t.Fatal(err)
	}
	schema := configSchema(t)
	for _, tc := range []struct {
		name, data, wantError string
	}{
		{"unknown key", `{"user.name":"Example","unknown":"x"}`, `unknown configuration key "unknown"`},
		{"case mismatch", `{"USER.NAME":"Example"}`, `unknown configuration key "USER.NAME"`},
		{"number", `{"user.email":42}`, `"user.email" must be a string`},
		{"null", `{"code.path":null}`, `"code.path" must be a string`},
		{"nested object", `{"user.name":{"value":"Example"}}`, `"user.name" must be a string`},
		{"malformed JSON", `{"user.name":`, "invalid JSON"},
		{"multiple values", `{} {}`, "invalid JSON"},
		{"non-object", `[]`, "must be a JSON object"},
		{"null document", `null`, "must be a JSON object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(repo.Dir(), "config.json")
			if err := os.WriteFile(path, []byte(tc.data), 0o600); err != nil {
				t.Fatal(err)
			}
			var document any
			if json.Unmarshal([]byte(tc.data), &document) == nil {
				if err := schema.Validate(document); err == nil {
					t.Errorf("schema accepted invalid config: %s", tc.data)
				}
			}
			_, err := repo.Config(t.Context())
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Errorf("Config = %v, want %q", err, tc.wantError)
			}
			err = repo.SetConfig(t.Context(), "user.name", "Example")
			if err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Errorf("SetConfig = %v, want %q", err, tc.wantError)
			}
			if got := string(readFile(t, path)); got != tc.data {
				t.Errorf("invalid config changed to %q, want %q", got, tc.data)
			}
		})
	}
	if err := repo.SetConfig(t.Context(), "unknown", "example"); err == nil || !strings.Contains(err.Error(), "unknown configuration key") {
		t.Errorf("SetConfig with unsupported key = %v, want unknown key error", err)
	}
	if _, _, err := repo.GetConfig(t.Context(), "unknown"); err == nil || !strings.Contains(err.Error(), "unknown configuration key") {
		t.Errorf("GetConfig with unsupported key = %v, want unknown key error", err)
	}
}

func TestConfigFallbacks(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))

	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	osName := current.Name
	if osName == "" {
		osName = current.Username
	}
	username := current.Username
	if _, name, ok := strings.Cut(username, "\\"); ok {
		username = name
	}
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, key, global, local, want string
		stored                         *string
		found, noGit                   bool
	}{
		{name: "erga wins", key: "user.name", global: "Global", local: "Local", stored: new("Erga"), want: "Erga", found: true},
		{name: "explicit empty wins", key: "user.name", local: "Local", stored: new(""), found: true},
		{name: "local Git wins over global Git", key: "user.name", global: "Global", local: "Local", want: "Local", found: true},
		{name: "global Git outside a work tree", key: "user.email", global: "global@example.test", want: "global@example.test", found: true},
		{name: "OS name", key: "user.name", want: osName, found: true},
		{name: "OS email without git installed", key: "user.email", want: username + "@" + hostname, found: true, noGit: true},
		{name: "unset code path", key: "code.path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			global := "[user]\n"
			if tc.global != "" {
				_, key, _ := strings.Cut(tc.key, ".")
				global += key + " = " + tc.global + "\n"
			}
			if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(global), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.local != "" {
				runGit(t, dir, "init")
				runGit(t, dir, "config", tc.key, tc.local)
			}
			if tc.noGit {
				t.Setenv("PATH", t.TempDir())
			}
			repo, err := Init(t.Context(), dir, InitOptions{NoExclude: true})
			if err != nil {
				t.Fatal(err)
			}
			if tc.stored != nil {
				if err := repo.SetConfig(t.Context(), tc.key, *tc.stored); err != nil {
					t.Fatal(err)
				}
			}
			value, found, err := repo.GetConfig(t.Context(), tc.key)
			if err != nil || value != tc.want || found != tc.found {
				t.Errorf("GetConfig(%q) = %q, %t, %v, want %q, %t, nil", tc.key, value, found, err, tc.want, tc.found)
			}
		})
	}
}

func TestConfigUsesAssociatedCodePath(t *testing.T) {
	root := t.TempDir()
	codeRoot := filepath.Join(root, "source")
	if err := os.Mkdir(codeRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, codeRoot, "init")
	runGit(t, codeRoot, "config", "user.name", "Code User")
	repo, err := Init(t.Context(), filepath.Join(root, "tasks"), InitOptions{NoExclude: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetConfig(t.Context(), "code.path", "../source"); err != nil {
		t.Fatal(err)
	}
	name, found, err := repo.GetConfig(t.Context(), "user.name")
	if name != "Code User" || !found || err != nil {
		t.Errorf("user.name = %q, %t, %v, want Code User", name, found, err)
	}
}

// TestConfigSchemaFixtures checks the config schema against its examples.
// Go config parsing gains code.snapshots with M3 (#161).
func TestConfigSchemaFixtures(t *testing.T) {
	schema := configSchema(t)
	for _, group := range []string{"valid", "invalid"} {
		paths, err := filepath.Glob(filepath.Join("..", "..", "spec", "schemas", "examples", group, "config.*.json"))
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) == 0 {
			t.Fatalf("no %s config fixtures found", group)
		}
		for _, path := range paths {
			t.Run(group+"/"+filepath.Base(path), func(t *testing.T) {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
				if err != nil {
					t.Fatalf("fixtures must be valid JSON: %v", err)
				}
				if err := schema.Validate(instance); (err == nil) != (group == "valid") {
					t.Fatalf("schema validation: %v; want valid: %t", err, group == "valid")
				}
			})
		}
	}
}

func configSchema(t *testing.T) *jsonschema.Schema {
	t.Helper()
	schema, err := jsonschema.NewCompiler().Compile("../../spec/schemas/config.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	return schema
}
