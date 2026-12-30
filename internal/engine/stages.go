package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/leaf"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// FeaturesFile is where Odin writes the plan's tasks and where each stands, in the project (spec §3.3 rule 2).
const FeaturesFile = ".factory/features.json"

// runTasks reads the plan, the typed output of the node n names with from (ygg.plan/v1), checks every task is ready
// (the Definition of Ready, spec §4.2) and derives features.json from it. A plan that isn't ready is a refusal: it
// goes back to the node n names with back_to, the planner, as input with every problem listed; with no back_to, or
// once the returns are used, the node fails. A blocked plan says what only a person can give, so it stops the run
// for one, in every mode, and is not sent back. The tasks of a ready plan are recorded in build order, in run.json
// and in features.json, with all of them to do. A node that names a leaves file also checks that the project's
// runtime realm provides every need of the file's realms (spec §6.1): init runs after it, and the plan can't change
// the leaves file, so an unmet need fails the node and goes back to no one.
func runTasks(ctx context.Context, r *run.Run, n schema.Node) error {
	attempt, err := startAttempt(r, n)
	if err != nil {
		return err
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventNodeStarted, Node: n.ID, Attempt: attempt}); err != nil {
		return err
	}
	fs, source, sum, spec, refusal, err := readPlan(ctx, r, n)
	if err != nil {
		return err
	}
	if refusal != "" {
		ev := gungnir.Event{Name: gungnir.EventNodeFailed, Node: n.ID, Attempt: attempt, Result: firstLine(refusal)}
		if err := r.Log(ev); err != nil {
			return err
		}
		if sent, err := sendBack(r, n, refusal); sent || err != nil {
			return err
		}
		return &nodeFailure{errors.New(refusal)}
	}
	if err := cmp.Or(checkLeavesNeeds(r, spec), checkMoves(r, fs)); err != nil {
		if lerr := r.Log(gungnir.Event{Name: gungnir.EventNodeFailed, Node: n.ID, Attempt: attempt, Result: firstLine(err.Error())}); lerr != nil {
			return lerr
		}
		return &nodeFailure{err}
	}
	s := r.State
	s.Features, s.Parts, s.PlanSource, s.PlanSHA256 = nil, nil, source, sum
	if n.Parts {
		p, err := loadOutput[schema.Plan](r, n.From)
		if err != nil {
			return &nodeFailure{fmt.Errorf("the plan can't be read: %w", err)}
		}
		s.Parts = partRecords(r.Setup.Consumes, p)
	}
	for _, f := range fs {
		s.Features = append(s.Features, schema.FeatureRecord{Feature: f, Status: schema.TaskTodo})
	}
	if err := writeFeatures(r); err != nil {
		return err
	}
	s.Summaries[n.ID] = fmt.Sprintf("%d task(s) are ready, from the output of %s (%s)", len(fs), n.From, source)
	return r.Log(gungnir.Event{Name: gungnir.EventTasksReady, Node: n.ID, Attempt: attempt, Result: s.Summaries[n.ID]})
}

