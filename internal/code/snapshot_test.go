package code

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// snapshot is an M2 experiment. The ref points to the working tree commit and
// its sole parent holds the staged tree. The base belongs in the code reference.
// Keeping it out of the ancestry avoids retaining existing private paths from
// the base history through the snapshot ref.
func (r *Repository) snapshot(ctx context.Context) (string, error) {
	temp, err := os.MkdirTemp("", "erga-snapshot-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(temp) }()

	config := []configValue{
		{"core.hooksPath", temp},
		{"core.fsmonitor", "false"},
		{"core.splitIndex", "false"},
		{"core.ignoreStat", "false"},
		{"core.logAllRefUpdates", "false"},
		{"gc.auto", "0"},
		{"maintenance.auto", "false"},
	}
	pathEnv, pathConfig, err := r.snapshotPathConfig(ctx)
	if err != nil {
		return "", err
	}
	config = append(config, pathConfig...)
	filters, err := r.git.config(ctx, `^filter\..*\.(clean|process|required)$`, true)
	if err != nil {
		return "", err
	}
	// Capture with Git's built-in conversions only. Invoking a configured
	// filter could run external code and write to the checkout or LFS store.
	for _, key := range filters {
		value := ""
		if strings.HasSuffix(key, ".required") {
			value = "false"
		}
		config = append(config, configValue{key, value})
	}
	env := gitConfigEnv(config)
	env = append(env, pathEnv...)
	env = append(env,
		"GIT_AUTHOR_NAME=erga", "GIT_AUTHOR_EMAIL=snapshot@erga.invalid",
		"GIT_COMMITTER_NAME=erga", "GIT_COMMITTER_EMAIL=snapshot@erga.invalid",
	)
	git := func(environment []string, input []byte, args ...string) ([]byte, error) {
		return r.git.runWithInput(ctx, environment, input, args...)
	}

	entries, err := git(env, nil, "ls-files", "-t", "--stage", "--sparse", "-z")
	if err != nil {
		return "", err
	}
	// ls-files shows intent-to-add entries as empty blobs. Git's staged
	// diff can distinguish them from files actually staged as empty.
	stagedAdds := func(vis string) ([]byte, error) {
		return git(env, nil, "diff", "--cached", "--name-only", "-z", "--diff-filter=A",
			"--no-renames", "--no-ext-diff", "--no-textconv", vis, "--")
	}
	visible, err := stagedAdds("--ita-visible-in-index")
	if err != nil {
		return "", err
	}
	invisible, err := stagedAdds("--ita-invisible-in-index")
	if err != nil {
		return "", err
	}
	intent := make(map[string]bool)
	for path := range bytes.SplitSeq(visible, []byte{0}) {
		intent[string(path)] = true
	}
	for path := range bytes.SplitSeq(invisible, []byte{0}) {
		delete(intent, string(path))
	}

	var staged bytes.Buffer
	for entry := range bytes.SplitSeq(entries, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		meta, path, ok := strings.Cut(string(entry), "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 4 {
			return "", fmt.Errorf("unexpected Git index entry")
		}
		if snapshotReservedPath(path) || intent[path] {
			continue
		}
		if fields[0] == "S" {
			return "", fmt.Errorf("snapshot does not support skip-worktree entries")
		}
		if fields[3] != "0" {
			return "", fmt.Errorf("snapshot does not support unresolved merges")
		}
		staged.Write(entry[2:]) // drop the ls-files -t status prefix
		staged.WriteByte(0)
	}

	scratch := slices.Clone(env)
	scratch = append(scratch, "GIT_INDEX_FILE="+filepath.Join(temp, "index"))
	if _, err := git(scratch, nil, "read-tree", "--empty"); err != nil {
		return "", err
	}
	if staged.Len() != 0 {
		if _, err := git(scratch, staged.Bytes(), "update-index", "-z", "--index-info"); err != nil {
			return "", err
		}
	}
	commit := func(message string, parents ...string) (string, error) {
		tree, err := git(scratch, nil, "write-tree")
		if err != nil {
			return "", err
		}
		out, err := git(scratch, nil, append([]string{"commit-tree", strings.TrimSpace(string(tree)),
			"--no-gpg-sign", "-m", message}, parents...)...)
		return strings.TrimSpace(string(out)), err
	}
	indexCommit, err := commit("erga snapshot index")
	if err != nil {
		return "", err
	}
	// Enforce exclusion before Git reads file contents. Exclude both the
	// reserved entry itself (e.g. a gitlink) and everything under it.
	if _, err := git(scratch, nil, "add", "--all", "--", ".",
		":(top,icase,exclude,glob)**/.erga", ":(top,icase,exclude,glob)**/.erga/**"); err != nil {
		return "", err
	}
	workCommit, err := commit("erga snapshot worktree", "-p", indexCommit)
	if err != nil {
		return "", err
	}
	ref := "refs/erga/snapshots/" + rand.Text()
	if _, err := git(env, nil, "update-ref", "--no-deref", ref, workCommit, ""); err != nil {
		return "", err
	}
	return ref, nil
}

// snapshotPathConfig lets Git resolve the user's ignore and attribute files
// without loading unrelated user config into commands that write objects.
func (r *Repository) snapshotPathConfig(ctx context.Context) ([]string, []configValue, error) {
	var pathEnv []string
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH"} {
		if value, ok := os.LookupEnv(key); ok {
			pathEnv = append(pathEnv, key+"="+value)
		}
	}
	queryEnv := slices.Clone(pathEnv)
	for _, key := range []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM"} {
		if value, ok := os.LookupEnv(key); ok {
			queryEnv = append(queryEnv, key+"="+value)
		}
	}

	var config []configValue
	for _, key := range []string{"core.excludesFile", "core.attributesFile"} {
		out, err := r.git.runWithEnv(ctx, queryEnv, "config", "--null", "--type=path", "--get", key)
		if gitNoResult(err) {
			// With the same home directories Git uses its normal default.
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		config = append(config, configValue{key, strings.TrimSuffix(string(out), "\x00")})
	}
	return pathEnv, config, nil
}

func snapshotReservedPath(path string) bool {
	for part := range strings.SplitSeq(path, "/") {
		if strings.EqualFold(part, ".erga") {
			return true
		}
	}
	return false
}
