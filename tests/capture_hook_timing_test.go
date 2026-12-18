package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const hookTimingTraceEnv = "ERGA_HOOK_TIMING_TRACE"

var hookTimingProjectFolder = regexp.MustCompile(`[^a-zA-Z0-9]`)

func TestHookCaptureTiming(t *testing.T) {
	value := os.Getenv("ERGA_HOOK_TIMING_SAMPLES")
	if value == "" {
		t.Skip("set ERGA_HOOK_TIMING_SAMPLES to opt in")
	}
	count, err := strconv.Atoi(value)
	if err != nil || count < 1 {
		t.Fatal("ERGA_HOOK_TIMING_SAMPLES must be a positive integer")
	}

	logHookTimingEnvironment(t)
	timedBinary := buildHookTimingBinary(t)
	var probe options
	home := installClaudeProbe(t, &probe)
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{16 << 10, 1 << 20, 16 << 20} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			var cold, warm hookTimings
			for range count {
				runHookTimingPair(t, probe.env, home, ergaPath, size, &cold, &warm)
			}
			cold.report(t, "cold")
			warm.report(t, "warm")

			cold, warm = hookTimings{}, hookTimings{}
			for range count {
				runHookTimingPair(t, probe.env, home, timedBinary, size, &cold, &warm)
			}
			cold.reportTrace(t, "cold")
			warm.reportTrace(t, "warm")
		})
	}
}

type hookTimings struct {
	bytes                             int
	caller, callerStart, workerStart  []time.Duration
	worker                            []time.Duration
	timeouts, captured, callerOver200 int
	diagnostics                       map[string]int
}

func (s *hookTimings) report(t *testing.T, mode string) {
	t.Helper()
	n := len(s.caller)
	t.Logf("%s ~%d bytes: caller %s; timeout %d/%d (%.1f%%); captured %d/%d (%.1f%%); wall >200 ms %d/%d; other diagnostics %v",
		mode, s.bytes, hookPercentiles(s.caller), s.timeouts, n, 100*float64(s.timeouts)/float64(n),
		s.captured, n, 100*float64(s.captured)/float64(n), s.callerOver200, n, s.diagnostics)
}

func (s *hookTimings) reportTrace(t *testing.T, mode string) {
	t.Helper()
	t.Logf("%s ~%d bytes: timing build (%d attempts): caller startup %s; worker startup %s; worker execution %s",
		mode, s.bytes, len(s.caller), hookPercentiles(s.callerStart), hookPercentiles(s.workerStart), hookPercentiles(s.worker))
}

func hookPercentiles(values []time.Duration) string {
	if len(values) == 0 {
		return "n=0"
	}
	slices.Sort(values)
	n := len(values)
	rank := func(percent int) time.Duration { return values[(percent*n+99)/100-1] }
	return fmt.Sprintf("n=%d, p50 %.2f, p90 %.2f, p99 %.2f, max %.2f ms", n,
		float64(rank(50))/float64(time.Millisecond), float64(rank(90))/float64(time.Millisecond),
		float64(rank(99))/float64(time.Millisecond), float64(values[n-1])/float64(time.Millisecond))
}

