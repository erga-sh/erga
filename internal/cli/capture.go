package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/repository"
	"github.com/spf13/pflag"
)

func runCapture(in invocation, args []string) error {
	adapters, err := builtinAdapters()
	if err != nil {
		return err
	}
	return runCaptureWithAdapters(in, args, adapters)
}

func runCaptureWithAdapters(in invocation, args []string, adapters agent.Registry) error {
	flags := newCommandFlags("capture")
	name := flags.String("agent", "", "")
	latest := flags.Bool("latest", false, "")
	vendorID := flags.String("session", "", "")
	keepRaw := flags.Bool("keep-raw", false, "")
	asJSON := flags.Bool("json", false, "")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, pflag.ErrHelp) {
			return err
		}
		return usageError("invalid capture flags")
	}
	if flags.NArg() != 0 || *name == "" || *latest == flags.Changed("session") ||
		(flags.Changed("session") && *vendorID == "") {
		return usageError("capture requires --agent and exactly one of --latest or --session")
	}
	adapter, ok := adapters.Lookup(*name)
	if !ok {
		return usageError("unknown adapter")
	}
	ctx := context.Background()
	repo, _, err := discoverRepository(ctx, in)
	if err != nil {
		return err
	}
	project, err := captureProjectRoot(ctx, repo)
	if err != nil {
		return err
	}
	refs, err := adapter.Sessions(ctx, project)
	var diagnostic agent.CaptureDiagnostic
	switch {
	case errors.As(err, &diagnostic):
		return diagnostic
	case errors.Is(err, agent.ErrNotSupported):
		return errors.New("adapter does not support capture")
	case err != nil:
		if diagnostic := transcriptDiagnostic(adapter.Name(), err); diagnostic != nil {
			return diagnostic
		}
		return errors.New("could not list adapter sessions")
	}
	ref, err := selectCaptureSession(ctx, repo, project, refs, *vendorID)
	if err != nil {
		return err
	}
	result, err := captureSession(ctx, repo, adapter, ref, project, *keepRaw, manualCaptureSourceLimit)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(in.stdout, struct {
			ID       string `json:"id"`
			Revision string `json:"revision"`
			Changed  bool   `json:"changed"`
		}{result.ID, result.Revision, result.Changed})
	}
	verb := "unchanged"
	if result.Changed {
		verb = "captured"
	}
	_, err = fmt.Fprintln(in.stdout, verb, result.ID)
	return err
}

// selectCaptureSession picks the run to capture. --latest takes the newest run
// that belongs to the project. It fails if association cannot be verified or
// the selected run has no usable identity. Rejection then applies
// only to the chosen identity: it fails when that vendor id, or that key for
// refs without one, has more than one candidate.
func selectCaptureSession(ctx context.Context, repo *repository.Repository, project string, refs []agent.SessionRef, vendorID string) (agent.SessionRef, error) {
	key := ""
	if vendorID == "" {
		var skippedForeign bool
		for _, ref := range refs {
			_, err := captureProject(ctx, repo, project, ref.Project)
			if errors.Is(err, errCaptureProjectMismatch) {
				skippedForeign = true
				continue
			}
			if err != nil {
				return agent.SessionRef{}, err
			}
			if ref.Diagnostic != "" {
				return agent.SessionRef{}, ref.Diagnostic
			}
			vendorID, key = ref.VendorID, ref.Key
			break
		}
		if vendorID == "" && key == "" {
			if skippedForeign {
				return agent.SessionRef{}, errCaptureProject
			}
			return agent.SessionRef{}, errors.New("no matching adapter session")
		}
	}
	var match *agent.SessionRef
	for i := range refs {
		if refs[i].Diagnostic != "" || vendorID != "" && refs[i].VendorID != vendorID || vendorID == "" && refs[i].Key != key {
			continue
		}
		if match != nil {
			return agent.SessionRef{}, errors.New("vendor session id is ambiguous")
		}
		match = &refs[i]
	}
	if match == nil {
		return agent.SessionRef{}, errors.New("no matching adapter session")
	}
	return *match, nil
}

func captureSession(ctx context.Context, repo *repository.Repository, adapter agent.Adapter, ref agent.SessionRef, project string, keepRaw bool, limit int64) (repository.CapturedSession, error) {
	var sourceErr error
	result, err := repo.CaptureSession(ctx, adapter.Name(), ref.Key, keepRaw, func(ctx context.Context, id string, normalized, raw io.Writer) error {
		// Selection precedes the lock. Revalidate it before opening the source.
		origin, err := captureProject(ctx, repo, project, ref.Project)
		if err != nil {
			sourceErr = errCaptureProject
			return err
		}
		ref.Project = origin.path
		var bounded *hookCaptureOutput
		if limit == hookCaptureLimit {
			bounded = &hookCaptureOutput{writer: normalized, remaining: limit}
			normalized = bounded
		}
		err = captureSnapshot(ctx, adapter, ref, origin, id, normalized, raw, limit)
		if bounded != nil && bounded.exceeded {
			err = errHookOutputLimit
		}
		var diagnostic agent.CaptureDiagnostic
		switch {
		case errors.As(err, &diagnostic):
			sourceErr = diagnostic
		case errors.Is(err, errCaptureSource), errors.Is(err, errCaptureSourceLimit), errors.Is(err, errCaptureSourceChanged), errors.Is(err, errHookOutputLimit):
			sourceErr = err
		case errors.Is(err, agent.ErrNotSupported):
			sourceErr = agent.ErrNotSupported
		default:
			sourceErr = transcriptDiagnostic(adapter.Name(), err)
		}
		return err
	})
	if err != nil && sourceErr != nil {
		return result, sourceErr
	}
	return result, err
}

func transcriptDiagnostic(adapter string, err error) error {
	for _, class := range [...]error{
		agent.ErrTranscriptFormat, agent.ErrTranscriptOrigin, agent.ErrTranscriptRecord, agent.ErrTranscriptLimit,
	} {
		if errors.Is(err, class) {
			return fmt.Errorf("%s: %w", adapter, class)
		}
	}
	return nil
}
