package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/run"
)

// escalation is a loop that gave up: it ran out of attempts, an implementer disputed a finding that no
// check settles, an implementer or a reviewer answered that it could not do its work, a reviewer's answer
// could not be used twice in a row, or a check could not reach a service twice in one attempt (spec §4.6, §7.3,
// §9.5). The run stops for a person.
type escalation struct{ out jormungandr.Outcome }

func (e *escalation) Error() string {
	return "the loop gave up (" + e.out.Reason + "): " + e.out.Detail
}

// stopEscalation stops the run at the approval point escalation, as a gate node stops: a gate file with
// the findings that are still open and what the operator can do, gate_pending, and the run saved as
// stopped. The leaf stays at the last attempt's commit, so nothing is lost.
func stopEscalation(ctx context.Context, r *run.Run, n schema.Node, e *escalation) (Outcome, error) {
	newStop(r, n, gungnir.GateEscalation)
	s := r.State
	rel := filepath.Join("gates", fmt.Sprintf("%s-%d.md", n.ID, e.out.Attempts))
	var b strings.Builder
	fmt.Fprintf(&b, "# Escalation at loop %s (%s)\n\n", n.ID, gungnir.GateEscalation)
	fmt.Fprintf(&b, "- Run: %s\n- Mode: %s\n- Time: %s\n- Reason: %s\n\n", s.ID, s.Mode, time.Now().UTC().Format(time.RFC3339), e.out.Reason)
	// The detail holds agents' words (a blocked reason, a claim, a dispute's evidence): it can't start a heading here.
	fmt.Fprintf(&b, "## What happened\n\n%s\n\n", mdsafe.Text(e.out.Detail))
	if e.out.Reason == jormungandr.ReasonCheckUnavailable { // the one place that says why the service did not answer
		fmt.Fprintf(&b, "What the check wrote is in %s.\n\n", filepath.ToSlash(filepath.Join("logs", fmt.Sprintf("%s-%d-%s.log", n.ID, e.out.Attempts, e.out.Check))))
	}
	b.WriteString("## Findings still open\n\n")
	// What each source has seen (spec §7.3): a finding whose source did not look at the last attempt may be repaired
	// already, so it stands apart from those that the last attempt's ladder confirmed. A check whose service did not
	// answer judged nothing, so it has not looked at the attempt it stopped.
	rec, last := s.Loops[n.ID], e.out.Attempts
	var seen, since []gungnir.Finding
	for _, f := range e.out.Open {
		if lastLook(rec, n, f.Source) == last {
			seen = append(seen, f)
		} else {
			since = append(since, f)
		}
	}
	switch {
	case len(e.out.Open) == 0:
		b.WriteString("None.\n")
	case len(seen) == 0:
		fmt.Fprintf(&b, "None that its source saw in attempt %d.\n", last)
	}
	listFindings(&b, rec, n, seen)
	if len(since) > 0 {
		fmt.Fprintf(&b, "\n## Findings not looked at since: attempt %d may have repaired them\n\n"+
			"The source of each of these has not looked at attempt %d. A check runs only after the checks before it passed, "+
			"and a reviewer looks only at an attempt that passes every check.\n\n", last, last)
		listFindings(&b, rec, n, since)
	}
	behind := reviewersBehind(rec, n, last)
	if len(behind) > 0 {
		fmt.Fprintf(&b, "\n## Reviewers that have not looked at attempt %d\n\n", last)
		for _, rv := range behind {
			switch at := rec.State.Looked[rv]; {
			case at > 0:
				fmt.Fprintf(&b, "- %s, which last looked at attempt %d\n", mdsafe.Line(rv), at)
			case slices.ContainsFunc(e.out.Open, func(f gungnir.Finding) bool { return f.Source == rv }):
				fmt.Fprintf(&b, "- %s: the run's record does not say when it last looked\n", mdsafe.Line(rv))
			default:
				fmt.Fprintf(&b, "- %s, which has looked at no attempt\n", mdsafe.Line(rv))
			}
		}
	}
	u := s.Usage
	estimated := ""
	if u.CostEstimated {
		estimated = " (estimated)"
	}
	fmt.Fprintf(&b, "\n## Cost so far\n\n- Tokens: %d in, %d out, %d from cache\n- Turns: %d\n- Cost: $%.4f%s\n", u.InTok, u.OutTok, u.CacheTok, u.Turns, u.CostUSD, estimated)
	if e.out.Reason == ReasonContractDisputed {
		b.WriteString("\n## Decide\n\n" + disputeDecideText(r, n))
	} else {
		b.WriteString("\n## Decide\n\n" + decideText(s, n, e.out.Reason, rec.Escalation))
	}
	if len(behind) > 0 && approvableReason(e.out.Reason) {
		fmt.Fprintf(&b, "\nAfter an approval, the work goes on without a look at attempt %d by %s.\n", last, mdsafe.Line(listed(behind)))
	}
	if err := os.MkdirAll(filepath.Join(r.Dir, "gates"), 0o755); err != nil {
		return Outcome{}, err
	}
	if err := os.WriteFile(filepath.Join(r.Dir, rel), []byte(b.String()), 0o644); err != nil {
		return Outcome{}, err
	}
	ev := gungnir.Event{Name: gungnir.EventGatePending, Node: n.ID, Attempt: e.out.Attempts, Gate: n.ID, GateFile: rel,
		Note: fmt.Sprintf("%s: %s", gungnir.GateEscalation, e.out.Reason)}
	if err := r.Log(ev); err != nil {
		return Outcome{}, err
	}
	s.Status, s.Pending, s.PendingGate = run.StatusStopped, n.ID, gungnir.GateEscalation
	if err := recordShown(ctx, r, rel); err != nil {
		return Outcome{}, err
	}
	return Outcome{Status: run.StatusStopped, Gate: n.ID}, r.Save()
}

