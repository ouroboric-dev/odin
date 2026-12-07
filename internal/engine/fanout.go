package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The fanout node (change ui-design-per-screen, UI-D04; spec §4.2): its one scratch agent runs once for each screen
// of an earlier node's outline, one at a time or parallel at once (fanout_parallel.go), and Odin joins the answers
// into the node's output (joinUI). Each session has a workspace, ledger lines, usage and retries of its own, under
// the session key <body id>-<screen id>.
// An answer is kept as the output of its session; the node's record in run.json says which answers stand, so a
// resume asks only the screens with none.
//
// An answer stands when it passed the steps of its screen (change ui-design-quality, spec §4.2), which run when the
// answer comes and not at the join: the structure check (checkStructure), then the measured check (measuredStep in
// fanout_render.go), and then the review, which is not built yet (stepsAfterStructure). A step that refuses the answer
// sends the screen's session back with the reasons in the next round, as one attempt of the node, and the other
// screens are not asked again. On the node's last attempt the two steps differ: a screen the structure check refuses
// fails the node, and a screen with only measured faults is kept, with its open findings. The join still checks the
// whole design.
//
// Before any screen session the node reads the verdict of each shell of the outline, drawn alone (fanout_shells.go).
// A fault of a shell is the outline's: no screen is asked for it, and its open findings go to the UI gate.

// fanout is one run of a fanout node: what the sessions of its screens share.
type fanout struct {
	n       schema.Node
	outline schema.UIOutline
	recipes schema.UIRecipes
	rec     *run.FanoutRecord // the node's record in run.json
	// refused is, by screen id, what a step of the screen refused of the last answer of its session in this round. The
	// record holds the same as the sentence for the next session (Why); this is for the node's failure, when the
	// attempts are used.
	refused map[string][]joinProblem
	draw    *renderer // what draws the screens for the measured check; nil when the fanout sets render: skip
	last    bool      // this round is the node's last attempt: a screen with only measured faults is kept
	// outlineAttempt is the attempt of the outline's output: it names the kept folders of the outline's shells, each
	// drawn alone.
	outlineAttempt int
}

// sessionKey names the session of the body of fanout node n that designs item id.
func sessionKey(n schema.Node, id string) string { return n.Body[0].ID + "-" + id }

