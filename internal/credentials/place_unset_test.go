package credentials_test

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/odin/internal/credentials"
)

// A token_env is taken out of the environment however the YAML spells it, whether the loader takes the config or
// refuses it: what a program started after the load is given lacks the variable's value. An older Go's encoding/json
// refuses a mapping with a !!binary key, so the loader built with it refuses that config, which a newer one takes.
//
// serial: it sets the process environment and the package's UnsetOnLoad.
func TestLoadTakesOutATokenEnvHoweverItIsSpelled(t *testing.T) {
	// In place of os.Unsetenv: the variable is left empty, and the test's end puts it back.
	credentials.UnsetOnLoad = func(name string) error { t.Setenv(name, ""); return nil }
	t.Cleanup(func() { credentials.UnsetOnLoad = nil })
	const name = "MADE_UP_SHOP_TOKEN"
	binary := func(s string) string { return "!!binary " + base64.StdEncoding.EncodeToString([]byte(s)) }
	entry := func(fields string) string {
		return "trackers:\n  - { project: acme/shop, kind: command, scope: a/b, " + fields + " }\n" + validRest
	}
	for what, body := range map[string]string{
		"an alias as the key": entry("command: &k token_env, *k : " + name),
		"a binary key":        entry("command: adapter, " + binary("token_env") + " : " + name),
		"a binary value":      entry("command: adapter, token_env: " + binary(name)),
	} {
		t.Setenv(name, "made-up")
		f, _, err := credentials.Load(configOf(t, body), adapters.All)
		switch {
		case err != nil: // only that refusal: any other is a fault in this test's config
			if what != "a binary key" || !strings.Contains(err.Error(), "every key must be a string") {
				t.Errorf("%s: Load() = %v; want the tracker that names %s", what, err, name)
			}
		case len(f.Trackers) != 1 || f.Trackers[0].TokenEnv != name:
			t.Errorf("%s: Load() = %v; want the tracker that names %s", what, f, name)
		}
		// The child writes the names, of those asked after, whose value its environment holds.
		out := filepath.Join(t.TempDir(), "names")
		child := exec.Command("/bin/sh", "-c", //nolint:gosec // a fixed script
			`: > "$1"; [ -z "${PATH-}" ] || echo PATH >> "$1"; [ -z "${`+name+`-}" ] || echo `+name+` >> "$1"`, "sh", out)
		if err := child.Run(); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "PATH\n" {
			t.Errorf("%s: the child's environment has a value for %q, want only for PATH of the two", what, got)
		}
	}
}
