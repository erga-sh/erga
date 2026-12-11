// Package cli implements erga's command-line interface: command dispatch,
// help, output formatting, and exit codes. See spec/CLI.md.
package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/pflag"
)

const overviewUsage = "erga [-C <path>] [-h | --help] [--version] <command> [<args>]"

type command struct {
	name    string
	summary string
	usage   string
	run     func(in invocation, args []string) error
}

// commands lists the implemented commands, in the order help shows them.
// It is initialized in init to avoid an initialization cycle with runHelp.
var commands []command

func init() {
	commands = []command{
		{
			name:    "add",
			summary: "stage work tree changes",
			usage:   "erga add (-A | --all | <pathspec>...)",
			run:     runAdd,
		},
		{
			name:    "capture",
			summary: "import an agent session",
			usage:   "erga capture --agent <name> (--latest | --session <vendor id>) [--keep-raw] [--json]\n       erga capture --hook <name>",
			run:     runCapture,
		},
		{
			name:    "commit",
			summary: "record the index as a new commit (session links via --session arrive in M2)",
			usage:   "erga commit [-m <message>] [-a | --all] [--allow-empty] [--kind <manual|checkpoint>] [--agent <name>] [--session <id>]…",
			run:     runCommit,
		},
		{
			name:    "log",
			summary: "list commits",
			usage:   "erga log [-n <count>] [--oneline] [--json] [<revision>]",
			run:     runLog,
		},
		{
			name:    "show",
			summary: "show a commit and its changes",
			usage:   "erga show [--json] [<revision>]",
			run:     runShow,
		},
		{
			name:    "session",
			summary: "list, show, and remove captured sessions",
			usage:   "erga session list [--json] | erga session show <id> [--json] | erga session rm <id> [--json]",
			run:     runSession,
		},
		{
			name:    "diff",
			summary: "compare work tree, index, and commits",
			usage:   "erga diff [--stat] [--name-only] [--exit-code] [--staged | <rev> [<rev>]]",
			run:     runDiff,
		},
		{
			name:    "help",
			summary: "show help for erga or for a command",
			usage:   "erga help [<command>]",
			run:     runHelp,
		},
		{
			name:    "status",
			summary: "show task, work tree changes, and code state",
			usage:   "erga status [-s | --short | --json]",
			run:     runStatus,
		},
		{
			name:    "version",
			summary: "print the erga version",
			usage:   "erga version [--json]",
			run:     runVersion,
		},
		{
			name:    "init",
			summary: "create a repository and its first task",
			usage:   "erga init [<path>] [--title <text>] [--no-exclude]",
			run:     runInit,
		},
		{
			name:    "agent",
			summary: "list agents or set up their integration",
			usage:   agentUsage,
			run:     runAgent,
		},
		{
			name:    "config",
			summary: "read, write, or list repository settings",
			usage:   "erga config {<key> [--json] | <key> <value> | --list [--json]}",
			run:     runConfig,
		},
	}
}

// Run executes erga with args, which exclude the program name, and returns
// the process exit code.
func Run(args []string, stdin *os.File, stdout, stderr io.Writer) int {
	started := time.Now()
	if len(args) > 0 && args[0] == hookWorkerCommand {
		return int(runCaptureHookWorker(args[1:], stdin, builtinAdapters))
	}
	if _, found := findCaptureHook(args); found {
		ignoreHookBrokenPipe()
		adapters, err := builtinAdapters()
		if err != nil {
			return ExitOK
		}
		runCaptureHook(started, args, stdin, stdout, stderr, adapters, launchCaptureHookWorker)
		return ExitOK
	}
	in, args, err := parseInvocation(args, os.Getwd)
	if err != nil {
		return reportError(stderr, overviewUsage, err)
	}
	in.stdin, in.stdout, in.stderr = stdin, stdout, stderr
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		return reportError(stderr, overviewUsage, writeOverview(stdout))
	}

	name, rest := args[0], args[1:]
	if name == "--version" {
		name = "version"
	}
	cmd, ok := lookup(name)
	if !ok {
		if strings.HasPrefix(name, "-") {
			err = usageError(fmt.Sprintf("unknown option %q", name))
		} else {
			err = usageError(fmt.Sprintf("%q is not an erga command", name))
		}
		return reportError(stderr, overviewUsage, err)
	}

	err = cmd.run(in, rest)
	if errors.Is(err, errDifferences) {
		return ExitFailure
	}
	if errors.Is(err, pflag.ErrHelp) {
		err = writeCommandHelp(stdout, cmd)
	}
	return reportError(stderr, cmd.usage, err)
}

func lookup(name string) (command, bool) {
	for _, c := range commands {
		if c.name == name {
			return c, true
		}
	}
	return command{}, false
}

func runHelp(in invocation, args []string) error {
	flags := newCommandFlags("help")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	switch flags.NArg() {
	case 0:
		return writeOverview(in.stdout)
	case 1:
		name := flags.Arg(0)
		cmd, ok := lookup(name)
		if !ok {
			return usageError(fmt.Sprintf("no help for %q: not an erga command", name))
		}
		return writeCommandHelp(in.stdout, cmd)
	default:
		return usageError("help accepts at most one command")
	}
}

func writeOverview(w io.Writer) error {
	var text strings.Builder
	fmt.Fprintf(&text, "usage: %s\n\n", overviewUsage)
	fmt.Fprintln(&text, "erga versions work done with AI agents.")
	fmt.Fprintln(&text)
	fmt.Fprintln(&text, "commands:")
	for _, c := range commands {
		fmt.Fprintf(&text, "  %-10s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(&text)
	fmt.Fprintln(&text, "see 'erga help <command>' for help on a command.")
	_, err := io.WriteString(w, text.String())
	return err
}

func writeCommandHelp(w io.Writer, c command) error {
	_, err := fmt.Fprintf(w, "usage: %s\n\n%s\n", c.usage, c.summary)
	return err
}