// readPlan reads the plan node n.From kept, as Odin validated it, and applies the Definition of Ready to its tasks.
// Nothing reads a tasks.md: Odin renders that file from this output, for people. A plan that isn't ready gives a
// refusal, in words for the planner; a blocked plan is a *hardStop at external-input, with the planner's reason; err
// is otherwise Odin's own failure. source is the kept output's path in the project and sum its SHA-256; spec is the
// leaves file the node points at, parsed, and nil when it points at none.
func readPlan(ctx context.Context, r *run.Run, n schema.Node) (fs []schema.Feature, source, sum string, spec *schema.Leaves, refusal string, err error) {
	p, err := loadOutput[schema.Plan](r, n.From)
	if err != nil {
		return nil, "", "", nil, "", &nodeFailure{fmt.Errorf("the plan can't be read: %w", err)}
	}
	if p.Blocked != nil {
		return nil, "", "", nil, "", &hardStop{gate: gungnir.GateExternalInput, err: fmt.Errorf("the plan is blocked: %s", p.Blocked.Reason)}
	}
	// Parts say what waits for a merge, and a plan built without the wait would be worse than none.
	if len(p.Parts) > 0 && !n.Parts {
		return nil, "", "", nil, "this graph asks for no parts: leave parts out of the plan", nil
	}
	if n.Parts && severalRepositories(p) && r.Operator == "" {
		return nil, "", "", nil, "", &nodeFailure{errPartsInPlace}
	}
	ref := r.State.Outputs[n.From]
	if source, err = filepath.Rel(r.Project, filepath.Join(r.Dir, filepath.FromSlash(ref.Path))); err != nil {
		return nil, "", "", nil, "", err
	}
	fs = schema.FeaturesFromPlan(p)
	leaves, spec, refusal, err := planLeaves(r, n)
	if err != nil || refusal != "" {
		return nil, "", "", nil, refusal, err
	}
	var opts []schema.ReadyOption
	b, err := bindingOf(r)
	if err != nil {
		return nil, "", "", nil, "", err
	}
	if b != nil {
		// A run with a binding contract: the plan must build each of its operations once, in the leaf that owns it.
		owner, err := contractLeaf(r, spec)
		if err != nil {
			return nil, "", "", nil, "", err
		}
		opts = append(opts, schema.WithContract(owner, b.ops))
	}
	// A run with scenarios: the plan must name each of them, in a task that comes late enough (CS-T10).
	withScenarios, err := scenariosReadiness(r, spec)
	if err != nil {
		return nil, "", "", nil, "", err
	}
	if withScenarios != nil {
		opts = append(opts, withScenarios)
	}
	var problems []schema.Problem
	if err := schema.CheckReady(fs, leaves, opts...); err != nil {
		var re *schema.ReadinessError
		switch {
		case errors.Is(err, schema.ErrContractLeaf):
			// The leaf that owns the contract is Odin's to find, never the planner's to fix.
			return nil, "", "", nil, "", &nodeFailure{fmt.Errorf("the run binds the contract that %s wrote, and no single leaf of the project owns the API's contract (a realm's leaf.contract): %w", b.node, err)}
		case errors.Is(err, schema.ErrWebLeaf):
			// The web leaf, the one whose realm runs the scenarios, is Odin's to find, never the planner's to fix.
			return nil, "", "", nil, "", &nodeFailure{fmt.Errorf("the run has scenarios, and no leaf of the project is of the realm that runs them (scenarios in its pack.yaml): %w", err)}
		case !errors.As(err, &re):
			return nil, "", "", nil, err.Error(), nil
		}
		problems = re.Problems
	}
	ui, err := uiDesignOf(r, n.From)
	if err != nil {
		return nil, "", "", nil, "", &nodeFailure{err}
	}
	hasUI := func(string) bool { return false }
	if ui != nil || slices.ContainsFunc(fs, func(f schema.Feature) bool { return len(f.Screens) > 0 }) {
		if hasUI, err = layerHasUI(r, spec); err != nil {
			return nil, "", "", nil, err.Error(), nil
		}
	}
	bound := ""
	if b != nil {
		bound = string(b.text)
	}
	if problems = append(problems, viewProblems(fs, ui, hasUI, bound)...); len(problems) > 0 {
		return nil, "", "", nil, (&schema.ReadinessError{Problems: problems}).Error(), nil
	}
	if fs, err = schema.ReadyOrder(fs); err != nil {
		return nil, "", "", nil, err.Error(), nil
	}
	if n.Parts {
		if fs, refusal, err = inParts(ctx, r, p, fs); err != nil || refusal != "" {
			return nil, "", "", nil, refusal, err
		}
	}
	return fs, filepath.ToSlash(source), ref.SHA256, spec, "", nil
}

