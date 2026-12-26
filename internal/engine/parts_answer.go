package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// PartAnswer is what a person says at part-done besides a note (change changes-across-repositories, R9).
type PartAnswer struct {
	Live   []string          // the repositories of which what the plan asks is live
	Merged map[string]string // by repository, the last commit of the change as it was merged
	Login  string            // the person's login name, which only the ledger gets
}

// approvePart is Approve at part-done: an approval with nothing but a note.
func approvePart(ctx context.Context, r *run.Run, d schema.Decisions) error {
	_, err := ApprovePart(ctx, r, d, PartAnswer{Login: run.CurrentUser()})
	return err
}

// ApprovePart is Approve at part-done. It tries a failed delivery again, looks for each merge that the part waits for in what the
// person fetched, and takes the person's word on what is live and on a merge that git cannot tell. The run goes on when nothing is
// left. Else it stays there with what was found and what was given, the gate file says what is left, and the ledger gets no
// gate_approved. warnings are for the person to read before the run goes on. A refusal records nothing.
func ApprovePart(ctx context.Context, r *run.Run, d schema.Decisions, a PartAnswer) (warnings []string, err error) {
	if err := pending(r, string(gungnir.GatePartDone)); err != nil {
		return nil, err
	}
	if err := checkGiven(r, d, false); err != nil {
		return nil, err
	}
	s, nodes := r.State, r.Nodes()
	if err := onlyANote(d); err != nil {
		return nil, err
	}
	if err := samePlan(r); err != nil {
		return nil, err
	}
	at := partToStart(s, nodes)
	if at < 0 {
		return nil, errors.New("the run waits before a part, and no part comes next: run.json was changed")
	}
	part := &s.Parts[at]
	if err := checkNames(ctx, r, *part, a); err != nil {
		return nil, err
	}
	delivered := map[string]bool{} // before this answer, so that its merge can be there
	for _, repository := range neededRepositories(*part) {
		st, err := standingOf(ctx, r, *part, repository)
		if err != nil {
			return nil, err
		}
		delivered[repository] = st.wait == nil && !st.merged
	}
	if err := deliverParts(ctx, r); err != nil {
		return nil, err
	}

	// First all that can refuse the answer, and then what is written.
	type merge struct {
		repository, commit, login string
	}
	var merges []merge
	var words []run.LiveWord
	var looked, gone []string // gone: a merge that is recorded, and was taken back
	for _, repository := range neededRepositories(*part) {
		st, err := standingOf(ctx, r, *part, repository)
		if err != nil {
			return nil, err
		}
		named, isNamed := a.Merged[repository]
		says := slices.Contains(a.Live, repository)
		if st.wait != nil {
			if isNamed || says {
				return nil, fmt.Errorf("the answer on %q is refused, and nothing was recorded: %s", repository, st.wait.Do)
			}
			continue
		}
		if !st.merge {
			continue
		}
		switch leaf := s.Leaves[repository]; {
		case !st.merged && isNamed:
			commit, err := delivery.NamedMerge(ctx, st.theirs.GitDir, leaf.Base, named, run.Branch(s.ID))
			if err == nil {
				var has bool
				if has, err = hasWork(ctx, st.theirs, leaf, commit, st.theirs.Head); err == nil && !has {
					err = errors.New("the default branch, as last fetched, does not have its work any more, since a later commit took it back")
				}
			}
			if err != nil {
				return nil, fmt.Errorf("--merged is refused for %q, and nothing was recorded: %w", repository, err)
			}
			merges, st.merged = append(merges, merge{repository, commit, a.Login}), true
		case !st.merged:
			m, back, err := lookForMerge(ctx, r, st.theirs, leaf)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil || back || m.Commit == "" || len(m.Ask) > 0 { // the lines of the gate say why
				if err == nil && st.unread == nil && st.commit != "" {
					gone = append(gone, repository)
				}
				if delivered[repository] && !part.HasLooked(repository) {
					looked = append(looked, repository)
				}
				break
			}
			merges, st.merged = append(merges, merge{repository: repository, commit: m.Commit}), true
			if len(m.Warn) > 0 {
				warnings = append(warnings, fmt.Sprintf("%q was merged as %.12s, and after that came commits that can be a revert or a change of it: %s",
					repository, m.Commit, someOf(m.Warn)))
			}
		case isNamed && st.commit == "":
			return nil, fmt.Errorf("--merged is refused for %q, and nothing was recorded: nothing landed in this part, so there is nothing to merge", repository)
		case isNamed && !sameCommit(st.commit, named):
			return nil, fmt.Errorf("--merged is refused for %q, and nothing was recorded: its merge is recorded already, as %s", repository, st.commit)
		}
		if !says || len(st.unsaid) == 0 {
			continue
		}
		if !st.merged {
			tried := *part
			tried.Tries = []run.PartTry{{Looked: []string{repository}}}
			waits, err := waitFor(ctx, r, tried, repository)
			if err != nil {
				return nil, err
			}
			text := ""
			for _, w := range waits {
				text += "\n- " + w.Line()
			}
			return nil, fmt.Errorf("--live is refused for %q, and nothing was recorded: it can be live only after its merge, which is not known yet%s", repository, text)
		}
		for _, asked := range st.unsaid {
			words = append(words, run.LiveWord{Repository: repository, Asked: asked, At: time.Now().UTC()})
		}
	}

	record := func(repository, commit string) {
		p := &s.Parts[slices.IndexFunc(s.Parts, func(p run.PartRecord) bool { return p.Repository == repository })]
		if p.Merged != "" && p.Merged != commit { // what was live went with the merge
			for i := range s.Parts {
				s.Parts[i].Words = slices.DeleteFunc(s.Parts[i].Words, func(w run.LiveWord) bool { return w.Repository == repository })
			}
		}
		p.Merged = commit
	}
	for _, repository := range gone {
		record(repository, "")
	}
	for _, m := range merges {
		if err := r.Log(gungnir.Event{Name: gungnir.EventPartMerged, Repository: m.repository, Commit: m.commit, Login: m.login}); err != nil {
			return nil, err
		}
		record(m.repository, m.commit)
	}
	for _, w := range words {
		if err := r.Log(gungnir.Event{Name: gungnir.EventPartLive, Repository: w.Repository, Login: a.Login,
			Note: fmt.Sprintf("for the part %q: %s", part.Repository, quoted([]string{metrics.Clean(w.Asked)}))}); err != nil {
			return nil, err
		}
		part.Words = append(part.Words, w)
	}
	waits, err := waitsFor(ctx, r, nodes)
	if err != nil {
		return nil, err
	}
	if len(waits) > 0 {
		if len(looked) > 0 || given(d) {
			try := run.PartTry{At: time.Now().UTC(), Looked: looked}
			if given(d) {
				try.Note = d.Decisions[0].Text
			}
			part.Tries = append(part.Tries, try)
			if waits, err = waitsFor(ctx, r, nodes); err != nil { // after a try, the lines say what was found
				return nil, err
			}
		}
		if _, err := writePartFile(r, nodes, waits); err != nil {
			return nil, err
		}
		reached("the gate file")
		return warnings, r.Save()
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventGateApproved, Node: s.Pending, Gate: string(gungnir.GatePartDone), Note: noteOf(d), Login: a.Login}); err != nil {
		return nil, err
	}
	reached("gate_approved")
	leavePart(s)
	if err := r.Save(); err != nil {
		return nil, err
	}
	reached("the answer")
	return warnings, nil
}

