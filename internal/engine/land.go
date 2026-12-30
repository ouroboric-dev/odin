package engine

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/guardrail"
	"github.com/ouroboric-dev/odin/internal/leaf"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/merge"
	"github.com/ouroboric-dev/odin/internal/pointer"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/shrink"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// runMerge lands the run's branch of n's leaf on the leaf's main through the merge gate (spec
// §4.5). The gate's checks are n's pack checks, run in the leaf on the branch with main merged in.
// The merged commit becomes the leaf's checkpoint, and the commit Landed names. With n's recheck: changed, the gate
// runs no check on a head whose loop's checks passed with what they would read now (keptChecks; change
// checks-run-once). A refusal fails the node: the work goes back to the loop (Phase 4), and a resume starts the gate
// again from the last checkpoint.
// leafGit is a leaf as the git that guardrail reads: with the git dir Odin chose, never the leaf's own .git file.
type leafGit struct{ l *leaf.Leaf }

func (g leafGit) Run(ctx context.Context, args ...string) (string, error) {
	return g.l.Git(ctx, args...)
}
func (g leafGit) Output(ctx context.Context, args ...string) ([]byte, error) {
	return g.l.Output(ctx, args...)
}

// shownGuard ties an approval at guardrail-change to what the stop showed: a node that was approved passes its guard
// when the guarded change is the one that the person saw, and stops again when it is another.
type shownGuard struct {
	dir        string // the repo the change is made in
	approved   bool
	shown, now string   // the guarded change (guardedChange) of the stop, and the one of this land or move
	base, to   string   // the two sides of this one: commits, or for a move the project's commit and the tree it would commit
	paths      []string // the guarded paths it touches
}

func shownAt(s *run.State, node, dir string) *shownGuard {
	return &shownGuard{dir: dir, approved: s.GuardWaived[node], shown: s.GuardShown[node]}
}

// pass is guardErr, what the guard said of base..head in repo, or nil when it was approved. head is asked only when
// something is guarded.
func (g *shownGuard) pass(ctx context.Context, repo guardrail.Git, guardErr error, base string, head func() (string, error)) error {
	var ge *guardrail.Error
	if !errors.As(guardErr, &ge) {
		return guardErr
	}
	to, err := head()
	if err != nil {
		return err
	}
	g.base, g.to, g.paths = base, to, nil
	for _, h := range ge.Hits {
		g.paths = append(g.paths, h.Path)
	}
	if g.now, err = guardedChange(ctx, repo, base, to, g.paths); err != nil {
		return err
	}
	if g.approved && g.now == g.shown {
		return nil
	}
	return guardErr
}

// shows tells a person how to see the change that an approval covers: git's own diff of the guarded paths, which no
// attribute, setting or replaced object of the repo hides. less then draws each control and formatting character of the
// diff as text, whatever the person's LESS says. The person pastes the line into a shell of their own, so a name that is
// more than plain is not in it: without a path the command shows the whole change, and without the folder there is none.
func (g *shownGuard) shows() string {
	if !plainWord(g.dir) {
		return fmt.Sprintf("The approval covers the change of the paths above from %s to %s, and nothing else in a guarded path. "+
			"There is no command here that shows it: the name of the project's folder holds a character that a shell may read as more than a name.\n", g.base, g.to)
	}
	text, paths := "The approval covers what this command shows, and nothing else in a guarded path:", g.paths
	for _, p := range g.paths {
		if !plainWord(p) {
			text = "The approval covers the change of the paths above, and nothing else in a guarded path. This command shows the whole change, " +
				"since the name of a guarded path holds a character that a shell may read as more than a name:"
			paths = nil
			break
		}
	}
	command := append([]string{"git", "--no-replace-objects", "-c", "core.fsmonitor=false", "--literal-pathspecs", "-C", g.dir,
		"diff", "--text", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=none", "--submodule=short",
		g.base, g.to, "--"}, paths...)
	return text + "\n\n    " + shell.Line(command...) + " | less -+R -+r -U\n"
}

