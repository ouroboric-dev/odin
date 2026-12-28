package engine

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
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
	Part   string            // the part that waits, for which the word on what is live is; "" for the one that waits now
	Login  string            // the person's login name, which only the ledger gets
}

// approvePart is Approve at part-done: an approval with nothing but a note.
func approvePart(ctx context.Context, r *run.Run, d schema.Decisions) error {
	_, _, err := ApprovePart(ctx, r, d, PartAnswer{Login: run.CurrentUser()})
	return err
}

// ApprovePart is Approve at part-done. It tries a failed delivery again, looks for each merge that the part waits for in what the
// person fetched, and takes the person's word on what is live and on a merge that git cannot tell. The run goes on when nothing is
// left. Else it stays there with what was found and what was given, the gate file says what is left, and the ledger gets no
// gate_approved. taken is each word of the person that was taken, and warnings are for them to read before the run goes on. A refusal
// records nothing of the answer.
func ApprovePart(ctx context.Context, r *run.Run, d schema.Decisions, a PartAnswer) (taken, warnings []string, err error) {
	if err := pending(r, string(gungnir.GatePartDone)); err != nil {
		return nil, nil, err
	}
	if err := checkGiven(r, d, false); err != nil {
		return nil, nil, err
	}
	s, nodes := r.State, r.Nodes()
	if err := onlyANote(d); err != nil {
		return nil, nil, err
	}
	if err := samePlan(r); err != nil {
		return nil, nil, err
	}
	at := partToStart(s, nodes)
	if at < 0 {
		return nil, nil, errors.New("the run waits before a part, and no part comes next: run.json was changed")
	}
	part := &s.Parts[at]
	if err := checkNames(ctx, r, *part, a); err != nil {
		return nil, nil, err
	}
	delivered := map[string]bool{} // before this answer, so that its merge can be there
	for _, repository := range neededRepositories(*part) {
		st, err := standingOf(ctx, r, *part, repository)
		if err != nil {
			return nil, nil, err
		}
		delivered[repository] = st.wait == nil && !st.merged
	}
	was, err := delivery.Recorded(r.Dir, s.ID)
	if err != nil {
		return nil, nil, err
	}
	if err := deliverParts(ctx, r); err != nil {
		return nil, nil, err
	}
	recording := false // from then on an error is no refusal
	defer func() {     // a refusal after a delivery that changed something leaves a gate file that says so
		if err == nil || recording || ctx.Err() != nil {
			return
		}
		is, lerr := delivery.Recorded(r.Dir, s.ID)
		if lerr == nil && !reflect.DeepEqual(was, is) {
			var waits []Wait
			if waits, lerr = waitsFor(ctx, r, nodes); lerr == nil && len(waits) > 0 {
				var file string
				if file, lerr = writePartFile(r, nodes, waits); lerr == nil {
					if lerr = recordShown(ctx, r, file); lerr == nil {
						lerr = r.Save()
					}
				}
			}
		}
		err = errors.Join(err, lerr)
	}()

	// First all that can refuse the answer, and then what is written.
	type merge struct {
		repository, commit, login string
	}
	var merges []merge
	var words []run.LiveWord
	var looked, gone []string // gone: a merge that is recorded, and was taken back
	var unchanged []string
	for _, repository := range neededRepositories(*part) {
		st, err := standingOf(ctx, r, *part, repository)
		if err != nil {
			return nil, nil, err
		}
		named, isNamed := a.Merged[repository]
		says := slices.Contains(a.Live, repository)
		if st.wait != nil {
			if isNamed || says {
				return nil, nil, fmt.Errorf("the answer on %q is refused, and nothing of your answer was recorded: %s", repository, r.State.WithCode(st.wait.Do))
			}
			continue
		}
		if !st.merge {
			continue
		}
		var unsure []string // commits elsewhere, which can still matter after a rebase
		switch leaf := s.Leaves[repository]; {
		case isNamed && (!st.merged || st.commit != "" && !sameCommit(st.commit, named)): // or another one than the recorded
			commit, same, changes, err := namedMerge(ctx, r, st, leaf, named)
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			if err != nil {
				return nil, nil, fmt.Errorf("--merged is refused for %q, and nothing of your answer was recorded: %w", repository, err)
			}
			if !changes {
				unchanged = append(unchanged, fmt.Sprintf("%q: the commit %.12s that you named has no change in the files of this part.", repository, commit))
			} else if len(same) > 0 {
				unchanged = append(unchanged, fmt.Sprintf("%q: at the commit %.12s that you named, these files of the part are as they were before it: %s.",
					repository, commit, metrics.Clean(fewOf(same))))
			}
			if st.commit != commit {
				st.unsaid = st.live // what was live goes with the merge
			}
			merges, st.merged, st.commit = append(merges, merge{repository, commit, a.Login}), true, commit
		case !st.merged:
			m, back, err := lookForMerge(ctx, r, st.theirs, leaf)
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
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
			merges, st.merged, st.commit = append(merges, merge{repository: repository, commit: m.Commit}), true, m.Commit
			unsure = m.Warn
		case isNamed && st.commit == "":
			return nil, nil, fmt.Errorf("--merged is refused for %q, and nothing of your answer was recorded: nothing landed in this part, so there is nothing to merge", repository)
		}
		if st.merged && st.commit != "" {
			leaf := s.Leaves[repository]
			since, err := delivery.Since(ctx, st.theirs.GitDir, leaf.Base, leaf.Landed, st.commit, run.Branch(s.ID))
			if err != nil {
				return nil, nil, fmt.Errorf("what came to %q after its merge: %w", repository, err)
			}
			if len(since) == 0 {
				since = unsure
			}
			if len(since) > 0 {
				warnings = append(warnings, fmt.Sprintf("%q was merged as %.12s, and after that came commits that can be a revert or a change of it: %s",
					repository, st.commit, someOf(since)))
			}
		}
		if !says || len(st.unsaid) == 0 {
			continue
		}
		if !st.merged {
			tried := *part
			tried.Tries = []run.PartTry{{Looked: []string{repository}}}
			own, err := operatorsPin(ctx, r, part.Repository)
			if err != nil {
				return nil, nil, err
			}
			waits, err := waitFor(ctx, r, tried, own, repository)
			if err != nil {
				return nil, nil, err
			}
			text := ""
			for _, w := range waits {
				text += "\n- " + r.State.WithCode(w.Line())
			}
			return nil, nil, fmt.Errorf("--live is refused for %q, and nothing of your answer was recorded: it can be live only after its merge, which is not known yet%s", repository, text)
		}
		for _, asked := range st.unsaid {
			words = append(words, run.LiveWord{Repository: repository, Asked: asked, At: time.Now().UTC()})
		}
	}

	// Every line that this answer writes holds what it was bound to (change a-run-that-waits, R3): the stop as it was
	// shown, before this answer gives it a new code.
	seen, err := seenOf(r, d, a.Live, a.Part, a.Merged)
	if err != nil {
		return nil, nil, err
	}
	recording = true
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
		if err := r.Log(gungnir.Event{Name: gungnir.EventPartMerged, Repository: m.repository, Commit: m.commit, Login: m.login, Seen: seen}); err != nil {
			return nil, nil, err
		}
		record(m.repository, m.commit)
		if m.login != "" {
			taken = append(taken, fmt.Sprintf("Taken as your word: %q was merged as %.12s, and the plan still holds.", m.repository, m.commit))
		}
	}
	for _, w := range words {
		if err := r.Log(gungnir.Event{Name: gungnir.EventPartLive, Repository: w.Repository, Login: a.Login, Seen: seen,
			Note: fmt.Sprintf("for the part %q: %s", part.Repository, quoted([]string{metrics.Clean(w.Asked)}))}); err != nil {
			return nil, nil, err
		}
		part.Words = append(part.Words, w)
		taken = append(taken, fmt.Sprintf("Taken as your word, for the part %q: this is live: %s", part.Repository, spoken(w.Asked)))
	}
	waits, err := waitsFor(ctx, r, nodes)
	if err != nil {
		return nil, nil, err
	}
	for i := range unchanged {
		if len(waits) == 0 {
			unchanged[i] += " The run goes on, on your word"
		} else {
			unchanged[i] += " It counts, on your word"
		}
	}
	warnings = append(unchanged, warnings...)
	if len(waits) > 0 {
		if len(looked) > 0 || given(d) {
			try := run.PartTry{At: time.Now().UTC(), Looked: looked}
			if given(d) {
				try.Note = d.Decisions[0].Text
			}
			part.Tries = append(part.Tries, try)
			if waits, err = waitsFor(ctx, r, nodes); err != nil { // after a try, the lines say what was found
				return nil, nil, err
			}
		}
		// An answer that leaves the run at the stop gives the stop a new code, in the same Save as what it changes.
		if s.Stop != nil {
			s.Reissue(s.Pending, s.PendingGate)
		}
		file, err := writePartFile(r, nodes, waits)
		if err != nil {
			return nil, nil, err
		}
		if s.Stop != nil {
			if err := recordShown(ctx, r, file); err != nil {
				return nil, nil, err
			}
		}
		reached("the gate file")
		return taken, warnings, r.Save()
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventGateApproved, Node: s.Pending, Gate: string(gungnir.GatePartDone), Note: noteOf(d), Login: a.Login, Seen: seen}); err != nil {
		return nil, nil, err
	}
	reached("gate_approved")
	leavePart(s)
	if err := r.Save(); err != nil {
		return nil, nil, err
	}
	reached("the answer")
	return taken, warnings, nil
}

