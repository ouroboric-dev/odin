package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/gate/uireview"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/uipage"
)

// The UI gate (spec §7.1): the run stops after the UI design, before its publication and the plan. ygg run review shows
// the owner the prototypes and saves her choices in the run's gate folder, as the page's own state
// (gates/<gate>-<n>.choices.json) and as the decisions file (gates/<gate>-<n>.decisions.json) that ygg run approve or
// ygg run reject reads. The folder is the run's: no sandbox mounts it. Saving approves nothing.

// savedFile is the path, relative to the run folder, of what the review of attempt n of gate keeps, by its kind:
// choices or decisions.
func savedFile(gate string, n int, kind string) string {
	return filepath.Join("gates", fmt.Sprintf("%s-%d.%s.json", gate, n, kind))
}

// savedChoices is the page's state as it is kept: the choices, and the design they were made on.
type savedChoices struct {
	Design  string           `json:"design"` // the SHA-256 of the UI design's kept output
	Choices uireview.Choices `json:"choices"`
}

// maxChoicesFile bounds the file of the page's state, which holds what a save of at most 64 KiB sent.
const maxChoicesFile = 256 << 10

// UIReview is the review of the UI gate a run is stopped at, and where its choices are kept. It holds no lock on the
// run: a save takes it, and keeps nothing when the run has moved on.
type UIReview struct {
	uireview.Review
	dir    string // the run folder
	design string // the SHA-256 of the UI design's kept output
}

// OpenUIReview opens the review of run id of project at gate, which must be the UI gate the run waits at. It reads the
// design waiting there, the run's design input and what it read of the earlier designs, each as Odin kept it, and
// changes nothing.
func OpenUIReview(project, id, gate string) (*UIReview, error) {
	if !run.ValidID(id) {
		return nil, fmt.Errorf("%q is not a run id", id)
	}
	project, err := filepath.Abs(project)
	if err != nil {
		return nil, err
	}
	dir := run.Dir(project, id)
	s, err := run.LoadStateToRead(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no run %s in %s", id, project)
	}
	if err != nil {
		return nil, err
	}
	if err := waitsForReview(s, gate); err != nil {
		return nil, err
	}
	in, err := design.Load(run.DesignDir(project))
	if err != nil {
		return nil, err
	}
	if in.SHA256 != s.DesignSHA256 {
		return nil, fmt.Errorf("the design input changed since the run started (%s); start a new run", run.DesignDir(project))
	}
	r := &run.Run{Project: project, Dir: dir, State: s}
	u, err := loadOutput[schema.UI](r, s.Reviewing)
	if err != nil {
		return nil, err
	}
	if u.Blocked != nil {
		return nil, fmt.Errorf("%s designed nothing to review: it is blocked, and %s says why; ygg run approve goes on to its publication, which stops for what the stage lacks, and ygg run reject designs again", s.Reviewing, filepath.Join(dir, "gates"))
	}
	compared, err := compareEarlier(r, u)
	if err != nil {
		return nil, err
	}
	seen := ""
	if s.Stop != nil {
		seen = s.Stop.Code
	}
	return &UIReview{Review: uireview.Review{Run: s.ID, Gate: gate, Seen: seen, Round: s.Attempts[gate], UI: u, Input: in, Compared: compared,
		Measured: openFindings(s, s.Reviewing), Shells: openShells(s, s.Reviewing)}, dir: dir, design: s.Outputs[s.Reviewing].SHA256}, nil
}

// openShells are, by shell name, the open findings of the measured check on the shells of the design of node, each
// drawn alone, with the folder of the pictures (spec §7.1). nil when there is none.
func openShells(s *run.State, node string) map[string]uireview.ShellFindings {
	var out map[string]uireview.ShellFindings
	for name, m := range s.MeasuredShells[node] {
		if len(m.Reasons) == 0 {
			continue
		}
		if out == nil {
			out = map[string]uireview.ShellFindings{}
		}
		out[name] = uireview.ShellFindings{Reasons: m.Reasons, Pictures: m.Pictures}
	}
	return out
}

// openFindings are, by screen id, the open findings of the measured check on the design of node: the reasons of each
// screen the fanout kept with faults on its last attempt (spec §7.1). nil when there is none.
func openFindings(s *run.State, node string) map[string][]string {
	var out map[string][]string
	for id, m := range s.Measured[node] {
		if len(m.Reasons) == 0 {
			continue
		}
		if out == nil {
			out = map[string][]string{}
		}
		out[id] = m.Reasons
	}
	return out
}

