package cli

import "testing"

func TestBuiltinAdapters(t *testing.T) {
	registry, err := builtinAdapters()
	if err != nil {
		t.Fatal(err)
	}
	adapters := registry.List()
	if len(adapters) != 1 || adapters[0].Name() != "generic" {
		t.Fatalf("built-in adapters = %v, want generic", adapters)
	}
}