// runFanout runs fanout node n. A screen whose answer a step of the screen or the join refuses is asked again alone,
// with the reasons, until the node's attempts are used (the node's Attempts: the sessions of one screen in one run of
// the node); a screen that answers blocked stops the node for a person, who is named it. The rendered check is on
// unless the node sets render: skip, and a run that cannot draw then stops before any screen session
// (fanoutRenderer).
func runFanout(ctx context.Context, r *run.Run, n schema.Node) error {
	s := r.State
	if skipped(r, n.Over) { // the outline did not run: the product has no UI realm
		delete(s.Outputs, n.ID)
		delete(s.Fanouts, n.ID)
		delete(s.Measured, n.ID)
		delete(s.MeasuredShells, n.ID)
		return skip(r, n, noUIRealm)
	}
	if len(n.Body) != 1 {
		return &nodeFailure{fmt.Errorf("node %s: a fanout runs one body node", n.ID)}
	}
	body := n.Body[0]
	over, ok := s.Outputs[n.Over]
	if !ok || schema.Contract(over.Contract) != schema.ContractUIOutline {
		return &nodeFailure{fmt.Errorf("node %s fans out over the screens of %s, which has no %s kept in this run", n.ID, n.Over, schema.ContractUIOutline)}
	}
	if schema.Contract(n.Assemble) != schema.ContractUI {
		return &nodeFailure{fmt.Errorf("node %s assembles %s, which this Odin cannot join", n.ID, n.Assemble)}
	}
	outline, err := loadOutput[schema.UIOutline](r, n.Over)
	if err != nil {
		return &nodeFailure{err}
	}
	if outline.Blocked != nil {
		return &nodeFailure{fmt.Errorf("node %s: %s is blocked: %s", n.ID, n.Over, outline.Blocked.Reason)}
	}
	if len(outline.Screens) == 0 {
		return &nodeFailure{fmt.Errorf("node %s: the outline %s lists no screen, so there is nothing to fan out over", n.ID, n.Over)}
	}
	recipesNode := slices.IndexFunc(body.Input, func(in string) bool { return schema.Contract(s.Outputs[in].Contract) == schema.ContractUIRecipes })
	if recipesNode < 0 {
		return &nodeFailure{fmt.Errorf("node %s: no input of %s holds the recipes (%s) that the join needs", n.ID, body.ID, schema.ContractUIRecipes)}
	}
	recipesName := body.Input[recipesNode]
	recipes, err := loadOutput[schema.UIRecipes](r, recipesName)
	if err != nil {
		return &nodeFailure{err}
	}
	if r.Setup.Design == nil {
		return &nodeFailure{fmt.Errorf("node %s joins a UI design, and the run has no design input to check it against", n.ID)}
	}
	// The outline's own session was held to this already (verifyOutline). A shell is on the page of every screen that
	// names it, so no screen session could mend one: none starts.
	if err := checkShells(r, outline); err != nil {
		return &nodeFailure{fmt.Errorf("node %s: the outline %s holds a shell the design input refuses: %w", n.ID, n.Over, err)}
	}
	// The switch of the rendered check, before any screen session too: a run that cannot draw stops here.
	draw, err := fanoutRenderer(r, n)
	if err != nil {
		return err
	}
	// Each shell has its verdict before any screen session too: the one the outline's node kept, or a drawing made
	// here. A fault is the outline's, and asks no screen: the node goes on, and hands the open findings to the gate.
	shells, err := fanoutShells(ctx, r, n, draw, outline, over.Attempt)
	if err != nil {
		return err
	}
	attempt, err := startAttempt(r, n)
	if err != nil {
		return err
	}

	// The answers that stand are the ones of this outline and these recipes, kept by an earlier try of this run of the
	// node. A run of the node that finished left no record, so a run of it again, as a rejection asks, starts with none.
	basis := over.SHA256 + "+" + s.Outputs[recipesName].SHA256
	rec := s.Fanouts[n.ID]
	if rec == nil || rec.Basis != basis {
		rec = &run.FanoutRecord{Basis: basis}
	}
	if rec.Done == nil {
		rec.Done = map[string]bool{}
	}
	if rec.Why == nil {
		rec.Why = map[string]string{}
	}
	if rec.Answered == nil { // a record written before the measured check has neither
		rec.Answered = map[string]bool{}
	}
	if rec.Measured == nil {
		rec.Measured = run.OpenFindings{}
	}
	rec.Blocked = "" // a person answered it, or this is a resume
	if s.Fanouts == nil {
		s.Fanouts = map[string]*run.FanoutRecord{}
	}
	s.Fanouts[n.ID] = rec
	if err := r.Save(); err != nil {
		return err
	}

	f := &fanout{n: n, outline: outline, recipes: recipes, rec: rec, refused: map[string][]joinProblem{}, draw: draw, outlineAttempt: over.Attempt}
	for round := 1; ; round++ {
		f.last = round >= n.Attempts
		ids := make([]string, len(outline.Screens))
		for i, sc := range outline.Screens {
			ids[i] = sc.ID
		}
		if err := askScreens(ctx, r, f, ids); err != nil {
			return err
		}
		// A screen with no answer that stands is asked again before any join: the structure check refused its answer,
		// the measured check found a fault of the screen, or the answer is for another screen.
		var refused []joinProblem
		var measured, other []string
		for _, sc := range outline.Screens {
			switch {
			case rec.Done[sc.ID]:
			case len(f.refused[sc.ID]) > 0:
				refused = append(refused, f.refused[sc.ID]...)
			case len(rec.Measured[sc.ID].Reasons) > 0:
				measured = append(measured, sc.ID)
			default:
				other = append(other, sc.ID)
			}
		}
		var failed []error // why the node fails if this was its last attempt
		if len(refused) > 0 {
			failed = append(failed, &joinError{refused})
		}
		if len(measured) > 0 { // never on the last attempt: there such a screen is kept
			failed = append(failed, fmt.Errorf("the measured check found faults of %s", strings.Join(measured, ", ")))
		}
		if len(other) > 0 {
			failed = append(failed, fmt.Errorf("the answers for %s are not for the screen asked", strings.Join(other, ", ")))
		}
		if len(failed) == 0 { // every screen has an answer that stands
			var parts []schema.UIScreen
			for _, sc := range outline.Screens {
				part, err := loadOutput[schema.UIScreen](r, sessionKey(n, sc.ID))
				if err != nil {
					return &nodeFailure{err}
				}
				parts = append(parts, part)
			}
			u, joinErr := joinUI(outline, recipes, parts, r.Setup.Design)
			if joinErr == nil {
				return finishFanout(r, n, u, len(parts), attempt, shells)
			}
			var je *joinError
			if !errors.As(joinErr, &je) || len(je.screens()) == 0 {
				return &nodeFailure{joinErr} // the whole design, not a screen, is wrong: no session can mend it alone
			}
			for _, id := range je.screens() {
				delete(rec.Done, id)
				rec.Why[id] = joinReason(je, id)
			}
			failed = []error{joinErr}
		}
		if err := r.Save(); err != nil {
			return err
		}
		if round >= n.Attempts {
			err := failed[0]
			for _, more := range failed[1:] {
				err = fmt.Errorf("%w; %w", err, more)
			}
			return &nodeFailure{fmt.Errorf("after %d tries: %w", round, err)}
		}
	}
}