// checkLeavesNeeds checks the needs of the realms of the leaves file spec (none when spec is nil), with the
// runtime realm the file pins or the project records. The realms are loaded from the realm store as init loads
// them, and nothing is recorded: init, after this node, takes them. Realms that can't be loaded, or pins that
// disagree, are not this node's to refuse: init refuses them, with every problem, before it creates anything.
func checkLeavesNeeds(r *run.Run, spec *schema.Leaves) error {
	if spec == nil {
		return nil
	}
	_, runtime, leafRealms, err := planLeafRealms(r, spec)
	if err != nil {
		return nil // init's refusal, which it makes before it creates anything
	}
	return r.Setup.CheckNeedsWith(runtime, leafRealms)
}

// checkMoves refuses a plan with a task that the graph could not land where it works, before its first task: the acceptance check of a move
// that no realm of the leaf's umbrella has, and in a project below also what works for the leaves of the project itself alone. A leaf that
// init is to make is init's to check.
func checkMoves(r *run.Run, fs []schema.Feature) error {
	var leaves []string
	for _, f := range fs {
		if _, _, _, ok := r.Setup.UmbrellaOf(f.Layer); ok && !slices.Contains(leaves, f.Layer) {
			leaves = append(leaves, f.Layer)
		}
	}
	for _, leaf := range leaves {
		if err := checkTask(r, leaf); err != nil {
			return fmt.Errorf("%s cannot have a task in this graph: %w", leaf, err)
		}
	}
	return nil
}

// checkTask asks checkMove about each node that a task in leaf would go through.
func checkTask(r *run.Run, leaf string) error {
	for _, each := range r.Setup.Graph.Nodes {
		if each.Kind != schema.KindForeach {
			continue
		}
		for _, n := range each.Body {
			if err := checkMove(r, n, leaf); err != nil {
				return err
			}
		}
	}
	return nil
}

// NoTaskBelow is a line for each project below in which no task of this graph can be, with the reason. It is for the start of a run:
// checkMoves refuses such a task when the plan is there, and paid for.
func NoTaskBelow(r *run.Run) (lines []string) {
	asked := map[string]bool{r.Project: true} // by the folder of the umbrella: checkMove says the same of each leaf in one
	for _, leaf := range r.Setup.ProjectLeaves() {
		u, _, _, ok := r.Setup.UmbrellaOf(leaf)
		if !ok || asked[u.Dir] {
			continue
		}
		asked[u.Dir] = true
		at, err := filepath.Rel(r.Project, u.Dir)
		if err == nil {
			err = checkTask(r, leaf)
		}
		if err != nil {
			lines = append(lines, fmt.Sprintf("This graph takes no task in %s: %v", at, err))
		}
	}
	return lines
}

func checkMove(r *run.Run, n schema.Node, leaf string) error {
	for _, c := range n.Acceptance {
		if err := r.Setup.CheckMove(leaf, c); err != nil {
			return fmt.Errorf("its node %s: %w", n.ID, err)
		}
	}
	u, _, _, _ := r.Setup.UmbrellaOf(leaf)
	if u.Dir == r.Project {
		return nil
	}
	at, err := filepath.Rel(r.Project, u.Dir)
	if err != nil {
		return err
	}
	there := filepath.Join(cmp.Or(r.Operator, r.Project), at) // the person's, and not the copy's
	switch {
	case n.Kind == schema.KindPointer && len(n.Generated) > 0:
		return fmt.Errorf("its node %s commits %s with the move, and ygg makes those for the project of the run alone, not for %s. For such a task, start a run in %s", n.ID, strings.Join(n.Generated, " and "), at, there)
	case n.Gate == gungnir.GatePointerContract:
		// The full rule is the index of each umbrella above the leaf, and the strictest answer.
		return fmt.Errorf("its node %s is a %s gate. It reads who uses a contract in the index of %s alone, and would pass a change that breaks a repository outside it. For such a task, use a graph without the gate. A run in %s has it, and sees no more", n.ID, n.Gate, at, there)
	}
	return nil
}

