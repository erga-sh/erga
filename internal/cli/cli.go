// Package cli implements erga's command-line interface: command dispatch,
// help, output formatting, and exit codes. See spec/CLI.md.
package cli

import (
	"fmt"
	"io"
	"strings"
)

// Exit codes, as defined in spec/CLI.md.
const (
	ExitOK      = 0
	ExitFailure = 1
	ExitUsage   = 2
)

type command struct {
	name    string
	summary string
	usage   string
	run     func(args []string, stdout, stderr io.Writer) int
}

// commands lists the implemented commands, in the order help shows them.
// It is initialized in init to avoid an initialization cycle with runHelp.
var commands []command

func init() {
	commands = []command{
		{
			name:    "help",
			summary: "show help for erga or for a command",
			usage:   "erga help [<command>]",
			run:     runHelp,
		},
		{
			name:    "version",
			summary: "print the erga version",
			usage:   "erga version [--json]",
			run:     runVersion,
		},
	}
}

// Run executes erga with args, which exclude the program name, and returns
// the process exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		writeOverview(stdout)
		return ExitOK
	}

	name, rest := args[0], args[1:]
	switch name {
	case "-h", "--help":
		writeOverview(stdout)
		return ExitOK
	case "--version":
		return runVersion(nil, stdout, stderr)
	}

	cmd, ok := lookup(name)
	if !ok {
		if strings.HasPrefix(name, "-") {
			fmt.Fprintf(stderr, "erga: unknown option %q\nsee 'erga help'.\n", name)
		} else {
			fmt.Fprintf(stderr, "erga: %q is not an erga command\nsee 'erga help'.\n", name)
		}
		return ExitUsage
	}
	if len(rest) > 0 && (rest[0] == "-h" || rest[0] == "--help") {
		writeCommandHelp(stdout, cmd)
		return ExitOK
	}
	return cmd.run(rest, stdout, stderr)
}

func lookup(name string) (command, bool) {
	for _, c := range commands {
		if c.name == name {
			return c, true
		}
	}
	return command{}, false
}

func runHelp(args []string, stdout, stderr io.Writer) int {
	switch len(args) {
	case 0:
		writeOverview(stdout)
		return ExitOK
	case 1:
		cmd, ok := lookup(args[0])
		if !ok {
			fmt.Fprintf(stderr, "erga: no help for %q: not an erga command\n", args[0])
			return ExitUsage
		}
		writeCommandHelp(stdout, cmd)
		return ExitOK
	default:
		fmt.Fprintln(stderr, "usage: erga help [<command>]")
		return ExitUsage
	}
}

func writeOverview(w io.Writer) {
	fmt.Fprintln(w, "usage: erga [-h | --help] [--version] <command> [<args>]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "erga versions work done with AI agents.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "commands:")
	for _, c := range commands {
		fmt.Fprintf(w, "  %-10s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "see 'erga help <command>' for help on a command.")
}

func writeCommandHelp(w io.Writer, c command) {
	fmt.Fprintf(w, "usage: %s\n\n%s\n", c.usage, c.summary)
}
