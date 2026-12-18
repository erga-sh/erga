package privacy

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Notice is the limitation notice. Every export prints it on standard error
// as "notice: " + Notice, also with --json.
const Notice = "redaction rules " + RulesVersion + " detect only the formats they list. they cannot find every secret or sensitive value. review the capsule before you share it."

// RedactName scans a name (a member path, a history path, or a ref name) as
// text. It returns the redacted form, which is the form to print wherever the
// name appears, and the findings, which are blocking. Name findings have no
// line.
func RedactName(name string) (string, []Finding) {
	spans, _ := detect(name, false)
	if len(spans) == 0 {
		return name, nil
	}
	redacted, all := converge(name, false, newLineMap(0, false), spans)
	return redacted, sortFindings(findings(all, false))
}

// Inclusion is one parsed --include-unscanned value.
type Inclusion struct {
	Path   string
	SHA256 string
	// Printed is the path's redacted form, the form every diagnostic about
	// the path prints.
	Printed string
}

// ParseInclusion parses an --include-unscanned value <member path>=<sha256>,
// split at its last '='. The path is scanned by itself only to decide how it
// is printed. argument is the value's position, which the error names; the
// error never contains the value.
func ParseInclusion(value string, argument int) (Inclusion, error) {
	i := strings.LastIndexByte(value, '=')
	if i <= 0 || !isDigest(value[i+1:]) {
		return Inclusion{}, fmt.Errorf("invalid --include-unscanned value (argument %d)", argument)
	}
	path := value[:i]
	printed, _ := RedactName(path)
	return Inclusion{Path: path, SHA256: value[i+1:], Printed: printed}, nil
}

func isDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if (s[i] < '0' || s[i] > '9') && (s[i] < 'a' || s[i] > 'f') {
			return false
		}
	}
	return true
}

// Action is what export does with a finding.
type Action string

// The actions of spec/REDACTION.md, outcomes.
const (
	Redacted Action = "redacted"
	Blocked  Action = "blocked"
)

// Report is the redaction report. Every path, session id, and commit in it
// must already be in its printed (redacted) form; the report adds nothing
// that is not given to it.
type Report struct {
	Written   bool
	Findings  []ReportFinding
	Omitted   []Omission
	Unscanned []Unscanned
	Refusals  []Refusal
}

// ReportFinding locates one finding. Field is set instead of Line for a
// name, commit message, or ref name finding; a key finding has both.
type ReportFinding struct {
	Commit string `json:"commit,omitempty"`
	Path   string `json:"path,omitempty"`
	Line   int64  `json:"line,omitempty"`
	Field  string `json:"field,omitempty"`
	Rule   string `json:"rule"`
	Action Action `json:"action"`
}