// planLeaves returns the leaves a task may work in: those the project has, and those the spec stage named
// in the leaves file the node points at, which init has not created yet. spec is that file, parsed: nil when
// the node points at none.
func planLeaves(r *run.Run, n schema.Node) (leaves []string, spec *schema.Leaves, refusal string, err error) {
	// Never nil: no leaf at all is a list a layer is checked against, not no check.
	leaves = append([]string{}, r.Setup.ProjectLeaves()...)
	if n.Leaves != "" {
		// The leaves file is the one Odin wrote from the spec's typed leaves when it published the spec (spec-docs),
		// read back as data Odin wrote, not as anything an agent wrote.
		data, rerr := readLeavesFile(r, n.Leaves)
		if rerr != nil {
			return nil, nil, fmt.Sprintf("the leaves file %s can't be read (%v), so the tasks' leaves can't be checked. The spec stage names the product's leaves there.", n.Leaves, rerr), nil
		}
		l, perr := schema.ParseLeaves(n.Leaves, data)
		if perr != nil {
			return nil, nil, perr.Error(), nil
		}
		leaves = append(leaves, l.Paths()...)
		spec = l
	}
	slices.Sort(leaves)
	return slices.Compact(leaves), spec, "", nil
}

// writeFeatures writes features.json from the run's record of the tasks.
func writeFeatures(r *run.Run) error {
	s := r.State
	if err := os.MkdirAll(filepath.Join(r.Project, ".factory"), 0o755); err != nil {
		return err
	}
	f := &schema.Features{Run: s.ID, Source: s.PlanSource, SourceSHA256: s.PlanSHA256, Tasks: slices.Clone(s.Features)}
	return f.Save(filepath.Join(r.Project, filepath.FromSlash(FeaturesFile)))
}

// taskInput is the section of the task input: what the session's task is, as the plan states it (spec §4.4: a
// session reads its task from features.json, and Odin, the only reader of that file, puts the task in the prompt).
// It is empty for a node that works for no task. In order: the title, the layer, the criteria, the named test and
// the dependencies, then the planner's text under "What the plan says" and, when the task has one, its OpenAPI text
// under "The contract", in a yaml fence no run of backticks in it can close; in a run with a binding contract, that it
// binds and the operations the task builds (boundTask). Every field is whole: the plan's schema
// and the readiness check bound them, and Odin never cuts one (B-176). Every line is data to the session, written so
// that none starts a heading.
func taskInput(r *run.Run, n schema.Node) string {
	i := slices.IndexFunc(r.State.Features, func(f schema.FeatureRecord) bool { return n.Task != "" && f.Slug() == n.Task })
	if i < 0 {
		return ""
	}
	f := r.State.Features[i]
	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n%s\n\nAcceptance criteria:\n", mdsafe.Text(f.ID+": "+mdsafe.Line(f.Title)), mdsafe.Text("You work in the leaf "+f.Layer+"."))
	b.WriteString(mdsafe.Bullets(f.Criteria))
	fmt.Fprintf(&b, "\n%s\n", mdsafe.Text("The test that proves it: "+mdsafe.Line(f.Test)))
	if len(f.DependsOn) > 0 {
		fmt.Fprintf(&b, "\n%s\n", mdsafe.Text("It builds on: "+strings.Join(f.DependsOn, ", ")+" (already landed)."))
	}
	if strings.TrimSpace(f.Text) != "" {
		b.WriteString("\n### What the plan says\n\n" + mdsafe.Text(f.Text) + "\n")
	}
	if strings.TrimSpace(f.Contract) != "" {
		b.WriteString("\n### The contract\n\n" + mdsafe.Fenced("yaml", f.Contract))
	}
	b.WriteString(boundTask(r, f.Feature))
	return b.String()
}

// expanded is a foreach node that became the nodes of its tasks: Position now points at the first of them.
type expanded struct{}

func (*expanded) Error() string { return "expanded" }