// listFindings writes the findings of one part of the gate file, each with the attempt its source last looked at. A
// finding's fields are its source's words too: each reads as its text (mdsafe).
func listFindings(b *strings.Builder, rec *run.LoopRecord, n schema.Node, findings []gungnir.Finding) {
	for _, f := range findings {
		fmt.Fprintf(b, "- %s (%s, from %s) at %s\n", mdsafe.Line(f.ID), mdsafe.Line(string(f.Severity)), mdsafe.Line(f.Source), mdsafe.Line(f.Location))
		b.WriteString("  " + mdsafe.Item(strings.TrimSpace(f.Claim), 2) + "\n")
		what, did := "check", "ran in"
		if isReviewer(n, f.Source) {
			what, did = "reviewer", "looked at"
		}
		if at := lastLook(rec, n, f.Source); at > 0 {
			fmt.Fprintf(b, "  The %s %s last %s attempt %d.\n", what, mdsafe.Line(f.Source), did, at)
		} else { // a state written before Odin kept it
			fmt.Fprintf(b, "  The run's record does not say which attempt the %s %s last %s.\n", what, mdsafe.Line(f.Source), did)
		}
	}
}

// lastLook is the attempt in which a finding's source last looked at the loop's work: for a reviewer, the last attempt
// whose report went into the book (Jormungandr's Looked); for a check, the last attempt it ran in. It is 0 when the
// record does not say, as in a state written before Odin kept it.
func lastLook(rec *run.LoopRecord, n schema.Node, source string) int {
	if isReviewer(n, source) {
		return rec.State.Looked[source]
	}
	if at := rec.CheckRan[source]; at > 0 {
		return at
	}
	if slices.ContainsFunc(rec.Checks, func(c run.CheckView) bool { return c.Check == source }) {
		return rec.ChecksAttempt
	}
	return 0
}

func isReviewer(n schema.Node, source string) bool {
	return slices.ContainsFunc(n.Reviewers, func(r schema.Reviewer) bool { return r.ID == source })
}

// reviewersBehind are the loop's reviewers that have not looked at attempt last, in the graph's order.
func reviewersBehind(rec *run.LoopRecord, n schema.Node, last int) []string {
	var out []string
	for _, rv := range n.Reviewers {
		if rec.State.Looked[rv.ID] != last {
			out = append(out, rv.ID)
		}
	}
	return out
}

