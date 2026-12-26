package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
)

// specsFinding is the spec reviewer's report with its one finding, a major one, open.
const specsFinding = `    - result: { status: ok, report: [ { id: spec-1, source: spec, severity: major, location: "build.txt:1", claim: "build.txt says less than the brief asks", status: open } ] }
`

// heldLoop is a loop that gives up with two findings open: the spec reviewer holds spec-1 in the two attempts whose
// work passes the check, and the third attempt's work fails the check, which raises check-unit-result. The fourth
// session of each is what a rejection that sends the work back runs: work that passes, and spec-1 once more.
const heldLoop = `steps:
  build:
    - actions: [ { write: { path: build.txt, content: "done\n" } } ]
      result: { status: ok, output: '{"summary": "done"}' }
    - actions: [ { write: { path: build.txt, content: "done again\n" } } ]
      result: { status: ok, output: '{"summary": "done"}' }
    - actions: [ { write: { path: build.txt, content: "todo\n" } } ]
      result: { status: ok, output: '{"summary": "done"}' }
    - actions: [ { write: { path: build.txt, content: "done for good\n" } } ]
      result: { status: ok, output: '{"summary": "done"}' }
  build-spec:
` + specsFinding + specsFinding + specsFinding + `  build-quality:
    - result: { status: ok, report: [] }
    - result: { status: ok, report: [] }
    - result: { status: ok, report: [] }
`

