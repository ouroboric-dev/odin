package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// Each command that removes or stops something reaches the program with the names as they are, also after shown.
func TestTheCommandsThatRemoveHoldTheirNamesAsTheyAre(t *testing.T) {
	t.Parallel()
	for _, name := range oddNames {
		for what, c := range map[string]struct {
			text string
			want []string
		}{
			"a leftover":          {leftover{kind: leftPod}.advice(name), []string{"ygg", "run", "clean", "--project", name}},
			"a network":           {"run: " + byHand(gateway.Leftover{Name: name, Network: true}), []string{"podman", "network", "rm", name}},
			"a running gateway":   {"run: " + byHand(gateway.Leftover{Name: name, State: "running"}), []string{"podman", "rm", "-f", name}},
			"a stopped gateway":   {"run: " + byHand(gateway.Leftover{Name: name}), []string{"podman", "rm", name}},
			"a project":           {"run: " + (&cleanProject{dir: name, config: name}).named(), []string{"ygg", "run", "clean", "--project", name, "--config", name}},
			"a run":               {"run: " + run.Command(name, "run rm", rmA), []string{"ygg", "run", "rm", rmA, "--project", name}},
			"beside another name": {shown("a\nb\x1b; run: " + byHand(gateway.Leftover{Name: name})), []string{"podman", "rm", name}},
		} {
			_, command, _ := strings.Cut(c.text, "run: ")
			if got := typed(t, command); !slices.Equal(got, c.want) {
				t.Errorf("%s, %s: got %q, want %q", what, command, got, c.want)
			}
		}
	}
}

// A folder that doctor names to be removed is in a command as it is, or in none.
func TestDoctorNamesAFolderToRemove(t *testing.T) {
	t.Parallel()
	for _, name := range append([]string{"a\nb", "a\x1bb"}, oddNames...) {
		work := filepath.Join(t.TempDir(), name)
		id := "20261220-100000-aaaaaa"
		half := runcopy.Root(work, id)
		if err := os.MkdirAll(filepath.Join(half, "slotbook"), 0o755); err != nil {
			t.Fatal(err)
		}
		rmWrite(t, filepath.Join(half, runcopy.Making), `{"version":1,"run":"`+id+`","project":"/p","name":"slotbook"}`)
		then := time.Now().Add(-48 * time.Hour)
		for _, p := range []string{filepath.Join(half, runcopy.Making), filepath.Join(half, "slotbook"), half} {
			if err := os.Chtimes(p, then, then); err != nil {
				t.Fatal(err)
			}
		}
		var fixes []string
		(&command{ctx: context.Background()}).checkHostCopies(work, func(_, _, _, fix string) { fixes = append(fixes, fix) }, func(_, _, _ string) {})
		if len(fixes) != 1 {
			t.Errorf("%q: %q", name, fixes)
			continue
		}
		if strings.ContainsAny(name, "\n\x1b") {
			if strings.HasPrefix(fixes[0], "rm ") || !strings.Contains(fixes[0], "by hand") {
				t.Errorf("%q: %s", name, fixes[0])
			}
			continue
		}
		if got, want := typed(t, strings.Replace(fixes[0], "rm ", "podman ", 1)), []string{"podman", "-r", half}; !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", fixes[0], got, want)
		}
	}
}

// The command that ygg models setup runs as root is the one that it printed.
// serial: sets the environment.
func TestModelsSetupPrintsWhatItRuns(t *testing.T) {
	for _, name := range []string{`a b`, `a\'b`, `a';b`} {
		s, log := gpuSetup(t, "")
		dir := filepath.Join(t.TempDir(), name)
		spec := filepath.Join(dir, "nvidia.yaml")
		rmWrite(t, spec, "cdiVersion: 0.6.0\ncontainerEdits:\n  mounts:\n    - hostPath: /nowhere/at/all\n")
		s.cmd.host.cdi = []string{dir}
		_, out := s.answer2("y\n", true)
		_, line, ok := strings.Cut(out, "as root:\n  sudo ")
		line, _, _ = strings.Cut(line, "\n")
		if !ok {
			t.Fatalf("no command:\n%s", out)
		}
		_, words, _ := strings.Cut(line, " cdi ")
		if got, want := typed(t, "podman cdi "+words), []string{"podman", "cdi", "generate", "--output=" + spec}; !slices.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", line, got, want)
		}
		if got := sudoCalls(log); !strings.Contains(got, "--output="+spec+"\n") {
			t.Errorf("it ran %q", got)
		}
	}
}
