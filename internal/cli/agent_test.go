package cli

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/erga-sh/erga/internal/agent"
	"github.com/erga-sh/erga/internal/agent/agenttest"
)

func TestDetectAgents(t *testing.T) {
	t.Parallel()
	broken := errors.New("probe failed")
	for _, err := range []error{nil, broken} {
		registry, regErr := agent.NewRegistry(agenttest.Fake{ID: "z-last", DetectFunc: func(context.Context) (agent.Detection, error) {
			return agent.Detection{Installed: true, Version: "1.2", SessionStore: t.TempDir(), Capabilities: []string{"protocol", "import", "protocol"}}, err
		}}, agenttest.Fake{ID: "a-first"})
		if regErr != nil {
			t.Fatal(regErr)
		}
		rows, gotErr := detectAgents(context.Background(), registry)
		if err != nil {
			if rows != nil || !errors.Is(gotErr, broken) || !strings.Contains(gotErr.Error(), "z-last") {
				t.Fatalf("rows %v, error %v", rows, gotErr)
			}
			continue
		}
		if gotErr != nil || len(rows) != 2 ||
			!reflect.DeepEqual(rows[0], agentDetection{Name: "a-first", Capabilities: []string{}}) ||
			rows[1].Name != "z-last" || !rows[1].Installed || rows[1].Version != "1.2" || rows[1].SessionStore == "" ||
			!reflect.DeepEqual(rows[1].Capabilities, []string{"import", "protocol"}) {
			t.Fatalf("rows %v, error %v", rows, gotErr)
		}
	}
}