// expandForeach turns foreach node n into its task shape once for each task the plan holds, in the leaf and
// the realm each task names (spec §4.2, change realm-leaf-naming). A plan the tasks node has not read, or a
// task whose leaf the project lacks, fails the node.
func expandForeach(ctx context.Context, r *run.Run, n schema.Node) error {
	if len(r.State.Features) == 0 {
		return &nodeFailure{fmt.Errorf("%s repeats its nodes for every task, and the run has no plan yet: a tasks node must come before it", n.ID)}
	}
	if err := r.Expand(ctx, n.ID); err != nil {
		return &nodeFailure{err}
	}
	return &expanded{}
}

// finishTask marks done the task whose last node the walk has just left, and startTask marks doing the
// task whose first node is next. Each writes features.json and a line in the ledger when a task changes.
// A task that is skipped because one it depends on is blocked is neither: it is blocked, by skipBlocked,
// which runs between the two.
func finishTask(r *run.Run, nodes []schema.Node) error {
	s := r.State
	if s.Position > 0 && s.Position <= len(nodes) {
		if prev := nodes[s.Position-1]; prev.Task != "" && (s.Position == len(nodes) || nodes[s.Position].Task != prev.Task) {
			return setTask(r, prev.Task, schema.TaskDone, gungnir.Event{Name: gungnir.EventTaskDone})
		}
	}
	return nil
}

// startTask is described at finishTask. A task does not start on a website whose design/ a person changed on main: its
// work could not land, so that is a *nodeFailure before any session, and the task is still to do.
func startTask(ctx context.Context, r *run.Run, nodes []schema.Node) error {
	s := r.State
	if s.Position >= len(nodes) || nodes[s.Position].Task == "" {
		return nil
	}
	n := nodes[s.Position]
	i := slices.IndexFunc(s.Features, func(f schema.FeatureRecord) bool { return f.Slug() == n.Task })
	if rec, ok := s.Leaves[n.Repo]; ok && n.Repo != "" && i >= 0 && s.Features[i].Status == schema.TaskTodo {
		// Where the leaf's main is as the task starts, saved with the task's start: blockTask puts main back
		// there if the task is given up after its merge landed.
		l, err := r.Leaf(n.Repo)
		if err != nil {
			return err
		}
		if rec.TaskBase, err = l.Rev(ctx, "main"); err != nil {
			return err
		}
		var dm *designMoved
		if err := personsDesign(ctx, r, n, rec.TaskBase, "the task did not start"); errors.As(err, &dm) {
			return &nodeFailure{err}
		} else if err != nil {
			return err
		}
		before := rec.Landed
		rec.TaskLands, rec.LandedBefore = nil, &before
		s.Leaves[n.Repo] = rec
	}
	event := gungnir.Event{Name: gungnir.EventTaskStarted}
	if i >= 0 && s.Features[i].Status == schema.TaskTodo {
		if part := startOf(s, s.Features[i].Layer); part != nil {
			event.Repository, event.Commit, event.Result = part.Repository, part.Start, startSaid(*part)
		}
	}
	return setTask(r, n.Task, schema.TaskDoing, event)
}

// setTask moves the task with the node id slug to status, if that moves it forward: todo to doing, and
// doing to done. A task that is already done, or blocked, stays as it is, and so does a task that is to do
// when the walk leaves its nodes: it was taken up again (Retry) and has not been built yet.
func setTask(r *run.Run, slug string, to schema.TaskStatus, event gungnir.Event) error {
	s := r.State
	i := slices.IndexFunc(s.Features, func(f schema.FeatureRecord) bool { return f.Slug() == slug })
	if i < 0 {
		return nil
	}
	from := s.Features[i].Status
	forward := (to == schema.TaskDoing && from == schema.TaskTodo) || (to == schema.TaskDone && from == schema.TaskDoing)
	if !forward {
		return nil
	}
	s.Features[i].Status = to
	if err := writeFeatures(r); err != nil {
		return err
	}
	event.Task, event.Note = slug, s.Features[i].ID
	if err := r.Log(event); err != nil {
		return err
	}
	return r.Save()
}

