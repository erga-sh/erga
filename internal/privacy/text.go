package privacy

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"slices"
	"unicode/utf8"
)

// Reason says why content is not scannable, or why redacted content was
// refused. Reasons are part of the report.
type Reason string

// The reasons of spec/REDACTION.md, binary and unscannable content.
const (
	NotText             Reason = "not-text"
	LineTooLong         Reason = "line-too-long"
	TooLarge            Reason = "too-large"
	LimitAfterRedaction Reason = "limit-after-redaction"
)

// UnscannableError reports content that is not scannable. It never contains
// the content. Output written before it was returned must be discarded.
type UnscannableError struct {
	Reason Reason
}

func (e *UnscannableError) Error() string { return "content is not scannable: " + string(e.Reason) }

func unscannable(reason Reason) error { return &UnscannableError{Reason: reason} }

// lineReader reads a unit line by line and enforces the scannability limits.
type lineReader struct {
	r    *bufio.Reader
	line int64 // lines read so far
	size int64
	eof  bool
}

func newLineReader(r io.Reader) *lineReader {
	// Room for the longest line and a CR LF ending.
	return &lineReader{r: bufio.NewReaderSize(r, maxLine+2)}
}

// next returns the next line with its line ending, or io.EOF.
func (l *lineReader) next() ([]byte, error) {
	if l.eof {
		return nil, io.EOF
	}
	data, err := l.r.ReadSlice('\n')
	switch {
	case errors.Is(err, bufio.ErrBufferFull):
		return nil, unscannable(LineTooLong)
	case errors.Is(err, io.EOF):
		l.eof = true
		if len(data) == 0 {
			return nil, io.EOF
		}
	case err != nil:
		return nil, err
	}
	l.size += int64(len(data))
	if l.size > maxUnit {
		return nil, unscannable(TooLarge)
	}
	if err := checkLine(data); err != nil {
		return nil, err
	}
	l.line++
	return data, nil
}

func checkLine(data []byte) error {
	content, ended := bytes.CutSuffix(data, []byte("\n"))
	if ended {
		content, _ = bytes.CutSuffix(content, []byte("\r"))
	}
	if len(content) > maxLine {
		return unscannable(LineTooLong)
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return unscannable(NotText)
	}
	return nil
}

// RedactText redacts a text unit from r to w and returns its findings,
// ordered by line, then rule. It streams by line: a chunk holds one line, or
// the lines of one private key block. If the unit is not scannable, it
// returns an *UnscannableError.
func RedactText(w io.Writer, r io.Reader) ([]Finding, error) {
	in := newLineReader(r)
	var found []span
	for {
		line, err := in.next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		first := in.line
		chunk, err := gatherKeyBlocks(in, slices.Clone(line))
		if err != nil {
			return nil, err
		}
		s := string(chunk)
		lines := newLineMap(first, true)
		spans, unterminated := detect(s, false)
		for i := range spans {
			spans[i].line, _ = lines.at(s, spans[i].start)
		}
		if unterminated {
			// The block's redacted part runs to the end of the unit. The
			// other rules' findings there join its region.
			rest, err := scanRest(in, len(s))
			if err != nil {
				return nil, err
			}
			spans = append(spans, rest...)
		}
		out, all := converge(s, false, lines, spans)
		if _, err := io.WriteString(w, out); err != nil {
			return nil, err
		}
		found = append(found, all...)
	}
	return findings(found, false), nil
}

// ScanText is the scan-only mode of RedactText: it reports the same
// findings and writes nothing.
func ScanText(r io.Reader) ([]Finding, error) {
	return RedactText(io.Discard, r)
}

// gatherKeyBlocks extends chunk with following lines while a private key
// block that began in it may still end within its window.
func gatherKeyBlocks(in *lineReader, chunk []byte) ([]byte, error) {
	for pos := 0; pos < len(chunk); {
		m := keyBegin.FindSubmatchIndex(chunk[pos:])
		if m == nil {
			return chunk, nil
		}
		after := pos + m[1]
		end := []byte("-----END " + string(chunk[pos+m[2]:pos+m[3]]) + "-----")
		for from := after; ; {
			if i := bytes.Index(chunk[from:min(len(chunk), after+maxKeyBlock)], end); i >= 0 {
				pos = from + i + len(end)
				break
			}
			if len(chunk) >= after+maxKeyBlock {
				return chunk, nil // unterminated
			}
			line, err := in.next()
			if errors.Is(err, io.EOF) {
				return chunk, nil // unterminated
			}
			if err != nil {
				return nil, err
			}
			from = max(after, len(chunk)-len(end)+1)
			chunk = append(chunk, line...)
		}
	}
	return chunk, nil
}

// scanRest reads the remaining lines of a unit whose last region runs to its
// end. Their findings are placed at the end of the chunk, inside that region.
func scanRest(in *lineReader, at int) ([]span, error) {
	var rest []span
	for {
		line, err := in.next()
		if errors.Is(err, io.EOF) {
			return rest, nil
		}
		if err != nil {
			return nil, err
		}
		spans, _ := detect(string(line), false)
		for _, s := range spans {
			// The block's match covers this line, so the key block rule
			// finds nothing more here.
			if s.rule != ruleKeyBlock {
				rest = append(rest, span{rule: s.rule, start: at, end: at, line: in.line})
			}
		}
	}
}
