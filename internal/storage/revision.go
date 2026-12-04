package storage

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Revision errors. Compare them with errors.Is. An ambiguous revision also
// has the concrete type *AmbiguousRevisionError, which lists the candidates.
var (
	// ErrUnknownRevision reports a revision that does not name a commit.
	ErrUnknownRevision = errors.New("unknown revision")
	// ErrAmbiguousRevision reports an abbreviated id that matches more than
	// one object.
	ErrAmbiguousRevision = errors.New("ambiguous revision")
	// ErrRevisionPastRoot reports a ~n suffix that walks past the root commit.
	ErrRevisionPastRoot = errors.New("revision walks past the root commit")
)

// AmbiguousRevisionError is an abbreviated object id that matches more than
// one object. Candidates are the full ids, sorted ascending.
type AmbiguousRevisionError struct {
	Revision   string
	Candidates []ID
}

func (e *AmbiguousRevisionError) Error() string {
	msg := fmt.Sprintf("ambiguous revision %q:", e.Revision)
	for _, id := range e.Candidates {
		msg += " " + string(id)
	}
	return msg
}

// Unwrap lets errors.Is match ErrAmbiguousRevision.
func (e *AmbiguousRevisionError) Unwrap() error { return ErrAmbiguousRevision }

// ObjectKind is the kind of one stored object.
type ObjectKind string

// Object kinds.
const (
	ObjectCommit ObjectKind = "commit"
	ObjectTree   ObjectKind = "tree"
	ObjectBlob   ObjectKind = "blob"
	ObjectTag    ObjectKind = "tag"
)

// Object is one stored object. Commit is set for a commit and for a tag
// that peels to a commit, and empty otherwise.
type Object struct {
	ID     ID
	Kind   ObjectKind
	Commit ID
}

// ResolveRevision resolves rev to a commit id, using the syntax in
// spec/CORE.md. tree supplies HEAD. The name is resolved before suffixes
// are applied from left to right.
func ResolveRevision(ctx context.Context, store Store, tree WorkTree, rev string) (ID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name, suffixes, ok := parseRevision(rev)
	if !ok {
		return "", unknownRevision(rev)
	}
	id, err := resolveName(ctx, store, tree, name, rev)
	if err != nil {
		return "", err
	}
	for _, suffix := range suffixes {
		id, err = applySuffix(ctx, store, id, suffix, rev)
		if err != nil {
			return "", err
		}
	}
	return id, nil
}

type revisionSuffix struct {
	op byte
	n  uint64
}

// parseRevision splits a base name from ~n and ^n suffixes. A suffix with
// no number means 1, as in Git. The bool is false when the text is not this
// syntax at all.
func parseRevision(rev string) (string, []revisionSuffix, bool) {
	i := strings.IndexAny(rev, "~^")
	if i < 0 {
		return rev, nil, true
	}
	name := rev[:i]
	rest := rev[i:]
	var suffixes []revisionSuffix
	for len(rest) > 0 {
		op := rest[0]
		if op != '~' && op != '^' {
			return "", nil, false
		}
		rest = rest[1:]
		j := 0
		for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
			j++
		}
		if j == 0 {
			// a bare ~ or ^, unless some other character follows
			if len(rest) > 0 && rest[0] != '~' && rest[0] != '^' {
				return "", nil, false
			}
			suffixes = append(suffixes, revisionSuffix{op: op, n: 1})
			continue
		}
		n, err := strconv.ParseUint(rest[:j], 10, 64)
		if err != nil {
			return "", nil, false
		}
		suffixes = append(suffixes, revisionSuffix{op: op, n: n})
		rest = rest[j:]
	}
	return name, suffixes, true
}

func resolveName(ctx context.Context, store Store, tree WorkTree, name, rev string) (ID, error) {
	if name == "" {
		return "", unknownRevision(rev)
	}
	if name == "HEAD" {
		head, err := tree.Head(ctx)
		switch {
		case errors.Is(err, ErrNotCommit):
			return "", unknownRevision(rev)
		case err != nil:
			return "", err
		case head.Commit == "":
			return "", unknownRevision(rev)
		default:
			return commitForObject(ctx, store, string(head.Commit), rev)
		}
	}
	// a full id is the object, even when a ref has the same name
	if isHex(name) && len(name) == hexIDLen {
		return commitForObject(ctx, store, strings.ToLower(name), rev)
	}
	id, found, err := resolveRefName(ctx, store, name)
	if errors.Is(err, ErrNotCommit) {
		return "", unknownRevision(rev)
	}
	if err != nil {
		return "", err
	}
	if found {
		return id, nil
	}
	if isHex(name) && len(name) >= minAbbrev {
		return commitForObject(ctx, store, strings.ToLower(name), rev)
	}
	return "", unknownRevision(rev)
}

