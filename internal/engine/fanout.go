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

// sessionKey names the session of the body of fanout node n that designs item id.
func sessionKey(n schema.Node, id string) string { return n.Body[0].ID + "-" + id }

// runFanout runs fanout node n. A screen whose answer the join refuses is asked again alone, with the join's reason,
// until the node's attempts are used (the node's Attempts: the sessions of one screen in one run of the node); a
// screen that answers blocked stops the node for a person, who is named it.
func runFanout(ctx context.Context, r *run.Run, n schema.Node) error {
	s := r.State
	if skipped(r, n.Over) { // the outline did not run: the product has no UI realm
		delete(s.Outputs, n.ID)
		delete(s.Fanouts, n.ID)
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
	rec.Blocked = "" // a person answered it, or this is a resume
	if s.Fanouts == nil {
		s.Fanouts = map[string]*run.FanoutRecord{}
	}
	s.Fanouts[n.ID] = rec
	if err := r.Save(); err != nil {
		return err
	}

	for round := 1; ; round++ {
		ids := make([]string, len(outline.Screens))
		for i, sc := range outline.Screens {
			ids[i] = sc.ID
		}
		if err := askScreens(ctx, r, n, rec, ids); err != nil {
			return err
		}
		var waiting []string // screens whose answer is not the outline's: they are asked again before any join
		for _, sc := range outline.Screens {
			if !rec.Done[sc.ID] {
				waiting = append(waiting, sc.ID)
			}
		}
		var joinErr error
		if len(waiting) == 0 {
			var u schema.UI
			var parts []schema.UIScreen
			for _, sc := range outline.Screens {
				part, err := loadOutput[schema.UIScreen](r, sessionKey(n, sc.ID))
				if err != nil {
					return &nodeFailure{err}
				}
				parts = append(parts, part)
			}
			if u, joinErr = joinUI(outline, recipes, parts, r.Setup.Design); joinErr == nil {
				return finishFanout(r, n, u, len(parts), attempt)
			}
			var je *joinError
			if !errors.As(joinErr, &je) || len(je.screens()) == 0 {
				return &nodeFailure{joinErr} // the whole design, not a screen, is wrong: no session can mend it alone
			}
			for _, id := range je.screens() {
				delete(rec.Done, id)
				rec.Why[id] = joinReason(je, id)
			}
			waiting = je.screens()
		}
		if err := r.Save(); err != nil {
			return err
		}
		if round >= n.Attempts {
			err := joinErr
			if err == nil {
				err = fmt.Errorf("the answers for %s are not for the screen asked", strings.Join(waiting, ", "))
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

// askScreen runs the session that designs screen id of fanout node n, and records what came of it in rec: the answer
// stands (Done), or it is for another screen (and is asked again), or it is blocked, which stops the node for a person
// who is told the screen.
func askScreen(ctx context.Context, r *run.Run, n schema.Node, rec *run.FanoutRecord, id string) error {
	s := r.State
	key := sessionKey(n, id)
	if _, err := outputPath(key); err != nil {
		return &nodeFailure{err}
	}
	sn := n.Body[0] // the body, as the session of this screen: its id is the session's
	sn.ID = key
	sp, err := scratchSession(ctx, r, sn, map[string]string{extraScreen: id})
	if err != nil {
		return err
	}
	if why := rec.Why[id]; why != "" {
		sp.text += "\n\n" + repairSection(schema.ContractUIScreen, errors.New(why))
	}
	part, res, ev, err := sessionWithOutput[schema.UIScreen](ctx, r, sp)
	if err != nil {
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
		rec.Why[id] = fmt.Sprintf("You were asked to design the screen %s, and your answer is for the screen %q. Answer for %s.", id, part.ID, id)
		return nil
	}
	delete(s.Reasons, key) // a person's answer to its block, used
	delete(rec.Why, id)
	rec.Done[id] = true
	return r.Save()
}

// finishFanout keeps the joined design as the output of node n, and forgets the node's record.
func finishFanout(r *run.Run, n schema.Node, u schema.UI, screens, attempt int) error {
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
	delete(s.Fanouts, n.ID)
	delete(s.Reasons, n.ID)
	delete(s.Refusals, n.ID)
	s.Summaries[n.ID] = fmt.Sprintf("joined %d screen(s) into the %s", screens, schema.ContractUI)
	return r.Log(gungnir.Event{Name: gungnir.EventNodeFinished, Node: n.ID, Attempt: attempt, Result: s.Summaries[n.ID]})
}
