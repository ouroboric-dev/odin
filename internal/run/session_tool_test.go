package run

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// The work image holds the session's tool of the Gleipnir this module pins (sandbox/assets/ygg-submit.mjs), and the
// tool refuses a contract its table does not list: "is not a contract this session can submit". So the table of the
// pinned Gleipnir is the list of the Gungnir this module pins, each contract with its schema file. Gleipnir tests the
// same against its own pin of Gungnir; this one fails when Odin's pin of Gungnir moves ahead of what its pin of
// Gleipnir knows, before a session meets it.
func TestTheSessionToolOfThePinnedGleipnirKnowsTheContractsOfThePinnedGungnir(t *testing.T) {
	t.Parallel()
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/ouroboric-dev/gleipnir").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	file := filepath.Join(strings.TrimSpace(string(out)), "sandbox", "assets", "ygg-submit.mjs")
	script, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	block := regexp.MustCompile(`(?s)const CONTRACTS = \{(.*?)\};`).FindSubmatch(script)
	if block == nil {
		t.Fatalf("%s has no CONTRACTS table", file)
	}
	listed := map[string]string{}
	for _, m := range regexp.MustCompile(`'([^']+)':\s*'([^']+)'`).FindAllSubmatch(block[1], -1) {
		listed[string(m[1])] = string(m[2])
	}
	want := map[string]string{}
	for _, c := range schema.Contracts() {
		f, ok := c.SchemaFile()
		if !ok {
			t.Fatalf("gungnir has no schema for %s", c)
		}
		want[string(c)] = f
	}
	if len(want) == 0 {
		t.Fatal("gungnir lists no contract")
	}
	if !maps.Equal(listed, want) {
		for c := range want {
			if _, ok := listed[c]; !ok {
				t.Errorf("the session's tool of the pinned gleipnir does not know %s", c)
			}
		}
		t.Errorf("the contracts of the session's tool = %v; want gungnir's %v (move the pin of gleipnir in go.mod)", listed, want)
	}
}
