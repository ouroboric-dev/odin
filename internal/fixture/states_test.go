package fixture

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runview"
)

// waitingContractGate is the first real fixture, from this package's folder.
const waitingContractGate = "../../testdata/impeccable/fixtures/waiting-contract-gate/1"

// genState generates the state of the waiting-contract-gate/1 fixture at now, with its default since, and returns the
// run's folder.
func genState(t *testing.T, state string, now time.Time) (*Template, string) {
	t.Helper()
	tpl, err := Load(waitingContractGate)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := Generate(tpl, state, -1, now, out); err != nil {
		t.Fatal(err)
	}
	return tpl, run.Dir(filepath.Join(out, "proj"), tpl.Run)
}

// viewOf is the run's view as the graph server makes it: one Reader, kept across requests.
func viewOf(t *testing.T, dir string) *schema.RunView {
	t.Helper()
	v, err := runview.NewReader(16).View(dir)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestWaiting generates waiting: the run waits at version-t001's contract gate, whose gate file the view reads, and
// the viewer reads the pack as the one the run pinned.
func TestWaiting(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	_, dir := genState(t, "waiting", now)
	v := viewOf(t, dir)
	const gate = "version-t001-contract-gate"
	if v.Run.State != string(run.StatusStopped) {
		t.Errorf("the run's state is %q; want stopped", v.Run.State)
	}
	if v.Pack.State != "same" {
		t.Errorf("the pack reads as %q (%s); want same", v.Pack.State, v.Pack.Error)
	}
	w := v.Waiting
	switch {
	case w == nil:
		t.Fatal("the view waits at no gate")
	case w.Node != gate || w.Gate != string(gungnir.GatePointerContract) || w.Task != "version-t001":
		t.Errorf("the view waits at %s (%s, task %s); want %s (pointer-contract, task version-t001)", w.Node, w.Gate, w.Task, gate)
	case w.Error != "":
		t.Errorf("the wait's error: %s", w.Error)
	case !strings.Contains(w.Text, "# Approval point "+gate+" (pointer-contract)"):
		t.Errorf("the gate file's text is not the gate's:\n%s", w.Text)
	}
	// The run's last lines, after the gate went pending, are its sandboxes going down.
	if want := now.Add(-(39 * time.Hour)); v.Run.LastEvent == nil || !v.Run.LastEvent.Equal(want) || w.Since.After(want) {
		t.Errorf("the last event at %v, the wait since %v; want the last at now - 1d15h, %v, and the wait from before it",
			v.Run.LastEvent, w.Since, want)
	}
	if len(v.Unplaced) > 0 {
		t.Errorf("names the graph places nowhere: %+v", v.Unplaced)
	}
}

// TestWaitingRoundTrip generates waiting with its default since and captures it again with the same since and last
// visit: the template comes back byte for byte, and capture warns of nothing (design §9.2: capture of a generated
// run gives back the template). The generation's store holds the scripts the run reads, so no --include or --map
// is needed.
func TestWaitingRoundTrip(t *testing.T) {
	tpl, err := Load(waitingContractGate)
	if err != nil {
		t.Fatal(err)
	}
	const state = "waiting"
	out := filepath.Join(t.TempDir(), "out")
	if err := Generate(tpl, state, -1, time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC), out); err != nil {
		t.Fatal(err)
	}
	st := tpl.States[state]
	var warnings strings.Builder
	o := Options{ID: tpl.ID, Version: tpl.Version, Description: tpl.Description, State: state, Since: st.Since,
		LastVisit: st.LastVisit, LastVisitAt: tpl.LastVisits[st.LastVisit], Warn: &warnings}
	fixture := filepath.Join(t.TempDir(), tpl.ID, strconv.Itoa(tpl.Version))
	if err := Capture(filepath.Join(out, "proj"), tpl.Run, filepath.Join(out, "store"), fixture, o); err != nil {
		t.Fatal(err)
	}
	if warnings.Len() > 0 {
		t.Errorf("capture warned:\n%s", warnings.String())
	}
	want, got := fixtureFiles(t, filepath.Join(waitingContractGate, "template")), fixtureFiles(t, filepath.Join(fixture, "template"))
	for p := range want {
		if _, ok := got[p]; !ok {
			t.Errorf("template/%s is not in the capture", p)
		} else if got[p] != want[p] {
			t.Errorf("template/%s differs in the capture", p)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("template/%s is only in the capture", p)
		}
	}
}

