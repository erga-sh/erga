package diff

import "testing"

func TestCIProbeWindowsFailure(t *testing.T) {
	t.Fatal("deliberate Windows failure to verify merge-gate")
}
