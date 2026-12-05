package agent_test

import (
	"slices"
	"testing"

	"github.com/erga-sh/erga/internal/agent"
)

type named struct {
	agent.Adapter
	name string
}

func (a named) Name() string { return a.name }

func TestRegistry(t *testing.T) {
	a, b := named{name: "zulu"}, named{name: "alpha-2"}
	input := []agent.Adapter{a, b}
	r, err := agent.NewRegistry(input...)
	if err != nil {
		t.Fatal(err)
	}
	input[0] = b
	if got := r.List(); !slices.Equal(got, []agent.Adapter{a, b}) {
		t.Fatalf("List = %v, want constructor order", got)
	}
	r.List()[0] = b
	if got, ok := r.Lookup("zulu"); !ok || got != a {
		t.Fatalf("Lookup(zulu) = %v, %v", got, ok)
	}
	if got, ok := r.Lookup("missing"); ok || got != nil {
		t.Fatalf("Lookup(missing) = %v, %v", got, ok)
	}
	if !slices.Equal(r.List(), []agent.Adapter{a, b}) {
		t.Fatal("List exposed registry state")
	}
	if _, err := agent.NewRegistry(a, a); err == nil {
		t.Fatal("duplicate name accepted")
	}
	for _, name := range []string{"", "Upper", "1first", "bad--name", "last-", "a/b"} {
		if _, err := agent.NewRegistry(named{name: name}); err == nil {
			t.Errorf("invalid name %q accepted", name)
		}
	}
}
