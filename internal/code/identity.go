package code

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// IdentityConfig looks up user.name or user.email in Git's effective
// configuration. A relative codePath starts at ergaRoot. Git can read its
// user and system configuration even without a code working tree.
func IdentityConfig(ctx context.Context, ergaRoot, codePath, key string) (string, bool, error) {
	switch key {
	case "user.name", "user.email":
	default:
		return "", false, fmt.Errorf("unsupported git identity key %q", key)
	}
	binary, err := findGit()
	if err != nil {
		return "", false, err
	}
	dir := codePath
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(ergaRoot, dir)
	}
	g := gitCommand{binary: binary, dir: dir}
	out, err := g.runWithEnv(ctx, gitUserConfigEnv(), "config", "--includes", "--null", "--get", key)
	if gitNoResult(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return strings.TrimSuffix(string(out), "\x00"), true, nil
}

func gitUserConfigEnv() []string {
	// Allow Git's normal config locations for read-only configuration queries,
	// while still excluding ambient repository paths and config injection.
	var env []string
	for _, name := range []string{
		"HOME", "USERPROFILE", "XDG_CONFIG_HOME",
		"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM",
	} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}
