package fixture

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// goldenRoot is the folder the golden generations go into, one folder per state.
const goldenRoot = "/tmp/ygg-fixture-golden"

// TestGoldenWaitingContractGate1 generates each state of the fixture with a fixed clock and the state's default
// age, and compares its Digest with fixture.yaml's golden. After a deliberate change of the template, read the
// logged digest and store it.
//
// The output folder's path is written into the files and hashed into others (@@ROOT@@, @@SHA256:...@@), so the
// generation goes to the same absolute path each time, under /tmp, which a machine's temporary folder does not change.
func TestGoldenWaitingContractGate1(t *testing.T) {
	tpl, err := Load("../../testdata/impeccable/fixtures/waiting-contract-gate/1")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for state := range tpl.States {
		t.Run(state, func(t *testing.T) {
			out := filepath.Join(goldenRoot, state)
			if err := os.RemoveAll(out); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(out) })
			if err := Generate(tpl, state, -1, now, out); err != nil {
				t.Fatal(err)
			}
			got, err := Digest(out)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("digest of %s: %s", state, got)
			if want := tpl.Golden[state]; got != want {
				t.Errorf("digest %s, fixture.yaml golden %q", got, want)
			}
		})
	}
}
