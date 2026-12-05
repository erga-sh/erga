package gitstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/storage/filesystem/dotgit"

	"github.com/erga-sh/erga/internal/storage"
)

const (
	maxRenameScore      = 60000
	minRenameScore      = maxRenameScore / 2
	basenameRenameScore = 3 * maxRenameScore / 4
	renameLimit         = 1000
	candidatesPerTarget = 4
	// Pair count alone does not bound the cost of loading files or
	// comparing fingerprints. These budgets cover both inexact passes.
	maxRenameBytes     = 32 << 20
	maxRenameChunkWork = 8 << 20
)

func regular(mode storage.FileMode) bool {
	return mode == storage.ModeRegular || mode == storage.ModeExecutable
}

// detectRenames pairs additions and deletions in the path-ordered diff.
// Exact matches and high-scoring unique basenames take precedence over the
// bounded search across all remaining regular files.
func (w *WorkTree) detectRenames(ctx context.Context, from, to storage.State, changes []storage.FileChange) ([]storage.FileChange, error) {
	var sources, targets []int
	for i, c := range changes {
		switch c.Change {
		case storage.Deleted:
			sources = append(sources, i)
		case storage.Added:
			targets = append(targets, i)
		}
	}
	if len(sources) == 0 || len(targets) == 0 {
		return changes, nil
	}

	pair := func(src, dst, score int) {
		old, target := &changes[src], &changes[dst]
		target.Change, target.OldPath, target.Old = storage.Renamed, old.Path, old.Old
		target.Similarity = score * 100 / maxRenameScore
		old.Change = storage.Unmodified
	}
	if err := pairExactRenames(ctx, changes, sources, targets, pair); err != nil {
		return nil, err
	}

	cache := make(map[storage.ID]renameContent)
	sizes := make(map[storage.ID]int64)
	sizeReader := renameSizes{dir: dotgit.New(w.repo.fs.Filesystem())}
	blobSize := func(entry storage.FileEntry) (int64, error) {
		if size, ok := sizes[entry.ID]; ok {
			return size, nil
		}
		size, err := sizeReader.blobSize(plumbing.NewHash(string(entry.ID)))
		if err != nil {
			return 0, err
		}
		sizes[entry.ID] = size
		return size, nil
	}
	bytesLeft, chunksLeft := int64(maxRenameBytes), maxRenameChunkWork
	load := func(state storage.State, name string, entry storage.FileEntry) (renameContent, error) {
		if content, ok := cache[entry.ID]; ok {
			return content, nil
		}
		if err := ctx.Err(); err != nil {
			return renameContent{}, err
		}
		var data []byte
		var err error
		if state.Kind == storage.WorkTreeState {
			data, err = w.readFile(ctx, state, name, bytesLeft)
		} else {
			// The snapshot already recorded the blob ID, including for the index.
			size, sizeErr := blobSize(entry)
			if sizeErr != nil {
				return renameContent{}, fmt.Errorf("size rename candidate %q: %w", name, sizeErr)
			}
			if size > bytesLeft {
				return renameContent{}, errFileReadLimit
			}
			data, err = w.repo.readBlob(plumbing.NewHash(string(entry.ID)), bytesLeft)
		}
		if err != nil {
			return renameContent{}, fmt.Errorf("read rename candidate %q: %w", name, err)
		}
		bytesLeft -= int64(len(data))
		content := countRenameChunks(data)
		cache[entry.ID] = content
		return content, nil
	}
	score := func(src, dst int) (int, error) {
		if bytesLeft <= 0 || chunksLeft <= 0 {
			return 0, nil
		}
		// Eliminate impossible stored pairs from object headers and delta
		// prefixes before loading full contents.
		if from.Kind != storage.WorkTreeState && to.Kind != storage.WorkTreeState {
			oldEntry, newEntry := changes[src].Old, changes[dst].New
			oldSize, err := blobSize(oldEntry)
			if err != nil {
				return 0, fmt.Errorf("size rename candidate %q: %w", changes[src].Path, err)
			}
			newSize, err := blobSize(newEntry)
			if err != nil {
				return 0, fmt.Errorf("size rename candidate %q: %w", changes[dst].Path, err)
			}
			if !compatibleRenameSizes(oldSize, newSize) {
				return 0, nil
			}
			var unreadOld, unreadNew int64
			if _, loaded := cache[oldEntry.ID]; !loaded {
				unreadOld = oldSize
			}
			if _, loaded := cache[newEntry.ID]; !loaded {
				unreadNew = newSize
			}
			if unreadOld > bytesLeft || unreadNew > bytesLeft-unreadOld {
				return 0, nil
			}
		}
		old, err := load(from, changes[src].Path, changes[src].Old)
		if err != nil {
			if errors.Is(err, errFileReadLimit) {
				bytesLeft = 0
				return 0, nil
			}
			return 0, err
		}
		target, err := load(to, changes[dst].Path, changes[dst].New)
		if err != nil {
			if errors.Is(err, errFileReadLimit) {
				bytesLeft = 0
				return 0, nil
			}
			return 0, err
		}
		work := min(len(old.chunks), len(target.chunks))
		if work > chunksLeft {
			chunksLeft = 0
			return 0, nil
		}
		chunksLeft -= work
		return old.similarity(target), nil
	}
	sources = slices.DeleteFunc(sources, func(i int) bool {
		return changes[i].Change != storage.Deleted || !regular(changes[i].Old.Mode)
	})
	targets = slices.DeleteFunc(targets, func(i int) bool {
		return changes[i].Change != storage.Added || !regular(changes[i].New.Mode)
	})
	oldNames, newNames := uniqueBasenames(changes, sources), uniqueBasenames(changes, targets)
	for _, dst := range targets {
		base := path.Base(changes[dst].Path)
		if newNames[base] != dst {
			continue
		}
		src, ok := oldNames[base]
		if !ok || src < 0 {
			continue
		}
		similarity, err := score(src, dst)
		if err != nil {
			return nil, err
		}
		if similarity >= basenameRenameScore {
			pair(src, dst, similarity)
		}
	}

	sources = slices.DeleteFunc(sources, func(i int) bool { return changes[i].Change != storage.Deleted })
	targets = slices.DeleteFunc(targets, func(i int) bool { return changes[i].Change != storage.Added })
	if len(sources) > 0 && len(targets) <= renameLimit*renameLimit/len(sources) {
		candidates, err := renameCandidates(ctx, changes, sources, targets, score)
		if err != nil {
			return nil, err
		}
		for _, c := range candidates {
			if changes[c.src].Change == storage.Deleted && changes[c.dst].Change == storage.Added {
				pair(c.src, c.dst, c.score)
			}
		}
	}
	return slices.DeleteFunc(changes, func(c storage.FileChange) bool { return c.Change == storage.Unmodified }), nil
}