// Omission is an optional file left out because it is not scannable.
type Omission struct {
	Path   string `json:"path"`
	Reason Reason `json:"reason"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Unscanned is a file included without scanning, with the user's consent.
type Unscanned struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Refusal is content other than a finding that prevented export. Exactly one
// of Path, Session, and Commit is set; Line is set for limit-after-redaction.
type Refusal struct {
	Path    string `json:"path,omitempty"`
	Session string `json:"session,omitempty"`
	Commit  string `json:"commit,omitempty"`
	Line    int64  `json:"line,omitempty"`
	Reason  Reason `json:"reason"`
}

// Counts are the report's totals.
type Counts struct {
	Findings  int `json:"findings"`
	Redacted  int `json:"redacted"`
	Blocked   int `json:"blocked"`
	Omitted   int `json:"omitted"`
	Unscanned int `json:"unscanned"`
}

// AddUnit adds a unit's findings at path. They are redacted unless blocked
// is set (history, --fail-on-findings); key findings are always blocked.
func (r *Report) AddUnit(path string, found []Finding, blocked bool) {
	for _, f := range found {
		rf := ReportFinding{Path: path, Line: f.Line, Rule: f.Rule, Action: Redacted}
		if f.Key {
			rf.Field = "key"
		}
		if blocked || f.Key {
			rf.Action = Blocked
		}
		r.Findings = append(r.Findings, rf)
	}
}

// AddName adds the blocking findings of a member path, given in its redacted
// form as returned by RedactName.
func (r *Report) AddName(printed string, found []Finding) {
	for _, f := range found {
		r.Findings = append(r.Findings, ReportFinding{Path: printed, Field: "path", Rule: f.Rule, Action: Blocked})
	}
}

// Blocked reports whether a finding prevents export.
func (r *Report) Blocked() bool {
	return r.Counts().Blocked > 0
}

// Counts returns the report's totals.
func (r *Report) Counts() Counts {
	c := Counts{Findings: len(r.Findings), Omitted: len(r.Omitted), Unscanned: len(r.Unscanned)}
	for _, f := range r.Findings {
		if f.Action == Blocked {
			c.Blocked++
		} else {
			c.Redacted++
		}
	}
	return c
}

// MarshalJSON writes the JSON form. Every array is present.
func (r *Report) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		RulesVersion string          `json:"rules_version"`
		Written      bool            `json:"written"`
		Counts       Counts          `json:"counts"`
		Findings     []ReportFinding `json:"findings"`
		Omitted      []Omission      `json:"omitted"`
		Unscanned    []Unscanned     `json:"unscanned"`
		Refusals     []Refusal       `json:"refusals"`
		Notice       string          `json:"notice"`
	}{
		RulesVersion, r.Written, r.Counts(),
		nonNil(r.Findings), nonNil(r.Omitted), nonNil(r.Unscanned), nonNil(r.Refusals),
		Notice,
	})
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// WriteText writes the text form, which ends with the notice. Untrusted
// names have terminal controls escaped.
func (r *Report) WriteText(w io.Writer) error {
	var b strings.Builder
	c := r.Counts()
	noun := "findings"
	if c.Findings == 1 {
		noun = "finding"
	}
	fmt.Fprintf(&b, "redaction rules %s: %d %s (%d redacted, %d blocked), %d omitted, %d included without scanning\n",
		RulesVersion, c.Findings, noun, c.Redacted, c.Blocked, c.Omitted, c.Unscanned)
	for _, f := range r.Findings {
		loc := ""
		if f.Commit != "" {
			loc = "history " + escapeControls(f.Commit) + " "
		}
		loc += escapeControls(f.Path)
		if f.Line > 0 {
			loc += fmt.Sprintf(":%d", f.Line)
		}
		if f.Field != "" {
			loc += " " + f.Field
		}
		fmt.Fprintf(&b, "%-9s %s  %s\n", f.Action, loc, f.Rule)
	}
	for _, o := range r.Omitted {
		fmt.Fprintf(&b, "omitted   %s  %s  %d bytes  sha256 %s\n", escapeControls(o.Path), o.Reason, o.Size, o.SHA256)
	}
	for _, u := range r.Unscanned {
		fmt.Fprintf(&b, "unscanned %s  %d bytes  sha256 %s\n", escapeControls(u.Path), u.Size, u.SHA256)
	}
	for _, f := range r.Refusals {
		var loc string
		switch {
		case f.Session != "":
			loc = "session " + escapeControls(f.Session)
		case f.Commit != "":
			loc = "history " + escapeControls(f.Commit)
		default:
			loc = escapeControls(f.Path)
		}
		if f.Line > 0 {
			loc += fmt.Sprintf(":%d", f.Line)
		}
		fmt.Fprintf(&b, "refused   %s  %s\n", loc, f.Reason)
	}
	b.WriteString("notice: " + Notice + "\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// Warning returns the warning to print on standard error for a file included
// without scanning. u.Path must be its printed form.
func Warning(u Unscanned) string {
	return fmt.Sprintf("warning: included without scanning: %s (%d bytes, sha256 %s). it may contain secrets.",
		escapeControls(u.Path), u.Size, u.SHA256)
}

// escapeControls renders C0 controls and DEL as visible JSON-style escapes,
// as the CLI does for session text (spec/AGENT.md, normalized session).
func escapeControls(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) == -1 {
		return s
	}
	var text strings.Builder
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == 0x7f {
			fmt.Fprintf(&text, "\\u%04x", c)
		} else {
			text.WriteByte(c)
		}
	}
	return text.String()
}