// plainWord says whether s is letters, digits, and the marks that mean nothing between single quotes in bash, zsh and fish. It is
// narrower than what shell.Line can hold: a name in the command that an approval rests on takes no other mark.
func plainWord(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" '._-/+,=@%:;()[]{}<>~*?#$&|^", r)
	})
}

// guardedChange identifies what base..head does to paths, the guarded ones: the paths, and the mode and content of each on
// both sides, as one hash.
func guardedChange(ctx context.Context, repo guardrail.Git, base, head string, paths []string) (string, error) {
	raw, err := repo.Output(ctx, append([]string{"--literal-pathspecs", "diff", "--raw", "-z", "--no-renames", "--no-abbrev", "--ignore-submodules=none", base, head, "--"}, paths...)...)
	return fmt.Sprintf("%x", sha256.Sum256(append([]byte(strings.Join(paths, "\x00")+"\x00\x00"), raw...))), err
}

// indexTree is the tree that the git commands of steps make of base in the repo at dir, in an index of its own. steps
// gets a folder for its own files, which is removed.
func indexTree(ctx context.Context, r *run.Run, dir, base string, steps func(tmp string) ([][]string, error)) (string, error) {
	tmp, err := os.MkdirTemp(r.Dir, "guard-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	more, err := steps(tmp)
	if err != nil {
		return "", err
	}
	var out []byte
	for _, args := range slices.Concat([][]string{{"read-tree", base}}, more, [][]string{{"write-tree"}}) {
		if out, err = git.OutputEnv(ctx, dir, []string{"GIT_INDEX_FILE=" + filepath.Join(tmp, "index")}, args...); err != nil {
			return "", err
		}
	}
	return strings.TrimSpace(string(out)), nil
}

// stopAtGuard stops node n, an init or a publication, at guardrail-change when err, what the guard said of base..to in
// repo (a leaf's path, or "" for the project), names a guarded path, unless a person approved this change (shownGuard).
func stopAtGuard(ctx context.Context, r *run.Run, n schema.Node, repo string, g guardrail.Git, err error, base, to string) error {
	dir := r.Project
	if repo != "" {
		dir = r.RepoDir(repo)
	}
	guarded := shownAt(r.State, n.ID, dir)
	err = guarded.pass(ctx, g, err, base, func() (string, error) { return to, nil })
	var ge *guardrail.Error
	if errors.As(err, &ge) {
		delete(r.State.GuardWaived, n.ID)
		r.State.GuardShown[n.ID] = guarded.now
		if repo == "" { // a leaf's commit is on the run's branch; the tree of a change of the project is on nothing
			if _, err := git.Run(ctx, r.Project, "update-ref", shownRef(r, n), to); err != nil {
				return err
			}
		}
		return &hardStop{gate: gungnir.GateGuardrailChange, err: named(ge, repo), guard: guarded}
	}
	if err == nil && guarded.now != "" { // approved, and only for this change: the next one of the node stops again
		forgetGuard(ctx, r, n)
	}
	return err
}

// named is err with its paths, which are from the repository at repo, from the project.
func named(err *guardrail.Error, repo string) error {
	from := &guardrail.Error{}
	for _, h := range err.Hits {
		from.Hits = append(from.Hits, guardrail.Hit{Path: path.Join(repo, h.Path), Why: h.Why})
	}
	return from
}

// shownRef keeps the tree that a stop of n shows, until the change is made.
func shownRef(r *run.Run, n schema.Node) string { return "refs/ygg/" + r.State.ID + "/shown/" + n.ID }

// forgetGuard drops what was shown and approved at the stops of n, an init or a publication.
func forgetGuard(ctx context.Context, r *run.Run, n schema.Node) {
	if r.State.GuardShown[n.ID] != "" {
		_, _ = git.Run(ctx, r.Project, "update-ref", "-d", shownRef(r, n)) // a ref that stays costs a tree, and no change
	}
	delete(r.State.GuardWaived, n.ID)
	delete(r.State.GuardShown, n.ID)
}

// guardFiles is stopAtGuard for files that n is about to write to the project, by path, and to remove from it. The
// built-in entries alone guard them. The tree they make is what is judged and shown: a file that is there already as it
// would be written is no change. created is the folder of the repository that the files are the first of, or "" when they
// are the project's own.
func guardFiles(ctx context.Context, r *run.Run, n schema.Node, created string, write map[string][]byte, remove []string) error {
	paths := slices.Concat(slices.Sorted(maps.Keys(write)), remove)
	inRepo := slices.Clone(paths)
	for i, p := range inRepo {
		inRepo[i] = strings.TrimPrefix(p, created+"/")
	}
	if !guardrail.MayStop(inRepo) {
		return nil
	}
	base, err := git.Run(ctx, r.Project, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	to, err := indexTree(ctx, r, r.Project, base, func(tmp string) ([][]string, error) {
		var steps [][]string
		for _, p := range paths {
			data, ok := write[p]
			if !ok {
				steps = append(steps, []string{"update-index", "--force-remove", "--", p})
				continue
			}
			blob := filepath.Join(tmp, "blob")
			if err := os.WriteFile(blob, data, 0o600); err != nil {
				return nil, err
			}
			id, err := git.Run(ctx, r.Project, "hash-object", "-w", "--path="+p, blob) // as git add would store it
			if err != nil {
				return nil, err
			}
			mode := "100644"
			if st, err := os.Lstat(filepath.Join(r.Project, filepath.FromSlash(p))); err == nil && st.Mode()&0o111 != 0 {
				mode = "100755" // writing a file that is there keeps its mode
			}
			steps = append(steps, []string{"update-index", "--add", "--replace", "--cacheinfo", mode, id, p})
		}
		return steps, nil
	})
	if err != nil {
		return err
	}
	g := guardrail.Dir(r.Project)
	if created != "" {
		return stopAtGuard(ctx, r, n, "", g, guardrail.CheckNewRepo(ctx, g, created, base, to), base, to)
	}
	return stopAtGuard(ctx, r, n, "", g, guardrail.CheckBuiltIn(ctx, g, base, to), base, to)
}

func runMerge(ctx context.Context, r *run.Run, n schema.Node) error {
	attempt, err := startAttempt(r, n)
	if err != nil {
		return err
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventNodeStarted, Node: n.ID, Attempt: attempt}); err != nil {
		return err
	}
	l, err := r.Leaf(n.Repo)
	if err != nil {
		return err
	}
	rec := r.State.Leaves[n.Repo]
	began := time.Now()
	spec := merge.Spec{Leaf: l, Branch: rec.Branch, Base: "main", Lock: r.LockFile(n.Repo),
		Check: func(ctx context.Context) error {
			head, err := l.Head(ctx)
			if err != nil {
				return err
			}
			if err := landsDesign(ctx, r, n, attempt, head); err != nil { // the commit that lands holds the same design
				return err
			}
			return tidied(ctx, l, runChecks(ctx, r, n, attempt, n.Checks, n.Repo, l.Dir()))
		}}
	var kept []run.CheckRecord // the records the gate kept, when it ran no check
	if n.Rechecks() == schema.RecheckChanged {
		spec.Kept = func(ctx context.Context, head, base string) bool {
			var ok bool
			kept, ok = keptChecks(ctx, r, n, rec.Checked, head, base, time.Now())
			return ok
		}
	}
	// Main may have moved while a stop waited, so an approved land is checked too: it passes when the guarded change is
	// the one that the stop showed.
	guarded := shownAt(r.State, n.ID, l.Dir())
	spec.Guard = func(ctx context.Context, base, head string) error {
		// Before a person is asked about main: a land that was stopped after it moved main is the run's, not theirs.
		// A land of a task and a land outside one are both recorded, so a resume knows it.
		if err := settleLands(ctx, l, &rec, base); err != nil {
			return err
		}
		r.State.Leaves[n.Repo] = rec
		if err := personsDesign(ctx, r, n, base, "nothing was landed"); err != nil {
			return err
		}
		if err := guarded.pass(ctx, leafGit{l}, guardrail.Check(ctx, leafGit{l}, base, head, nil), base, func() (string, error) { return head, nil }); err != nil {
			return err
		}
		return saveLand(ctx, r, l, n.Repo, &rec, base, head)
	}
	res, landErr := merge.Land(ctx, spec)
	// A waiver is for the next land only: whatever came of it, a later land is not waived.
	delete(r.State.GuardWaived, n.ID)
	delete(r.State.GuardShown, n.ID)
	var hs *hardStop
	if errors.As(landErr, &hs) { // the sandbox broke a hardening rule
		return hs
	}
	var ge *guardrail.Error
	if errors.As(landErr, &ge) { // the branch changes a path that is guarded in the leaf
		// The branch, with the base merged in, is what the stop shows and what waits for the person: a resume holds the
		// leaf to it, so the approval is for this commit (restoreLeaves).
		rec.Checkpoint = res.Checked
		r.State.Leaves[n.Repo], r.State.GuardShown[n.ID] = rec, guarded.now
		return &hardStop{gate: gungnir.GateGuardrailChange, err: landErr, guard: guarded}
	}
	if leaf.IsPolicy(landErr) { // a check rewrote the leaf's .git or planted a repository
		return &hardStop{gate: gungnir.GatePolicyViolation, err: landErr}
	}
	ev := gungnir.Event{Name: gungnir.EventNodeFinished, Node: n.ID, Attempt: attempt, Task: n.Task,
		DurationMS: time.Since(began).Milliseconds()}
	if landErr != nil {
		if workRefused(landErr) && res.Checked != "" {
			// The branch, with the base merged in, is what the checks refused: the loop goes on from there.
			rec.Checkpoint = res.Checked
			r.State.Leaves[n.Repo] = rec
		}
		return failLanding(r, n, ev, landErr)
	}
	rec.Checkpoint, rec.Landed = res.Merged, res.Merged
	r.State.Leaves[n.Repo] = rec
	ev.Result, ev.Commit = "merged into main", res.Merged
	summary := fmt.Sprintf("merged %s into main at %s", rec.Branch, res.Merged)
	if res.Kept {
		ev.Note = keptNote(res.Merged, kept)
		summary += "; checks passed in the loop"
	}
	if err := r.Log(ev); err != nil {
		return err
	}
	r.State.Summaries[n.ID] = summary
	return nil
}

// recheckBound is how old the oldest record a land keeps may be (change checks-run-once, Q2): the advisory services
// that some checks ask answer differently over time.
const recheckBound = 24 * time.Hour

// keptChecks says whether the records cover every check of the merge node n's list on head, the branch's head with
// base merged in, and returns them (change checks-run-once). Each record must be of head, ended on base, with the
// realm pin, the design hash, the consumed contract's commit and the binding contract's variables that the gate would
// give the check now, less than recheckBound before now, and head holds the same design. Anything missing, different or unreadable is a no: the gate then runs every check.
func keptChecks(ctx context.Context, r *run.Run, n schema.Node, records []run.CheckRecord, head, base string, now time.Time) ([]run.CheckRecord, bool) {
	if len(n.Checks) == 0 {
		return nil, false
	}
	rl, err := r.Setup.NodeRealm(n)
	if err != nil || rl.Hash == "" {
		return nil, false
	}
	if why, err := r.DesignProblem(ctx, rl, n.Repo, head); err != nil || why != "" {
		return nil, false // the gate then says it (landsDesign)
	}
	contract, err := apiContractOf(ctx, r, n)
	if err != nil {
		return nil, false
	}
	bound, err := boundEnv(r, n.ID)
	if err != nil {
		return nil, false
	}
	var kept []run.CheckRecord
	for _, name := range n.Checks {
		i := slices.IndexFunc(records, func(c run.CheckRecord) bool { return c.Check == name && c.Commit == head && c.Full() })
		if i < 0 {
			return nil, false
		}
		c := records[i]
		if c.Commit != head || c.Main != base || c.RealmSHA256 != rl.Hash || c.DesignSHA256 != r.State.DesignHash(n.Repo) ||
			c.Contract != contract.Commit || c.Bound != boundKey(bound) || c.Ended.IsZero() || c.Ended.After(now) || now.Sub(c.Ended) >= recheckBound {
			return nil, false
		}
		kept = append(kept, c)
	}
	return kept, true
}

// keptNote is the note of a land that ran no check: on what commit the checks passed, in which loop and attempt.
func keptNote(commit string, kept []run.CheckRecord) string {
	var names, where []string
	for _, c := range kept {
		names = append(names, c.Check)
		if w := fmt.Sprintf("loop %s, attempt %d", c.Loop, c.Attempt); !slices.Contains(where, w) {
			where = append(where, w)
		}
	}
	return fmt.Sprintf("checks not run again: %s passed on %s in %s", strings.Join(names, ", "), commit, strings.Join(where, "; "))
}

// runPointer moves n's leaf pointer in the leaf's parent umbrella to the leaf's main, one level
// (spec §3.4), under the parent's lock: n's pack checks run in the leaf at that commit, its
// acceptance checks in the parent, and the shrink guard reads the parent's generated files. When main
// is ahead of the leaf and holds the landed commit, the move takes main as it is and runs the checks
// on it; a main that does not hold the landed commit stops the node. With n's recheck: changed, the
// leaf's checks do not run when that commit is the one the leaf's last land checked and landed
// (change checks-run-once); the acceptance checks always run. A shrunk file stops the run at the hard
// approval point shrink-guard; failed checks fail the node.
func runPointer(ctx context.Context, r *run.Run, n schema.Node) error {
	attempt, err := startAttempt(r, n)
	if err != nil {
		return err
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventNodeStarted, Node: n.ID, Attempt: attempt}); err != nil {
		return err
	}
	nodes, err := tree.Resolve(ctx, r.Setup.Root, filepath.Join(r.Setup.ProjectPath, n.Repo))
	if err != nil {
		return err
	}
	parent, leafNode := nodes[len(nodes)-2], nodes[len(nodes)-1]
	child, err := filepath.Rel(parent.Dir, leafNode.Dir)
	if err != nil {
		return err
	}
	parentRepo, err := filepath.Rel(r.Project, parent.Dir)
	if err != nil {
		return err
	}
	l, err := r.Leaf(n.Repo)
	if err != nil {
		return err
	}
	to, err := l.Rev(ctx, "main")
	if err != nil {
		return err
	}
	if judged, ok := r.State.Judged[n.ID]; ok && judged != to {
		// A pointer-contract gate judged the move to another commit; main moved on since (spec §3.4).
		return &nodeFailure{fmt.Errorf("main of %s is at %.12s, but the pointer-contract gate judged the move to %.12s; no command runs the gate again: move main of %s back to that commit and resume, or start a new run", n.Repo, to, judged, n.Repo)}
	}
	if head, err := l.Head(ctx); err != nil {
		return err
	} else if head != to {
		// Main is ahead of the leaf. The move takes main as it is only when main holds the landed commit: a main
		// put back before the landing has the run's work off it, and the move must stop, not take main as it is.
		if rec := r.State.Leaves[n.Repo]; rec.Landed != "" {
			if _, err := l.Git(ctx, "merge-base", "--is-ancestor", rec.Landed, to); err != nil {
				return &nodeFailure{fmt.Errorf("main of %s is at %.12s, which does not hold the landed commit %.12s; put main back to that commit and resume, or start a new run", n.Repo, to, rec.Landed)}
			}
		}
	}
	if err := shipRouting(r, n, attempt, parent); err != nil {
		return err
	}
	s := r.State
	check := func(ctx context.Context) error {
		return tidied(ctx, l, runChecks(ctx, r, n, attempt, n.Checks, n.Repo, l.Dir()))
	}
	var kept string // the note of a move that does not run the leaf's checks again
	if rec := s.Leaves[n.Repo]; n.Rechecks() == schema.RecheckChanged && rec.Landed != "" && rec.Landed == to {
		check, kept = nil, landedNote(rec)
	}
	began := time.Now()
	guarded := shownAt(s, n.ID, parent.Dir)
	guard := func(ctx context.Context, changed []string, tree string) error {
		at, err := git.Run(ctx, parent.Dir, "rev-parse", "HEAD")
		if err != nil {
			return err
		}
		repo := guardrail.Dir(parent.Dir)
		return guarded.pass(ctx, repo, guardrail.CheckPaths(ctx, repo, at, changed), at, func() (string, error) { return tree, nil })
	}
	res, moveErr := pointer.Move(ctx, pointer.Spec{Parent: parent, Child: child, Leaf: l, To: to, Guard: guard,
		Lock:  r.LockFile(parentRepo),
		Check: check,
		Acceptance: func(ctx context.Context) error {
			return runAcceptance(ctx, r, n, attempt, parent.Dir, n.Repo, to)
		},
		Generated: n.Generated, SkipShrink: s.Waived[n.ID],
		Message: fmt.Sprintf("Move %s to %.12s (run %s, node %s)", child, to, s.ID, n.ID)})
	var hs *hardStop
	if errors.As(moveErr, &hs) { // the sandbox broke a hardening rule
		return hs
	}
	// A waiver is for the next move only: whatever came of it, a later move is not waived (backlog B-010).
	delete(s.Waived, n.ID)
	delete(s.GuardWaived, n.ID)
	delete(s.GuardShown, n.ID)
	var ge *guardrail.Error
	if errors.As(moveErr, &ge) { // the move commits a path that is guarded in the parent
		if _, err := git.Run(ctx, parent.Dir, "update-ref", shownRef(r, n), guarded.to); err != nil {
			return err
		}
		s.GuardShown[n.ID] = guarded.now
		return &hardStop{gate: gungnir.GateGuardrailChange, err: named(ge, parentRepo), guard: guarded}
	}
	var se *shrink.Error
	if errors.As(moveErr, &se) {
		// The attempt the node_started line opened closes in the ledger (backlog B-010).
		fail := gungnir.Event{Name: gungnir.EventNodeFailed, Node: n.ID, Attempt: attempt, Task: n.Task, Result: moveErr.Error(),
			DurationMS: time.Since(began).Milliseconds()}
		if err := r.Log(fail); err != nil {
			return err
		}
		if guarded.now != "" {
			// The guard passed because a person approved it. That approval is tied to its content, so it holds for the
			// move after this stop; the one of the shrink guard is tied to none, and is given again.
			s.GuardWaived[n.ID], s.GuardShown[n.ID] = true, guarded.now
		}
		return &hardStop{gate: gungnir.GateShrinkGuard, err: moveErr}
	}
	if leaf.IsPolicy(moveErr) { // a check rewrote the leaf's .git or planted a repository
		return &hardStop{gate: gungnir.GatePolicyViolation, err: moveErr}
	}
	ev := gungnir.Event{Name: gungnir.EventNodeFinished, Node: n.ID, Attempt: attempt, Task: n.Task,
		DurationMS: time.Since(began).Milliseconds()}
	if moveErr != nil {
		if err := personsDesign(ctx, r, n, to, "the pointer was not moved"); err != nil {
			moveErr = err
		}
		return failLanding(r, n, ev, moveErr)
	}
	if guarded.shown != "" {
		_, _ = git.Run(ctx, parent.Dir, "update-ref", "-d", shownRef(r, n)) // a ref that stays costs a tree, and no move
	}
	if res.Commit != "" {
		moved := gungnir.Event{Name: gungnir.EventPointerMoved, Node: n.ID, Attempt: attempt, Task: n.Task, Commit: res.Commit,
			Note: fmt.Sprintf("%s: %.12s -> %.12s", filepath.Join(parentRepo, child), res.From, res.To)}
		if err := r.Log(moved); err != nil {
			return err
		}
	} else if attempt > 1 {
		// The pointer is already there on a later attempt: an earlier attempt moved it, and the ledger may
		// not have the line, if the process died between the commit and the line (backlog B-010).
		logged, err := ledger.Has(filepath.Join(r.Dir, "ledger.jsonl"), func(e gungnir.Event) bool {
			return e.Name == gungnir.EventPointerMoved && e.Node == n.ID
		})
		if err != nil {
			return err
		}
		if !logged {
			moved := gungnir.Event{Name: gungnir.EventPointerMoved, Node: n.ID, Attempt: attempt, Task: n.Task,
				Note: fmt.Sprintf("%s: already at %.12s; an earlier attempt moved it and the run didn't record it", filepath.Join(parentRepo, child), res.To)}
			if err := r.Log(moved); err != nil {
				return err
			}
		}
	}
	ev.Result, ev.Commit, ev.Note = "moved "+child, res.Commit, kept
	if err := r.Log(ev); err != nil {
		return err
	}
	s.Summaries[n.ID] = fmt.Sprintf("moved %s to %s", child, to)
	return nil
}