func runHookTimingPair(t *testing.T, env []string, home, binary string, size int, cold, warm *hookTimings) {
	t.Helper()
	f := newCommitFixture(t)
	defer func() {
		if err := os.RemoveAll(f.opts.dir); err != nil {
			t.Fatal(err)
		}
	}()
	f.opts.env = env
	ergaWith(t, f.opts, "agent", "setup", "claude-code", "--yes").wantCode(t, 0)
	root, err := filepath.EvalSymlinks(f.opts.dir)
	if err != nil {
		t.Fatal(err)
	}
	folder := hookTimingProjectFolder.ReplaceAllString(root, "-")
	source := filepath.Join(home, "projects", folder, claudeVendorID+".jsonl")
	defer func() {
		if err := os.Remove(source); err != nil {
			t.Fatal(err)
		}
	}()
	if err := os.MkdirAll(filepath.Dir(source), 0o700); err != nil {
		t.Fatal(err)
	}
	quote := func(s string) string {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	fixture := filepath.Join("fixtures", "claude-code", "normal")
	payload := strings.NewReplacer(`"SOURCE"`, quote(source), `"PROJECT_CHILD"`, quote(root)).Replace(readFixture(t, filepath.Join(fixture, "hook.json")))
	opening, _, _ := strings.Cut(readFixture(t, filepath.Join(fixture, "source", "projects", "PROJECT", claudeVendorID+".jsonl")), "\n")
	opening = strings.ReplaceAll(opening, `"PROJECT"`, quote(root))
	record := func(i int, content string) string {
		line := strings.ReplaceAll(opening, "demo prompt", content)
		return strings.ReplaceAll(line, "20000000-0000-4000-8000-000000000001", fmt.Sprintf("20000000-0000-4000-8000-%012x", i)) + "\n"
	}
	var transcript strings.Builder
	const coldMarker = "erga timing first capture"
	const warmMarker = "erga timing appended record"
	for i := 1; transcript.Len() < size; i++ {
		transcript.WriteString(record(i, strings.Repeat("x", 4096)))
	}
	transcript.WriteString(record(1<<24, coldMarker))
	writeFixture(t, source, transcript.String())
	protectSessionFixture(t, source)
	cold.bytes = transcript.Len()
	measureHook(t, f.opts, binary, payload, coldMarker, cold)

	file, err := os.OpenFile(source, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	appended := record(1<<24+1, warmMarker)
	_, writeErr := file.WriteString(appended)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		t.Fatal(err)
	}
	warm.bytes = cold.bytes + len(appended)
	measureHook(t, f.opts, binary, payload, warmMarker, warm)
}

func measureHook(t *testing.T, opts options, binary, payload, marker string, s *hookTimings) {
	t.Helper()
	trace := filepath.Join(t.TempDir(), "trace")
	ctx, cancel := context.WithTimeout(t.Context(), defaultTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "capture", "--hook", "claude-code")
	cmd.Dir = opts.dir
	cmd.Env = environ(t.TempDir(), append(slices.Clone(opts.env), hookTimingTraceEnv+"="+trace))
	cmd.Stdin = strings.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 5 * time.Second

	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start)
	if err != nil || stdout.Len() != 0 {
		t.Fatalf("hook invocation: err=%v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
	}
	s.caller = append(s.caller, elapsed)
	if binary != ergaPath {
		s.readTrace(t, trace, start)
		waitForTimingLock(t, opts.dir)
		return
	}
	if elapsed > 200*time.Millisecond {
		s.callerOver200++
	}
	switch diagnostic := strings.TrimSpace(stderr.String()); diagnostic {
	case "":
	case "erga: hook capture timed out":
		s.timeouts++
	default:
		if s.diagnostics == nil {
			s.diagnostics = make(map[string]int)
		}
		s.diagnostics[diagnostic]++
	}
	if hookRevisionContains(t, opts.dir, marker) {
		s.captured++
	}
	waitForTimingLock(t, opts.dir)
}

// The production caller may return before its detached worker has unwound.
// Drain the lock outside the measurement before changing or removing the fixture.
func waitForTimingLock(t *testing.T, root string) {
	t.Helper()
	deadline := time.Now().Add(defaultTimeout)
	for {
		_, err := os.Stat(filepath.Join(root, ".erga", "lock"))
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("hook worker did not release its lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Look up the current published revision and read only its tail. A previous
// revision cannot count for this attempt, even if a detached worker ran late.
func hookRevisionContains(t *testing.T, root, marker string) bool {
	t.Helper()
	dir := filepath.Join(root, ".erga", "sessions")
	data, err := os.ReadFile(filepath.Join(dir, "catalog.json"))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	var catalog struct {
		Sessions map[string]struct{ Current string }
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	for id, entry := range catalog.Sessions {
		file, err := os.Open(filepath.Join(dir, id, "normalized", entry.Current+".jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		info, err := file.Stat()
		if err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
		tail, readErr := io.ReadAll(io.NewSectionReader(file, max(0, info.Size()-4096), 4096))
		if err := errors.Join(readErr, file.Close()); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(tail, []byte(marker)) {
			return true
		}
	}
	return false
}