// TestMovedOnGate generates moved-on-gate: version-t001 passed its contract gate; version-t002 ran to its own contract
// gate and waits there, and the view reads its gate file. The operator's last look (at-plan-gate) came before
// either.
func TestMovedOnGate(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	_, dir := genState(t, "moved-on-gate", now)
	v := viewOf(t, dir)
	const gate = "version-t002-contract-gate"
	if v.Run.State != string(run.StatusStopped) {
		t.Errorf("the run's state is %q; want stopped", v.Run.State)
	}
	w := v.Waiting
	switch {
	case w == nil:
		t.Fatal("the view waits at no gate")
	case w.Node != gate || w.Gate != string(gungnir.GatePointerContract) || w.Task != "version-t002":
		t.Errorf("the view waits at %s (%s, task %s); want %s (pointer-contract, task version-t002)", w.Node, w.Gate, w.Task, gate)
	case w.Error != "":
		t.Errorf("the wait's error: %s", w.Error)
	case !strings.Contains(w.Text, "# Approval point "+gate+" (pointer-contract)"):
		t.Errorf("the gate file's text is not the gate's:\n%s", w.Text)
	}
	if w.File != "gates/"+gate+"-1.md" {
		t.Errorf("the gate file is %s", w.File)
	}
	if c := v.Run.Current; c == nil || c.ID != gate {
		t.Errorf("the run's current step is %+v; want %s", c, gate)
	}
	if want := now.Add(-(39 * time.Hour)); v.Run.LastEvent == nil || !v.Run.LastEvent.Equal(want) || !w.Since.Equal(want) {
		t.Errorf("the last event at %v, the wait since %v; want both at now - 1d15h, %v", v.Run.LastEvent, w.Since, want)
	}
	status := map[string]string{}
	for _, task := range v.Tasks {
		status[task.Slug] = task.Status
	}
	if status["version-t001"] != string(schema.TaskDone) || status["version-t002"] != string(schema.TaskDoing) {
		t.Errorf("the tasks' statuses: %v; want version-t001 done, version-t002 doing", status)
	}
	if len(v.Unplaced) > 0 {
		t.Errorf("names the graph places nowhere: %+v", v.Unplaced)
	}
	if v.Ledger.Unreadable > 0 {
		t.Errorf("%d unreadable ledger lines", v.Ledger.Unreadable)
	}
	if _, err := ledger.Verify(filepath.Join(dir, "ledger.jsonl"), ledger.Anchor{}); err != nil {
		t.Errorf("the ledger does not verify: %v", err)
	}
	// version-t001's contract gate was approved, after the base run's last line.
	var approved bool
	for _, e := range readEvents(t, dir) {
		if e.Name == gungnir.EventGateApproved && e.Node == "version-t001-contract-gate" {
			approved = true
		}
	}
	if !approved {
		t.Error("no gate_approved line for version-t001-contract-gate")
	}
	s, err := run.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Pending != gate || s.Status != run.StatusStopped {
		t.Errorf("run.json: status %s, pending %s", s.Status, s.Pending)
	}
}

