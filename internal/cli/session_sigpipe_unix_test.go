//go:build unix

package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/erga-sh/erga/internal/session"
)

func TestSessionShowRestoresSIGPIPE(t *testing.T) {
	const childSession = "ERGA_TEST_SIGPIPE_SESSION"
	const returned = "session show returned\n"
	if id := os.Getenv(childSession); id != "" {
		if code := Run([]string{"session", "show", id}, nil, os.Stdout, os.Stderr); code != ExitOK {
			os.Exit(code)
		}
		_, _ = fmt.Fprint(os.Stderr, returned)
		_, _ = fmt.Fprintln(os.Stdout, "write after session show")
		os.Exit(99)
	}

	repo := openSessionRepo(t)
	saved := captureCLISession(t, repo, "pipe", false, session.Header{}, nil)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestSessionShowRestoresSIGPIPE$")
	cmd.Env = append(os.Environ(), childSession+"="+saved.ID)
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = writer, &stderr
	err = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGPIPE || stderr.String() != returned {
		t.Fatalf("child = %v, stderr = %q; want SIGPIPE only after session show returns", err, stderr.String())
	}
}