// Each source appears in two queues. Once a rename consumes it, each
// queue discards its index at most once, even if every file has the same ID.
func pairExactRenames(ctx context.Context, changes []storage.FileChange, sources, targets []int, pair func(int, int, int)) error {
	type blobKey struct {
		id   storage.ID
		mode storage.FileMode
	}
	type nameKey struct {
		blobKey
		base string
	}
	key := func(entry storage.FileEntry) blobKey {
		mode := entry.Mode
		if regular(mode) {
			mode = storage.ModeRegular
		}
		return blobKey{entry.ID, mode}
	}
	byBlob := make(map[blobKey][]int)
	byName := make(map[nameKey][]int)
	for _, src := range sources {
		c := changes[src]
		blob := key(c.Old)
		name := nameKey{blob, path.Base(c.Path)}
		byBlob[blob] = append(byBlob[blob], src)
		byName[name] = append(byName[name], src)
	}
	firstUnused := func(queue []int) []int {
		for len(queue) > 0 && changes[queue[0]].Change != storage.Deleted {
			queue = queue[1:]
		}
		return queue
	}
	for _, dst := range targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		target := changes[dst]
		blob := key(target.New)
		name := nameKey{blob, path.Base(target.Path)}
		if queue := firstUnused(byName[name]); len(queue) > 0 {
			pair(queue[0], dst, maxRenameScore)
			byName[name] = queue[1:]
			continue
		}
		delete(byName, name)
		if queue := firstUnused(byBlob[blob]); len(queue) > 0 {
			pair(queue[0], dst, maxRenameScore)
			byBlob[blob] = queue[1:]
		} else {
			delete(byBlob, blob)
		}
	}
	return nil
}

