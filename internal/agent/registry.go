package agent

import (
	"fmt"
	"regexp"
	"slices"
)

var adapterName = regexp.MustCompile(`^[a-z][a-z0-9]*(?:-[a-z0-9]+)*$`)

// Registry holds adapters in the order supplied by its caller.
type Registry struct {
	ordered []Adapter
	byName  map[string]Adapter
}

// NewRegistry rejects invalid and duplicate adapter IDs.
func NewRegistry(adapters ...Adapter) (Registry, error) {
	r := Registry{ordered: slices.Clone(adapters), byName: make(map[string]Adapter, len(adapters))}
	for _, adapter := range adapters {
		if adapter == nil {
			return Registry{}, fmt.Errorf("nil agent adapter")
		}
		name := adapter.Name()
		if !adapterName.MatchString(name) {
			return Registry{}, fmt.Errorf("invalid agent adapter name %q", name)
		}
		if _, exists := r.byName[name]; exists {
			return Registry{}, fmt.Errorf("duplicate agent adapter name %q", name)
		}
		r.byName[name] = adapter
	}
	return r, nil
}

// Lookup returns the adapter with the exact ID.
func (r Registry) Lookup(name string) (Adapter, bool) {
	adapter, ok := r.byName[name]
	return adapter, ok
}

// List returns the registered adapters in constructor order.
func (r Registry) List() []Adapter {
	return slices.Clone(r.ordered)
}