// keptScreen reports whether the kept answer of the session key can be read: a file that is gone or changed is asked
// for again, not trusted.
func keptScreen(r *run.Run, key string) bool {
	_, err := loadOutput[schema.UIScreen](r, key)
	return err == nil
}

// joinReason is what the join said about screen id, for its next session.
func joinReason(je *joinError, id string) string {
	var rules []string
	for _, p := range je.problems {
		if p.screen == id {
			rules = append(rules, p.rule)
		}
	}
	return "The screen " + id + " cannot be joined into the design: " + strings.Join(rules, "; ") + "."
}

// askScreen runs the session that designs screen id of the fanout f, and records what came of it in the node's
// record: the answer stands (Done), or it is for another screen or a step of the screen refuses it (and the screen is
// asked again, with the reasons), or it is blocked, which stops the node for a person who is told the screen. An
// answer that an earlier process kept, and whose measured check did not end, is read in place of a session
// (keptAnswer): the steps run on it again.
func askScreen(ctx context.Context, r *run.Run, f *fanout, id string) error {
	s, n, rec := r.State, f.n, f.rec
	key := sessionKey(n, id)
	if _, err := outputPath(key); err != nil {
		return &nodeFailure{err}
	}
	delete(f.refused, id) // what was refused is of the answer before
	part, kept := keptAnswer(r, f, id)
	if !kept {
		delete(rec.Answered, id)
		sn := n.Body[0] // the body, as the session of this screen: its id is the session's
		sn.ID = key
		sp, err := scratchSession(ctx, r, sn, map[string]string{extraScreen: id})
		if err != nil {
			return err
		}
		if why := rec.Why[id]; why != "" {
			sp.text += "\n\n" + repairSection(schema.ContractUIScreen, errors.New(why))
		} else if reasons := rec.Measured[id].Reasons; len(reasons) > 0 {
			sp.text += "\n\n" + measuredSection(id, reasons)
		}
		var res gungnir.Result
		var ev gungnir.Event
		if part, res, ev, err = sessionWithOutput[schema.UIScreen](ctx, r, sp); err != nil {
			return nodeError(err)
		}
		ev.Name, ev.Result = gungnir.EventNodeFinished, res.Summary
		if err := r.Log(ev); err != nil {
			return err
		}
		s.Summaries[key] = res.Summary
		switch {
		case part.Blocked != nil:
			rec.Blocked = id
			if err := r.Save(); err != nil {
				return err
			}
			return &hardStop{gate: gungnir.GateExternalInput, err: fmt.Errorf("the session of the screen %s is blocked: %s", id, part.Blocked.Reason)}
		case part.ID != id:
			delete(rec.Measured, id) // what was measured is of the answer before
			rec.Why[id] = fmt.Sprintf("You were asked to design the screen %s, and your answer is for the screen %q. Answer for %s.", id, part.ID, id)
			return nil
		}
		delete(s.Reasons, key) // a person's answer to its block, used
	}
	// The steps of the screen, in order: the answer stands when none refuses it.
	screen, refused := checkStructure(f.outline, f.recipes, r.Setup.Design, id, part)
	if refused != nil {
		delete(rec.Answered, id)
		delete(rec.Measured, id) // this answer was not measured
		rec.Why[id], f.refused[id] = joinReason(refused, id), refused.problems
		return r.Save()
	}
	delete(rec.Why, id)
	stands, err := stepsAfterStructure(ctx, r, f, screen)
	if err != nil {
		return err
	}
	if stands {
		rec.Done[id] = true
	}
	return r.Save()
}

