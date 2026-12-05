package diff

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sergi/go-diff/diffmatchpatch"
)

const (
	// Bound go-diff's search space and the data it interns. Larger inputs
	// use an edit-budgeted search before falling back to replacement.
	maxMatchLines = 8192
	maxMatchPairs = 4 << 20
	maxMatchBytes = 4 << 20
	// A nonzero timeout enables go-diff's half-match speedup.
	matchTimeout = time.Second
	// funcLineMax is the length at which Git cuts the line it shows after a
	// hunk's line numbers.
	funcLineMax = 80
)

// side is one version of a file: its lines, each with its line ending, and
// which of them the diff changes, that is, deletes from the old version or
// inserts into the new one.
type side struct {
	lines   []string
	changed []bool
}

func newSide(content []byte) *side {
	s := &side{lines: splitLines(string(content))}
	s.changed = make([]bool, len(s.lines))
	return s
}

// splitLines splits s after each newline. A last line without a newline is
// a line too.
func splitLines(s string) []string {
	var out []string
	for s != "" {
		i := strings.IndexByte(s, '\n') + 1
		if i == 0 {
			i = len(s)
		}
		out = append(out, s[:i])
		s = s[i:]
	}
	return out
}

// match marks the lines that differ between a and b, as found by go-diff's
// Myers diff. With a timeout set, go-diff also uses a speedup that can
// return a slightly larger set than the minimal one, as go-git's diffs do.
func match(a, b *side, before, after []byte) bool {
	n, m := len(a.lines), len(b.lines)
	if n+m > maxMatchLines || m > 0 && n > maxMatchPairs/m || len(before)+len(after) > maxMatchBytes {
		if matchSparse(a, b) {
			return true
		}
		markMiddle(a, b)
		return false
	}
	dmp := diffmatchpatch.New()
	dmp.DiffTimeout = matchTimeout
	ra, rb, _ := dmp.DiffLinesToRunes(string(before), string(after))
	if len(ra) != len(a.lines) || len(rb) != len(b.lines) {
		// go-diff split the lines differently: cannot happen, but replacing
		// everything is still a correct diff
		markMiddle(a, b)
		return false
	}
	i, j := 0, 0
	for _, d := range dmp.DiffMainRunes(ra, rb, false) {
		n := utf8.RuneCountInString(d.Text)
		switch d.Type {
		case diffmatchpatch.DiffEqual:
			i += n
			j += n
		case diffmatchpatch.DiffDelete:
			for range n {
				a.changed[i] = true
				i++
			}
		case diffmatchpatch.DiffInsert:
			for range n {
				b.changed[j] = true
				j++
			}
		}
	}
	return true
}

func markMiddle(a, b *side) {
	start, endA, endB := 0, len(a.lines), len(b.lines)
	for start < min(endA, endB) && a.lines[start] == b.lines[start] {
		start++
	}
	for endA > start && endB > start && a.lines[endA-1] == b.lines[endB-1] {
		endA--
		endB--
	}
	for i := start; i < endA; i++ {
		a.changed[i] = true
	}
	for i := start; i < endB; i++ {
		b.changed[i] = true
	}
}

// A run is a maximal range [start, end) of changed lines of a side. It can
// be empty: between two unchanged lines there is always a run. The i-th
// run of one side and the i-th run of the other replace each other.
type run struct{ start, end int }

func (s *side) isChanged(i int) bool {
	return i >= 0 && i < len(s.lines) && s.changed[i]
}

// firstRun returns the run before the first unchanged line.
func (s *side) firstRun() run {
	var r run
	for s.isChanged(r.end) {
		r.end++
	}
	return r
}

// nextRun moves r to the run after the unchanged line that follows it, and
// reports false if there is none.
func (s *side) nextRun(r *run) bool {
	if r.end >= len(s.lines) {
		return false
	}
	r.start = r.end + 1
	r.end = r.start
	for s.isChanged(r.end) {
		r.end++
	}
	return true
}

// prevRun moves r to the run before the unchanged line that precedes it,
// if there is one.
func (s *side) prevRun(r *run) {
	if r.start == 0 {
		return
	}
	r.end = r.start - 1
	r.start = r.end
	for s.isChanged(r.start - 1) {
		r.start--
	}
}

// shiftDown moves the non-empty run r one line down, if the line after it
// equals its first line: the diff stays the same, only which of two equal
// lines it calls changed differs. A run that then touches the next one
// absorbs it.
func (s *side) shiftDown(r *run) bool {
	if r.end >= len(s.lines) || s.lines[r.start] != s.lines[r.end] {
		return false
	}
	s.changed[r.start], s.changed[r.end] = false, true
	r.start++
	r.end++
	for s.isChanged(r.end) {
		r.end++
	}
	return true
}

// shiftUp moves the non-empty run r one line up, if the line before it
// equals its last line. A run that then touches the previous one absorbs
// it.
func (s *side) shiftUp(r *run) bool {
	if r.start == 0 || s.lines[r.start-1] != s.lines[r.end-1] {
		return false
	}
	r.end--
	r.start--
	s.changed[r.start], s.changed[r.end] = true, false
	for s.isChanged(r.start - 1) {
		r.start--
	}
	return true
}

