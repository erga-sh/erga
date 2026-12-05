// Package diff writes changes between file versions as unified diffs, in
// the format of git diff --no-color, so that tools and people who read Git
// diffs can read erga's.
//
// Lines are matched with github.com/sergi/go-diff, a Myers diff that go-git
// also uses. When several minimal diffs exist, Git and go-diff may choose
// differently. The result is normalized using Git's change grouping and
// indentation heuristic.
package diff

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/erga-sh/erga/internal/storage"
)

const (
	// contextLines is the number of unchanged lines around each change.
	contextLines = 3
	// binaryCheckBytes is how much of a file Git looks at to decide whether
	// it is binary.
	binaryCheckBytes = 8000
	// abbrevLen is the length of abbreviated ids, Git's minimum.
	abbrevLen = 7
	// fileKindMask selects the kind of a file mode: regular file or
	// symbolic link.
	fileKindMask = 0o170000
)

// IsBinary reports whether Git treats content as binary: whether its first
// 8000 bytes contain a NUL byte.
func IsBinary(content []byte) bool {
	return bytes.IndexByte(content[:min(len(content), binaryCheckBytes)], 0) >= 0
}

// Write writes the unified diff of change c, whose old and new contents are
// before and after, as git diff --no-color does: a header, then hunks with
// three lines of context, or one line saying that binary files differ.
// before is ignored for an added file and after for a deleted one.
//
// A file that changes kind, such as a regular file that becomes a symbolic
// link, is written as a deletion followed by an addition, as Git does.
func Write(w io.Writer, c storage.FileChange, before, after []byte) error {
	if err := check(c); err != nil {
		return err
	}
	var buf bytes.Buffer
	if c.Change == storage.Modified && c.Old.Mode&fileKindMask != c.New.Mode&fileKindMask {
		writeFile(&buf, storage.FileChange{Path: c.Path, Change: storage.Deleted, Old: c.Old}, before, nil)
		writeFile(&buf, storage.FileChange{Path: c.Path, Change: storage.Added, New: c.New}, nil, after)
	} else {
		writeFile(&buf, c, before, after)
	}
	_, err := w.Write(buf.Bytes())
	return err
}

func check(c storage.FileChange) error {
	if c.Path == "" {
		return errors.New("diff: empty path")
	}
	switch c.Change {
	case storage.Added:
		if c.New.Mode == 0 || c.New.ID == "" {
			return fmt.Errorf("diff %s: added file without a new version", c.Path)
		}
	case storage.Deleted:
		if c.Old.Mode == 0 || c.Old.ID == "" {
			return fmt.Errorf("diff %s: deleted file without an old version", c.Path)
		}
	case storage.Modified, storage.Renamed:
		if c.Old.Mode == 0 || c.Old.ID == "" || c.New.Mode == 0 || c.New.ID == "" {
			return fmt.Errorf("diff %s: modified file without both versions", c.Path)
		}
		if c.Change == storage.Renamed {
			if c.OldPath == "" || c.OldPath == c.Path || c.Similarity < 50 || c.Similarity > 100 || c.Old.Mode&fileKindMask != c.New.Mode&fileKindMask {
				return fmt.Errorf("diff %s: invalid rename", c.Path)
			}
		} else if c.Old == c.New {
			return fmt.Errorf("diff %s: modified file without a difference", c.Path)
		}
	default:
		return fmt.Errorf("diff %s: cannot write a change of kind %s", c.Path, c.Change)
	}
	return nil
}