// waitsForReview refuses a run that is not stopped at the UI gate gate.
func waitsForReview(s *run.State, gate string) error {
	switch {
	case s.Status != run.StatusStopped || s.Pending == "":
		return fmt.Errorf("run %s isn't waiting at an approval point", s.ID)
	case s.Pending != gate:
		return fmt.Errorf("run %s is waiting at %s, not %s", s.ID, s.Pending, gate)
	case s.PendingGate != gungnir.GateUI || s.Reviewing == "":
		return fmt.Errorf("%s is the approval point %s, which has no review page: only the ui approval point has one", gate, s.PendingGate)
	}
	return nil
}

// Saved is the choices kept on this design, or nil before any.
func (u *UIReview) Saved() (*uireview.Choices, error) {
	data, ok, err := readGateFile(u.dir, savedFile(u.Gate, u.Round, "choices"), maxChoicesFile)
	if err != nil || !ok {
		return nil, err
	}
	var kept savedChoices
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&kept); err != nil {
		return nil, fmt.Errorf("the choices kept in %s: %w", savedFile(u.Gate, u.Round, "choices"), err)
	}
	if kept.Design != u.design {
		return nil, nil
	}
	return &kept.Choices, nil
}

// Save keeps the choices c: the decisions file ygg run approve or ygg run reject reads, and the page's state. It holds the
// run's lock while it writes, and writes nothing when the design no longer waits at the gate (uireview.ErrStale).
func (u *UIReview) Save(c uireview.Choices) (uireview.Saved, error) {
	var none uireview.Saved
	d, err := uireview.Decisions(u.UI, u.Round, c)
	if err != nil {
		return none, err
	}
	unlock, err := run.Lock(u.dir)
	if err != nil {
		return none, err
	}
	defer unlock()
	// It reads run.json and never saves it: the choices go to the gate's files.
	s, err := run.LoadStateToRead(u.dir)
	if err != nil {
		return none, err
	}
	if waitsForReview(s, u.Gate) != nil || s.Attempts[u.Gate] != u.Round || s.Outputs[s.Reviewing].SHA256 != u.design {
		return none, uireview.ErrStale
	}
	rel := savedFile(u.Gate, u.Round, "decisions")
	if err := writeGateJSON(u.dir, rel, d); err != nil {
		return none, err
	}
	if err := writeGateJSON(u.dir, savedFile(u.Gate, u.Round, "choices"), savedChoices{Design: u.design, Choices: c}); err != nil {
		return none, err
	}
	return uireview.Saved{Path: filepath.Join(u.dir, rel), Decisions: d}, nil
}

// SavedDecisions is the decisions file the review of the UI gate gate saved, for the run waiting there, with its path.
// ok is false at any other stop, and when nothing was saved on the design waiting there.
func SavedDecisions(r *run.Run, gate string) (d schema.Decisions, path string, ok bool, err error) {
	s := r.State
	if waitsForReview(s, gate) != nil {
		return d, "", false, nil
	}
	rel := savedFile(gate, s.Attempts[gate], "decisions")
	path = filepath.Join(r.Dir, rel)
	if err := noSymlinks(r.Dir, path); err != nil {
		return d, path, false, err
	}
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return d, "", false, nil
	}
	if d, err = ReadDecisions(path); err != nil {
		return d, path, false, err
	}
	return d, path, true, nil
}

// readGateFile reads the file at rel of the run folder dir, a regular file reached through no link; ok is false when
// there is none.
func readGateFile(dir, rel string, limit int64) (data []byte, ok bool, err error) {
	path := filepath.Join(dir, rel)
	if err := noSymlinks(dir, path); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return nil, false, fmt.Errorf("%s is not a regular file", path)
	}
	data, err = io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, false, errors.Join(fmt.Errorf("%s is not a file ygg wrote", path), err)
	}
	return data, true, nil
}

