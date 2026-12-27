package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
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
	const waiting = "part:     repos/api: waiting. As last looked at:\n"
	short := `to do:    "repos/web": no merge of it was found. If it is not merged yet, push and merge its branch ` + run.Branch(id) + `; if it is, see below. Wait until this is live: "The page is up." Then run: git -C `
	approve(ExitStopped)
	out := status("part:     repos/web: delivered\n", waiting, short, "in full:\n", "no merge of it was found in the default branch", "if you did merge it")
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
	out = status("part:     repos/web: merged\n", waiting, `to do:    "repos/web": it is merged. Wait until this is live: "The page is up." Then run: ygg run approve `)
	if strings.Contains(out, "in full:") {
		t.Errorf("the one line is there twice:\n%s", out)
	}

	// The text that a person pastes elsewhere has no folder, and so no line of the gate.
	_, redacted, _ := ygg(t, "run", "report", "--redact", id, "--project", dir)
	if !strings.Contains(redacted, "part:     repos/api: waiting\n") || strings.Contains(redacted, "to do: ") {
		t.Errorf("the evidence is\n%s", redacted)
	}

	// The run of an older ygg has no lines in run.json.
	edit := func(change func(*run.State)) {
		t.Helper()
		s, err := run.LoadState(runDir)
		if err != nil {
			t.Fatal(err)
		}
		change(s)
		if err := s.Save(runDir); err != nil {
			t.Fatal(err)
		}
	}
	var was []run.PartWait
	edit(func(s *run.State) { was, s.Parts[1].Waits = s.Parts[1].Waits, nil })
	out = status(waiting, `to do:    "repos/api": what it waits for is in the file "`+filepath.Join(runDir, "gates", "part-done-2.md"))
	if strings.Contains(out, "in full:") {
		t.Errorf("the one line is there twice:\n%s", out)
	}

	// A delivery.json that cannot be read, and an error of the run, can name folders.
	delivered := filepath.Join(runDir, schema.DeliveryFile)
	raw, err := os.ReadFile(delivered)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(delivered, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	edit(func(s *run.State) { s.Parts[1].Waits, s.Error = was, "look in "+filepath.Join(dir, "repos/web") })
	status("parts:    can't be told: ")
	_, redacted, _ = ygg(t, "run", "report", "--redact", id, "--project", dir)
	if !strings.Contains(redacted, "parts:    can't be told\n") || !strings.Contains(redacted, "error:    look in [REDACTED]/repos/web\n") || strings.Contains(redacted, dir) {
		t.Errorf("the evidence is\n%s", redacted)
	}
	if err := os.WriteFile(delivered, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	edit(func(s *run.State) { s.Error = "" })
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
	status("part:     repos/web: delivered\n", "part:     repos/api: building. It was built on repos/web, so merge that first, if it is not merged yet.\n")
}
