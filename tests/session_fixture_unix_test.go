//go:build !windows

package tests

import "testing"

// The fixture is already created with owner-only Unix modes.
func protectSessionFixture(_ *testing.T, _ string) {}