// blocksTasks reports whether the run gives a task up where the other modes stop and ask, and goes on with the
// rest: an unattended run's answer to a contract a task may not change, and to an exhausted loop (spec §7.3).
func blocksTasks(r *run.Run, n schema.Node) bool {
	return r.State.Mode == gungnir.ModeUnattended && n.Task != ""
}

// escalationStops reports whether the config says gates: { escalation: stop }. A run of every mode then stops
// for a person at a loop that gave up: an unattended run gives no task up there (spec §7.2).
func escalationStops(r *run.Run) bool {
	return r.Setup.Config.Gates[gungnir.GateEscalation] == "stop"
}

// blockTask gives up the task node n works for: the task is blocked, with the reason, the leaf is put
// back to its main as it was when the task started, with what the task did kept on a ref for the
// operator, and Position moves past the task's nodes. A merge of the task that landed is taken off main
// too, so no later task builds on work a gate refused. The tasks that depend on it are blocked when the
// walk reaches them (skipBlocked). A task given up again after a retry keeps the work of each time on a ref of
// its own (taskRef).
func blockTask(ctx context.Context, r *run.Run, nodes []schema.Node, n schema.Node, why string) error {
	s := r.State
	ref, err := putTaskBack(ctx, r, n, "blocked")
	if err != nil {
		return err
	}
	if ref != "" {
		why += fmt.Sprintf(" What the task did is kept on %s (%s).", ref, shell.Line("git", "-C", r.RepoDir(n.Repo), "log", ref))
	}
	if err := markBlocked(r, n.Task, why); err != nil {
		return err
	}
	for s.Position < len(nodes) && nodes[s.Position].Task == n.Task {
		s.Position++
	}
	s.Pending, s.PendingGate = "", ""
	return r.Save()
}

// putTaskBack puts the leaf of the task node n works for back to its main as it was before the task's work, with what
// the task did kept on a ref of its own (taskRef, with why), which it returns. A merge of the task that landed is
// taken off main too, unless main holds a commit that is not the task's: that is a *nodeFailure, and nothing has changed.
// It returns "" for a node that works in no leaf the run tracks.
func putTaskBack(ctx context.Context, r *run.Run, n schema.Node, why string) (string, error) {
	s := r.State
	rec, ok := s.Leaves[n.Repo]
	if !ok || n.Repo == "" {
		return "", nil
	}
	l, err := r.Leaf(n.Repo)
	if err != nil {
		return "", err
	}
	release, err := lock.Take(r.LockFile(n.Repo))
	if err != nil {
		return "", err
	}
	defer release()
	main, err := l.Rev(ctx, "main")
	if err != nil {
		return "", err
	}
	base, err := mainBefore(ctx, l, n.Repo, rec, main)
	if err != nil {
		return "", err
	}
	ref, err := taskRef(ctx, l, s.ID, why, n.Task)
	if err != nil {
		return "", err
	}
	if _, err := l.Git(ctx, "update-ref", ref, rec.Checkpoint); err != nil {
		return "", err
	}
	if base != main {
		if err := moveMain(ctx, l, base, main); err != nil {
			return "", err
		}
	}
	if err := l.Reset(ctx, rec.Branch, base); err != nil {
		return "", err
	}
	switch { // what the leaf's last land was, without the task's own
	case rec.LandedBefore != nil:
		rec.Landed = *rec.LandedBefore
	case base != main: // a run.json from before LandedBefore was recorded: what it was is not known
		rec.Landed = ""
	}
	rec.Checkpoint, rec.TaskBase, rec.TaskLands, rec.LandedBefore = base, "", nil, nil
	s.Leaves[n.Repo] = rec
	return ref, nil
}

// moveMain moves the leaf's main from the commit from to the commit to, only if it is still at from.
func moveMain(ctx context.Context, l *leaf.Leaf, to, from string) error {
	_, err := l.Git(ctx, "update-ref", "refs/heads/main", to, from)
	return err
}

