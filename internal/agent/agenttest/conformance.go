// Package agenttest provides the shared M2 adapter conformance checks.
package agenttest

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/session"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Suite describes one installation profile. Prepare it in Run's callback,
// including any environment or path substitutions needed by the adapter. Use
// separate profiles when a fixture changes the result of discovery. DiscoveryError
// optionally identifies the expected error class from a supported Sessions call.
type Suite struct {
	Adapter        agent.Adapter
	Project        string
	VendorRoot     string
	DiscoveryError error
	Fixtures       []Fixture
}

// Fixture holds a prepared case from tests/fixtures/<adapter>/<case>. Ref is
// the expected run metadata and Source is the absolute staged transcript path.
// For an error case, ExpectedError is the error class named in expected-error.txt.
// Hook contains the optional hook.json payload. HookError optionally names its
// expected resolution failure, independently of capture. UnknownFieldSource is a second
// copy of a successful input with an extra field added to a recognized record.
type Fixture struct {
	Name               string
	Ref                agent.SessionRef
	ID                 string
	Hook               []byte
	HookError          error
	UnknownFieldSource []byte
	Expected           []byte
	ExpectedError      error
}

// Run exercises prepared fixtures and the adapter's detected capabilities.
// On Linux it re-executes the test with networking denied before preparation.
// On other platforms it runs the same contract and fixture checks in process.
func Run(t *testing.T, prepare func(*testing.T) Suite) {
	t.Helper()
	if err := offlineTest(t, func() {
		// Prepare may enter a temporary project for hook resolution.
		if _, err := normalizedSchema(); err != nil {
			t.Fatal(err)
		}
		if err := check(t.Context(), prepare(t)); err != nil {
			t.Fatal(err)
		}
	}, "conformance"); err != nil {
		t.Fatal(err)
	}
}

func check(ctx context.Context, s Suite) (err error) {
	if _, err := agent.NewRegistry(s.Adapter); err != nil {
		return err
	}
	before, err := snapshot(s.VendorRoot)
	if err != nil {
		return err
	}
	defer func() {
		after, readErr := snapshot(s.VendorRoot)
		if readErr != nil || !reflect.DeepEqual(before, after) {
			err = errors.Join(err, errors.New("vendor files changed during conformance"))
		}
	}()

	d, err := s.Adapter.Detect(ctx)
	if err != nil {
		return fmt.Errorf("Detect: %w", err)
	}
	if err := checkDetection(s.Adapter.Name(), d); err != nil {
		return err
	}
	project := s.Project
	if project == "" {
		project, err = os.Getwd()
		if err != nil {
			return err
		}
	}
	if cmd, err := s.Adapter.Launch(ctx, agent.Handoff{Project: project, BriefPath: filepath.Join(project, "brief.md")}); !errors.Is(err, agent.ErrNotSupported) || cmd.Path != "" || cmd.Dir != "" || len(cmd.Args) != 0 {
		return errors.New("Launch must return ErrNotSupported and an empty command")
	}
	imports := slices.Contains(d.Capabilities, "capture.import")
	// An unverified hook capability still resolves payloads: hook entries
	// installed earlier keep running after an upgrade.
	hooks := d.Status("capture.hook") != agent.Unsupported
	refs, err := s.Adapter.Sessions(ctx, project)
	switch {
	case !imports:
		if !errors.Is(err, agent.ErrNotSupported) || len(refs) != 0 {
			return fmt.Errorf("Sessions must return ErrNotSupported and no references without capture.import, got %w", err)
		}
	case s.DiscoveryError != nil:
		if errors.Is(s.DiscoveryError, agent.ErrNotSupported) || !errors.Is(err, s.DiscoveryError) || len(refs) != 0 {
			return errors.Join(fmt.Errorf("expected discovery error %s and no references", s.DiscoveryError.Error()), err)
		}
	case err != nil:
		return fmt.Errorf("Sessions disagrees with capture.import capability: %w", err)
	}
	for _, ref := range refs {
		if !validRef(ref) {
			return errors.New("Sessions returned invalid run metadata")
		}
	}
	if !slices.IsSortedFunc(refs, compareRefs) {
		return errors.New("Sessions must sort by newest known start time, then key")
	}
	if !hooks {
		if ref, err := s.Adapter.ResolveHook(ctx, project, []byte("{}")); !errors.Is(err, agent.ErrNotSupported) || ref != (agent.SessionRef{}) {
			return errors.New("ResolveHook must return ErrNotSupported and an empty reference without capture.hook")
		}
	}
	if !imports && !hooks {
		var output bytes.Buffer
		err := s.Adapter.Capture(ctx, agent.SessionRef{}, "unsupported", bytes.NewReader(nil), &output)
		if !errors.Is(err, agent.ErrNotSupported) || output.Len() != 0 || len(s.Fixtures) != 0 {
			return errors.New("Capture must return ErrNotSupported and no output without a capture capability")
		}
		return nil
	}

	if s.VendorRoot == "" {
		return errors.New("capture fixtures require a vendor root to check for changes")
	}
	if len(s.Fixtures) == 0 {
		return errors.New("capture capabilities require capture fixtures")
	}
	for _, f := range s.Fixtures {
		if err := s.checkFixture(ctx, project, f, refs, imports, hooks); err != nil {
			return fmt.Errorf("fixture %q: %w", f.Name, err)
		}
	}
	return nil
}

