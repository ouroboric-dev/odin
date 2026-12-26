package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runview"
)

// The command that the run page starts acts on the stop that it names, and on no later one.
func TestAnAnswerActsOnTheStopThatItExpects(t *testing.T) {
	t.Parallel()
	dir, id := runAtAGate(t)
	if code, out, errOut := ygg(t, "run", "approve", id, "design-gate", "--project", dir); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	stop := func() string {
		t.Helper()
		v, err := runview.Build(run.Dir(dir, id))
		if err != nil || v.Waiting == nil {
			t.Fatalf("the run waits at no stop: %v", err)
		}
		return v.Waiting.Gate + "@" + v.Waiting.Since.Format(time.RFC3339Nano)
	}
	first := stop()
	if code, out, errOut := ygg(t, "run", "reject", id, "spec-gate", "--project", dir, "--expect-stop", first, "--reason", "again"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	second := stop()
	if first == second {
		t.Fatalf("the run did not stop again: %s", second)
	}
	_, since, _ := strings.Cut(second, "@")
	for _, expect := range []string{first, "escalation@" + since, "spec", "spec@noon", ""} {
		for verb, more := range map[string][]string{"approve": nil, "reject": {"--reason", "no"}} {
			before := runFiles(t, run.Dir(dir, id))
			code, out, errOut := ygg(t, append([]string{"run", verb, id, "spec-gate", "--project", dir, "--expect-stop", expect}, more...)...)
			if code != ExitRefused || !strings.Contains(errOut, "stop") {
				t.Errorf("%s of %q: exit %d:\n%s%s", verb, expect, code, out, errOut)
			}
			if runFiles(t, run.Dir(dir, id)) != before {
				t.Errorf("%s of %q changed the run", verb, expect)
			}
		}
	}
	// A run that records no kind of its stop is answered with none.
	state := filepath.Join(run.Dir(dir, id), "run.json")
	was := read(t, state)
	put(t, state, strings.Replace(was, `"pending_gate": "spec"`, `"pending_gate": ""`, 1))
	if s := stop(); s != "@"+since {
		t.Fatalf("the run waits at %q", s)
	}
	if code, _, errOut := ygg(t, "run", "approve", id, "spec-gate", "--project", dir, "--expect-stop", second); code != ExitRefused || !strings.Contains(errOut, "waits at now") {
		t.Errorf("a kind that the run does not record: exit %d: %s", code, errOut)
	}
	if code, _, errOut := ygg(t, "run", "reject", id, "spec-gate", "--project", dir, "--expect-stop", "@"+since, "--reason", " "); code != ExitRefused || strings.Contains(errOut, "stop") {
		t.Errorf("no kind: exit %d: %s", code, errOut)
	}
	put(t, state, was)
	if code, out, errOut := ygg(t, "run", "approve", id, "spec-gate", "--project", dir, "--expect-stop", second); code != ExitStopped {
		t.Errorf("exit %d:\n%s%s", code, out, errOut)
	}
	if now := stop(); now == second {
		t.Errorf("the run still waits at %s", now)
	}
	if _, _, errOut := ygg(t, "run", "approve", "--help"); strings.Contains(errOut, "expect-stop") || !strings.Contains(errOut, "-decisions") {
		t.Errorf("the help of approve:\n%s", errOut)
	}
}

// Between two parts of a plan the command names the approval point, and the run stands at a node. An answer to that stop
// is taken as one, and an answer to another is refused.
func TestAnAnswerBetweenTwoPartsNamesItsStop(t *testing.T) {
	t.Parallel()
	dir, id := runAtAGate(t)
	state := filepath.Join(run.Dir(dir, id), "run.json")
	was := read(t, state)
	now := strings.Replace(was, `"pending_gate": "design"`, `"pending_gate": "part-done"`, 1)
	if now == was {
		t.Fatalf("the run records no such stop:\n%s", was)
	}
	put(t, state, now)
	v, err := runview.Build(run.Dir(dir, id))
	if err != nil || v.Waiting == nil {
		t.Fatalf("the run waits at no stop: %v", err)
	}
	since := v.Waiting.Since.Format(time.RFC3339Nano)
	for expect, another := range map[string]bool{"part-done@" + since: false, "design@" + since: true, "part-done@2026-01-01T00:00:00Z": true} {
		_, _, errOut := ygg(t, "run", "approve", id, "part-done", "--project", dir, "--expect-stop", expect)
		if got := strings.Contains(errOut, "Load the page again"); got != another {
			t.Errorf("%s: refused as another stop is %t, want %t: %s", expect, got, another, errOut)
		}
	}
}