// saveLand saves what a land is about to do to the leaf's main, before main moves (recordLand), so a land that is stopped
// after that is known.
func saveLand(ctx context.Context, r *run.Run, l *leaf.Leaf, repo string, rec *run.LeafRecord, base, head string) error {
	if err := recordLand(ctx, l, rec, base, head); err != nil {
		return err
	}
	r.State.Leaves[repo] = *rec
	return r.Save()
}

// settleLands goes over the lands of the leaf's task that rec holds, with the leaf's main at main. Those that are not on main
// are dropped. The last one that is there is the leaf's last land, also when it was stopped before the run recorded that.
func settleLands(ctx context.Context, l *leaf.Leaf, rec *run.LeafRecord, main string) error {
	var there []run.TaskLand
	for _, t := range rec.TaskLands {
		if on, err := broughtTo(ctx, l, t, main); err != nil {
			return err
		} else if len(on) > 0 {
			there = append(there, t)
		}
	}
	rec.TaskLands = there
	if i := len(there) - 1; i >= 0 && !there[i].Found {
		rec.Landed = there[i].Head
	}
	return nil
}

// recordLand records in rec, whose lands are settled (settleLands), that a land is about to move main from base to head.
func recordLand(ctx context.Context, l *leaf.Leaf, rec *run.LeafRecord, base, head string) error {
	work := rec.Checkpoint // the work, before main was merged into it
	if base != head {
		rec.TaskLands = append(rec.TaskLands, run.TaskLand{Base: base, Head: head})
		return nil
	}
	// Main holds the branch already: by the lands above, or because somebody else put the work there. Without a
	// task, the run's start is where the work is looked back from.
	from := cmp.Or(rec.TaskBase, rec.Base)
	past := []string{"^" + from}
	for _, t := range rec.TaskLands {
		past = append(past, "^"+t.Head)
	}
	more, err := l.Git(ctx, append([]string{"rev-list", "--max-count=1", work}, past...)...)
	if err == nil && more != "" {
		rec.TaskLands = append(rec.TaskLands, run.TaskLand{Base: from, Head: work, Found: true})
	}
	return err
}

// broughtTo is the commits on main that the land t brought. A person may have rebased one, or amended its message: a commit
// on main that makes the same change counts too, but for an empty one. One whose content was amended is not known again.
func broughtTo(ctx context.Context, l *leaf.Leaf, t run.TaskLand, main string) ([]string, error) {
	all, err := l.Git(ctx, "rev-list", t.Head, "^"+t.Base)
	if err != nil {
		return nil, err
	}
	off, err := l.Git(ctx, "rev-list", t.Head, "^"+t.Base, "^"+main)
	if err != nil {
		return nil, err
	}
	away := strings.Fields(off)
	on := slices.DeleteFunc(strings.Fields(all), func(id string) bool { return slices.Contains(away, id) })
	same, err := l.Git(ctx, "cherry", t.Head, main, t.Base) // "- <id>" for each commit of main that makes a change of the land
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(same, "\n") {
		id, is := strings.CutPrefix(line, "- ")
		if !is {
			continue
		}
		if changes, err := l.Git(ctx, "diff-tree", "--root", "--no-commit-id", "--name-only", "-r", id); err != nil {
			return nil, err
		} else if changes != "" {
			on = append(on, id)
		}
	}
	return on, nil
}

