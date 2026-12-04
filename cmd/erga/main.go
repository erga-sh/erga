// Command erga is a version control system for agentic work.
package main

import (
	"os"

	"github.com/erga-sh/erga/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
