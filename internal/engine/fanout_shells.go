package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// The shells of an outline, drawn alone (change ui-design-quality, UI-Q07; spec §4.2; the founder's decision R1,
// 2026-12-07). A shell is on the page of every screen that names it, so a fault that lives only in a shell is one no
// screen session can mend. Odin draws each shell on a page of its own (uipage.ShellFiles), with the renderer of the
// fanout that fans out over the outline, and a fault goes to the session of the outline, which wrote the shell:
//
//   - at the outline's node, when its answer comes and the static check of the shells passed (verifyOutline): a
//     fault refuses the answer, and the session is asked once more with what was measured, as for a shell the design
//     input refuses;
//   - a shell that still has a fault on the second answer does not fail the node: the outline is kept, with the
//     shell's open findings, which the UI gate shows (the founder's decision R2 for a screen, applied here);
//   - at the start of the fanout, before any screen session (fanoutShells): the verdict the outline's node kept is
//     read, and a shell with none is drawn. No session is asked for a fault there: a kept outline is not sent back,
//     and a screen is never asked for a shell's fault;
//   - a drawing that fails twice fails the node it ran in, and is no reason for a session.
//
// The switch is the fanout's: with render: skip, or with no fanout over the outline, no shell is drawn. A run that
// cannot draw is stopped by the fanout, which says why, and not by the outline's node.

// shellKey names the drawing of the shell name of the outline that fanout node n fans out over: where its pictures
// are kept (renders/<key>/<attempt>) and what its ledger lines name, <outline id>--shell-<name>. A screen and a shell
// may have one name, so the name alone would not tell them apart. A screen's key is <body id>-<screen id>, and an id
// holds no two dashes together and starts with a letter: so no outline can give a screen the key of a shell. Only a
// graph could, with a body named <outline id>- or <outline id>--shell…, and measureShell then draws nothing. The
// manifest names the shell too, so a kept folder is never read for anything else.
func shellKey(n schema.Node, name string) string { return n.Over + "--shell-" + name }