func checkDetection(name string, d agent.Detection) error {
	if !d.Installed && (d.Version != "" || d.SessionStore != "" || len(d.Capabilities) != 0 || len(d.Unverified) != 0) {
		return errors.New("Detect returned installation metadata for an absent adapter")
	}
	if d.SessionStore != "" && !filepath.IsAbs(d.SessionStore) {
		return errors.New("Detect returned a non-absolute session store path")
	}
	if name == "generic" && (!d.Installed || d.Version != "" || d.SessionStore != "" || !slices.Equal(d.Capabilities, []string{"protocol"}) || len(d.Unverified) != 0) {
		return errors.New("generic must report only protocol, with no vendor version, session store, or unverified capability")
	}
	seen := make(map[string]bool)
	for _, capability := range slices.Concat(d.Capabilities, d.Unverified) {
		switch {
		case capability == "launch":
			return errors.New("M2 adapter reported the launch capability as supported or unverified")
		case !slices.Contains(agent.Capabilities, capability):
			return fmt.Errorf("unknown capability %q", capability)
		case seen[capability]:
			return fmt.Errorf("capability %q reported twice or with two statuses", capability)
		}
		seen[capability] = true
	}
	return nil
}

func validRef(ref agent.SessionRef) bool {
	identified := ref.Key != "" && ref.Diagnostic == ""
	unidentified := ref.Key == "" && ref.VendorID == "" && ref.Diagnostic != "" && !ref.StartedAt.IsZero()
	return (identified || unidentified) && filepath.IsAbs(ref.Project) && filepath.IsAbs(ref.Source)
}

func compareRefs(a, b agent.SessionRef) int {
	switch {
	case a.StartedAt.IsZero() && !b.StartedAt.IsZero():
		return 1
	case !a.StartedAt.IsZero() && b.StartedAt.IsZero():
		return -1
	case !a.StartedAt.Equal(b.StartedAt):
		return b.StartedAt.Compare(a.StartedAt)
	default:
		return cmp.Compare(a.Key, b.Key)
	}
}