func uniqueBasenames(changes []storage.FileChange, indices []int) map[string]int {
	names := make(map[string]int, len(indices))
	for _, i := range indices {
		base := path.Base(changes[i].Path)
		if _, exists := names[base]; exists {
			names[base] = -1
		} else {
			names[base] = i
		}
	}
	return names
}

type renameCandidate struct {
	src, dst, score int
	sameBasename    bool
}

func betterRename(a, b renameCandidate) bool {
	if a.score != b.score {
		return a.score > b.score
	}
	return a.sameBasename && !b.sameBasename
}

func renameCandidates(ctx context.Context, changes []storage.FileChange, sources, targets []int, score func(int, int) (int, error)) ([]renameCandidate, error) {
	var candidates []renameCandidate
	for _, dst := range targets {
		best := make([]renameCandidate, 0, candidatesPerTarget)
		for _, src := range sources {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			similarity, err := score(src, dst)
			if err != nil {
				return nil, err
			}
			if similarity < minRenameScore {
				continue
			}
			c := renameCandidate{src, dst, similarity, path.Base(changes[src].Path) == path.Base(changes[dst].Path)}
			if len(best) < candidatesPerTarget {
				best = append(best, c)
			} else {
				// Replace the weakest candidate, keeping earlier ties.
				worst := 0
				for i := 1; i < len(best); i++ {
					if !betterRename(best[i], best[worst]) {
						worst = i
					}
				}
				if betterRename(c, best[worst]) {
					best[worst] = c
				}
			}
		}
		candidates = append(candidates, best...)
	}
	sort.SliceStable(candidates, func(i, j int) bool { return betterRename(candidates[i], candidates[j]) })
	return candidates, nil
}

type renameContent struct {
	size   int64
	chunks map[uint32]int64
}

// Git estimates reused bytes with a multiset of chunks ending at a newline
// or after 64 bytes. Text excludes the CR in CRLF from the chunk counts.
// These hash constants reproduce Git's diffcore-delta chunk fingerprints.
func countRenameChunks(data []byte) renameContent {
	content := renameContent{size: int64(len(data)), chunks: make(map[uint32]int64)}
	text := bytes.IndexByte(data[:min(len(data), 8000)], 0) < 0
	var high, low uint32
	var length int64
	for i, c := range data {
		if text && c == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			continue
		}
		high, low = (high<<7)^(low>>25), (low<<7)^(high>>25)
		high += uint32(c)
		length++
		if c == '\n' || length == 64 {
			content.chunks[(high+low*97)%107927] += length
			high, low, length = 0, 0, 0
		}
	}
	if length > 0 {
		content.chunks[(high+low*97)%107927] += length
	}
	return content
}

func compatibleRenameSizes(a, b int64) bool {
	smaller, larger := min(a, b), max(a, b)
	return larger > 0 && smaller >= larger-smaller
}

func (a renameContent) similarity(b renameContent) int {
	size := max(a.size, b.size)
	if !compatibleRenameSizes(a.size, b.size) {
		return 0
	}
	if len(a.chunks) > len(b.chunks) {
		a, b = b, a
	}
	var shared int64
	for chunk, count := range a.chunks {
		shared += min(count, b.chunks[chunk])
	}
	return int(shared * maxRenameScore / size)
}
