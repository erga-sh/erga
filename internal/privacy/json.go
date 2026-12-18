package privacy

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"slices"
	"unicode/utf8"
)

// ErrInvalidJSON reports a JSON-aware unit that is not one valid JSON
// document or record. It carries no position or content.
var ErrInvalidJSON = errors.New("JSON-aware unit is not valid JSON")

// RedactJSON redacts one JSON document of a JSON-aware unit, such as
// capsule.json, work/task.json, or work/artifacts.json. Only string tokens
// with findings change; every other byte is kept. Findings in object keys
// are reported with Key set and are not redacted. A document must fit in the
// line bound.
func RedactJSON(doc []byte) ([]byte, []Finding, error) {
	if err := checkDocument(doc); err != nil {
		return nil, nil, err
	}
	return redactRecord(doc, 1, true)
}

// ScanJSON is the scan-only mode of RedactJSON.
func ScanJSON(doc []byte) ([]Finding, error) {
	_, found, err := RedactJSON(doc)
	return found, err
}

func checkDocument(doc []byte) error {
	if len(doc) > maxLine {
		return unscannable(LineTooLong)
	}
	if bytes.IndexByte(doc, 0) >= 0 || !utf8.Valid(doc) {
		return unscannable(NotText)
	}
	return nil
}

// RedactJSONLines redacts a JSON Lines session record by record from r to w.
// A record's findings are at its line. over lists the lines of records that
// exceed the line bound after redaction (limit-after-redaction); if it is not
// empty, the output must be discarded. The run continues past them so that
// every finding is reported.
func RedactJSONLines(w io.Writer, r io.Reader) (found []Finding, over []int64, err error) {
	in := newLineReader(r)
	for {
		line, err := in.next()
		if errors.Is(err, io.EOF) {
			return found, over, nil
		}
		if err != nil {
			return nil, nil, err
		}
		content, ending := splitEnding(line)
		out, recordFound, err := redactRecord(content, in.line, false)
		if err != nil {
			return nil, nil, err
		}
		found = append(found, recordFound...)
		if len(out) > maxLine {
			over = append(over, in.line)
		}
		if _, err := w.Write(out); err != nil {
			return nil, nil, err
		}
		if _, err := w.Write(ending); err != nil {
			return nil, nil, err
		}
	}
}

// ScanJSONLines is the scan-only mode of RedactJSONLines.
func ScanJSONLines(r io.Reader) ([]Finding, error) {
	found, _, err := RedactJSONLines(io.Discard, r)
	return found, err
}

func splitEnding(line []byte) (content, ending []byte) {
	n := len(line)
	if n > 0 && line[n-1] == '\n' {
		n--
		if n > 0 && line[n-1] == '\r' {
			n--
		}
	}
	return line[:n], line[n:]
}

// redactRecord redacts one JSON value that starts at line first. In a
// multiline document, findings are at the line where their string starts;
// in a record, at the record's line.
func redactRecord(doc []byte, first int64, multiline bool) ([]byte, []Finding, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(doc))
	var (
		out      []byte
		found    []Finding
		copied   int     // doc bytes up to here are in out or replaced
		counted  int     // newlines before here are counted in line
		line     = first // line of offset counted
		member   string  // the current object member's key
		topLevel int
	)
	for {
		kind := dec.PeekKind()
		if kind != '"' {
			if _, err := dec.ReadToken(); err != nil {
				if errors.Is(err, io.EOF) && topLevel == 1 {
					break
				}
				return nil, nil, ErrInvalidJSON
			}
		} else {
			depth := dec.StackDepth()
			parent, length := dec.StackIndex(depth)
			isKey := parent == '{' && length%2 == 0
			raw, err := dec.ReadValue()
			if err != nil {
				return nil, nil, ErrInvalidJSON
			}
			end := int(dec.InputOffset())
			start := end - len(raw)
			if multiline {
				line += int64(bytes.Count(doc[counted:start], []byte("\n")))
				counted = start
			}
			decoded, err := jsontext.AppendUnquote(nil, raw)
			if err != nil {
				return nil, nil, ErrInvalidJSON
			}
			s := string(decoded)
			jsonName := !isKey && parent == '{' && isName(member)
			spans, _ := detect(s, jsonName)
			for i := range spans {
				spans[i].line = line
			}
			if isKey {
				member = s
				found = append(found, findings(spans, true)...)
			} else if len(spans) > 0 {
				redacted, all := converge(s, jsonName, newLineMap(line, false), spans)
				found = append(found, findings(all, false)...)
				encoded, err := jsontext.AppendQuote(nil, redacted)
				if err != nil {
					return nil, nil, ErrInvalidJSON
				}
				out = append(append(out, doc[copied:start]...), encoded...)
				copied = end
			}
		}
		if dec.StackDepth() == 0 {
			if topLevel++; topLevel > 1 {
				return nil, nil, ErrInvalidJSON
			}
		}
	}
	if copied == 0 {
		return doc, sortFindings(found), nil
	}
	return append(out, doc[copied:]...), sortFindings(found), nil
}

// sortFindings orders the findings of one unit by line, then rule.
func sortFindings(found []Finding) []Finding {
	slices.SortStableFunc(found, func(a, b Finding) int {
		if a.Line != b.Line {
			if a.Line < b.Line {
				return -1
			}
			return 1
		}
		return slices.Index(ruleNames[:], a.Rule) - slices.Index(ruleNames[:], b.Rule)
	})
	return found
}
