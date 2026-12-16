package cli

import "testing"

func TestBuiltinAdapters(t *testing.T) {
	registry, err := builtinAdapters()
	if err != nil {
		t.Fatal(err)
	}
	adapters := registry.List()
	if len(adapters) != 2 || adapters[0].Name() != "claude-code" || adapters[1].Name() != "generic" {
		t.Fatalf("built-in adapters = %v, want claude-code and generic", adapters)
	}
}