// samePlan refuses an answer when the plan, or what run.json has of its parts, is no longer what a person approved at the plan gate.
func samePlan(r *run.Run) error {
	p, err := planOfParts(r)
	if err != nil || p == nil {
		return err
	}
	var now []schema.Part
	for _, part := range r.State.Parts {
		now = append(now, part.Part)
	}
	was, err := json.Marshal(orderParts(r.Setup.Project.Umbrella, p.Parts))
	if err != nil {
		return err
	}
	is, err := json.Marshal(now)
	if err == nil && !bytes.Equal(was, is) {
		return errors.New("the parts in run.json are not those of the plan that was approved")
	}
	return err
}

// checkNames refuses an answer on a repository that the stop does not ask about.
func checkNames(ctx context.Context, r *run.Run, part run.PartRecord, a PartAnswer) error {
	var live, merged []string
	for _, repository := range neededRepositories(part) {
		st, err := standingOf(ctx, r, part, repository)
		if err != nil {
			return err
		}
		if st.merge {
			merged = append(merged, repository)
		}
		if len(st.live) > 0 {
			live = append(live, repository)
		}
	}
	for _, c := range []struct {
		option       string
		given, takes []string
	}{{"--live", a.Live, live}, {"--merged", slices.Sorted(maps.Keys(a.Merged)), merged}} {
		for _, name := range c.given {
			switch {
			case slices.Contains(c.takes, name):
			case len(c.takes) == 0:
				return fmt.Errorf("%s %q is refused: the part %q waits for no such answer here", c.option, name, part.Repository)
			default:
				return fmt.Errorf("%s %q is refused: for the part %q it takes %s", c.option, name, part.Repository, quoted(c.takes))
			}
		}
	}
	return nil
}

// sameCommit reports whether name is the commit id, or a start of it that is long enough.
func sameCommit(id, name string) bool {
	return delivery.IsCommitID(name) && len(name) <= len(id) && id[:len(name)] == name
}

// onlyANote refuses what a person gave at part-done besides a note, which has the id that Note gives it.
func onlyANote(d schema.Decisions) error {
	note := len(d.Decisions) == 1 && strings.HasPrefix(d.Decisions[0].ID, "note-"+string(gungnir.GatePartDone))
	if len(d.Answers) > 0 || len(d.Decisions) > 0 && !note {
		return errors.New("no stage reads a decision or an answer that is given at part-done, so nothing was recorded. The plan is approved already, " +
			"and the run goes on with it. For a word on this approval, give a note (--note)")
	}
	return nil
}
