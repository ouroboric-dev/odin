package engine

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/uimeasure"
	"github.com/ouroboric-dev/odin/internal/uipage"
)

// The measured check in the fanout of the UI design (change ui-design-quality, UI-Q07; spec §4.2): the second step of
// a screen, after the structure check. Odin draws the pages of the screen's answer in the render sandbox (renders.go)
// and reads what its rules found. The step decides what a fault does to the screen:
//
//   - a fault of the screen (every fault whose place is not the shell) asks the screen's session again with the
//     reasons, as one attempt of the node;
//   - on the node's last attempt such a screen is kept, with its open findings, which the UI gate shows (the founder,
//     2026-12-07);
//   - a fault that lives only in a shell is no reason for a screen: it stays in the kept manifest, and the ledger
//     says so, and where the verdict of the shell drawn alone is (fanout_shells.go), which is the outline's;
//   - a drawing that fails is no reason for a session: the node fails, the answer stays, and a resume draws again.

// fanoutRenderer is the switch of the rendered check for fanout node n, read before any screen session. A node that
// sets render: skip draws nothing: it gets no renderer, the ledger says so, and the static rules still hold, since
// the structure check runs them. Any other node needs a realm that draws (newRenderer): a run that cannot draw fails
// the node here, with the reason and both ways out.
func fanoutRenderer(r *run.Run, n schema.Node) (*renderer, error) {
	if n.Render == schema.RenderSkip {
		return nil, r.Log(gungnir.Event{Name: gungnir.EventCheckResult, Node: n.ID, Result: "the rendered check is off",
			Note: "the fanout sets render: " + schema.RenderSkip + ": no prototype is drawn, and the static rules still hold"})
	}
	leaves, err := outlineLeaves(r, n)
	if err != nil {
		return nil, &nodeFailure{err}
	}
	d, err := newRenderer(r, n.ID, leaves)
	var cannot *cannotDraw
	switch {
	case errors.As(err, &cannot):
		return nil, &nodeFailure{fmt.Errorf("the prototypes of the screens cannot be drawn: %s. Two ways out: the UI realm's pack.yaml names in leaf.renders "+
			"the check that draws them (the realm needs a sandbox stack, and the run a sandbox), or the fanout sets render: %s, which switches the "+
			"rendered check off and keeps the static rules", cannot.why, schema.RenderSkip)}
	case err != nil:
		return nil, &nodeFailure{err}
	}
	return d, nil
}

// outlineLeaves are the leaves of the spec the outline of fanout node n was written for: the spec among the inputs of
// the node it fans out over, which is the one that said the product has a UI realm (meetsCondition).
func outlineLeaves(r *run.Run, n schema.Node) (*schema.Leaves, error) {
	nodes := r.Nodes()
	if i := slices.IndexFunc(nodes, func(m schema.Node) bool { return m.ID == n.Over }); i >= 0 {
		for _, in := range nodes[i].Input {
			if schema.Contract(r.State.Outputs[in].Contract) != schema.ContractSpec {
				continue
			}
			spec, err := loadOutput[schema.Spec](r, in)
			if err != nil {
				return nil, err
			}
			return &spec.Leaves, nil
		}
	}
	return nil, fmt.Errorf("no input of %s holds the spec that names the leaves, so the realm that draws the prototypes is not known: "+
		"give %s the spec as an input, or set render: %s on the fanout", n.Over, n.Over, schema.RenderSkip)
}

