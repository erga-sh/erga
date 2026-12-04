package code

import (
	"context"
	"encoding/hex"
	"path/filepath"
	"strings"
)

// Available reports whether a recorded code state can be found locally.
// M1 can check clean references, including references to unborn branches.
// The snapshot field is reserved and has no local object format in M1.
func (r Reference) Available(ctx context.Context, ergaRoot, configuredPath string) bool {
	if r.Dirty || r.Snapshot != "" {
		return false
	}
	path := configuredPath
	if path == "" {
		path = filepath.FromSlash(r.Path)
		if filepath.IsAbs(path) || filepath.VolumeName(path) != "" {
			return false
		}
	}
	local, err := Discover(ctx, ergaRoot, path)
	if err != nil || local == nil {
		return false
	}
	if r.Commit == "" {
		return local.unborn(ctx, r.Branch)
	}
	// Recorded values can come from imported Git history. Use only a full
	// object id, so Git cannot interpret it as an option or a ref name.
	if len(r.Commit) != 40 && len(r.Commit) != 64 {
		return false
	}
	if _, err := hex.DecodeString(r.Commit); err != nil {
		return false
	}
	objectType, err := local.git.run(ctx, "cat-file", "-t", r.Commit)
	if err != nil || strings.TrimSpace(string(objectType)) != "commit" {
		return false
	}
	// Verify the tree and its files without traversing the commit's parents.
	// A shallow clone can reconstruct the commit without its history.
	_, err = local.git.run(ctx, "rev-list", "--quiet", "--objects", "--no-walk", r.Commit, "--")
	return err == nil
}

func (r *Repository) unborn(ctx context.Context, branch string) bool {
	if branch == "" {
		return false
	}
	ref, err := r.git.run(ctx, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || strings.TrimSpace(string(ref)) != "refs/heads/"+branch {
		return false
	}
	_, err = r.git.run(ctx, "rev-parse", "--verify", "--quiet", "HEAD")
	return gitNoResult(err)
}
