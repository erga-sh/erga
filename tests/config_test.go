package tests

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfig(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	opts := options{dir: root}
	r := ergaWith(t, opts, "config", "--list")
	r.wantCode(t, 3)
	r.wantStdout(t)
	r.wantStderr(t, "no erga repository found")
	initForConfig(t, opts)

	r = ergaWith(t, opts, "config", "code.path", "--json")
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "is unset")

	for _, args := range [][]string{{"user.name", "Ada Lovelace"}, {"user.email", ""}} {
		r := ergaWith(t, opts, append([]string{"config"}, args...)...)
		r.wantCode(t, 0)
		r.wantStdout(t)
		r.wantStderr(t)
	}
	child := filepath.Join(root, "nested")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	r = ergaWith(t, options{dir: child}, "config", "user.name")
	r.wantCode(t, 0)
	r.wantStdout(t, "Ada Lovelace\n")
	r.wantStderr(t)
	r = ergaWith(t, opts, "config", "user.email")
	r.wantCode(t, 0)
	r.wantStdout(t, "\n")
	r.wantStderr(t)
	r = ergaWith(t, opts, "config", "--list")
	r.wantCode(t, 0)
	r.wantStdout(t, "user.email=\n", "user.name=Ada Lovelace\n")
	r.wantStderr(t)

	r = ergaWith(t, options{env: []string{"ERGA_DIR=../.erga"}}, "-C", child, "config", "--list", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t)
	var settings map[string]string
	r.wantJSON(t, &settings)
	if !maps.Equal(settings, map[string]string{"user.name": "Ada Lovelace", "user.email": ""}) {
		t.Errorf("settings = %v", settings)
	}
	r = ergaWith(t, opts, "config", "user.email", "--json")
	r.wantCode(t, 0)
	r.wantStderr(t)
	var setting struct{ Key, Value string }
	r.wantJSON(t, &setting)
	if setting.Key != "user.email" || setting.Value != "" {
		t.Errorf("setting = %+v", setting)
	}

	r = ergaWith(t, options{dir: root, env: []string{"ERGA_DIR="}}, "config", "--list")
	r.wantCode(t, 3)
	r.wantStdout(t)
	r.wantStderr(t, "no erga repository found")
	writeFixture(t, filepath.Join(root, ".erga", "config.json"), `{"unknown":"value"}`)
	r = ergaWith(t, opts, "config", "user.name")
	r.wantCode(t, 1)
	r.wantStdout(t)
	r.wantStderr(t, "unknown configuration key")
}

func TestConfigUnknownKey(t *testing.T) {
	t.Parallel()
	repo := options{dir: t.TempDir()}
	initForConfig(t, repo)

	for _, tc := range []struct {
		name string
		opts options
	}{
		{name: "inside repository", opts: repo},
		{name: "outside repository", opts: options{dir: t.TempDir()}},
		{name: "empty override", opts: options{dir: repo.dir, env: []string{"ERGA_DIR="}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, args := range [][]string{{"unknown"}, {"unknown", "value"}} {
				r := ergaWith(t, tc.opts, append([]string{"config"}, args...)...)
				r.wantCode(t, 2)
				r.wantStdout(t)
				r.wantStderr(t, "unknown configuration key", "usage: erga config")
			}
		})
	}
}

func TestConfigIdentityFallback(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	opts := options{dir: root, env: []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}}
	initForConfig(t, opts)

	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	name := current.Name
	if name == "" {
		name = current.Username
	}
	username := current.Username
	if _, suffix, ok := strings.Cut(username, "\\"); ok {
		username = suffix
	}
	for key, value := range map[string]string{"user.name": name, "user.email": username + "@" + host} {
		wantConfigValue(t, opts, key, value)
	}

	gitRun(t, root, "init", "--template=", "code")
	codeDir := filepath.Join(root, "code")
	gitRun(t, codeDir, "config", "user.name", "Git Name")
	gitRun(t, codeDir, "config", "user.email", "git@example.test")
	r := ergaWith(t, opts, "config", "code.path", "code")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
	wantConfigValue(t, opts, "user.name", "Git Name")
	wantConfigValue(t, opts, "user.email", "git@example.test")
}

func initForConfig(t *testing.T, opts options) {
	t.Helper()
	r := ergaWith(t, opts, "init", "--no-exclude")
	r.wantCode(t, 0)
	r.wantStdout(t)
	r.wantStderr(t)
	if t.Failed() {
		t.FailNow()
	}
}

func wantConfigValue(t *testing.T, opts options, key, value string) {
	t.Helper()
	r := ergaWith(t, opts, "config", key)
	r.wantCode(t, 0)
	r.wantStdout(t, value+"\n")
	r.wantStderr(t)
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		if os.Getenv("CI") != "" || os.Getenv("ERGA_REQUIRE_GIT") == "1" {
			t.Fatal(err)
		}
		t.Skip("git is unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), defaultTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = environ(t.TempDir(), []string{"GIT_CONFIG_NOSYSTEM=1"})
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func readFixture(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func writeFixture(t *testing.T, path, value string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}