// normalize merges adjacent runs and aligns replacements. When an insertion
// or deletion can slide across identical lines, Git's indentation heuristic
// favors boundaries around blank lines and between blocks.
func normalize(a, b *side) {
	place(a, b)
	place(b, a)
}

func place(s, other *side) {
	r, o := s.firstRun(), other.firstRun()
	for {
		if r.end > r.start {
			var paired bool
			var earliestEnd int
			for {
				size := r.end - r.start
				for s.shiftUp(&r) {
					other.prevRun(&o)
				}
				earliestEnd = r.end
				paired = o.end > o.start
				for s.shiftDown(&r) {
					other.nextRun(&o)
					paired = paired || o.end > o.start
				}
				if r.end-r.start == size {
					break
				}
			}
			if paired {
				for o.end == o.start && s.shiftUp(&r) {
					other.prevRun(&o)
				}
			} else if earliestEnd < r.end {
				end := preferredEnd(s.lines, r, earliestEnd)
				for r.end > end && s.shiftUp(&r) {
					other.prevRun(&o)
				}
			}
		}
		if !s.nextRun(&r) || !other.nextRun(&o) {
			return
		}
	}
}

// change is a run of changed lines on both sides: n1 lines of the old
// version from i1 replaced by n2 lines of the new one from i2.
type change struct{ i1, n1, i2, n2 int }

func changes(a, b *side) []change {
	var out []change
	i, j := 0, 0
	for i < len(a.lines) || j < len(b.lines) {
		if i < len(a.lines) && j < len(b.lines) && !a.changed[i] && !b.changed[j] {
			i++
			j++
			continue
		}
		c := change{i1: i, i2: j}
		for a.isChanged(i) {
			i++
		}
		for b.isChanged(j) {
			j++
		}
		c.n1, c.n2 = i-c.i1, j-c.i2
		if c.n1 == 0 && c.n2 == 0 {
			// the sides are out of step: cannot happen
			break
		}
		out = append(out, c)
	}
	return out
}

// hunk is a range of both versions with the changes in it.
type hunk struct {
	a, b *side
	// s1 and e1 delimit the hunk in the old version, s2 and e2 in the new.
	s1, e1, s2, e2 int
	changes        []change
	funcLine       string
}

// hunks returns the hunks of the diff from before to after.
func hunks(before, after []byte) []hunk {
	if bytes.Equal(before, after) {
		return nil
	}
	a, b := newSide(before), newSide(after)
	if match(a, b, before, after) {
		normalize(a, b)
	}
	cs := changes(a, b)
	var out []hunk
	var scanned int
	var label string
	for k := 0; k < len(cs); {
		// changes at most twice the context apart share a hunk
		e := k
		for e+1 < len(cs) && cs[e+1].i1-(cs[e].i1+cs[e].n1) <= 2*contextLines {
			e++
		}
		h := hunk{
			a: a, b: b,
			s1:      max(cs[k].i1-contextLines, 0),
			s2:      max(cs[k].i2-contextLines, 0),
			e1:      min(cs[e].i1+cs[e].n1+contextLines, len(a.lines)),
			e2:      min(cs[e].i2+cs[e].n2+contextLines, len(b.lines)),
			changes: cs[k : e+1],
		}
		for ; scanned < h.s1; scanned++ {
			if found := funcLine(a.lines[scanned]); found != "" {
				label = found
			}
		}
		h.funcLine = label
		out = append(out, h)
		k = e + 1
	}
	return out
}

// funcLine recognizes a line suitable for the label after the hunk range.
func funcLine(line string) string {
	if c := line[0]; 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '_' || c == '$' {
		return strings.TrimRight(line[:min(len(line), funcLineMax)], " \t\n\r")
	}
	return ""
}

func (h hunk) write(buf *bytes.Buffer) {
	fmt.Fprintf(buf, "@@ -%s +%s @@", lineRange(h.s1, h.e1-h.s1), lineRange(h.s2, h.e2-h.s2))
	if h.funcLine != "" {
		buf.WriteByte(' ')
		buf.WriteString(h.funcLine)
	}
	buf.WriteByte('\n')
	i := h.s1
	for _, c := range h.changes {
		for ; i < c.i1; i++ {
			writeLine(buf, ' ', h.a.lines[i])
		}
		for _, l := range h.a.lines[c.i1 : c.i1+c.n1] {
			writeLine(buf, '-', l)
		}
		for _, l := range h.b.lines[c.i2 : c.i2+c.n2] {
			writeLine(buf, '+', l)
		}
		i += c.n1
	}
	for ; i < h.e1; i++ {
		writeLine(buf, ' ', h.a.lines[i])
	}
}

// lineRange formats the start and length of a hunk's range as Git does: the
// length is left out when it is 1, and an empty range starts at the line
// before it.
func lineRange(start, n int) string {
	switch n {
	case 0:
		return strconv.Itoa(start) + ",0"
	case 1:
		return strconv.Itoa(start + 1)
	}
	return strconv.Itoa(start+1) + "," + strconv.Itoa(n)
}

func writeLine(buf *bytes.Buffer, prefix byte, line string) {
	buf.WriteByte(prefix)
	buf.WriteString(line)
	if !strings.HasSuffix(line, "\n") {
		buf.WriteString("\n\\ No newline at end of file\n")
	}
}
