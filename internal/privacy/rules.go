// Package privacy implements redaction rules version 1 (spec/REDACTION.md):
// detection, replacement with [REDACTED:<rule ids>] markers, a scan-only
// mode, and a report that never contains matched values. It uses the Go
// standard library only.
//
// Callers keep the parts of the specification that need other packages:
// validating task files against their schemas and sessions against the
// normalized-session reader after redaction, ordering the export, and
// writing the capsule. This package enforces the line bound after
// redaction itself.
package privacy

import (
	"math/bits"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// RulesVersion is the redaction rules version this package implements.
const RulesVersion = "1"

const (
	maxLine     = 4 << 20   // longest scannable line, without its line ending
	maxUnit     = 512 << 20 // largest scannable unit
	maxKeyBlock = 64 << 10  // the end marker must end this close after the begin marker
)

type rule uint8

// The rules in table order. The order decides marker ids and report order.
const (
	ruleAWS rule = iota
	ruleGoogle
	ruleGitHub
	ruleGitLab
	ruleKeyBlock
	ruleBearer
	ruleURL
	ruleAssignment
	ruleCount
)

var ruleNames = [ruleCount]string{
	"aws-access-key-id",
	"google-api-key",
	"github-token",
	"gitlab-token",
	"private-key-block",
	"bearer-token",
	"url-credentials",
	"secret-assignment",
}

func (r rule) String() string { return ruleNames[r] }

func charset(chars string) *[256]bool {
	var set [256]bool
	for _, c := range []byte(chars) {
		set[c] = true
	}
	return &set
}

const (
	digitsLetters = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

// A token rule's redacted part is submatch group. When alphabet is set, the
// redacted part must not touch a character of it on either side.
//
// A rule whose expression has no literal prefix would make the regexp engine
// try every position of a long line. Such a rule has an anchor instead: a
// lowercase literal that every match contains, found with ASCII case folding.
// Its expression is anchored and is tried only where a match can begin: at
// the anchor, or, when scheme is set, at the first letter of the run of
// scheme characters before it.
type tokenRule struct {
	rule     rule
	re       *regexp.Regexp
	group    int
	alphabet *[256]bool
	anchor   string
	scheme   *[256]bool
}

var tokenRules = []tokenRule{
	{ruleAWS, regexp.MustCompile(`(?:AKIA|ASIA)[0-9A-Z]{16}`), 0, charset(digitsLetters), "", nil},
	{ruleGoogle, regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`), 0, charset(digitsLetters + "_-"), "", nil},
	{ruleGitHub, regexp.MustCompile(`gh[pousr]_[0-9A-Za-z]{36,255}|github_pat_[0-9A-Za-z_]{22,255}`), 0, charset(digitsLetters + "_"), "", nil},
	{ruleGitLab, regexp.MustCompile(`glpat-[0-9A-Za-z_-]{20,255}`), 0, charset(digitsLetters + "_-"), "", nil},
	{ruleBearer, regexp.MustCompile(`\A[Bb][Ee][Aa][Rr][Ee][Rr][ \t]+([0-9A-Za-z._~+/=-]{16,})`), 1, charset(digitsLetters + "._~+/=-"), "bearer", nil},
	{ruleURL, regexp.MustCompile(`\A[A-Za-z][0-9A-Za-z+.-]*://[^\s/@:]*:([^\s/@]+)@`), 1, nil, "://", charset(digitsLetters + "+.-")},
}

var (
	keyBegin   = regexp.MustCompile(`-----BEGIN ([0-9A-Z ]*PRIVATE KEY(?: BLOCK)?)-----`)
	assignment = regexp.MustCompile(`\A[ \t]*["']?(?::=|=|:)[ \t]*["']?([^\s"']+)`)
	nameChars  = charset(digitsLetters + "_.-")
	// The name suffixes, compared with ASCII case folding only: a name is
	// made of ASCII characters, so a non-ASCII letter that folds to one
	// (such as the Kelvin sign) never forms a name.
	nameSuffixes = []string{"password", "passwd", "secret", "token", "apikey", "api_key", "api-key",
		"access_key", "access-key", "private_key", "private-key", "auth_key", "auth-key", "credential"}
)

// isName reports whether s is a whole secret-assignment name.
func isName(s string) bool {
	for i := 0; i < len(s); i++ {
		if !nameChars[s[i]] {
			return false
		}
	}
	for _, suffix := range nameSuffixes {
		if len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix) {
			return true
		}
	}
	return false
}

// indexFold returns the index of the first instance of the lowercase ASCII
// literal needle in s, comparing ASCII letters case-insensitively, or -1.
func indexFold(s, needle string) int {
	first := string([]byte{needle[0], needle[0] &^ 0x20})
	for i := 0; i+len(needle) <= len(s); i++ {
		j := strings.IndexAny(s[i:], first)
		if j < 0 {
			return -1
		}
		i += j
		if i+len(needle) <= len(s) && strings.EqualFold(s[i:i+len(needle)], needle) {
			return i
		}
	}
	return -1
}

// A span is one finding: the rule and its redacted part.
type span struct {
	rule       rule
	start, end int
	line       int64
}

// detect runs every rule independently over s. jsonName reports that s is a
// JSON string value whose member key is a secret-assignment name. It also
// reports whether a private key block is unterminated, so that its redacted
// part runs to the end of the scanned unit.
func detect(s string, jsonName bool) (spans []span, unterminated bool) {
	add := func(r rule, start, end int) {
		if !markersOnly(s[start:end]) {
			spans = append(spans, span{rule: r, start: start, end: end})
		}
	}
	for i := range tokenRules {
		tokenRules[i].find(s, add)
	}
	unterminated = findKeyBlocks(s, add)
	findAssignments(s, jsonName, add)
	return spans, unterminated
}

// match returns the next match at or after pos with offsets into s.
func (t *tokenRule) match(s string, pos int) []int {
	if t.anchor == "" {
		m := t.re.FindStringSubmatchIndex(s[pos:])
		for i := range m {
			m[i] += pos
		}
		return m
	}
	for from := pos; ; {
		var k int
		if t.anchor[0] >= 'a' && t.anchor[0] <= 'z' {
			k = indexFold(s[from:], t.anchor)
		} else {
			k = strings.Index(s[from:], t.anchor)
		}
		if k < 0 {
			return nil
		}
		k += from
		from = k + 1
		begin := k
		if t.scheme != nil {
			// The leftmost letter of the scheme run before the anchor.
			first := k
			for first > pos && t.scheme[s[first-1]] {
				first--
			}
			begin = -1
			for i := first; i < k; i++ {
				if c := s[i] | 0x20; c >= 'a' && c <= 'z' {
					begin = i
					break
				}
			}
			if begin < 0 {
				continue
			}
		}
		if m := t.re.FindStringSubmatchIndex(s[begin:]); m != nil {
			for i := range m {
				m[i] += begin
			}
			return m
		}
	}
}

func (t *tokenRule) find(s string, add func(rule, int, int)) {
	for pos := 0; pos < len(s); {
		m := t.match(s, pos)
		if m == nil {
			return
		}
		start, end := m[2*t.group], m[2*t.group+1]
		if t.alphabet != nil && (start > 0 && t.alphabet[s[start-1]] || end < len(s) && t.alphabet[s[end]]) {
			// A token starting inside this run of alphabet characters
			// would also touch the alphabet. Resume after the run.
			pos = start
			for pos < len(s) && t.alphabet[s[pos]] {
				pos++
			}
			continue
		}
		add(t.rule, start, end)
		pos = m[1]
	}
}

// findKeyBlocks reports whether the last block is unterminated.
func findKeyBlocks(s string, add func(rule, int, int)) bool {
	for pos := 0; pos < len(s); {
		m := keyBegin.FindStringSubmatchIndex(s[pos:])
		if m == nil {
			return false
		}
		start, after := pos+m[0], pos+m[1]
		end := "-----END " + s[pos+m[2]:pos+m[3]] + "-----"
		i := strings.Index(s[after:min(len(s), after+maxKeyBlock)], end)
		if i < 0 {
			add(ruleKeyBlock, start, len(s))
			return true
		}
		pos = after + i + len(end)
		add(ruleKeyBlock, start, pos)
	}
	return false
}

func findAssignments(s string, jsonName bool, add func(rule, int, int)) {
	if jsonName {
		// The JSON form: the whole string is the value. As a match it
		// covers the string, so the text form finds nothing after it.
		if secretValue(s) {
			add(ruleAssignment, 0, len(s))
		}
		return
	}
	// A name is a whole run of name characters, since the characters
	// that may follow it are not name characters. So a name is never
	// preceded by a name character, and a match starts at a run.
	for pos := 0; pos < len(s); {
		for pos < len(s) && !nameChars[s[pos]] {
			pos++
		}
		name := pos
		for pos < len(s) && nameChars[s[pos]] {
			pos++
		}
		if name == pos || !isName(s[name:pos]) {
			continue
		}
		m := assignment.FindStringSubmatchIndex(s[pos:])
		if m == nil {
			continue
		}
		if value := s[pos+m[2] : pos+m[3]]; secretValue(value) {
			add(ruleAssignment, pos+m[2], pos+m[3])
		}
		pos += m[1]
	}
}

// secretValue applies the value conditions of a secret assignment.
func secretValue(v string) bool {
	if v == "" || strings.IndexByte("$%<{", v[0]) >= 0 {
		return false
	}
	v = stripMarkers(v)
	return len(v) >= 8 && highEntropy(v)
}

// entropyBits is the fixed-point precision of log2Fixed. Integer arithmetic
// keeps the entropy decision identical on every platform.
const entropyBits = 24

// log2Fixed returns log2(x) for x >= 1 with entropyBits fractional bits,
// truncated. Powers of two, and numbers with the same odd part, get exact
// and equal fractions, so equal-frequency ties are decided exactly.
func log2Fixed(x uint64) uint64 {
	k := bits.Len64(x) - 1
	m := x << (63 - k) // the mantissa in [1, 2) with 63 fractional bits
	var frac uint64
	for i := entropyBits - 1; i >= 0; i-- {
		hi, lo := bits.Mul64(m, m)
		if hi >= 1<<63 {
			m = hi
			frac |= 1 << i
		} else {
			m = hi<<1 | lo>>63
		}
	}
	return uint64(k)<<entropyBits | frac
}

// highEntropy reports whether the Shannon entropy of v's byte frequencies is
// at least 3.0 bits per byte: n·log2(n) − Σ c·log2(c) ≥ 3n.
func highEntropy(v string) bool {
	var counts [256]uint64
	for i := 0; i < len(v); i++ {
		counts[v[i]]++
	}
	n := uint64(len(v))
	var sum uint64
	for _, c := range counts {
		if c > 1 {
			sum += c * log2Fixed(c)
		}
	}
	return n*log2Fixed(n)-sum >= 3*n<<entropyBits
}

const markerPrefix = "[REDACTED:"

// markerLen returns the length of the valid marker at the start of s, or 0.
// A valid marker names rules of this version in table order, each once.
func markerLen(s string) int {
	if !strings.HasPrefix(s, markerPrefix) {
		return 0
	}
	last := -1
	for i := len(markerPrefix); ; {
		j := i
		for j < len(s) && (s[j] >= 'a' && s[j] <= 'z' || s[j] == '-') {
			j++
		}
		r := slices.Index(ruleNames[:], s[i:j])
		if r <= last || j == len(s) {
			return 0
		}
		last = r
		switch s[j] {
		case ']':
			return j + 1
		case ',':
			i = j + 1
		default:
			return 0
		}
	}
}

// markersOnly reports whether s consists of one or more valid markers.
func markersOnly(s string) bool {
	if s == "" {
		return false
	}
	for s != "" {
		n := markerLen(s)
		if n == 0 {
			return false
		}
		s = s[n:]
	}
	return true
}

func stripMarkers(s string) string {
	if !strings.Contains(s, markerPrefix) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if n := markerLen(s[i:]); n > 0 {
			i += n
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func marker(rules uint16) string {
	var b strings.Builder
	b.WriteString(markerPrefix)
	for r := range ruleCount {
		if rules&(1<<r) != 0 {
			if b.Len() > len(markerPrefix) {
				b.WriteByte(',')
			}
			b.WriteString(ruleNames[r])
		}
	}
	b.WriteByte(']')
	return b.String()
}

// lineMap locates positions of a unit being redacted on the lines of the
// original unit. Unchanged text keeps its lines. A marker is located at the
// line where its region started.
type lineMap struct {
	multiline bool
	points    []linePoint
}

type linePoint struct {
	pos    int
	line   int64
	marker bool
}

func newLineMap(line int64, multiline bool) *lineMap {
	return &lineMap{multiline: multiline, points: []linePoint{{line: line}}}
}

func (m *lineMap) at(s string, pos int) (line int64, inMarker bool) {
	i := sort.Search(len(m.points), func(i int) bool { return m.points[i].pos > pos }) - 1
	p := m.points[i]
	if p.marker || !m.multiline {
		return p.line, p.marker
	}
	return p.line + int64(strings.Count(s[p.pos:pos], "\n")), false
}

// apply replaces the union of overlapping or touching spans with one marker
// per region, naming the distinct rules of the region.
func apply(s string, lines *lineMap, spans []span) (string, *lineMap) {
	slices.SortFunc(spans, func(a, b span) int { return a.start - b.start })
	var out strings.Builder
	next := &lineMap{multiline: lines.multiline}
	keep := func(from, to int) {
		if from == to {
			return
		}
		line, inMarker := lines.at(s, from)
		next.points = append(next.points, linePoint{out.Len(), line, inMarker})
		for _, p := range lines.points {
			if p.pos > from && p.pos < to {
				next.points = append(next.points, linePoint{out.Len() + p.pos - from, p.line, p.marker})
			}
		}
		out.WriteString(s[from:to])
	}
	prev := 0
	for i := 0; i < len(spans); {
		start, end := spans[i].start, spans[i].end
		var rules uint16
		for ; i < len(spans) && spans[i].start <= end; i++ {
			end = max(end, spans[i].end)
			rules |= 1 << spans[i].rule
		}
		keep(prev, start)
		line, _ := lines.at(s, start)
		next.points = append(next.points, linePoint{out.Len(), line, true})
		out.WriteString(marker(rules))
		prev = end
	}
	keep(prev, len(s))
	if len(next.points) == 0 {
		next.points = lines.points[:1]
	}
	return out.String(), next
}

// converge replaces the first pass's spans, then runs the rules again over
// the result until a pass finds nothing (spec/REDACTION.md, replacement).
// Every pass removes bytes that are not part of a valid marker or replaces
// markers with fewer, so the loop ends. It returns every pass's findings.
func converge(s string, jsonName bool, lines *lineMap, first []span) (string, []span) {
	found := slices.Clone(first)
	for spans := first; len(spans) > 0; {
		s, lines = apply(s, lines, spans)
		spans, _ = detect(s, jsonName)
		for i := range spans {
			spans[i].line, _ = lines.at(s, spans[i].start)
		}
		found = append(found, spans...)
	}
	return s, found
}

// Finding is one match of one rule. It never carries matched content.
type Finding struct {
	Rule string
	// Line is the 1-based line in the unit as scanned; in a JSON-aware unit,
	// the line where the string or key starts. It is 0 for names.
	Line int64
	// Key reports a finding in a JSON object key. Keys are never redacted,
	// so such a finding is blocking.
	Key bool
}

func findings(spans []span, key bool) []Finding {
	slices.SortStableFunc(spans, func(a, b span) int {
		if a.line != b.line {
			if a.line < b.line {
				return -1
			}
			return 1
		}
		return int(a.rule) - int(b.rule)
	})
	out := make([]Finding, len(spans))
	for i, s := range spans {
		out[i] = Finding{Rule: s.rule.String(), Line: s.line, Key: key}
	}
	return out
}