// namedMerge is the commit that a person named as the merge of leaf, with what delivery.NamedMerge says of the files of the part. The person's word stands
// for what nobody can tell. It is an error against what git says: the default branch does not have the work now, or has the merge later.
func namedMerge(ctx context.Context, r *run.Run, st standing, leaf run.LeafRecord, named string) (commit string, same []string, changes bool, err error) {
	branch := run.Branch(r.State.ID)
	commit, same, changes, err = delivery.NamedMerge(ctx, st.theirs.GitDir, leaf.Base, leaf.Landed, named, branch)
	if err != nil {
		return "", nil, false, err
	}
	has, err := hasWork(ctx, st.theirs, leaf, commit, st.theirs.Head)
	if err != nil {
		return "", nil, false, err
	}
	// When the merge cannot be looked for, the person's word is all there is.
	found, ferr := delivery.FindMerge(ctx, st.theirs.GitDir, leaf.Base, leaf.Landed, branch)
	if ferr != nil {
		found = delivery.Merge{}
	}
	switch there := cmp.Or(found.Commit, st.commit); {
	case !has && (there != "" || changes):
		return "", nil, false, fmt.Errorf("%s. If it was taken back, merge it again. If the work is still there in another form, name the newest commit that has it. %s", removedLater(cmp.Or(there, commit)), planHolds)
	case !has:
		return "", nil, false, fmt.Errorf("the default branch, as last fetched, does not have the work of this part now. Merge it first. If it is there in another form, name the newest commit that has it. %s", planHolds)
	case found.Commit != "":
		before, err := delivery.IsBefore(ctx, st.theirs.GitDir, commit, found.Commit)
		if err != nil {
			return "", nil, false, err
		} else if before {
			return "", nil, false, fmt.Errorf("%.12s is before the merge, which is %.12s: name that one", commit, found.Commit)
		}
	}
	return commit, same, changes, nil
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
	was, err := json.Marshal(orderParts(r.Setup.Consumes, p.Parts))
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
	if a.Part != "" && a.Part != part.Repository {
		return fmt.Errorf("--part is refused for %q, and nothing of your answer was recorded: the run waits before the part %q now, and your word is for another one. See what this one asks: %s",
			a.Part, part.Repository, r.State.Command("view status"))
	}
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