// readEvents reads the run's ledger.
func readEvents(t *testing.T, dir string) []gungnir.Event {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var out []gungnir.Event
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		var e gungnir.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

// signalWriter keeps what is written to it and closes ready at the first write.
type signalWriter struct {
	mu    sync.Mutex
	text  strings.Builder
	ready chan struct{}
}

func (w *signalWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.text.Len() == 0 {
		defer close(w.ready)
	}
	return w.text.Write(p)
}

func (w *signalWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.text.String()
}

// TestStalledHeld generates stalled-2h: with hold on the run's lock the view's run is running, its last event two
// hours old; once hold lets go, it is interrupted.
func TestStalledHeld(t *testing.T) {
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	_, dir := genState(t, "stalled-2h", now)
	if v := viewOf(t, dir); v.Run.State != "interrupted" {
		t.Errorf("with no hold, the run's state is %q; want interrupted", v.Run.State)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &signalWriter{ready: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- Hold(ctx, dir, w) }()
	select {
	case <-w.ready:
	case err := <-done:
		t.Fatalf("Hold ended before it held the lock: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("Hold wrote nothing in 10 s")
	}
	if got, want := w.String(), "holding "+dir+"\n"; got != want {
		t.Errorf("Hold wrote %q; want %q", got, want)
	}
	v := viewOf(t, dir)
	if v.Run.State != string(run.StatusRunning) || v.Run.Lock != "held" {
		t.Errorf("with hold, the run's state is %q, its lock %q; want running, held", v.Run.State, v.Run.Lock)
	}
	if want := now.Add(-2 * time.Hour); v.Run.LastEvent == nil || !v.Run.LastEvent.Equal(want) {
		t.Errorf("the last event at %v; want now - 2h, %v", v.Run.LastEvent, want)
	}
	if v.Waiting != nil {
		t.Errorf("a running run waits at %+v", v.Waiting)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Hold: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Hold did not end in 10 s after its context ended")
	}
	if v := viewOf(t, dir); v.Run.State != "interrupted" {
		t.Errorf("after hold, the run's state is %q; want interrupted", v.Run.State)
	}
}

// TestHoldRefuses refuses a run folder that is not there, and a lock another holder has.
func TestHoldRefuses(t *testing.T) {
	if err := Hold(context.Background(), filepath.Join(t.TempDir(), "gone"), &strings.Builder{}); err == nil {
		t.Error("Hold of a folder that is not there: no error")
	}
	dir := t.TempDir()
	release, err := lock.Take(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var out strings.Builder
	if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Hold(context.Background(), dir, &out); !errors.Is(err, lock.ErrHeld) {
		t.Errorf("Hold of a held lock = %v; want ErrHeld", err)
	}
	if out.Len() > 0 {
		t.Errorf("Hold of a held lock wrote %q", out.String())
	}
}

// addState adds the state "later" to the copy of tiny in dir, with the adds file text and a file of its own, and
// returns the copy.
func addState(t *testing.T, adds string, files map[string]string) string {
	t.Helper()
	dir := copyTiny(t)
	p := filepath.Join(dir, "fixture.yaml")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	more := "  later:\n    since: 1h\n    last_visit: before-design\n    adds: later.jsonl\nlast_visits:"
	data = []byte(strings.Replace(string(data), "last_visits:", more, 1))
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	write := func(rel, text string) {
		p := filepath.Join(dir, "states", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("later.jsonl", adds)
	for rel, text := range files {
		write("later/files/"+rel, text)
	}
	return dir
}

const (
	laterRun   = `{"run": {"status": "stopped", "pending": "design-gate", "pending_gate": "design", "position": 1, "attempts": {"design-gate": 1}, "updated": "@@T+3000@@"}}`
	laterEvent = `{"time":"@@T+3000@@","ygg.run.id":"` + tinyRun + `","ygg.node.id":"design-gate","event":"gate_pending","ygg.attempt":1,"ygg.gate.name":"design-gate","ygg.ref.gate_file":"gates/design-gate-1.md"}`
	laterGate  = "proj/.factory/runs/" + tinyRun + "/gates/design-gate-1.md"
)

// TestAddsApplied generates a state that adds a line to the run, merges into run.json and adds a file: the ledger
// holds the base's lines and then the state's, chained; run.json has the merge; the file is there, its placeholders
// written; and since counts from the state's last line.
func TestAddsApplied(t *testing.T) {
	dir := addState(t, laterRun+"\n"+laterEvent+"\n", map[string]string{laterGate: "# design-gate\n\n- Time: @@T+3000@@\n- Root: @@ROOT@@\n"})
	tpl, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	out := filepath.Join(t.TempDir(), "out")
	if err := Generate(tpl, "later", -1, now, out); err != nil {
		t.Fatal(err)
	}
	rdir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	if _, err := ledger.Verify(filepath.Join(rdir, "ledger.jsonl"), ledger.Anchor{}); err != nil {
		t.Fatalf("the ledger does not verify: %v", err)
	}
	events := readEvents(t, rdir)
	if len(events) != 3 || events[2].Name != gungnir.EventGatePending || !events[2].Time.Equal(now.Add(-time.Hour)) {
		t.Fatalf("the ledger: %+v; want the base's 2 lines and gate_pending at now - 1h", events)
	}
	if want := now.Add(-time.Hour - 3*time.Second); !events[0].Time.Equal(want) {
		t.Errorf("the run started at %v; want %v", events[0].Time, want)
	}
	s, err := run.LoadState(rdir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Status != run.StatusStopped || s.Pending != "design-gate" || s.Position != 1 || s.Attempts["design-gate"] != 1 ||
		s.Attempts["design"] != 1 || !s.Updated.Equal(events[2].Time) {
		t.Errorf("run.json: status %s, pending %s, position %d, attempts %v, updated %v", s.Status, s.Pending, s.Position, s.Attempts, s.Updated)
	}
	if s.Ledger.Seq != 3 {
		t.Errorf("run.json's anchor is at %d; want 3", s.Ledger.Seq)
	}
	gate, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(laterGate)))
	if err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := "# design-gate\n\n- Time: " + stamp(events[2].Time) + "\n- Root: " + abs + "\n"; string(gate) != want {
		t.Errorf("the gate file:\n%s\nwant:\n%s", gate, want)
	}
	// The base state is as it was: no line, no merge and no file of later.
	base := filepath.Join(t.TempDir(), "base")
	if err := Generate(tpl, "stalled", -1, now, base); err != nil {
		t.Fatal(err)
	}
	if n := len(readEvents(t, run.Dir(filepath.Join(base, "proj"), tinyRun))); n != 2 {
		t.Errorf("stalled has %d lines; want 2", n)
	}
	if _, err := os.Stat(filepath.Join(base, filepath.FromSlash(laterGate))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stalled holds later's file: %v", err)
	}
}

// TestLoadRefusesAdds refuses a state's adds and files that would not make a run.
func TestLoadRefusesAdds(t *testing.T) {
	for name, c := range map[string]struct {
		adds  string
		files map[string]string
	}{
		"a line before the base's last":      {adds: strings.Replace(laterEvent, "@@T+3000@@", "@@T+1000@@", 1) + "\n"},
		"a line after the state's last":      {adds: strings.Replace(laterEvent, "@@T+3000@@", "@@T+4000@@", 1) + "\n" + laterEvent + "\n"},
		"a line with seq":                    {adds: strings.Replace(laterEvent, `{"time"`, `{"seq":3,"time"`, 1) + "\n"},
		"a line of another run":              {adds: strings.Replace(laterEvent, tinyRun, "20261201-090000-ffffff", 1) + "\n"},
		"a run line that is not first":       {adds: laterEvent + "\n" + laterRun + "\n"},
		"a run line with another key":        {adds: `{"run": {"status": "stopped"}, "colour": "red"}` + "\n" + laterEvent + "\n"},
		"a merge that breaks run.json":       {adds: `{"run": {"schema": "ygg.run/v9"}}` + "\n" + laterEvent + "\n"},
		"a merge of a field run.json lacks":  {adds: `{"run": {"colour": "red"}}` + "\n" + laterEvent + "\n"},
		"a merge that renames the run":       {adds: `{"run": {"id": "20261201-090000-ffffff"}}` + "\n" + laterEvent + "\n"},
		"an unknown placeholder":             {adds: strings.Replace(laterEvent, `gates/design-gate-1.md`, `@@HOME@@/x.md`, 1) + "\n"},
		"a file the template has":            {adds: laterEvent + "\n", files: map[string]string{"proj/umbrella.yaml": "x\n"}},
		"a file at the run's ledger":         {adds: laterEvent + "\n", files: map[string]string{"proj/.factory/runs/" + tinyRun + "/ledger.jsonl": "x\n"}},
		"a file at visit.json":               {adds: laterEvent + "\n", files: map[string]string{"visit.json": "{}\n"}},
		"a file with an unknown placeholder": {adds: laterEvent + "\n", files: map[string]string{laterGate: "@@HOME@@\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(addState(t, c.adds, c.files))
			if err == nil {
				t.Fatal("Load: no error")
			}
			t.Log(err)
		})
	}
}
