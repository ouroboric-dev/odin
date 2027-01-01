package endpoint

import (
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// This package chooses which addresses ygg asks, and with what: no run may change it unseen.
func TestTheEndpointIsGuarded(t *testing.T) {
	t.Parallel()
	list, err := schema.LoadGuardrails("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"internal/endpoint/list.go", "internal/endpoint/below/any.go"} {
		if _, ok := list.Match(file); !ok {
			t.Errorf("guardrails.yaml does not guard %s", file)
		}
	}
}