// landedNote is the note of a move to the commit the leaf's last land checked and landed, which runs no leaf check:
// that commit, and the loop and attempt the checks passed in when the land kept the loop's records of it.
func landedNote(rec run.LeafRecord) string {
	note := "leaf checks not run again: land checked and landed " + rec.Landed
	var on []run.CheckRecord
	for _, c := range rec.Checked {
		if c.Commit == rec.Landed && c.Full() {
			on = append(on, c)
		}
	}
	if len(on) > 0 {
		note = keptNote(rec.Landed, on)
	}
	return note
}

// The folders of a website and of the API it consumes, from the top of the snapshot, for its acceptance check.
const (
	WebDirEnv = "YGG_WEB_DIR"
	APIDirEnv = "YGG_API_DIR"
)

// runAcceptance runs a pointer node's acceptance checks (change voluspa): for each check the node names, the
// check of each realm of the leaves of the umbrella at parentDir, which lists the leaf, that defines it, in realm-name order,
// the first failure being the move's. In a run with a sandbox, each realm's check runs in a sandbox of its own that holds a snapshot of
// that umbrella, on that realm's acceptance stack, over the committed files of every leaf, the one being moved
// at the commit it moves to; nothing of a leaf's working copy or git dir is in it, and what the check writes
// stays in the snapshot. With no sandbox, the same checks run on the host in the umbrella, as before. No
// realm having the check is a failure, never a pass: Prepare refuses such a project and checkMoves such a task, and this is the
// second line.
//
// In such a sandbox the check of a realm of websites runs once for each of them, at every move (run.MoveRuns), with
// the command of its shape and its folders in WebDirEnv and APIDirEnv. When the umbrella has several, each has a snapshot of
// its own, whose sandbox is stopped before the next website's starts, and which is removed when the website passed. A failure
// names the website and says how many were left.
func runAcceptance(ctx context.Context, r *run.Run, n schema.Node, attempt int, parentDir, leafRepo, to string) error {
	for _, c := range n.Acceptance {
		runs, err := r.Setup.MoveRuns(leafRepo, c)
		if err != nil {
			return &nodeFailure{err}
		}
		if len(runs) == 0 {
			return &nodeFailure{fmt.Errorf("node %s runs the acceptance check %s, and no realm of the project that lists %s has an acceptance check %s", n.ID, c, leafRepo, c)}
		}
		// The scenarios check runs the scenarios that are due at the move, in the snapshot, within the scenarios' own time
		// limit; with none due it is skipped, and its line says so (CS-T16).
		timeout, env := time.Duration(n.Timeout), map[string]string(nil)
		if c == ScenariosRung {
			due, limit := moveScenarios(r, n)
			if len(due) == 0 {
				if err := r.Log(gungnir.Event{Name: gungnir.EventCheckResult, Node: n.ID, Attempt: attempt, Result: ScenariosRung + ": skipped", Note: "no scenario is due"}); err != nil {
					return err
				}
				continue
			}
			if r.Sandbox == nil {
				return &nodeFailure{fmt.Errorf("node %s runs the scenarios at its move, which run in a snapshot sandbox, and this run has none", n.ID)}
			}
			timeout, env = limit, map[string]string{ScenariosEnv: scenariosFolder(r), ScenarioTagsEnv: scenarioTags(due)}
		}
		left := 0 // websites still to check
		for _, one := range runs {
			if one.Leaf != "" {
				left++
			}
		}
		several := left > 1
		for _, one := range runs {
			rl, about, env := one.Realm, &acceptance{}, env
			if one.Leaf != "" {
				left--
				env = map[string]string{WebDirEnv: one.Dir}
				if one.API != "" {
					env[APIDirEnv] = one.API
				}
				if several {
					about = &acceptance{website: one.Leaf, left: left}
				}
			}
			exec := func(argv []string, logPath string) (error, error) {
				return command(ctx, r, n.ID, "", parentDir, argv, time.Duration(n.Timeout), logPath)
			}
			if r.Sandbox != nil {
				runner, err := r.MoveRunner(ctx, n.ID, rl, leafRepo, about.website, map[string]string{leafRepo: to})
				var se *run.SnapshotError
				if errors.As(err, &se) {
					return &nodeFailure{err}
				} else if err != nil {
					return sandboxStart(err)
				}
				if runner, err = withBound(r, n.ID, runner); err != nil {
					return err
				}
				if env != nil {
					runner = envRunner{runner, env}
				}
				exec = func(argv []string, logPath string) (error, error) {
					return commandOn(ctx, runner, n.ID, argv, timeout, logPath)
				}
			}
			err := runChecksWith(ctx, r, n, attempt, []string{c}, rl, about, exec)
			if about.website != "" { // each has the services of the whole product, so no two websites' sandboxes are up at a time
				key := run.SnapshotKey(n.ID, rl, about.website)
				err = errors.Join(err, r.DownSandbox(context.WithoutCancel(ctx), key))
				if err == nil { // a website that failed keeps its snapshot, for a person to look at
					err = r.RemoveSnapshot(key)
				}
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// failLanding fails a merge or pointer node that the gate refused, or whose target another process
// holds. Anything else is a failure of Odin itself. A gate that refused because a check ran and failed on
// the work sends the work back into the loop that made it when the node names one (spec §4.5, back_to); a
// base that doesn't merge cleanly, a target another process holds, and a refusal for Odin's own failure
// under the checks (an interrupt, a sandbox that failed, a check the realm lacks, a leaf that couldn't be
// tidied) fail the node, since the implementer can't fix any of them (review I-5). So does a person's change to design/
// on main (designMoved).
func failLanding(r *run.Run, n schema.Node, ev gungnir.Event, err error) error {
	var mr *merge.Refused
	var pr *pointer.Refused
	var dm *designMoved
	if !errors.As(err, &mr) && !errors.As(err, &pr) && !errors.As(err, &dm) && !errors.Is(err, lock.ErrHeld) {
		return err
	}
	ev.Name, ev.Result = gungnir.EventNodeFailed, err.Error()
	if lerr := r.Log(ev); lerr != nil {
		return lerr
	}
	if workRefused(err) {
		if sent, serr := sendBack(r, n, refusalOf(err)); sent || serr != nil {
			return serr
		}
	}
	return &nodeFailure{err}
}

// workRefused reports whether a gate refused the work because one of its checks ran and failed: a merge
// gate's checks, or a pointer move's checks or acceptance.
func workRefused(err error) bool {
	var mr *merge.Refused
	var pr *pointer.Refused
	var cf *checkFailed
	if !errors.As(err, &cf) {
		return false
	}
	return (errors.As(err, &mr) && mr.Why == merge.WhyChecks) || errors.As(err, &pr)
}

// tidied returns the checks' own result, after putting the leaf back to the commit they ran on, so
// no file a check wrote blocks the next run (backlog B-004). A leaf the checks left breaking a sandbox
// rule isn't cleaned: that is the error, for a hard stop.
func tidied(ctx context.Context, l *leaf.Leaf, checkErr error) error {
	if err := l.Tidy(ctx); err != nil {
		return err
	}
	return checkErr
}