// writeFile writes the diff of a change that check accepted and that does
// not change the kind of the file.
func writeFile(buf *bytes.Buffer, c storage.FileChange, before, after []byte) {
	oldName, newName := quote("a/"+c.SourcePath()), quote("b/"+c.Path)
	fmt.Fprintf(buf, "diff --git %s %s\n", oldName, newName)
	switch c.Change {
	case storage.Added:
		fmt.Fprintf(buf, "new file mode %06o\n", c.New.Mode)
		fmt.Fprintf(buf, "index %s..%s\n", strings.Repeat("0", abbrevLen), abbrev(c.New.ID))
		oldName, before = "/dev/null", nil
	case storage.Deleted:
		fmt.Fprintf(buf, "deleted file mode %06o\n", c.Old.Mode)
		fmt.Fprintf(buf, "index %s..%s\n", abbrev(c.Old.ID), strings.Repeat("0", abbrevLen))
		newName, after = "/dev/null", nil
	default:
		if c.Old.Mode != c.New.Mode {
			fmt.Fprintf(buf, "old mode %06o\nnew mode %06o\n", c.Old.Mode, c.New.Mode)
		}
		if c.Change == storage.Renamed {
			fmt.Fprintf(buf, "similarity index %d%%\nrename from %s\nrename to %s\n",
				c.Similarity, quote(c.OldPath), quote(c.Path))
		}
		if c.Old.ID == c.New.ID {
			return
		}
		fmt.Fprintf(buf, "index %s..%s", abbrev(c.Old.ID), abbrev(c.New.ID))
		if c.Old.Mode == c.New.Mode {
			fmt.Fprintf(buf, " %06o", c.New.Mode)
		}
		buf.WriteByte('\n')
	}
	if IsBinary(before) || IsBinary(after) {
		fmt.Fprintf(buf, "Binary files %s and %s differ\n", oldName, newName)
		return
	}
	writeTextHunks(buf, oldName, newName, before, after)
}

// WriteTextPatch writes a unified proposal for a text file. A nil side
// represents a missing file. The patch preserves bytes even when Git
// would normally treat an instruction file containing NUL as binary.
func WriteTextPatch(w io.Writer, path string, mode uint32, before, after []byte) error {
	var buf bytes.Buffer
	oldName, newName := quote("a/"+path), quote("b/"+path)
	fmt.Fprintf(&buf, "diff --git %s %s\n", oldName, newName)
	switch {
	case before == nil:
		fmt.Fprintf(&buf, "new file mode %06o\n", mode)
		oldName = "/dev/null"
	case after == nil:
		fmt.Fprintf(&buf, "deleted file mode %06o\n", mode)
		newName = "/dev/null"
	}
	writeTextHunks(&buf, oldName, newName, before, after)
	_, err := w.Write(buf.Bytes())
	return err
}

func writeTextHunks(buf *bytes.Buffer, oldName, newName string, before, after []byte) {
	hunks := hunks(before, after)
	if len(hunks) == 0 {
		// an empty file was added or deleted: Git writes no file names
		return
	}
	// Git ends a name that contains a space with a tab, so that the name
	// can be told apart from text that follows it
	fmt.Fprintf(buf, "--- %s%s\n", oldName, tabIfSpace(oldName))
	fmt.Fprintf(buf, "+++ %s%s\n", newName, tabIfSpace(newName))
	for _, h := range hunks {
		h.write(buf)
	}
}

func abbrev(id storage.ID) string {
	return string(id)[:min(len(id), abbrevLen)]
}

func tabIfSpace(name string) string {
	if strings.Contains(name, " ") {
		return "\t"
	}
	return ""
}

// quote returns name as Git writes file names with core.quotePath enabled,
// its default: unchanged, or in double quotes with C escapes when it
// contains a double quote, a backslash, a control character, or a byte
// outside ASCII.
func quote(name string) string {
	needed := false
	for i := 0; i < len(name); i++ {
		if c := name[i]; c < 0x20 || c == '"' || c == '\\' || c >= 0x7f {
			needed = true
			break
		}
	}
	if !needed {
		return name
	}
	var sb strings.Builder
	sb.WriteByte('"')
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch c {
		case '"', '\\':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		case '\a':
			sb.WriteString(`\a`)
		case '\b':
			sb.WriteString(`\b`)
		case '\t':
			sb.WriteString(`\t`)
		case '\n':
			sb.WriteString(`\n`)
		case '\v':
			sb.WriteString(`\v`)
		case '\f':
			sb.WriteString(`\f`)
		case '\r':
			sb.WriteString(`\r`)
		default:
			if c < 0x20 || c >= 0x7f {
				fmt.Fprintf(&sb, `\%03o`, c)
			} else {
				sb.WriteByte(c)
			}
		}
	}
	sb.WriteByte('"')
	return sb.String()
}