// keptAnswer is the answer of screen id that an earlier process of the run kept and did not finish measuring
// (FanoutRecord.Answered): its drawing failed, or the process stopped. It is read in place of a session, so a resume
// spends nothing on the screen. A kept answer that cannot be read, or is not an answer for the screen, is none.
func keptAnswer(r *run.Run, f *fanout, id string) (schema.UIScreen, bool) {
	if !f.rec.Answered[id] {
		return schema.UIScreen{}, false
	}
	part, err := loadOutput[schema.UIScreen](r, sessionKey(f.n, id))
	if err != nil || part.Blocked != nil || part.ID != id {
		return schema.UIScreen{}, false
	}
	return part, true
}

// stepsAfterStructure runs the steps of a screen that follow the structure check (change ui-design-quality, spec
// §4.2), on the screen as the joined design will hold it, and reports whether its answer stands: the measured check
// (measuredStep), and then the review, when the body of the fanout has one, which is not built yet. A step that does
// not let the answer stand records what the screen's next session is told, and the session is asked again with it, as
// one attempt.
func stepsAfterStructure(ctx context.Context, r *run.Run, f *fanout, screen schema.Screen) (bool, error) {
	return measuredStep(ctx, r, f, screen)
}

// finishFanout keeps the joined design as the output of node n, and forgets the node's record: what the measured
// check left open of the screens it kept goes to State.Measured, and what it left open of the shells of the outline,
// drawn alone, to State.MeasuredShells.
func finishFanout(r *run.Run, n schema.Node, u schema.UI, screens, attempt int, shells run.OpenFindings) error {
	s := r.State
	raw, err := json.Marshal(u)
	if err != nil {
		return err
	}
	if err := schema.Validate(schema.ContractUI, raw); err != nil {
		return &nodeFailure{fmt.Errorf("the joined design is not a valid %s: %w", schema.ContractUI, err)}
	}
	if err := keepOutput(r, n.ID, schema.ContractUI, raw, attempt); err != nil {
		return err
	}
	// The record goes, and the open findings of the screens that were kept with measured faults stay with the run, for
	// the UI gate. A run of the node that kept none leaves none of an earlier run of it.
	open := run.OpenFindings{}
	if rec := s.Fanouts[n.ID]; rec != nil {
		for id, m := range rec.Measured {
			if rec.Done[id] && len(m.Reasons) > 0 {
				open[id] = m
			}
		}
	}
	delete(s.Measured, n.ID)
	if len(open) > 0 {
		if s.Measured == nil {
			s.Measured = map[string]run.OpenFindings{}
		}
		s.Measured[n.ID] = open
	}
	delete(s.MeasuredShells, n.ID)
	if len(shells) > 0 {
		if s.MeasuredShells == nil {
			s.MeasuredShells = map[string]run.OpenFindings{}
		}
		s.MeasuredShells[n.ID] = shells
	}
	delete(s.Fanouts, n.ID)
	delete(s.Reasons, n.ID)
	delete(s.Refusals, n.ID)
	s.Summaries[n.ID] = fmt.Sprintf("joined %d screen(s) into the %s", screens, schema.ContractUI)
	if len(open) > 0 {
		s.Summaries[n.ID] += fmt.Sprintf(", %d kept with open findings of the measured check", len(open))
	}
	if len(shells) > 0 {
		s.Summaries[n.ID] += ", " + countOf(len(shells), "shell") + " with open findings of the measured check"
	}
	return r.Log(gungnir.Event{Name: gungnir.EventNodeFinished, Node: n.ID, Attempt: attempt, Result: s.Summaries[n.ID]})
}
