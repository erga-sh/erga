package code

import (
	"context"
	"encoding/hex"
	"path/filepath"
	"strings"
)

// Available reports whether the code state a reference points to exists on
// this machine. It is independent of Recoverable: a dirty reference without a
// snapshot is not recoverable, but its base commit may still be available.
//
// In M1, a reference is available when its recorded commit, with its tree,
// exists in the code repository at configuredPath or, when that is empty, at
// the recorded path. A reference without a commit (an unborn branch) refers
// to no objects and is not available. M1 has no snapshot objects, so a
// reference with a snapshot is not reported available; checking snapshot
// objects belongs here once they exist.
func (r Reference) Available(ctx context.Context, ergaRoot, configuredPath string) bool {
	if r.Commit == "" || r.Snapshot != "" {
		return false
	}
	// Recorded values can come from imported Git history. Use only a full
	// object id, so Git cannot interpret it as an option or a ref name.
	if len(r.Commit) != 40 && len(r.Commit) != 64 {
		return false
	}
	if _, err := hex.DecodeString(r.Commit); err != nil {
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
	objectType, err := local.git.run(ctx, "cat-file", "-t", r.Commit)
	if err != nil || strings.TrimSpace(string(objectType)) != "commit" {
		return false
	}
	// Verify the tree and its files without traversing the commit's parents.
	// A shallow clone can reconstruct the commit without its history.
	_, err = local.git.run(ctx, "rev-list", "--quiet", "--objects", "--no-walk", r.Commit, "--")
	return err == nil
}
