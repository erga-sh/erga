package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/repository"
)

const (
	hookWorkerCommand      = "__capture-hook-worker"
	hookLockGrant     byte = 0xff // Never part of a validated UTF-8 payload.
)

func launchCaptureHookWorker(ctx context.Context, name, dir string, payload []byte) hookResult {
	executable, err := os.Executable()
	if err != nil {
		return hookWorkerFailed
	}
	deadline, _ := ctx.Deadline()
	if ctx.Err() != nil {
		return hookTimeout
	}
	cmd := exec.Command(executable, hookWorkerCommand, name, dir, strconv.FormatInt(deadline.UnixNano(), 10))
	detachCaptureWorker(cmd)

	// The final byte grants single-use lock permission. The launcher never
	// kills the worker, including when it stops waiting at the caller deadline.
	// If the pipe closes before the grant, the worker cannot acquire a lock.
	cmd.Stdin = bytes.NewReader(append(payload, hookLockGrant))
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return hookOK
	case errors.As(err, &exit) && exit.ExitCode() > 0 && exit.ExitCode() < len(hookDiagnostics):
		return hookResult(exit.ExitCode())
	default:
		return hookWorkerFailed
	}
}

func runCaptureHookWorker(args []string, stdin io.Reader, registry func() (agent.Registry, error)) hookResult {
	if len(args) != 3 || stdin == nil {
		return hookWorkerFailed
	}
	nanos, err := strconv.ParseInt(args[2], 10, 64)
	if err != nil {
		return hookWorkerFailed
	}
	// A detached worker can also unwind on a cooperative termination signal.
	// Set up cancellation before it reads the single-use grant.
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	now := time.Now()
	ctx, cancel := context.WithDeadline(signals, now.Add(min(time.Unix(0, nanos).Sub(now), hookWorkerBudget)))
	defer cancel()

	grant, err := io.ReadAll(io.LimitReader(stdin, hookPayloadLimit+2))
	if err != nil || len(grant) == 0 || grant[len(grant)-1] != hookLockGrant {
		return hookWorkerFailed
	}
	if ctx.Err() != nil {
		return hookTimeout
	}
	payload, result := readCaptureHookPayload(bytes.NewReader(grant[:len(grant)-1]))
	if result != hookOK {
		return result
	}
	adapters, err := registry()
	if err != nil {
		return hookWorkerFailed
	}
	adapter, ok := adapters.Lookup(args[0])
	if !ok {
		return hookUnknownAdapter
	}
	cwd, err := os.Getwd()
	if err != nil {
		return hookRepository
	}
	repo, err := repository.Discover(ctx, cwd, "", false)
	if err != nil {
		return captureHookResult(ctx, err, hookRepository)
	}
	if !sameCapturePath(repo.Dir(), args[1]) {
		return hookRedirect
	}
	return captureHook(ctx, adapter, repo, payload)
}
