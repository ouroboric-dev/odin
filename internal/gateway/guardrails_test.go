package gateway

import (
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

func TestTheGatewayIsGuarded(t *testing.T) {
	g, err := schema.LoadGuardrails("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"internal/gateway/gateway.go", "internal/gateway/address.go", "internal/gateway/guardrails_test.go"} {
		got, ok := g.Match(path)
		if !ok || got.Why != "who gets a credential, and which address it goes to" {
			t.Errorf("Match(%s) = %+v, %v; want it guarded", path, got, ok)
		}
	}
}
