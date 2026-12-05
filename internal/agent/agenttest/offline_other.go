//go:build !linux || (!amd64 && !arm64)

package agenttest

import "testing"

const networkEnforced = false

func offlineTest(t *testing.T, run func(), _ string) error {
	t.Helper()
	run()
	return nil
}