// measuredStep is the measured check of screen, whose answer passed the structure check, and reports whether the
// answer stands. With no renderer (render: skip) it does. Otherwise the pages of the screen are drawn, or the verdict
// that was kept for this answer is read (renderScreen), and the faults of the screen decide: none, and the answer
// stands; some, and the record holds their reasons (FanoutRecord.Measured) for the screen's next session, or, on the
// node's last attempt, as the open findings of a screen that is kept.
//
// The record says the answer is kept (Answered) before the drawing starts, and no longer when the step ends. So a
// drawing that fails twice, a sandbox that does not start and a process that stops leave an answer that a resume
// draws, with no session.
func measuredStep(ctx context.Context, r *run.Run, f *fanout, screen schema.Screen) (bool, error) {
	rec, id := f.rec, screen.ID
	if f.draw == nil {
		delete(rec.Measured, id)
		return true, nil
	}
	key := sessionKey(f.n, id)
	ref := r.State.Outputs[key]
	files, err := uipage.ScreenFiles(r.Setup.Design, sharedBy(f.outline, f.recipes), screen)
	if err != nil { // the structure check passed the screen: this is a shell or a recipe, which no screen session mends
		return false, &nodeFailure{fmt.Errorf("the pages of the screen %s cannot be written to draw them: %w", id, err)}
	}
	states := make([]string, len(screen.States))
	for i, st := range screen.States {
		states[i] = st.ID
	}
	rec.Answered[id] = true
	if err := r.Save(); err != nil {
		return false, err
	}
	res, err := renderScreen(ctx, r, f.draw, renderRequest{Key: key, Attempt: ref.Attempt, Screen: id, States: states, Answer: ref.SHA256, Files: files})
	if err != nil {
		return false, drawingError(err, "the answer is kept, and a resume draws it again")
	}
	delete(rec.Answered, id)

	kept := path.Join(renderPrefix, key, strconv.Itoa(ref.Attempt))
	ev := gungnir.Event{Name: gungnir.EventCheckResult, Node: key, Attempt: ref.Attempt, Realm: f.draw.realm.Name}
	// A fault that lives only in a shell is the outline's, not the screen's: the screen is not asked for it. The shell
	// was measured alone before this session, and that verdict is the one the outline's session and the UI gate read.
	if shell := res.ofShell(); len(shell) > 0 {
		note := ev
		note.Result = fmt.Sprintf("%s: %s of the shell is no reason for the screen", f.draw.check, countOf(len(shell), "fault"))
		note.Note = shellNote(f, screen, shell, kept)
		if err := r.Log(note); err != nil {
			return false, err
		}
	}
	reasons := uimeasure.Reasons(res.ofScreen())
	if len(reasons) == 0 {
		delete(rec.Measured, id)
		return true, nil
	}
	rec.Measured[id] = run.Measured{Reasons: reasons, Pictures: kept}
	if !f.last {
		return false, nil // the next round asks the screen's session again, with the reasons
	}
	ev.Result = fmt.Sprintf("%s: the screen is kept with %s", f.draw.check, countOf(len(res.ofScreen()), "open finding"))
	ev.Note = "this was the last attempt of " + f.n.ID + ": the UI gate shows them, and the pictures are in " + kept
	return true, r.Log(ev)
}

// countOf is n things, in words: "1 fault", "2 faults".
func countOf(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return strconv.Itoa(n) + " " + thing + "s"
}

// drawingError is what the node does with an error of the drawing of a screen, or of a shell drawn alone. A drawing
// that failed twice, and a run that cannot draw after all, fail the node, and no session is asked again for it: then
// says what a resume does. A screen's answer is kept, so a resume draws again and asks no session. A sandbox that did
// not start, a broken hardening rule and a run that was interrupted are already what the engine reads. Anything else
// is an error of Odin's own, and stays as it is.
func drawingError(err error, then string) error {
	var (
		failed *nodeFailure
		stop   *hardStop
		twice  *drawFailed
		cannot *cannotDraw
	)
	switch {
	case errors.As(err, &failed), errors.As(err, &stop):
		return err
	case errors.As(err, &twice):
		return &nodeFailure{fmt.Errorf("%w; no session is asked again for it: %s", err, then)}
	case errors.As(err, &cannot), errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return &nodeFailure{err}
	}
	return err
}

// measuredSection is what the next session of screen id is told when the measured check found faults of its answer:
// the heading of every answer that could not be used, a sentence of the check's own, and one reason for each fault,
// as its text (mdsafe: a reason names an element by the words of the session's own markup).
func measuredSection(id string, reasons []string) string {
	return "## Your answer could not be used\n\n" + measuredFaults("The screen "+mdsafe.Line(id), reasons) + mendEveryFault(schema.ContractUIScreen)
}

// measuredFaults is the sentence of the measured check on what was drawn, a screen or a shell, and one reason for
// each fault, as its text.
func measuredFaults(drawn string, reasons []string) string {
	widths := make([]string, len(schema.ReviewWidths()))
	for i, w := range schema.ReviewWidths() {
		widths[i] = strconv.Itoa(w)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s was drawn at %s pixels, and these faults were measured:\n\n", drawn, strings.Join(widths, " and "))
	for _, reason := range reasons {
		b.WriteString("- " + mdsafe.Item(reason, 2) + "\n")
	}
	return b.String() + "\n"
}

// mendEveryFault is the last sentence of a session that is asked again for measured faults: how to hand back its
// document of contract c.
func mendEveryFault(c schema.Contract) string {
	return fmt.Sprintf("Mend every fault and hand back the whole `%s` document again: through the tool `submit`, or, if you do not "+
		"have it, as your final answer, which is then exactly one JSON document, bare or in one code fence, and nothing else.\n", c)
}
