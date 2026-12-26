package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// The status has the parts, and for a run that waits first the shortest form of what to do, and then the lines of the gate, whole.
func TestStatusOfParts(t *testing.T) {
	t.Parallel()
	dir, id, runDir, merge := waitsBeforeAPart(t, "The page is up.")
	status := func(wants ...string) string {
		t.Helper()
		code, out, errOut := ygg(t, "view", "status", id, "--project", dir)
		if code != ExitDone {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		last := -1
		for _, want := range wants {
			at := strings.Index(out, want)
			if at <= last {
				t.Errorf("the status does not say %q, or not in its place:\n%s", want, out)
			}
			last = at
		}
		return out
	}
	approve := func(want int, more ...string) {
		t.Helper()
		if code, out, errOut := ygg(t, append([]string{"run", "approve", id, "part-done", "--project", dir}, more...)...); code != want {
			t.Fatalf("exit %d, want %d: %s%s", code, want, out, errOut)
		}
	}
	short := `to do:    "repos/web": merge its branch ` + run.Branch(id) + `. Wait until this is live: "The page is up." Then run: git -C `
	approve(ExitStopped)
	out := status("part:     repos/web: delivered\n", "part:     repos/api: waiting\n", short, "in full:\n", "no merge of it was found", "if you did merge it")
	gate, err := os.ReadFile(filepath.Join(runDir, "gates", "part-done-2.md"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(gate)) {
		if strings.HasPrefix(line, `- "`) && !strings.Contains(out, "  "+line) {
			t.Errorf("the status does not have the line of the gate, %s", line)
		}
	}
	merge()
	approve(ExitStopped)
	out = status("part:     repos/web: merged\n", "part:     repos/api: waiting\n", `to do:    "repos/web": it is merged. Wait until this is live: "The page is up." Then run: ygg run approve `)
	if strings.Contains(out, "in full:") {
		t.Errorf("the one line is there twice:\n%s", out)
	}

	// The text that a person pastes elsewhere has no folder, and so no line of the gate.
	_, redacted, _ := ygg(t, "run", "report", "--redact", id, "--project", dir)
	if !strings.Contains(redacted, "part:     repos/api: waiting\n") || strings.Contains(redacted, "to do: ") {
		t.Errorf("the evidence is\n%s", redacted)
	}
	approve(ExitDone, "--live", "repos/web")
	if out := status("part:     repos/web: merged\n"); strings.Contains(out, "to do: ") {
		t.Errorf("a run that is done has something to do:\n%s", out)
	}
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	s.Parts[0].Merged, s.Parts[1].Start, s.Parts[1].On = "", s.Leaves["repos/api"].Base, []string{"repos/web"}
	if err := s.Save(runDir); err != nil {
		t.Fatal(err)
	}
	status("part:     repos/web: delivered\n", "part:     repos/api: building. It was built on repos/web, so merge that first.\n")
}
