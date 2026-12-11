package agent

import (
	"bytes"
	_ "embed"
	"fmt"
	"regexp"
	"strings"
)

const (
	protocolVersion = "1"
	markerPrefix    = "<!-- erga:protocol"
	endMarker       = "<!-- erga:protocol end -->"
	separator       = "<!-- erga:separator -->"
)

var (
	//go:embed protocol-v1.md
	protocolV1  string
	beginMarker = regexp.MustCompile(`^<!-- erga:protocol begin version=([1-9][0-9]*) -->$`)
)

// EditProtocol computes an instruction file's new bytes without modifying input.
// A nil result on removal means the file should be absent.
func EditProtocol(data []byte, remove bool) ([]byte, error) {
	existing, err := findProtocol(data)
	if err != nil {
		return nil, err
	}
	if remove {
		if existing.version == "" {
			return data, nil
		}
		start := existing.start
		if start > 0 && data[start-1] == '\n' {
			previous := data[:start-1]
			lineStart := bytes.LastIndexByte(previous, '\n') + 1
			if bytes.Equal(bytes.TrimSuffix(previous[lineStart:], []byte("\r")), []byte(separator)) {
				start = lineStart
			}
		}
		return spliceProtocol(data, start, existing.end, ""), nil
	}

	if len(existing.version) > len(protocolVersion) || (len(existing.version) == len(protocolVersion) && existing.version > protocolVersion) {
		return nil, fmt.Errorf("line %d: protocol version %s is newer than supported version %s", existing.line, existing.version, protocolVersion)
	}
	ending := "\n"
	firstLF := bytes.IndexByte(data, '\n')
	if firstLF > 0 && data[firstLF-1] == '\r' {
		ending = "\r\n"
	}
	// A final CR can become the first CRLF when append supplies an LF.
	join := ending
	if firstLF < 0 && bytes.HasSuffix(data, []byte("\r")) {
		ending = "\r\n"
	}
	section := strings.ReplaceAll(strings.ReplaceAll(protocolV1, "\r\n", "\n"), "\n", ending)
	var result []byte
	switch {
	case existing.version != "":
		if bytes.Equal(data[existing.start:existing.end], []byte(section)) {
			return data, nil
		}
		result = spliceProtocol(data, existing.start, existing.end, section)
	case len(data) == 0:
		result = []byte(section)
	default:
		prefix := ""
		if data[len(data)-1] != '\n' {
			prefix = join
		}
		result = spliceProtocol(data, len(data), len(data), prefix+separator+ending+section)
	}
	if _, err := findProtocol(result); err != nil {
		return nil, err
	}
	return result, nil
}

func spliceProtocol(data []byte, start, end int, section string) []byte {
	if start+len(section)+len(data)-end == 0 {
		return nil
	}
	result := make([]byte, 0, start+len(section)+len(data)-end)
	result = append(result, data[:start]...)
	result = append(result, section...)
	return append(result, data[end:]...)
}

type protocolSection struct {
	start, end, line int
	version          string
}

func findProtocol(data []byte) (protocolSection, error) {
	var section protocolSection
	var fence codeFence
	var markers []int
	var problems []string
	var offset, lineNumber int
	for raw := range bytes.SplitAfterSeq(data, []byte("\n")) {
		lineNumber++
		line := strings.TrimSuffix(string(raw), "\n")
		if len(raw) > 0 && raw[len(raw)-1] == '\n' {
			line = strings.TrimSuffix(line, "\r")
		}
		// The byte-order mark belongs to the file, outside any section.
		start := offset
		if offset == 0 && strings.HasPrefix(line, "\ufeff") {
			line = strings.TrimPrefix(line, "\ufeff")
			start += len("\ufeff")
		}
		offset += len(raw)

		candidate := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(candidate, markerPrefix) {
			markers = append(markers, lineNumber)
			if fence.line != 0 {
				problems = append(problems, fmt.Sprintf("marker at line %d is inside the fence opened at line %d", lineNumber, fence.line))
			} else if match := beginMarker.FindStringSubmatch(line); match != nil {
				if len(markers) == 1 {
					section = protocolSection{start: start, line: lineNumber, version: match[1]}
				}
			} else if line == endMarker {
				if len(markers) == 2 && section.version != "" {
					section.end = offset
				}
			} else {
				problems = append(problems, fmt.Sprintf("malformed protocol marker at line %d", lineNumber))
			}
		}
		fence.scan(line, lineNumber)
	}
	if len(problems) > 0 {
		return protocolSection{}, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	if len(markers) > 0 && (len(markers) != 2 || section.end == 0) {
		return protocolSection{}, fmt.Errorf("unbalanced, duplicate, or out-of-order protocol markers at lines %v", markers)
	}
	return section, nil
}

type codeFence struct {
	line, width, listIndent int
	quoteIndents            []int
	kind                    byte
}

// Recognize CommonMark fence delimiters. Container prefixes are stripped
// locally, but a disappearing container never implicitly closes a fence.
func (f *codeFence) scan(line string, lineNumber int) {
	trimmed, quoteIndents, indentation := fencePrefix(line, f.line == 0)
	if f.line != 0 {
		if len(quoteIndents) != len(f.quoteIndents) || indentation < f.listIndent || indentation > f.listIndent+3 {
			return
		}
		for i, spaces := range quoteIndents {
			listIndent := f.quoteIndents[i]
			if spaces < listIndent || spaces > listIndent+3 {
				return
			}
		}
	}
	if trimmed == "" || (trimmed[0] != '`' && trimmed[0] != '~') {
		return
	}
	kind := trimmed[0]
	width := len(trimmed) - len(strings.TrimLeft(trimmed, string(kind)))
	if width < 3 {
		return
	}
	tail := trimmed[width:]
	if f.line != 0 {
		if kind == f.kind && width >= f.width && strings.Trim(tail, " \t") == "" {
			*f = codeFence{}
		}
	} else if kind != '`' || !strings.ContainsRune(tail, '`') {
		*f = codeFence{line: lineNumber, width: width, kind: kind, quoteIndents: quoteIndents, listIndent: indentation}
	}
}

func fencePrefix(line string, opening bool) (text string, quotes []int, indent int) {
	for {
		trimmed := strings.TrimLeft(line, " ")
		spaces := len(line) - len(trimmed)
		if trimmed == "" {
			return "", quotes, indent
		}
		if trimmed[0] == '>' && (spaces <= 3 || !opening) {
			line = trimmed[1:]
			if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
				line = line[1:]
			}
			if !opening {
				indent = spaces
			}
			quotes = append(quotes, indent)
			indent = 0
			continue
		}
		if !opening {
			return trimmed, quotes, indent + spaces
		}
		if spaces > 3 {
			return "", quotes, indent
		}
		width := listMarkerWidth(trimmed)
		if width == 0 {
			return trimmed, quotes, indent
		}
		rest := strings.TrimLeft(trimmed[width:], " \t")
		padding := len(trimmed) - width - len(rest)
		if padding > 4 {
			return "", quotes, indent
		}
		indent += spaces + width + padding
		line = rest
	}
}

func listMarkerWidth(line string) int {
	width := 1
	if line[0] != '-' && line[0] != '+' && line[0] != '*' {
		digits := 0
		for digits < len(line) && digits < 9 && line[digits] >= '0' && line[digits] <= '9' {
			digits++
		}
		if digits == 0 || digits == len(line) || (line[digits] != '.' && line[digits] != ')') {
			return 0
		}
		width = digits + 1
	}
	if width < len(line) && (line[width] == ' ' || line[width] == '\t') {
		return width
	}
	return 0
}