// mainBefore is where the leaf's main, now at main, goes when its task is taken back. From exactly where the task's own lands
// put it, main goes back to what it was before the first of them. When main holds none of what they brought, it stays. From
// anywhere else a move would drop a commit that is not the task's, or leave some of the task's work, so a person decides.
func mainBefore(ctx context.Context, l *leaf.Leaf, repo string, rec run.LeafRecord, main string) (string, error) {
	if rec.TaskBase == "" {
		return main, nil // a run.json from before TaskBase was recorded
	}
	lands := rec.TaskLands
	if len(lands) == 0 && rec.LandedBefore == nil && rec.Landed != "" {
		lands = []run.TaskLand{{Base: rec.TaskBase, Head: rec.Landed}} // a run.json from before TaskLands was recorded
	}
	var on []run.TaskLand
	var brought []string
	for _, t := range lands {
		if ids, err := broughtTo(ctx, l, t, main); err != nil {
			return "", err
		} else if len(ids) > 0 {
			on, brought = append(on, t), append(brought, ids...)
		}
	}
	if len(on) == 0 {
		return main, nil
	}
	own, at := true, on[0].Base
	for _, t := range on {
		own, at = own && !t.Found && t.Base == at, t.Head
	}
	if own && at == main {
		return on[0].Base, nil
	}
	// The task's commits, then the others that came to main since the task started.
	since, err := l.Git(ctx, "log", "--format=%H %h %s", main, "^"+rec.TaskBase)
	if err != nil {
		return "", err
	}
	var tasks, others []string
	for _, line := range strings.Split(since, "\n") {
		id, rest, _ := strings.Cut(line, " ")
		if slices.Contains(brought, id) {
			tasks = append(tasks, rest)
		} else {
			others = append(others, rest)
		}
	}
	return "", &nodeFailure{fmt.Errorf("the task is taken back, and some of its work is on main of %s, which is at %s: not where a land of the task left it, "+
		"so the run can't take the work off. Nothing was moved.\nThe task's commits on main:\n%s\nThe other commits that came to main since the task started:\n%s\n"+
		"Take the task's commits off main with git rebase or git reset, keep the others, and resume the run; after a git revert they are still there", repo, main, firstLines(tasks), firstLines(others))}
}

// firstLines is the first twenty of lines, and how many more there are.
func firstLines(lines []string) string {
	const most = 20
	if len(lines) == 0 {
		return "none"
	}
	if len(lines) > most {
		lines = append(slices.Clone(lines[:most]), fmt.Sprintf("and %d more", len(lines)-most))
	}
	return strings.Join(lines, "\n")
}

// markBlocked records the task as blocked, in features.json and the ledger.
func markBlocked(r *run.Run, slug, why string) error {
	s := r.State
	i := slices.IndexFunc(s.Features, func(f schema.FeatureRecord) bool { return f.Slug() == slug })
	if i < 0 || s.Features[i].Status == schema.TaskBlocked {
		return nil
	}
	s.Features[i].Status, s.Features[i].Why = schema.TaskBlocked, why
	if err := writeFeatures(r); err != nil {
		return err
	}
	return r.Log(gungnir.Event{Name: gungnir.EventTaskBlocked, Task: slug, Result: "blocked", Note: firstLine(why)})
}

// skipBlocked blocks, without starting it, the task whose nodes come next if a task it depends on is
// blocked, and moves Position past the task's nodes. It returns whether it moved.
func skipBlocked(r *run.Run, nodes []schema.Node) (bool, error) {
	s := r.State
	moved := false
	for s.Position < len(nodes) && nodes[s.Position].Task != "" {
		slug := nodes[s.Position].Task
		i := slices.IndexFunc(s.Features, func(f schema.FeatureRecord) bool { return f.Slug() == slug })
		if i < 0 {
			return moved, nil
		}
		f := s.Features[i]
		if f.Status != schema.TaskBlocked {
			dep := slices.IndexFunc(s.Features, func(g schema.FeatureRecord) bool {
				return g.Status == schema.TaskBlocked && slices.Contains(f.DependsOn, g.ID)
			})
			if dep < 0 {
				return moved, nil
			}
			if err := markBlocked(r, slug, dependsWhy(s.Features[dep].ID)); err != nil {
				return moved, err
			}
		}
		for s.Position < len(nodes) && nodes[s.Position].Task == slug {
			s.Position++
		}
		moved = true
		if len(s.Parts) > 0 {
			break // the next task can be the first one of a part that waits
		}
	}
	if moved {
		return true, r.Save()
	}
	return false, nil
}

// dependsWhy is why a task is blocked without having started: a task it depends on is blocked.
func dependsWhy(id string) string { return fmt.Sprintf("it depends on %s, which is blocked", id) }
