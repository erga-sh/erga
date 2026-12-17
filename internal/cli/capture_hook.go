package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/repository"
	"github.com/erga-sh/erga/internal/storage"
)

const (
	hookCallerBudget   = 200 * time.Millisecond
	hookWorkerBudget   = 150 * time.Millisecond
	hookResponseBudget = 15 * time.Millisecond
	hookPayloadLimit   = 64 << 10
	hookCaptureLimit   = 64 << 20
)

// findCaptureHook recognizes hook mode before general invocation parsing can
// produce a blocking usage status. A manual flag value can itself be "--hook".
func findCaptureHook(args []string) (command []string, found bool) {
	for len(args) >= 2 && args[0] == "-C" {
		args = args[2:]
	}
	if len(args) == 0 || args[0] != "capture" {
		return nil, false
	}
	for i := 1; i < len(args); i++ {
		switch {
		case args[i] == "--":
			return nil, false
		case args[i] == "--hook" || strings.HasPrefix(args[i], "--hook="):
			return args, true
		case args[i] == "--agent" || args[i] == "--session":
			i++
		}
	}
	return nil, false
}

func captureHookArgs(args []string) (name string, valid bool) {
	flags := newCommandFlags("capture")
	hook := flags.String("hook", "", "")
	err := flags.Parse(args[1:])
	if err != nil && *hook == "" {
		// Still return the adapter response if a bad option preceded --hook.
		for i, arg := range args[1:] {
			if arg == "--" {
				break
			}
			if value, ok := strings.CutPrefix(arg, "--hook="); ok {
				*hook = value
			} else if arg == "--hook" && i+2 < len(args) {
				*hook = args[i+2]
			}
		}
	}
	return *hook, err == nil && *hook != "" && flags.NArg() == 0
}

type hookUpdate struct {
	response     string
	result       hookResult
	inside, done bool
}

type captureHookWorker func(context.Context, string, string, []byte) hookResult

func runCaptureHook(started time.Time, args []string, stdin io.Reader, stdout, stderr io.Writer, adapters agent.Registry, work captureHookWorker) {
	workerCtx, cancel := context.WithDeadline(context.Background(), started.Add(hookWorkerBudget))
	defer cancel()

	// Repository discovery and stdin reads can block in the operating system.
	// Keep them off the caller's deadline path. The detached worker likewise
	// never inherits the caller's output streams.
	updates := make(chan hookUpdate, 2)
	go func() {
		updates <- doCaptureHook(workerCtx, args, stdin, adapters, updates, work)
	}()

	// Leave time for the fixed response and diagnostic. A caller that
	// stops draining its pipes must not extend the overall deadline.
	deadline := started.Add(hookCallerBudget)
	timer := time.NewTimer(time.Until(deadline.Add(-hookResponseBudget)))
	defer timer.Stop()
	var state hookUpdate
	result := hookTimeout
wait:
	for {
		select {
		case update := <-updates:
			if update.done {
				result = update.result
				break wait
			}
			state = update
		case <-timer.C:
			// A buffered repository result may have arrived with the timer.
			select {
			case update := <-updates:
				if update.done {
					result = update.result
				} else {
					state = update
				}
			default:
			}
			if !state.inside {
				return
			}
			break wait
		}
	}
	writeCaptureHook(deadline, stdout, stderr, state.response, result)
}

func writeCaptureHook(deadline time.Time, stdout, stderr io.Writer, response string, result hookResult) {
	if response == "" && result == hookOK {
		return
	}
	done := make(chan struct{})
	go func() {
		printCaptureHook(stdout, stderr, response, result)
		close(done)
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

func doCaptureHook(ctx context.Context, args []string, stdin io.Reader, adapters agent.Registry, updates chan<- hookUpdate, work captureHookWorker) (update hookUpdate) {
	update.done = true
	cwd, err := os.Getwd()
	if err != nil {
		update.result = hookRepository
		return update
	}
	physical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		update.result = hookRepository
		return update
	}
	dir, err := repository.DiscoverDir(ctx, physical)
	if errors.Is(err, storage.ErrRepositoryNotFound) || ctx.Err() != nil {
		return update
	}
	if err != nil {
		update.result = hookRepository
		return update
	}
	command, _ := findCaptureHook(args)
	name, valid := captureHookArgs(command)
	adapter, known := adapters.Lookup(name)
	state := hookUpdate{inside: true}
	if responder, ok := adapter.(agent.HookResponder); ok {
		state.response = responder.HookResponse()
	}
	updates <- state

	repo, err := repository.Open(ctx, dir)
	if errors.Is(err, storage.ErrRepositoryNotFound) {
		// DiscoverDir accepts any .erga entry. An empty directory has no
		// store, so there is no repository and the provisional reply must
		// be dropped. A file named .erga is a failed open: on Windows that
		// also returns ErrRepositoryNotFound, and it keeps the reply.
		if info, statErr := os.Stat(dir); statErr == nil && info.IsDir() {
			updates <- hookUpdate{}
			return update
		}
	}
	if err != nil {
		update.result = captureHookResult(ctx, err, hookRepository)
		return update
	}
	in, _, err := parseInvocation(args, func() (string, error) { return physical, nil })
	switch {
	case ctx.Err() != nil:
		update.result = hookTimeout
	case !valid || err != nil:
		update.result = hookArguments
	case !known:
		update.result = hookUnknownAdapter
	default:
		if in.dir != "" || in.ergaDirSet {
			if in.dir == "" {
				in.dir = physical
			}
			selected, _, err := discoverRepository(ctx, in)
			if err != nil || !sameCapturePath(repo.Dir(), selected.Dir()) {
				update.result = hookRedirect
				return update
			}
		}
		payload, result := readHookInput(ctx, stdin)
		if result == hookOK {
			result = work(ctx, name, repo.Dir(), payload)
		}
		update.result = result
	}
	return update
}

func readHookInput(ctx context.Context, stdin io.Reader) ([]byte, hookResult) {
	type input struct {
		payload []byte
		result  hookResult
	}
	read := make(chan input, 1)
	go func() {
		payload, result := readCaptureHookPayload(stdin)
		read <- input{payload, result}
	}()
	select {
	case in := <-read:
		if ctx.Err() == nil {
			return in.payload, in.result
		}
	case <-ctx.Done():
	}
	return nil, hookTimeout
}

func readCaptureHookPayload(stdin io.Reader) ([]byte, hookResult) {
	if stdin == nil {
		return nil, hookMalformed
	}
	payload, err := io.ReadAll(io.LimitReader(stdin, hookPayloadLimit+1))
	if err != nil {
		return nil, hookInput
	}
	if len(payload) > hookPayloadLimit {
		return nil, hookPayloadTooLarge
	}
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) == 0 || trimmed[0] != '{' || !utf8.Valid(payload) || !json.Valid(payload) {
		return nil, hookMalformed
	}
	return payload, hookOK
}

