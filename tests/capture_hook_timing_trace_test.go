package tests

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Use a Go build overlay so timing probes never enter a production binary.
// The probes capture timestamps in memory and write after cli.Run returns.
func buildHookTimingBinary(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mainFile := filepath.Join(root, "cmd", "erga", "main.go")
	workerFile := filepath.Join(root, "internal", "cli", "capture_hook_worker.go")
	mainOverlay := filepath.Join(dir, "main.go")
	workerOverlay := filepath.Join(dir, "worker.go")
	writeFixture(t, mainOverlay, `package main
import (
	"fmt"
	"os"
	"time"

	"github.com/erga-sh/erga/internal/cli"
)
func main() {
	entry := time.Now().UnixNano()
	code := cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	end := time.Now().UnixNano()
	path := os.Getenv("ERGA_HOOK_TIMING_TRACE")
	if path != "" {
		if len(os.Args) > 1 && os.Args[1] == "__capture-hook-worker" {
			path += ".worker"
		}
		line := fmt.Sprintf("%d %d %s\n", entry, end, os.Getenv("ERGA_HOOK_TIMING_SPAWN"))
		if err := os.WriteFile(path+".tmp", []byte(line), 0600); err != nil {
			os.Exit(125)
		}
		if err := os.Rename(path+".tmp", path); err != nil {
			os.Exit(125)
		}
	}
	os.Exit(code)
}
`)
	worker := readFixture(t, workerFile)
	const anchor = "\terr = cmd.Run()"
	if strings.Count(worker, anchor) != 1 {
		t.Fatal("hook worker launch changed; update the timing overlay")
	}
	writeFixture(t, workerOverlay, strings.Replace(worker, anchor,
		"\tcmd.Env = append(os.Environ(), \"ERGA_HOOK_TIMING_SPAWN=\"+strconv.FormatInt(time.Now().UnixNano(), 10))\n"+anchor, 1))
	overlay, err := json.Marshal(struct{ Replace map[string]string }{map[string]string{
		mainFile: mainOverlay, workerFile: workerOverlay,
	}})
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "overlay.json")
	writeFixture(t, config, string(overlay))
	binary := filepath.Join(dir, filepath.Base(ergaPath))
	cmd := exec.CommandContext(t.Context(), "go", "build", "-overlay="+config, "-o", binary, "./cmd/erga")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build timing binary: %v\n%s", err, out)
	}
	return binary
}

func (s *hookTimings) readTrace(t *testing.T, path string, start time.Time) {
	t.Helper()
	var entry, end, spawn int64
	data := readFixture(t, path)
	if _, err := fmt.Sscan(data, &entry, &end); err != nil || entry < start.UnixNano() || end < entry {
		t.Fatalf("invalid caller timestamps %q: %v", data, err)
	}
	s.callerStart = append(s.callerStart, time.Duration(entry-start.UnixNano()))

	worker, err := os.ReadFile(path + ".worker")
	if errors.Is(err, os.ErrNotExist) {
		// The caller can return before the worker enters main or unwinds.
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Sscan(string(worker), &entry, &end, &spawn); err != nil || spawn < start.UnixNano() || entry < spawn || end < entry {
		t.Fatalf("invalid worker timestamps %q: %v", worker, err)
	}
	s.workerStart = append(s.workerStart, time.Duration(entry-spawn))
	s.worker = append(s.worker, time.Duration(end-entry))
}

func logHookTimingEnvironment(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Logf("environment: GOOS=%s GOARCH=%s logical CPUs=%d Go=%s runner=%q image=%q version=%q",
		runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.Version(),
		os.Getenv("RUNNER_NAME"), os.Getenv("ImageOS"), os.Getenv("ImageVersion"))
	logCommand := func(name string, args ...string) string {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), name, args...).CombinedOutput()
		if err != nil {
			t.Logf("%s %v: unavailable (%v): %s", name, args, err, strings.TrimSpace(string(out)))
			return ""
		}
		t.Logf("%s %v: %s", name, args, strings.TrimSpace(string(out)))
		return string(out)
	}
	logCommand("git", "--version")
	logCommand("git", "rev-parse", "HEAD")
	logCommand("git", "status", "--short", "--", ":/")
	switch runtime.GOOS {
	case "darwin":
		logCommand("sw_vers")
		logCommand("sysctl", "-n", "hw.model", "machdep.cpu.brand_string")
		if _, row, ok := strings.Cut(strings.TrimSpace(logCommand("df", "-P", dir)), "\n"); ok {
			if fields := strings.Fields(row); len(fields) > 0 {
				logCommand("diskutil", "info", fields[0])
			}
		}
	case "linux":
		logCommand("uname", "-sr")
		logCommand("cat", "/etc/os-release")
		logCommand("lscpu")
		logCommand("findmnt", "-T", dir, "-no", "SOURCE,FSTYPE")
		logCommand("lsblk", "-o", "NAME,TYPE,MODEL,ROTA,SIZE")
	case "windows":
		drive := strings.TrimSuffix(filepath.VolumeName(dir), ":")
		logCommand("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
			"Get-CimInstance Win32_OperatingSystem | Format-List Caption,Version; "+
				"Get-CimInstance Win32_ComputerSystem | Format-List Manufacturer,Model; "+
				"Get-CimInstance Win32_Processor | Format-List Name,NumberOfLogicalProcessors; "+
				"Get-Volume -DriveLetter '"+drive+"' | Format-List DriveLetter,FileSystem,Size; "+
				"Get-Partition -DriveLetter '"+drive+"' | Get-Disk | Format-List FriendlyName,BusType,Size; "+
				"Get-PhysicalDisk | Format-Table FriendlyName,MediaType")
	}
}