// listed joins names as a sentence does: "a", "a and b", "a, b and c".
func listed(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// overruleText says, in a gate file, what --overrule does at a rejection that sends the work back to a loop (spec
// §4.6).
const overruleText = "With --reason, add --overrule <finding id>[,<finding id>] to overrule findings of a reviewer: each closes as overruled, " +
	"with the reason as its proof, the implementer is not given it, and the reviewer's repeat of it at the same location does not open it again. " +
	"A check's finding can't be named: words do not overrule a check.\n"

// decideText is the gate file's Decide section for a loop that escalated for reason: what a rejection and an
// approval do, each reason in its own words. A reviewer whose answer can't be read is offered no approval, and
// neither is a check that could not run. esc is the loop's escalation record, which names a blocked reviewer, or the
// check and its service.
func decideText(s *run.State, n schema.Node, reason string, esc *run.Escalation) string {
	reject := "    " + s.Answer("run reject", n.ID) + " --reason \"...\" | --decisions <file>\n\n"
	approve := "\n    " + s.Answer("run approve", n.ID) + " [--note \"...\" | --decisions <file>]\n\n"
	again := fmt.Sprintf("The reason goes to the implementer's next attempt, as its rejection input, and to each reviewer of the loop, as the operator's ruling. "+
		"The loop gets %d more attempts, with the findings above.\n", n.Attempts) + overruleText
	// What an approval's note does (change given-up-tasks, §7.2): it is kept for the loop's sessions, which read it if
	// the loop runs again.
	const noted = "A note goes to each reviewer of the loop, and to the implementer, as the operator's ruling, if the loop runs again.\n"
	switch reason {
	case jormungandr.ReasonDisputed:
		return reject + again + approve + "The implementer is right: the work goes on as it is, and the reviewer's claim above does not stop it. " +
			"The finding stays open in the ledger, with both sides: only a check or a reviewer can close one.\n" + noted
	case jormungandr.ReasonExhausted:
		return reject + again + approve + "The work goes on as it is. The findings stay open in the ledger: only a check or a reviewer can close one.\n" + noted
	case jormungandr.ReasonBlocked:
		return "The implementer answered that it could not do the work, for the reason above; no check or reviewer judged the attempt.\n\n" +
			reject + "The reason is the answer to what it lacked: it goes to the implementer's next attempt, and to each reviewer of the loop, as the operator's ruling. The loop gets " + fmt.Sprint(n.Attempts) +
			" more attempts.\n" + overruleText + approve + "The work goes on as the blocked attempt left it, unjudged. The findings stay open in the ledger: " +
			"only a check or a reviewer can close one.\n" + noted
	case jormungandr.ReasonReviewerBlocked:
		return "The reviewer answered that it could not review the work, twice in a row, for the reason above.\n\n" +
			reject + "The checks and the reviewer run again on the same work, and the implementer does not. The reason goes to the reviewer " +
			mdsafe.Line(blockedReviewer(esc)) + ", as its rejection input: it answers what the reviewer lacked.\n" + overruleText + approve + "The work goes on as it is, without that reviewer's report. The findings stay open " +
			"in the ledger: only a check or a reviewer can close one.\n" + noted
	case jormungandr.ReasonCheckUnavailable:
		// Spec §7.3: the work was not judged. The reason of the rejection is the ledger's: it answers no session,
		// as no session asked anything. The check's name and the service are the check's and the realm's words.
		var check, service string
		if esc != nil {
			check, service = esc.Check, esc.Service
		}
		return "The check " + mdsafe.Line(check) + " could not run, twice in this attempt: a service that the sandbox gives it did not answer (" +
			mdsafe.Line(service) + "). Nothing judged the work: no finding was raised, and no attempt was used.\n\n" +
			reject + "The checks and the reviewers run again on the same work, and the implementer does not. The reason is kept in the ledger, " +
			"for the record: no session reads it. Reject when the service answers again.\n\n" +
			"Approving is not offered: a check that did not run has passed nothing.\n"
	}
	return reject + "The checks and the reviewer run again on the same work. The reason goes to the reviewer " + mdsafe.Line(blockedReviewer(esc)) +
		", as its rejection input.\n" + overruleText + "\nApproving is not offered: a reviewer whose answer can't be read has " +
		"not approved anything. Fix the reviewer, its role or its prompt, and then reject, to ask it again.\n"
}

// blockedReviewer is the reviewer a reviewer-blocked or reviewer-unreadable escalation names, or "that could not
// answer" for a record without one.
func blockedReviewer(esc *run.Escalation) string {
	if esc == nil || esc.Reviewer == "" {
		return "that could not answer"
	}
	return esc.Reviewer
}