type hookResult int

const (
	hookOK hookResult = iota
	hookArguments
	hookUnknownAdapter
	hookRepository
	hookRedirect
	hookInput
	hookMalformed
	hookPayloadTooLarge
	hookTimeout
	hookUnsupported
	hookResolve
	hookProject
	hookSource
	hookSourceTooLarge
	hookOutputTooLarge
	hookLocked
	hookCaptureFailed
	hookWorkerFailed
	hookProjectUnauthorized
)

var hookDiagnostics = [...]string{
	hookArguments:           "invalid hook arguments",
	hookUnknownAdapter:      "unknown adapter",
	hookRepository:          "could not verify the hook repository",
	hookRedirect:            "hook repository override would redirect capture",
	hookInput:               "could not read hook payload",
	hookMalformed:           "malformed hook payload",
	hookPayloadTooLarge:     "hook payload exceeds 64 KiB",
	hookTimeout:             "hook capture timed out",
	hookUnsupported:         "adapter does not support capture",
	hookResolve:             "could not resolve hook session",
	hookProject:             "could not verify session project association",
	hookSource:              "could not verify or read session source",
	hookSourceTooLarge:      "session source exceeds 64 MiB",
	hookOutputTooLarge:      "normalized session output exceeds 64 MiB",
	hookLocked:              "repository is locked",
	hookCaptureFailed:       "could not capture session (check current task, transcript format, and storage)",
	hookWorkerFailed:        "could not run the hook capture worker",
	hookProjectUnauthorized: "no matching project hook configuration",
}

func printCaptureHook(stdout, stderr io.Writer, response string, result hookResult) {
	if response != "" {
		_, _ = io.WriteString(stdout, response)
	}
	if result > hookOK && result < hookResult(len(hookDiagnostics)) {
		_, _ = fmt.Fprintln(stderr, "erga:", hookDiagnostics[result])
	}
}

func captureHook(ctx context.Context, adapter agent.Adapter, repo *repository.Repository, payload []byte) hookResult {
	if authorizer, ok := adapter.(agent.ProjectHookAuthorizer); ok && !authorizer.AuthorizeProjectHook(ctx, repo.Root(), payload) {
		if ctx.Err() != nil {
			return hookTimeout
		}
		return hookProjectUnauthorized
	}
	project, err := captureProjectRoot(ctx, repo)
	if err != nil {
		return captureHookResult(ctx, err, hookProject)
	}
	ref, err := adapter.ResolveHook(ctx, project, payload)
	if err != nil {
		return captureHookResult(ctx, err, hookResolve)
	}
	_, err = captureSession(ctx, repo, adapter, ref, project, false, hookCaptureLimit)
	return captureHookResult(ctx, err, hookCaptureFailed)
}

func captureHookResult(ctx context.Context, err error, fallback hookResult) hookResult {
	switch {
	case err == nil:
		return hookOK
	case ctx.Err() != nil:
		return hookTimeout
	case errors.Is(err, agent.ErrNotSupported):
		return hookUnsupported
	case errors.Is(err, storage.ErrLocked):
		return hookLocked
	case errors.Is(err, errCaptureProject):
		return hookProject
	case errors.Is(err, errCaptureSourceLimit):
		return hookSourceTooLarge
	case errors.Is(err, errCaptureSource), errors.Is(err, errCaptureSourceChanged):
		return hookSource
	case errors.Is(err, errHookOutputLimit):
		return hookOutputTooLarge
	default:
		return fallback
	}
}

var errHookOutputLimit = errors.New("normalized session output exceeds 64 MiB")

type hookCaptureOutput struct {
	writer    io.Writer
	remaining int64
	exceeded  bool
}

func (w *hookCaptureOutput) Write(p []byte) (int, error) {
	if w.exceeded || int64(len(p)) > w.remaining {
		w.exceeded = true
		return 0, errHookOutputLimit
	}
	n, err := w.writer.Write(p)
	w.remaining -= int64(n)
	return n, err
}