// shellHash is the hash of a shell as the outline holds it: what a kept drawing of it was drawn from.
func shellHash(sh schema.Shell) (string, error) {
	raw, err := json.Marshal(sh)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// measureShell is the verdict of the measured check on the shell sh of the outline o, drawn alone by d, the renderer
// of fanout node n: the one that was kept under attempt, the attempt of the outline's session, when it was drawn
// from this shell with this renderer, and otherwise a new drawing, which is kept. drew says the shell was drawn now.
// The page of a shell is the same whatever else the outline holds, so a kept verdict stands until the shell, the
// design input, the realm or the rules change.
func measureShell(ctx context.Context, r *run.Run, d *renderer, n schema.Node, o schema.UIOutline, sh schema.Shell, attempt int) (*renderResult, bool, error) {
	ids := make([]string, len(o.Screens))
	for i, s := range o.Screens {
		ids[i] = s.ID
	}
	files, err := uipage.ShellFiles(r.Setup.Design, sh, ids)
	if err != nil { // the static check passed the shell before this
		return nil, false, &nodeFailure{fmt.Errorf("the page of the shell %s cannot be written to draw it: %w", sh.Name, err)}
	}
	answer, err := shellHash(sh)
	if err != nil {
		return nil, false, err
	}
	req := renderRequest{Key: shellKey(n, sh.Name), Attempt: max(attempt, 1), Shell: sh.Name, Answer: answer, Files: files}
	if slices.ContainsFunc(ids, func(id string) bool { return sessionKey(n, id) == req.Key }) {
		return nil, false, &nodeFailure{fmt.Errorf("the drawing of the shell %s and the one of a screen would be kept under one key, %s: "+
			"give the body of %s an id that does not start with %s-", sh.Name, req.Key, n.ID, n.Over)}
	}
	if res, err := keptRender(r, d, req); err == nil {
		return res, false, nil
	}
	res, err := drawScreen(ctx, r, d, req)
	return res, err == nil, err
}

// shellReasons are the reasons of the faults of a shell drawn alone. On its own page every fault counts, whatever
// its place: the page holds nothing but the shell.
func shellReasons(res *renderResult) []string { return reasonsOf(res.Faults) }

// shellPictures is the folder of the kept drawing of the shell name, from the run folder.
func shellPictures(n schema.Node, name string, attempt int) string {
	return path.Join(renderPrefix, shellKey(n, name), strconv.Itoa(max(attempt, 1)))
}

// openShell is a shell with faults of the measured check: its name, the reasons, and the folder of the pictures.
type openShell struct {
	name     string
	reasons  []string
	pictures string
}

// measuredShells is why an outline is sent back to its session: what the measured check found of its shells, drawn
// alone. The outline is valid for its contract and for the design input; the session reads what was measured.
type measuredShells struct{ shells []openShell }

func (e *measuredShells) Error() string { return e.result() + ": " + e.shells[0].reasons[0] }

// result is the refusal in one line of the ledger: how many faults, and of which shells.
func (e *measuredShells) result() string {
	names, faults := make([]string, len(e.shells)), 0
	for i, sh := range e.shells {
		names[i] = sh.name
		faults += len(sh.reasons)
	}
	of := "the shell " + names[0]
	if len(names) > 1 {
		of = "the shells " + strings.Join(names, ", ")
	}
	return "the measured check found " + countOf(faults, "fault") + " of " + of
}

// section is what the outline's session is told when it is asked once more: the heading of every answer that could
// not be used, then for each shell the sentence of the measured check and one reason for each fault, as for a screen
// (measuredSection), and how to hand the outline back.
func (e *measuredShells) section(c schema.Contract) string {
	var b strings.Builder
	b.WriteString("## Your answer could not be used\n\n")
	for _, sh := range e.shells {
		b.WriteString(measuredFaults("The shell "+mdsafe.Line(sh.name), sh.reasons))
	}
	return b.String() + mendEveryFault(c)
}

// shellRenderer is what draws the shells of the outline of node id, and the fanout node it belongs to: the fanout
// that fans out over the outline and joins a UI design. ok is false when nothing draws them: no such fanout, a fanout
// that sets render: skip, or a run that cannot draw. The fanout says the last one itself, with the reason and the
// ways out, before any screen session (fanoutRenderer), so the outline's node only draws nothing.
func shellRenderer(r *run.Run, id string) (schema.Node, *renderer, bool) {
	nodes := r.Nodes()
	i := slices.IndexFunc(nodes, func(m schema.Node) bool {
		return m.Kind == schema.KindFanout && m.Over == id && schema.Contract(m.Assemble) == schema.ContractUI
	})
	if i < 0 || nodes[i].Render == schema.RenderSkip || len(nodes[i].Body) != 1 || r.Setup.Design == nil {
		return schema.Node{}, nil, false
	}
	leaves, err := outlineLeaves(r, nodes[i])
	if err != nil {
		return schema.Node{}, nil, false
	}
	d, err := rendererOf(r, nodes[i].ID, leaves)
	if err != nil {
		return schema.Node{}, nil, false
	}
	return nodes[i], d, true
}

// measureOutlineShells is the measured check of the shells of o, the answer of the outline's node n, which passed
// the static check. Each shell is drawn alone, under the attempt of the session that answered. With no fault, or
// with nothing that draws (shellRenderer), the answer stands. A fault of the first answer refuses it (a
// *measuredShells), so the session is asked once more with what was measured. A fault of the second answer (again)
// does not: the outline is kept, the ledger says so, and the fanout reads the kept verdict and hands the open
// findings to the UI gate. An error that is not about the answer, such as a drawing that failed twice, ends the node
// with no session asked again (a *verifyStop).
func measureOutlineShells(ctx context.Context, r *run.Run, n schema.Node, o schema.UIOutline, again bool) error {
	f, d, ok := shellRenderer(r, n.ID)
	if !ok {
		return nil
	}
	attempt := r.State.Attempts[n.ID]
	var open []openShell
	for _, sh := range o.Shells {
		res, _, err := measureShell(ctx, r, d, f, o, sh, attempt)
		if err != nil {
			return &verifyStop{drawingError(err, "the node of the outline failed before its answer was kept, and a resume runs the node again")}
		}
		if reasons := shellReasons(res); len(reasons) > 0 {
			open = append(open, openShell{name: sh.Name, reasons: reasons, pictures: shellPictures(f, sh.Name, attempt)})
		}
	}
	switch {
	case len(open) == 0:
		return nil
	case !again:
		return &measuredShells{open}
	}
	for _, sh := range open {
		err := r.Log(gungnir.Event{Name: gungnir.EventCheckResult, Node: n.ID, Attempt: attempt, Realm: d.realm.Name,
			Result: fmt.Sprintf("%s: the outline is kept with %s of the shell %s", d.check, countOf(len(sh.reasons), "open finding"), sh.name),
			Note:   "the session of the outline was asked twice: no session is asked again, the UI gate shows them, and the pictures are in " + sh.pictures})
		if err != nil {
			return &verifyStop{err}
		}
	}
	return nil
}

// fanoutShells is the verdict of each shell of the outline o, read by fanout node n before any screen session: the
// one the outline's node kept under attempt, the attempt of the outline's output, or a new drawing when nothing valid
// is kept, as for an outline that an earlier Odin kept. It returns the open findings by shell name, which the node
// hands to the UI gate when it finishes (State.MeasuredShells). A fault stops nothing here and asks no session: the
// outline is kept, and a screen cannot mend a shell. With no renderer (render: skip) nothing is read. A drawing that
// fails twice fails the node: the outline stays kept, and a resume draws again.
func fanoutShells(ctx context.Context, r *run.Run, n schema.Node, d *renderer, o schema.UIOutline, attempt int) (run.OpenFindings, error) {
	if d == nil {
		return nil, nil
	}
	open := run.OpenFindings{}
	for _, sh := range o.Shells {
		res, drew, err := measureShell(ctx, r, d, n, o, sh, attempt)
		if err != nil {
			return nil, drawingError(err, "the outline is kept, and a resume draws it again")
		}
		reasons := shellReasons(res)
		if len(reasons) == 0 {
			continue
		}
		open[sh.Name] = run.Measured{Reasons: reasons, Pictures: shellPictures(n, sh.Name, attempt)}
		if !drew { // the outline's node said it, when it kept the outline
			continue
		}
		err = r.Log(gungnir.Event{Name: gungnir.EventCheckResult, Node: n.ID, Realm: d.realm.Name,
			Result: fmt.Sprintf("%s: the shell %s has %s", d.check, sh.Name, countOf(len(reasons), "open finding")),
			Note: "the outline " + n.Over + " is kept, and no session is asked for a fault of its shell: the UI gate shows them, and the pictures are in " +
				open[sh.Name].Pictures})
		if err != nil {
			return nil, err
		}
	}
	return open, nil
}

// shellNote is what the ledger says of faults of a screen's page that live only in its shell: they are no reason for
// the screen, and where the verdict of the shell drawn alone is, which is the one that counts for the shell.
func shellNote(f *fanout, screen schema.Screen, faults []uimeasure.Fault, kept string) string {
	reasons := uimeasure.Reasons(faults)
	note := reasons[0]
	if more := len(reasons) - 1; more > 0 {
		note += fmt.Sprintf(", and %d more", more)
	}
	note += "; in " + path.Join(kept, manifestName)
	if screen.Shell == "" {
		return note
	}
	return note + ". The shell " + screen.Shell + " was measured alone, before any screen session: its own verdict is in " +
		path.Join(shellPictures(f.n, screen.Shell, f.outlineAttempt), manifestName)
}