func (s Suite) checkFixture(ctx context.Context, project string, f Fixture, refs []agent.SessionRef, imports, hooks bool) error {
	if !validRef(f.Ref) || f.ID == "" {
		return errors.New("invalid fixture identity or paths")
	}
	ref := f.Ref
	if imports && f.ExpectedError == nil {
		index := slices.IndexFunc(refs, func(r agent.SessionRef) bool { return r.Source == ref.Source })
		if index < 0 || !sameRef(refs[index], ref) {
			return errors.New("manual discovery did not return the expected reference")
		}
		ref = refs[index]
	}
	if f.Hook != nil && hooks {
		resolved, err := s.Adapter.ResolveHook(ctx, project, f.Hook)
		if f.HookError != nil {
			if !errors.Is(err, f.HookError) || resolved != (agent.SessionRef{}) {
				return errors.Join(fmt.Errorf("expected hook error %s and empty reference", f.HookError.Error()), err)
			}
		} else {
			if err != nil {
				return fmt.Errorf("ResolveHook: %w", err)
			}
			if !sameRef(resolved, ref) {
				return errors.New("hook and manual reference or expected fixture reference disagree")
			}
			ref = resolved
		}
	}
	source, err := os.ReadFile(f.Ref.Source)
	if err != nil {
		return err
	}
	capture := func(ctx context.Context, source []byte) ([]byte, error) {
		var out bytes.Buffer
		err := s.Adapter.Capture(ctx, ref, f.ID, bytes.NewReader(source), &out)
		return out.Bytes(), err
	}

	first, err := capture(ctx, source)
	if f.ExpectedError != nil {
		if !errors.Is(err, f.ExpectedError) {
			return errors.Join(fmt.Errorf("expected capture error %s", f.ExpectedError.Error()), err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("Capture: %w", err)
	}
	if err := validateNormalized(first, s.Adapter.Name(), f.ID, ref); err != nil {
		return err
	}
	second, err := capture(ctx, source)
	if err != nil || !bytes.Equal(first, second) {
		return fmt.Errorf("Capture is not deterministic: %w", err)
	}
	if !bytes.Equal(first, f.Expected) {
		return errors.New("Capture differs from expected normalized output")
	}
	if f.UnknownFieldSource != nil {
		variant, err := capture(ctx, f.UnknownFieldSource)
		if err != nil || !bytes.Equal(first, variant) {
			return fmt.Errorf("unknown vendor field changed capture: %w", err)
		}
	}
	if err := s.checkCancellation(ctx, f.ID, ref, source); err != nil {
		return err
	}
	return nil
}

func (s Suite) checkCancellation(ctx context.Context, id string, ref agent.SessionRef, source []byte) error {
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.Adapter.Capture(canceled, ref, id, bytes.NewReader(source), io.Discard); err == nil {
		return errors.New("canceled Capture did not report failure")
	}
	during, cancel := context.WithCancel(ctx)
	defer cancel()
	reader := cancelReader{Reader: bytes.NewReader(source), cancel: cancel}
	if err := s.Adapter.Capture(during, ref, id, reader, io.Discard); err == nil {
		return errors.New("Capture ignored cancellation during input")
	}
	return nil
}

type cancelReader struct {
	io.Reader
	cancel context.CancelFunc
}

func (r cancelReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.cancel()
	return n, err
}

func sameRef(a, b agent.SessionRef) bool {
	return a.Key == b.Key && a.VendorID == b.VendorID && a.Project == b.Project && a.Source == b.Source && a.StartedAt.Equal(b.StartedAt)
}

func validateNormalized(data []byte, adapter, id string, ref agent.SessionRef) error {
	decoder := session.NewDecoder(bytes.NewReader(data))
	header, err := decoder.ReadHeader()
	if err != nil {
		return fmt.Errorf("normalized header: %w", err)
	}
	if header.Agent != adapter || header.ID != id || header.Project != ref.Project || header.VendorSessionID != ref.VendorID {
		return errors.New("normalized header disagrees with capture identity")
	}
	var canonical bytes.Buffer
	encoder := session.NewEncoder(&canonical)
	if err := encoder.WriteHeader(header); err != nil {
		return fmt.Errorf("normalized header: %w", err)
	}
	for {
		event, err := decoder.ReadEvent()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("normalized event: %w", err)
		}
		if err := encoder.WriteEvent(event); err != nil {
			return fmt.Errorf("normalized event: %w", err)
		}
	}
	if !bytes.Equal(data, canonical.Bytes()) {
		return errors.New("Capture did not produce normalized writer bytes")
	}
	schema, err := normalizedSchema()
	if err != nil {
		return err
	}
	for i, line := range bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n")) {
		record, err := jsonschema.UnmarshalJSON(bytes.NewReader(line))
		if err != nil {
			return fmt.Errorf("normalized line %d: %w", i+1, err)
		}
		if err := schema.Validate(record); err != nil {
			return fmt.Errorf("normalized line %d violates the session schema: %w", i+1, err)
		}
	}
	return nil
}

var normalizedSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	for {
		path := filepath.Join(dir, "spec", "schemas", "session.schema.json")
		if _, err := os.Stat(path); err == nil {
			compiler := jsonschema.NewCompiler()
			compiler.AssertFormat()
			return compiler.Compile(path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, errors.New("could not locate spec/schemas/session.schema.json above the test directory")
		}
		dir = parent
	}
})

func snapshot(root string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	if root == "" {
		return files, nil
	}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			files[path] = nil
		case entry.Type()&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			files[path] = []byte(target)
		case entry.Type().IsRegular():
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[path] = content
		default:
			return fmt.Errorf("non-regular vendor fixture %q", path)
		}
		return nil
	})
	return files, err
}
