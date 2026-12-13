package fixture

import (
	"path/filepath"
	"testing"
	"time"
)

// goldenRoot is the text written for @@ROOT@@ in the golden generations.
const goldenRoot = "/fixture-root"

// TestGoldenWaitingContractGate1 generates each state of the fixture with a fixed clock and the state's default
// age, and compares its Digest with fixture.yaml's golden. After a deliberate change of the template, read the
// logged digest and store it.
//
// The output folder's path would be written into the files and hashed into others (@@ROOT@@, @@SHA256:...@@), so
// the generation is given a fixed text for @@ROOT@@: the digest does not depend on the machine or the temp folder.
func TestGoldenWaitingContractGate1(t *testing.T) {
	tpl, err := Load("../../testdata/impeccable/fixtures/waiting-contract-gate/1")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for state := range tpl.States {
		t.Run(state, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out")
			if err := tpl.generate(state, -1, now, out, goldenRoot); err != nil {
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