// writeGateJSON writes v as JSON at rel of the run folder dir, through no link, replacing what is there at once.
func writeGateJSON(dir, rel string, v any) error {
	path := filepath.Join(dir, rel)
	if err := noSymlinks(dir, path); err != nil {
		return err
	}
	data, err := uireview.Encode(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// clearSaved removes what stands where the review of attempt n of gate saves: nothing there before the gate is
// reached is the owner's.
func clearSaved(r *run.Run, gate string, n int) error {
	for _, kind := range []string{"choices", "decisions"} {
		path := filepath.Join(r.Dir, savedFile(gate, n, kind))
		if err := noSymlinks(r.Dir, filepath.Dir(path)); err != nil {
			return &nodeFailure{err}
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return &nodeFailure{err}
		}
	}
	return nil
}

// uiScreensSection is what the gate file of the UI gate shows of the design of node: its screens, each with its brief,
// the name of its shell and its states with their kinds, or why there is none, and what it keeps and changes of the
// earlier designs, when there are any: an owner may approve from the file alone. A requirement is shown for a failure
// state only, and a screen of a design written before the brief shows none. A screen that was kept with open findings
// of the measured check is marked before its prototype, with each finding as its text and the folder of the pictures
// of that drawing; a screen with none shows nothing of it.
//
// Before the screens it names the shells of the design, once: each with the screens it is written around. A shell
// that was kept with open findings of the measured check, drawn alone, is marked there, in the same way, and on no
// screen.
func uiScreensSection(r *run.Run, node string) (string, error) {
	u, err := loadOutput[schema.UI](r, node)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if len(u.Shells) > 0 {
		b.WriteString("\n## Shells of the UI design\n\n")
	}
	for _, sh := range u.Shells {
		var around []string
		for _, s := range u.Screens {
			if s.Shell == sh.Name {
				around = append(around, mdsafe.Line(s.ID))
			}
		}
		if len(around) == 0 {
			around = []string{"no screen"}
		}
		b.WriteString("- " + mdsafe.Line(sh.Name) + ": around " + strings.Join(around, ", ") + "\n")
		if open := r.State.MeasuredShells[node][sh.Name]; len(open.Reasons) > 0 {
			b.WriteString("  - OPEN FINDINGS of the measured check, " + strconv.Itoa(len(open.Reasons)) + ": the shell was drawn alone, and the outline was kept with them. " +
				"The pictures of that drawing are in " + mdsafe.Line(open.Pictures) + ".\n")
			for _, reason := range open.Reasons {
				b.WriteString("    - " + mdsafe.Item(reason, 6) + "\n")
			}
		}
	}
	b.WriteString("\n## Screens of the UI design\n\n")
	if u.Blocked != nil {
		b.WriteString(mdsafe.Text("The UI design is blocked: "+u.Blocked.Reason) + "\n\n")
	}
	if len(u.Screens) == 0 {
		b.WriteString("None.\n")
	}
	for _, s := range u.Screens {
		b.WriteString("- " + mdsafe.Item(mdsafe.After(mdsafe.Line(s.ID)+": ", s.Purpose), 2) + "\n")
		if open := r.State.Measured[node][s.ID]; len(open.Reasons) > 0 {
			b.WriteString("  - OPEN FINDINGS of the measured check, " + strconv.Itoa(len(open.Reasons)) + ": the screen was kept with them on the last attempt of its design. " +
				"The pictures of that drawing are in " + mdsafe.Line(open.Pictures) + ".\n")
			for _, reason := range open.Reasons {
				b.WriteString("    - " + mdsafe.Item(reason, 6) + "\n")
			}
		}
		b.WriteString("  - address " + mdsafe.Line(s.Address) + ", prototype " + mdsafe.Line("ui/"+s.ID+".html") + "\n")
		if s.FirstRead != "" || s.Density != "" || s.Shell != "" {
			action, shell := "primary action: none", "no shell"
			if s.PrimaryAction != "" {
				action = mdsafe.Item(mdsafe.After("primary action: ", s.PrimaryAction), 4)
			}
			if s.Shell != "" {
				shell = "shell " + mdsafe.Line(s.Shell)
			}
			b.WriteString("  - " + mdsafe.Item(mdsafe.After("first read: ", s.FirstRead), 4) + "\n  - " + action + "\n" +
				"  - density " + mdsafe.Line(s.Density) + ", " + shell + "\n")
		}
		for _, st := range s.States {
			kind := schema.StateFailure // a state with no kind is one, as a design written before the kinds holds it
			if !st.IsFailure() {
				kind = mdsafe.Line(st.Kind)
			}
			state := mdsafe.Line(st.ID) + " (" + mdsafe.Line(st.Name) + "), " + kind + ", prototype " + mdsafe.Line("ui/"+uipage.StatePage(s.ID, st.ID))
			if st.IsFailure() {
				state = mdsafe.Item(mdsafe.After(state+": ", st.Requirement), 4)
			}
			b.WriteString("  - state " + state + "\n")
		}
	}
	compared, err := compareEarlier(r, u)
	if err != nil {
		return "", err
	}
	if compared != nil {
		b.WriteString("\n## Compared with the earlier designs\n\n" + compared.Markdown())
	}
	return b.String(), nil
}

// ownerChoices is what a person gave at the UI gates that review the design of node: ui.md says it.
func ownerChoices(r *run.Run, node string) schema.Decisions {
	var out schema.Decisions
	for _, n := range r.Nodes() {
		if n.Kind != schema.KindGate || n.Gate != gungnir.GateUI || designOf(r, n) != node {
			continue
		}
		if i := slices.IndexFunc(r.State.Decisions, func(g run.GateDecisions) bool { return g.Gate == n.ID }); i >= 0 {
			out.Decisions = append(out.Decisions, r.State.Decisions[i].Decisions.Decisions...)
			out.Answers = append(out.Answers, r.State.Decisions[i].Decisions.Answers...)
		}
	}
	return out
}