// hexIDLen is the length of a SHA-1 object id in hexadecimal. minAbbrev is
// Git's default minimum length for an abbreviated id.
const (
	hexIDLen  = 40
	minAbbrev = 4
)

// refPrefixes is Git's short-name order from gitrevisions.
var refPrefixes = []string{
	"refs/",
	"refs/tags/",
	"refs/heads/",
	"refs/remotes/",
}

func resolveRefName(ctx context.Context, store Store, name string) (ID, bool, error) {
	// a name that is already a full ref is that ref, which is Git's first
	// rule. other names are only looked up under refs/, because the store
	// rejects a ref that is not under refs/ or a pseudo-ref.
	candidates := make([]RefName, 0, len(refPrefixes)+1)
	if strings.HasPrefix(name, "refs/") {
		candidates = append(candidates, RefName(name))
	}
	for _, prefix := range refPrefixes {
		candidates = append(candidates, RefName(prefix+name))
	}
	seen := make(map[RefName]struct{}, len(candidates))
	for _, candidate := range candidates {
		if _, ok := seen[candidate]; ok || !plausibleRef(string(candidate)) {
			continue
		}
		seen[candidate] = struct{}{}
		id, err := store.Resolve(ctx, candidate)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return "", false, err
		}
		return id, true, nil
	}
	return "", false, nil
}

// plausibleRef reports whether name is safe to look up as a ref. It rejects
// traversal and Git's forbidden characters so a revision cannot address a
// path outside the repository.
func plausibleRef(name string) bool {
	if name == "" || name == "@" || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") || strings.HasSuffix(name, ".") {
		return false
	}
	if strings.Contains(name, "..") || strings.Contains(name, "//") || strings.Contains(name, "@{") || strings.Contains(name, `\`) || strings.HasSuffix(name, ".lock") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x20 || c == 0x7f || c == ' ' || c == '~' || c == '^' || c == ':' || c == '?' || c == '*' || c == '[' {
			return false
		}
	}
	return true
}

// commitForObject resolves a full or abbreviated id to the commit it names.
// Several matches are an ambiguous revision.
func commitForObject(ctx context.Context, store Store, prefix, rev string) (ID, error) {
	objects, err := store.ObjectsWithPrefix(ctx, prefix)
	if err != nil {
		return "", err
	}
	switch len(objects) {
	case 0:
		return "", unknownRevision(rev)
	case 1:
		if objects[0].Commit == "" {
			return "", unknownRevision(rev)
		}
		return objects[0].Commit, nil
	default:
		candidates := make([]ID, len(objects))
		for i, object := range objects {
			candidates[i] = object.ID
		}
		sort.Slice(candidates, func(i, j int) bool { return candidates[i] < candidates[j] })
		return "", &AmbiguousRevisionError{Revision: rev, Candidates: candidates}
	}
}

func applySuffix(ctx context.Context, store Store, id ID, suffix revisionSuffix, rev string) (ID, error) {
	switch suffix.op {
	case '~':
		for range suffix.n {
			commit, err := store.Commit(ctx, id)
			if err != nil {
				return "", err
			}
			if len(commit.Parents) == 0 {
				return "", fmt.Errorf("%w: %q", ErrRevisionPastRoot, rev)
			}
			id = commit.Parents[0]
		}
		return id, nil
	case '^':
		if suffix.n == 0 {
			return id, nil
		}
		commit, err := store.Commit(ctx, id)
		if err != nil {
			return "", err
		}
		if uint64(len(commit.Parents)) < suffix.n {
			return "", unknownRevision(rev)
		}
		return commit.Parents[suffix.n-1], nil
	default:
		return "", unknownRevision(rev)
	}
}

func unknownRevision(rev string) error {
	return fmt.Errorf("%w: %q", ErrUnknownRevision, rev)
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}
