package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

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
	case "rm":
		return runSessionRemove(in, args[1:])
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
	// Hold the repository lock only to resolve and open the revision, then
	// write without it so a slow or closed reader cannot leave it held.
	info, f, err := repo.OpenSession(ctx, id, "")
	if err != nil {
		return err
	}
	if f != nil {
		defer func() { _ = f.Close() }()
		// Validate every record first so a malformed transcript writes nothing
		// and --json is always one complete document.
		if err := readSessionEvents(f, func(session.Event) error { return nil }); err != nil {
			return err
		}
	}
	// Deliver SIGPIPE to a channel while writing so a closed stdout returns
	// EPIPE. Stop removes the subscription and restores the prior behavior.
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	defer signal.Stop(pipe)
	err = writeSessionShow(in.stdout, info, f, *asJSON)
	if errors.Is(err, syscall.EPIPE) {
		return nil
	}
	return err
}

// readSessionEvents decodes f from its start and calls emit for each event.
func readSessionEvents(f io.ReadSeeker, emit func(session.Event) error) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	dec := session.NewDecoder(f)
	if _, err := dec.ReadHeader(); err != nil {
		return err
	}
	for {
		event, err := dec.ReadEvent()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := emit(event); err != nil {
			return err
		}
	}
}

func writeSessionShow(w io.Writer, info repository.SessionInfo, f *os.File, asJSON bool) error {
	if asJSON {
		// The catalog validates the id and digest as ASCII alphanumerics.
		if _, err := fmt.Fprintf(w, `{"id":%q,"revision":%q,"raw_retained":%t,"available":%t,"untrusted_content":true,"header":`,
			info.ID, info.Revision, info.RawRetained, info.Available); err != nil {
			return err
		}
		if f == nil {
			_, err := io.WriteString(w, "null,\"events\":[]}\n")
			return err
		}
	} else {
		raw := "no"
		if info.RawRetained {
			raw = "yes"
		}
		if _, err := fmt.Fprintf(w, "session: %s\nrevision: %s\nadapter: %s\nraw retained: %s\n",
			escapeControls(info.ID), escapeControls(info.Revision), displayOrDash(info.Agent), raw); err != nil {
			return err
		}
		if f == nil {
			_, err := io.WriteString(w, "contents missing\n")
			return err
		}
		if _, err := io.WriteString(w, "untrusted transcript content (data only)\n"); err != nil {
			return err
		}
	}

	// Reuse a single record buffer for normalized encoding. The decoder and
	// encoder keep their sequence state across records.
	var record bytes.Buffer
	enc := session.NewEncoder(&record)
	writeRecord := func() error {
		defer record.Reset()
		if asJSON {
			_, err := w.Write(bytes.TrimSuffix(record.Bytes(), []byte("\n")))
			return err
		}
		line := strings.TrimSuffix(record.String(), "\n")
		_, err := fmt.Fprintln(w, escapeControls(line))
		return err
	}
	if err := enc.WriteHeader(*info.Header); err != nil {
		return err
	}
	if err := writeRecord(); err != nil {
		return err
	}
	if asJSON {
		if _, err := io.WriteString(w, ",\"events\":["); err != nil {
			return err
		}
	}
	separator := ""
	err := readSessionEvents(f, func(event session.Event) error {
		if err := enc.WriteEvent(event); err != nil {
			return err
		}
		if asJSON && separator != "" {
			if _, err := io.WriteString(w, separator); err != nil {
				return err
			}
		}
		separator = ",\n"
		return writeRecord()
	})
	if err != nil {
		return err
	}
	if asJSON {
		_, err := io.WriteString(w, "]}\n")
		return err
	}
	return nil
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
