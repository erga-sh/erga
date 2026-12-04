package cli

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// Version is the erga release version. Release builds set it with
// -ldflags "-X github.com/erga-sh/erga/internal/cli.Version=<version>".
var Version = "dev"

type versionInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Go      string `json:"go"`
}

func currentVersion() versionInfo {
	info := versionInfo{Version: Version, Go: runtime.Version()}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" {
				info.Commit = s.Value
			}
		}
	}
	return info
}

func runVersion(in invocation, args []string) error {
	flags := newCommandFlags("version")
	asJSON := flags.Bool("json", false, "print version information as JSON")
	if err := parseCommandFlags(flags, args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return usageError("version takes no positional arguments")
	}

	info := currentVersion()
	if *asJSON {
		return writeJSON(in.stdout, info)
	}
	_, err := fmt.Fprintf(in.stdout, "erga %s\n", info.Version)
	return err
}
