// Package code reads the source repository associated with an erga repository.
package code

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Repository is a Git working tree associated with an erga repository.
type Repository struct {
	git  gitCommand
	path string
}

// Root returns the absolute top-level directory reported by Git.
func (r *Repository) Root() string { return r.git.dir }

// Reference describes the state and identity hints of a code repository.
type Reference struct {
	Commit   string // empty before the first commit
	Branch   string // empty when HEAD is detached
	Dirty    bool
	Snapshot string // reserved for code snapshots (ADR-0004)

	Remotes []string
	Roots   []string
	Path    string // code working tree root relative to the erga repository
}

// Recoverable reports whether erga recorded enough to reconstruct the code.
func (r Reference) Recoverable() bool { return !r.Dirty || r.Snapshot != "" }

// Discover looks for Git starting from ergaRoot (the directory containing
// .erga), or from codePath when set. A relative codePath starts at ergaRoot.
// It returns nil without error when there is no Git working tree.
func Discover(ctx context.Context, ergaRoot, codePath string) (*Repository, error) {
	binary, err := findGit()
	if err != nil {
		return nil, err
	}

	ergaRoot, err = filepath.Abs(ergaRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve erga repository path: %w", err)
	}
	ergaRoot, err = filepath.EvalSymlinks(ergaRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve erga repository path: %w", err)
	}
	dir := codePath
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(ergaRoot, dir)
	}
	g := gitCommand{binary: binary, dir: dir}
	out, err := g.run(ctx, "rev-parse", "--show-toplevel")
	if outsideWorkTree(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	g.dir = strings.TrimSuffix(string(out), "\n")
	path, err := filepath.Rel(ergaRoot, g.dir)
	if err != nil {
		return nil, fmt.Errorf("relate code worktree to erga repository: %w", err)
	}
	return &Repository{git: g, path: filepath.ToSlash(path)}, nil
}

// Reference reads the current state without changing the working tree or index.
func (r *Repository) Reference(ctx context.Context) (Reference, error) {
	head, err := r.git.run(ctx, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil && !gitNoResult(err) {
		return Reference{}, err
	}
	branch, err := r.git.run(ctx, "symbolic-ref", "--quiet", "HEAD")
	if err != nil && !gitNoResult(err) {
		return Reference{}, err
	}
	dirty, err := r.dirty(ctx)
	if err != nil {
		return Reference{}, err
	}
	remotes, err := r.remotes(ctx)
	if err != nil {
		return Reference{}, err
	}
	commit := strings.TrimSpace(string(head))
	roots, err := r.roots(ctx, commit)
	if err != nil {
		return Reference{}, err
	}
	return Reference{
		Commit:  commit,
		Branch:  strings.TrimPrefix(strings.TrimSuffix(string(branch), "\n"), "refs/heads/"),
		Dirty:   dirty,
		Remotes: remotes,
		Roots:   roots,
		Path:    r.path,
	}, nil
}

func (r *Repository) dirty(ctx context.Context) (bool, error) {
	filters, err := r.git.config(ctx, `^filter\..*\.(clean|process|required)$`, true)
	if err != nil {
		return false, err
	}
	// Status may refresh the index by invoking clean filters or fsmonitor.
	// Disable these even when they are configured in this repository.
	config := []configValue{{key: "core.fsmonitor", value: "false"}}
	for _, key := range filters {
		value := ""
		if strings.HasSuffix(key, ".required") {
			value = "false"
		}
		config = append(config, configValue{key, value})
	}
	// Check submodule commit changes without running Git recursively in
	// independently configured submodule worktrees.
	out, err := r.git.runWithConfig(ctx, config, "status", "--porcelain=v1", "-z",
		"--untracked-files=all", "--ignore-submodules=dirty", "--", ".", ":(top,exclude,glob)**/.erga/**")
	return len(out) > 0, err
}

func (r *Repository) remotes(ctx context.Context) ([]string, error) {
	entries, err := r.git.config(ctx, `^remote\..*\.(url|pushurl)$`, false)
	if err != nil {
		return nil, err
	}
	var remotes []string
	for _, entry := range entries {
		_, value, _ := strings.Cut(entry, "\n")
		if sanitized := sanitizeRemote(value); sanitized != "" {
			remotes = append(remotes, sanitized)
		}
	}
	slices.Sort(remotes)
	return slices.Compact(remotes), nil
}

func sanitizeRemote(raw string) string {
	if strings.TrimSpace(raw) != raw || strings.ContainsFunc(raw, unicode.IsControl) {
		return ""
	}
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Opaque != "" || (u.Hostname() == "" && u.Scheme != "file") {
			return ""
		}
		u.User = nil
		u.RawQuery, u.Fragment, u.RawFragment = "", "", ""
		u.ForceQuery = false
		return u.String()
	}
	// Git also accepts scp-like remotes. Strip the user before the host,
	// and skip remote helpers, which take opaque transport-specific data.
	authority, rest, _ := strings.Cut(raw, ":")
	if strings.HasPrefix(rest, ":") && !strings.ContainsAny(authority, "/\\[") {
		return ""
	}
	if user, host, ok := strings.Cut(authority, "@"); ok && rest != "" && !strings.ContainsAny(user, "/\\") {
		raw = host + ":" + rest
	}
	if strings.ContainsAny(raw, "@?#") {
		return ""
	}
	return raw
}

func (r *Repository) roots(ctx context.Context, head string) ([]string, error) {
	// Raw output shows actual commit parents, even when Git treats a shallow
	// boundary or a graft as parentless during history traversal.
	args := []string{"log", "--max-parents=0", "--format=raw", "--no-patch",
		"--no-notes", "--no-show-signature", "--no-color", "--no-decorate",
		"--branches", "--tags", "--remotes"}
	// Limit the walk to code history. Stash and notes refs can introduce
	// unrelated roots. Include a detached HEAD even if no ref names it.
	if head != "" {
		args = append(args, head)
	}
	out, err := r.git.run(ctx, append(args, "--")...)
	if err != nil {
		return nil, err
	}
	var roots []string
	var candidate string
	for line := range strings.SplitSeq(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "commit "):
			candidate = strings.TrimPrefix(line, "commit ")
		case strings.HasPrefix(line, "parent "):
			candidate = ""
		case line == "" && candidate != "":
			roots = append(roots, candidate)
			candidate = ""
		}
	}
	slices.Sort(roots)
	return roots, nil
}