// Change review-loop, §4.6: ygg run reject --overrule is refused, and changes nothing, without --reason, with a
// decisions file, for an id that is not an open finding of the loop and for a finding of a check. The run's state
// file and its ledger are, byte for byte, what they were. With a reason and a reviewer's open finding it is taken:
// the loop goes on and passes though the reviewer repeats the finding, and status and the report list it apart.
func TestRejectOverruleIsRefusedWithNothingChangedUnlessItNamesAReviewersOpenFinding(t *testing.T) {
	t.Parallel()
	dir, config, realm := loopProject(t, heldLoop, "")
	code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", dir, "--config", config, "--graph", realm, "--mode", "key-points", "--brief", writeFile(t, "brief.md", "Write build.txt.\n"))
	id := runID(t, dir)
	if code != ExitStopped || !strings.Contains(out, "stopped at approval point build") {
		t.Fatalf("run: exit %d:\n%s%s\nwant a stop at the loop that gave up", code, out, errOut)
	}
	if s, _ := run.LoadState(run.Dir(dir, id)); s.Loops["build"] == nil || len(s.Loops["build"].State.Book.Open()) != 2 {
		t.Fatalf("the loop that gave up does not hold spec-1 and check-unit-result open: %+v", s.Loops["build"])
	}
	read := func() (string, string) {
		t.Helper()
		state, err := os.ReadFile(filepath.Join(run.Dir(dir, id), "run.json"))
		if err != nil {
			t.Fatal(err)
		}
		ledger, err := os.ReadFile(filepath.Join(run.Dir(dir, id), "ledger.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return string(state), string(ledger)
	}
	state, ledger := read()
	const reason = "The brief asks for no more than this sentence."
	decisions := writeFile(t, "reject.yaml", "schema: ygg.decisions/v1\nreason: "+reason+"\n")
	refusals := map[string]struct {
		args []string
		want string
	}{
		"without --reason":             {[]string{"--overrule", "spec-1"}, "--overrule needs --reason: the reason is the proof of each finding it overrules"},
		"with a decisions file":        {[]string{"--decisions", decisions, "--overrule", "spec-1"}, "--overrule goes with --reason, not with --decisions"},
		"an unknown id":                {[]string{"--reason", reason, "--overrule", "spec-9"}, "spec-9 is not an open finding of the loop build"},
		"a check's finding":            {[]string{"--reason", reason, "--overrule", "check-unit-result"}, "check-unit-result is a finding of the check unit: a person's reason can't overrule a check"},
		"a good id and a check's":      {[]string{"--reason", reason, "--overrule", "spec-1,check-unit-result"}, "check-unit-result is a finding of the check unit"},
		"a good id and an unknown one": {[]string{"--reason", reason, "--overrule", "spec-1, quality-1"}, "quality-1 is not an open finding of the loop build"},
		"an empty id":                  {[]string{"--reason", reason, "--overrule", "spec-1,"}, "--overrule takes finding ids with commas between them, and one of these is empty"},
		"no id":                        {[]string{"--reason", reason, "--overrule", ""}, "--overrule takes finding ids with commas between them, and one of these is empty"},
	}
	for name, c := range refusals {
		code, out, errOut := ygg(t, append([]string{"run", "reject", id, "build", "--project", dir}, c.args...)...)
		if code != ExitRefused || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: exit %d:\n%s%s\nwant a refusal that says %q", name, code, out, errOut, c.want)
		}
		if s, l := read(); s != state {
			t.Errorf("%s: the refused rejection changed run.json", name)
		} else if l != ledger {
			t.Errorf("%s: the refused rejection wrote to the ledger:\n%s", name, strings.TrimPrefix(l, ledger))
		}
	}

	code, out, errOut = ygg(t, "run", "reject", id, "build", "--project", dir, "--reason", reason, "--overrule", "spec-1")
	if code != ExitDone || !strings.Contains(out, "is done") {
		t.Fatalf("reject --overrule: exit %d:\n%s%s\nwant the loop to pass, though the reviewer repeats spec-1", code, out, errOut)
	}
	s, err := run.LoadState(run.Dir(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	if f := s.Loops["build"].State.Book.Records["spec-1"]; f.Status != gungnir.FindingOverruled || !f.OverruledByPerson || f.OverruledBy != "" || !strings.Contains(f.Proof, reason) {
		t.Errorf("spec-1 = %+v; want it overruled by a person, with the reason as its proof", f)
	}
	_, after := read()
	for _, want := range []string{`"event":"gate_rejected"`, `"event":"finding_overruled"`, `"ygg.finding.id":"spec-1"`, "overruled by a person: build.txt:1: build.txt says less than the brief asks"} {
		if !strings.Contains(strings.TrimPrefix(after, ledger), want) {
			t.Errorf("the ledger after the rejection lacks %q", want)
		}
	}
	code, out, _ = ygg(t, "view", "status", id, "--project", dir)
	for _, want := range []string{"overruled by a person: build: spec-1 (major, from spec) at build.txt:1", "reviewer's claim: build.txt says less than the brief asks",
		"A person overruled it: " + reason} {
		if code != ExitDone || !strings.Contains(out, want) {
			t.Errorf("status: exit %d, and it lacks %q:\n%s", code, want, out)
		}
	}
	if strings.Contains(out, "\noverruled: ") {
		t.Errorf("status lists a person's overruling among those of a check:\n%s", out)
	}
	// What a reviewer wrote stays on its line, and so does a person's reason.
	r := s.Loops["build"].State.Book.Records["spec-1"]
	was := *r
	const foreign = "said\noverruled: said\x1b[2J"
	r.Claim, r.Proof, r.Location = foreign, foreign, foreign
	odd := s.Leaves
	s.Leaves = map[string]run.LeafRecord{foreign: {Branch: foreign, Realm: foreign}}
	if err := s.Save(run.Dir(dir, id)); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := ygg(t, "view", "status", id, "--project", dir); strings.Count(out, `said\noverruled: said\x1b[2J`) != 6 || strings.Contains(out, "\x1b") {
		t.Errorf("a text of a session is not shown on its line:\n%s", out)
	}
	*r, s.Leaves = was, odd
	if err := s.Save(run.Dir(dir, id)); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := ygg(t, "run", "report", id, "--project", dir); code != ExitDone {
		t.Fatalf("report: exit %d:\n%s%s", code, out, errOut)
	}
	report, _ := os.ReadFile(filepath.Join(run.Dir(dir, id), "report.md"))
	for _, want := range []string{"## Findings a person overruled", "spec-1", "The person's reason"} {
		if !strings.Contains(string(report), want) {
			t.Errorf("the report lacks %q:\n%s", want, report)
		}
	}
	if strings.Contains(string(report), "## Findings a dispute overruled") {
		t.Errorf("the report lists a person's overruling as a dispute's:\n%s", report)
	}
	if code, out, _ := ygg(t, "view", "metrics", id, "--project", dir); code != ExitDone || !strings.Contains(out, "1 rejections") || !strings.Contains(out, "overruled 1") {
		t.Errorf("metrics: exit %d; want the rejection and the overruling counted:\n%s", code, out)
	}
}
