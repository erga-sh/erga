package diff

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/erga-sh/erga/internal/storage"
)

// WriteName writes a repository path using the same quoting as the patch.
func WriteName(w io.Writer, path string) error {
	_, err := fmt.Fprintln(w, quote(path))
	return err
}

// Stat describes the content changes for one path.
type Stat struct {
	path                    string
	insertions, deletions   int
	beforeBytes, afterBytes int
	binary                  bool
	showBinarySizes         bool
}

// FileStat counts the changes shown in the unified diff for a path.
// Git omits binary sizes when both sides refer to the same stored blob.
func FileStat(change storage.FileChange, before, after []byte, sameStoredBlob bool) Stat {
	s := Stat{path: statPath(change), beforeBytes: len(before), afterBytes: len(after)}
	s.binary = IsBinary(before) || IsBinary(after)
	if s.binary {
		s.showBinarySizes = !sameStoredBlob
		return s
	}
	for _, h := range hunks(before, after) {
		for _, change := range h.changes {
			s.insertions += change.n2
			s.deletions += change.n1
		}
	}
	return s
}

// statPath compacts the shared directory prefix and path suffix of a rename.
func statPath(c storage.FileChange) string {
	if c.Change != storage.Renamed {
		return quote(c.Path)
	}
	old, target := quote(c.OldPath), quote(c.Path)
	if old[0] == '"' || target[0] == '"' {
		return old + " => " + target
	}
	var prefix, suffix int
	for i := 0; i < min(len(old), len(target)) && old[i] == target[i]; i++ {
		if old[i] == '/' {
			prefix = i + 1
		}
	}
	// The slash at the end of the prefix can also start the suffix
	// when one side has no directory name inside the braces.
	suffixLimit := min(len(old), len(target)) - max(0, prefix-1)
	for i := 1; i <= suffixLimit && old[len(old)-i] == target[len(target)-i]; i++ {
		if old[len(old)-i] == '/' {
			suffix = i
		}
	}
	if prefix == 0 && suffix == 0 {
		return old + " => " + target
	}
	oldMiddle := old[prefix:max(prefix, len(old)-suffix)]
	targetMiddle := target[prefix:max(prefix, len(target)-suffix)]
	return old[:prefix] + "{" + oldMiddle + " => " + targetMiddle + "}" + target[len(target)-suffix:]
}

// WriteStat writes per-file counts followed by the totals.
func WriteStat(w io.Writer, stats []Stat) error {
	if len(stats) == 0 {
		return nil
	}
	var nameWidth, maxChanges, insertions, deletions int
	numWidth := 1
	for _, s := range stats {
		nameWidth = max(nameWidth, len(s.path))
		maxChanges = max(maxChanges, s.insertions+s.deletions)
		insertions += s.insertions
		deletions += s.deletions
		if s.binary {
			numWidth = 3
		}
	}
	numWidth = max(numWidth, len(strconv.Itoa(maxChanges)))
	// Use a fixed width for output that is independent of the terminal.
	const width = 80
	const separators = len("  |  ")
	nameWidth = min(nameWidth, max(width*5/8, width-1-separators-numWidth-maxChanges))
	graphWidth := min(maxChanges, width-1-separators-numWidth-nameWidth)

	var out strings.Builder
	for _, s := range stats {
		name := s.path
		if len(name) > nameWidth {
			name = "..." + name[len(name)-nameWidth+3:]
			if _, tail, ok := strings.Cut(name, "/"); ok && tail != "" {
				name = ".../" + tail
			}
		}
		fmt.Fprintf(&out, " %-*s |", nameWidth, name)
		if s.binary {
			fmt.Fprintf(&out, " %*s", numWidth, "Bin")
			if s.showBinarySizes {
				fmt.Fprintf(&out, " %d -> %d bytes", s.beforeBytes, s.afterBytes)
			}
			out.WriteByte('\n')
			continue
		}
		count := s.insertions + s.deletions
		fmt.Fprintf(&out, " %*d", numWidth, count)
		if count > 0 {
			added, removed := s.insertions, s.deletions
			if graphWidth < maxChanges {
				added, removed = scaleStatGraph(added, removed, maxChanges, graphWidth)
			}
			fmt.Fprintf(&out, " %s%s", strings.Repeat("+", added), strings.Repeat("-", removed))
		}
		out.WriteByte('\n')
	}
	fmt.Fprintf(&out, " %d %s changed", len(stats), label(len(stats), "file"))
	if insertions > 0 || deletions == 0 {
		fmt.Fprintf(&out, ", %d %s(+)", insertions, label(insertions, "insertion"))
	}
	if deletions > 0 || insertions == 0 {
		fmt.Fprintf(&out, ", %d %s(-)", deletions, label(deletions, "deletion"))
	}
	out.WriteByte('\n')
	_, err := io.WriteString(w, out.String())
	return err
}

// scaleStatGraph gives each nonzero count a marker and keeps the combined
// graph within the width assigned to this file.
func scaleStatGraph(added, removed, maximum, width int) (int, int) {
	scale := func(count int) int {
		if count == 0 {
			return 0
		}
		return 1 + int(int64(count)*int64(width-1)/int64(maximum))
	}
	total := scale(added + removed)
	if added > 0 && removed > 0 {
		total = max(total, 2)
	}
	if added < removed {
		plus := scale(added)
		return plus, total - plus
	}
	minus := scale(removed)
	return total - minus, minus
}

func label(count int, singular string) string {
	if count == 1 {
		return singular
	}
	return singular + "s"
}
