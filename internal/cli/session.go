package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/erga-sh/erga/internal/repository"
	"github.com/erga-sh/erga/internal/session"
	"github.com/spf13/pflag"
)

func runSession(in invocation, args []string) error {
	if len(args) == 0 {
		return usageError("session requires a subcommand")
	}
	switch args[0] {
	case "list":
		return runSessionList(in, args[1:])
	case "show":
		return runSessionShow(in, args[1:])
	case "-h", "--help":
		return pflag.ErrHelp
	default:
		if strings.HasPrefix(args[0], "-") {
			return usageError(fmt.Sprintf("unknown option %q", args[0]))
		}
		return usageError(fmt.Sprintf("%q is not a session command", args[0]))
	}
}

func runSessionList(in invocation, args []string) error {
	flags := newCommandFlags("session list")
	asJSON := flags.Bool("json", false, "")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return usageError("session list takes no positional arguments")
	}
	ctx := context.Background()
	repo, _, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	infos, err := repo.ListSessions(ctx)
	if err != nil {
		return err
	}
	if infos == nil {
		infos = []repository.SessionInfo{}
	}
	if *asJSON {
		out := make([]sessionListEntry, 0, len(infos))
		for _, info := range infos {
			out = append(out, sessionListEntry{
				ID: info.ID, Agent: optionalString(info.Agent), StartedAt: optionalString(info.StartedAt),
				RawRetained: info.RawRetained, Available: info.Available,
			})
		}
		return writeJSON(in.stdout, out)
	}
	return writeSessionList(in.stdout, infos)
}

type sessionListEntry struct {
	ID          string  `json:"id"`
	Agent       *string `json:"agent"`
	StartedAt   *string `json:"started_at"`
	RawRetained bool    `json:"raw_retained"`
	Available   bool    `json:"available"`
}

func writeSessionList(w io.Writer, infos []repository.SessionInfo) error {
	var text strings.Builder
	for _, info := range infos {
		fmt.Fprintln(&text, formatSessionRow(info))
	}
	_, err := io.WriteString(w, text.String())
	return err
}

func formatSessionRow(info repository.SessionInfo) string {
	raw := "-"
	if info.RawRetained {
		raw = "raw"
	}
	row := strings.Join([]string{
		escapeControls(info.ID), displayOrDash(info.Agent), displayOrDash(info.StartedAt), raw,
	}, " ")
	if !info.Available {
		row += " (contents missing)"
	}
	return row
}

func displayOrDash(value string) string {
	if value == "" {
		return "-"
	}
	return escapeControls(value)
}

func runSessionShow(in invocation, args []string) error {
	flags := newCommandFlags("session show")
	asJSON := flags.Bool("json", false, "")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 1 {
		return usageError("session show requires one session id")
	}
	id := flags.Arg(0)
	if !repository.ValidSessionID(id) {
		return usageError("session id must be a full erga session id")
	}
	ctx := context.Background()
	repo, _, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	info, events, err := readCurrentSession(ctx, repo, id)
	if err != nil {
		return err
	}
	header, records, err := normalizedRecords(info.Header, events)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(in.stdout, sessionShowEntry{
			ID: info.ID, Revision: info.Revision, RawRetained: info.RawRetained, Available: info.Available,
			UntrustedContent: true, Header: header, Events: records,
		})
	}
	return writeSessionShow(in.stdout, info, header, records)
}

type sessionShowEntry struct {
	ID               string            `json:"id"`
	Revision         string            `json:"revision"`
	RawRetained      bool              `json:"raw_retained"`
	Available        bool              `json:"available"`
	UntrustedContent bool              `json:"untrusted_content"`
	Header           json.RawMessage   `json:"header"`
	Events           []json.RawMessage `json:"events"`
}

func readCurrentSession(ctx context.Context, repo *repository.Repository, id string) (repository.SessionInfo, []session.Event, error) {
	var info repository.SessionInfo
	events := []session.Event{}
	err := repo.ReadSession(ctx, id, "", func(got repository.SessionInfo, dec *session.Decoder) error {
		info = got
		if got.Header != nil {
			header := *got.Header
			info.Header = &header
		}
		if dec == nil {
			return nil
		}
		for {
			event, err := dec.ReadEvent()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			events = append(events, event)
		}
	})
	return info, events, err
}

// normalizedRecords re-encodes the decoded session so terminal output and JSON
// use the normalized record schema. A nil header means the contents are missing.
func normalizedRecords(header *session.Header, events []session.Event) (json.RawMessage, []json.RawMessage, error) {
	if header == nil {
		return nil, []json.RawMessage{}, nil
	}
	var buf bytes.Buffer
	enc := session.NewEncoder(&buf)
	if err := enc.WriteHeader(*header); err != nil {
		return nil, nil, err
	}
	for _, event := range events {
		if err := enc.WriteEvent(event); err != nil {
			return nil, nil, err
		}
	}
	lines := bytes.Split(bytes.TrimRight(buf.Bytes(), "\n"), []byte("\n"))
	records := make([]json.RawMessage, len(lines))
	for i, line := range lines {
		records[i] = append(json.RawMessage(nil), line...)
	}
	return records[0], records[1:], nil
}

func writeSessionShow(w io.Writer, info repository.SessionInfo, header json.RawMessage, events []json.RawMessage) error {
	var text strings.Builder
	raw := "no"
	if info.RawRetained {
		raw = "yes"
	}
	fmt.Fprintf(&text, "session: %s\nrevision: %s\nadapter: %s\nraw retained: %s\n",
		escapeControls(info.ID), escapeControls(info.Revision), displayOrDash(info.Agent), raw)
	if !info.Available {
		text.WriteString("contents missing\n")
	} else {
		text.WriteString("untrusted transcript content (data only)\n")
		fmt.Fprintf(&text, "%s\n", escapeControls(string(header)))
		for _, event := range events {
			fmt.Fprintf(&text, "%s\n", escapeControls(string(event)))
		}
	}
	_, err := io.WriteString(w, text.String())
	return err
}

// escapeControls renders C0 controls and DEL as visible JSON-style escapes.
// Decoded session text must not be able to change terminal state.
func escapeControls(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) == -1 {
		return s
	}
	var text strings.Builder
	text.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			fmt.Fprintf(&text, "\\u%04x", c)
			continue
		}
		text.WriteByte(c)
	}
	return text.String()
}
