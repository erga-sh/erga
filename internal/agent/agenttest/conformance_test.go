package agenttest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/agent/generic"
	"github.com/erga-sh/erga/internal/session"
)

func TestGeneric(t *testing.T) {
	Run(t, func(*testing.T) Suite { return Suite{Adapter: generic.Adapter{}} })
}

func TestFake(t *testing.T) {
	Run(t, func(t *testing.T) Suite { return fakeSuite(t, "") })
}

func TestUnsupportedDiscoveryProfile(t *testing.T) {
	Run(t, func(t *testing.T) Suite {
		s := fakeSuite(t, "")
		s.DiscoveryError = errFormat
		s.Fixtures = s.Fixtures[1:]
		s.Fixtures[0].Hook = []byte("{}")
		s.Fixtures[0].HookError = errFormat
		a := s.Adapter.(Fake)
		a.SessionsFunc = func(context.Context, string) ([]agent.SessionRef, error) { return nil, errFormat }
		a.ResolveHookFunc = func(context.Context, string, []byte) (agent.SessionRef, error) {
			return agent.SessionRef{}, errFormat
		}
		s.Adapter = a
		return s
	})
}

func TestBrokenFakes(t *testing.T) {
	for _, test := range []struct{ defect, diagnostic string }{
		{"launch capability", "launch capability"},
		{"launch method", "Launch"},
		{"capture capability", "Sessions"},
		{"discovery order", "Sessions must sort"},
		{"mid-capture cancellation", "cancellation during input"},
		{"hook identity", "hook and manual"},
		{"sequence", "sequence"},
		{"nondeterministic", "deterministic"},
		{"unknown field", "unknown vendor field"},
		{"wrong fixture", "expected normalized output"},
		{"wrong error", "expected capture error"},
		{"mutates source", "vendor files changed"},
		{"ignores cancellation", "canceled Capture"},
	} {
		t.Run(test.defect, func(t *testing.T) {
			err := check(t.Context(), fakeSuite(t, test.defect))
			if err == nil || !strings.Contains(err.Error(), test.diagnostic) {
				t.Fatalf("check = %v, want %q", err, test.diagnostic)
			}
		})
	}
}

func TestNetworkViolation(t *testing.T) {
	if !networkEnforced {
		t.Skip("network enforcement runs on Linux")
	}
	err := offlineTest(t, func() {
		adapter := Fake{ID: "network", DetectFunc: func(context.Context) (agent.Detection, error) {
			// Attempt a connection even if the destination isn't reachable.
			conn, err := net.Dial("tcp", "127.0.0.1:1")
			if err == nil {
				_ = conn.Close()
			}
			return agent.Detection{}, nil
		}}
		if err := check(t.Context(), Suite{Adapter: adapter}); err != nil {
			t.Fatal(err)
		}
	}, "network")
	if err == nil || !strings.Contains(err.Error(), "network violation") {
		t.Fatalf("offline test = %v, want network violation", err)
	}
}

var errFormat = errors.New("unrecognized fake format")

func fakeSuite(t *testing.T, defect string) Suite {
	t.Helper()
	root := t.TempDir()
	project := t.TempDir()
	source := filepath.Join(root, "session.jsonl")
	input := []byte("{\"format\":\"fake/v1\"}\n")
	unknown := []byte("{\"format\":\"fake/v1\",\"future\":true}\n")
	badSource := filepath.Join(root, "unsupported.jsonl")
	for path, content := range map[string][]byte{source: input, badSource: []byte("{}\n")} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ref := agent.SessionRef{Key: "fake:run", VendorID: "run", Project: project, Source: source}
	badRef := agent.SessionRef{Key: "fake:old", Project: project, Source: badSource}
	event := session.Event{Seq: 1, Kind: "note", Text: "synthetic note"}
	write := func(w io.Writer, id string, e session.Event) error {
		enc := session.NewEncoder(w)
		if err := enc.WriteHeader(session.Header{ID: id, Agent: "fake", VendorFormat: "fake/v1", Project: project, VendorSessionID: ref.VendorID}); err != nil {
			return err
		}
		return enc.WriteEvent(e)
	}
	var expected bytes.Buffer
	if err := write(&expected, "s_00000000000000000000000001", event); err != nil {
		t.Fatal(err)
	}
	count := 0
	a := Fake{
		ID: "fake",
		DetectFunc: func(context.Context) (agent.Detection, error) {
			d := agent.Detection{Installed: true, SessionStore: root, Capabilities: []string{"protocol", "capture.import", "capture.hook"}}
			switch defect {
			case "launch capability":
				d.Capabilities = append(d.Capabilities, "launch")
			case "capture capability":
				d.Capabilities = []string{"protocol", "capture.hook"}
			}
			return d, nil
		},
		SessionsFunc: func(context.Context, string) ([]agent.SessionRef, error) {
			if defect == "discovery order" {
				return []agent.SessionRef{ref, badRef}, nil
			}
			return []agent.SessionRef{badRef, ref}, nil
		},
		ResolveHookFunc: func(context.Context, string, []byte) (agent.SessionRef, error) {
			result := ref
			if defect == "hook identity" {
				result.Key = "different"
			}
			return result, nil
		},
		CaptureFunc: func(ctx context.Context, r agent.SessionRef, id string, src io.Reader, dst io.Writer) error {
			if err := ctx.Err(); err != nil && defect != "ignores cancellation" {
				return err
			}
			data, err := io.ReadAll(src)
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil && defect != "ignores cancellation" && defect != "mid-capture cancellation" {
				return err
			}
			if !bytes.Contains(data, []byte("fake/v1")) {
				if defect == "wrong error" {
					return errors.New("unexpected failure")
				}
				return errFormat
			}
			count++
			e := event
			switch defect {
			case "sequence":
				var valid bytes.Buffer
				if err := write(&valid, id, e); err != nil {
					return err
				}
				_, err := dst.Write(bytes.Replace(valid.Bytes(), []byte(`"seq":1`), []byte(`"seq":2`), 1))
				return err
			case "nondeterministic":
				if count%2 == 0 {
					e.Text = "changed"
				}
			case "unknown field":
				if bytes.Contains(data, []byte("future")) {
					e.Text = "changed"
				}
			case "wrong fixture":
				e.Text = "changed"
			case "mutates source":
				if err := os.WriteFile(r.Source, []byte("changed"), 0o600); err != nil {
					return err
				}
			}
			return write(dst, id, e)
		},
	}
	if defect == "launch method" {
		a.LaunchFunc = func(context.Context, agent.Handoff) (agent.Command, error) {
			return agent.Command{Path: "fake"}, nil
		}
	}
	return Suite{
		Adapter: a, Project: project, VendorRoot: root,
		Fixtures: []Fixture{
			{Name: "verified", Ref: ref, ID: "s_00000000000000000000000001", Hook: []byte("{}"), UnknownFieldSource: unknown, Expected: expected.Bytes()},
			{Name: "unsupported", Ref: badRef, ID: "s_00000000000000000000000002", ExpectedError: errFormat},
		},
	}
}
