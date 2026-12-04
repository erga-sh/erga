package gitstore

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/erga-sh/erga/internal/storage"
)

// ObjectsWithPrefix implements storage.Store.
func (r *Repo) ObjectsWithPrefix(ctx context.Context, prefix string) ([]storage.Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	prefix = strings.ToLower(prefix)
	if !hexPrefixOK(prefix) {
		return nil, fmt.Errorf("invalid object id prefix %q", prefix)
	}
	raw, err := hexPrefix(prefix)
	if err != nil {
		return nil, err
	}
	hashes, err := r.fs.HashesWithPrefix(raw)
	if err != nil {
		return nil, fmt.Errorf("objects with prefix %s: %w", prefix, err)
	}
	var out []storage.Object
	// HashesWithPrefix can return the same hash from several packs.
	seen := make(map[plumbing.Hash]struct{}, len(hashes))
	for _, hash := range hashes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, ok := seen[hash]; ok {
			continue
		}
		id := storage.ID(hash.String())
		if !strings.HasPrefix(string(id), prefix) {
			continue
		}
		found, err := r.objectAt(hash)
		if err != nil {
			return nil, err
		}
		seen[hash] = struct{}{}
		out = append(out, found)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// objectAt reads the object and, when it is a commit or an annotated tag
// that peels to one, the commit id.
func (r *Repo) objectAt(hash plumbing.Hash) (storage.Object, error) {
	obj, err := r.fs.EncodedObject(plumbing.AnyObject, hash)
	if err != nil {
		return storage.Object{}, fmt.Errorf("object %s: %w", hash, err)
	}
	kind, err := objectKind(obj.Type())
	if err != nil {
		return storage.Object{}, fmt.Errorf("object %s: %w", hash, err)
	}
	found := storage.Object{ID: storage.ID(hash.String()), Kind: kind}
	switch obj.Type() {
	case plumbing.CommitObject:
		found.Commit = found.ID
	case plumbing.TagObject:
		tag, err := object.DecodeTag(r.fs, obj)
		if err != nil {
			return storage.Object{}, fmt.Errorf("tag %s: %w", hash, err)
		}
		commit, ok, err := r.commitOf(tag.Target)
		if err != nil {
			return storage.Object{}, err
		}
		if ok {
			found.Commit = commit
		}
	}
	return found, nil
}

// commitOf returns the commit hash names, peeling annotated tags. ok is
// false when the object is a tree, a blob, or a tag that does not peel to a
// commit.
func (r *Repo) commitOf(hash plumbing.Hash) (storage.ID, bool, error) {
	for range 16 {
		obj, err := r.fs.EncodedObject(plumbing.AnyObject, hash)
		if err != nil {
			if errors.Is(err, plumbing.ErrObjectNotFound) {
				return "", false, fmt.Errorf("%w: object %s", storage.ErrNotFound, hash)
			}
			return "", false, fmt.Errorf("object %s: %w", hash, err)
		}
		switch obj.Type() {
		case plumbing.CommitObject:
			return storage.ID(hash.String()), true, nil
		case plumbing.TagObject:
			tag, err := object.DecodeTag(r.fs, obj)
			if err != nil {
				return "", false, fmt.Errorf("tag %s: %w", hash, err)
			}
			hash = tag.Target
		default:
			return "", false, nil
		}
	}
	return "", false, fmt.Errorf("tag chain at %s is too long", hash)
}

func objectKind(t plumbing.ObjectType) (storage.ObjectKind, error) {
	switch t {
	case plumbing.CommitObject:
		return storage.ObjectCommit, nil
	case plumbing.TreeObject:
		return storage.ObjectTree, nil
	case plumbing.BlobObject:
		return storage.ObjectBlob, nil
	case plumbing.TagObject:
		return storage.ObjectTag, nil
	default:
		return "", fmt.Errorf("unknown object type %s", t)
	}
}

func hexPrefixOK(prefix string) bool {
	if prefix == "" {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := prefix[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// hexPrefix converts a hexadecimal id prefix to the bytes HashesWithPrefix
// can match. An odd last digit is dropped; the caller filters on the full
// hex prefix.
func hexPrefix(prefix string) ([]byte, error) {
	if len(prefix)%2 == 1 {
		prefix = prefix[:len(prefix)-1]
	}
	if prefix == "" {
		return nil, nil
	}
	raw, err := hex.DecodeString(prefix)
	if err != nil {
		return nil, fmt.Errorf("invalid object id prefix %q", prefix)
	}
	return raw, nil
}
