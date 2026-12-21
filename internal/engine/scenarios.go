package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gleipnir/checks"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The scenarios rung (change binding-contract-and-scenarios, spec §4.2, §9.5). A loop with scenarios: true runs, as
// the last rung of its ladder, after the leaf's checks and before the reviewers, the scenarios that are due for its
// task: the check of the realm that runs scenarios (pack.yaml scenarios.check), typed, in a snapshot sandbox of that
// realm, with the task's leaf at the attempt's commit and every other leaf at the commit the project records for it.
// Each failing scenario is one finding; a service that did not answer uses no attempt, as for any check.

const (
	// ScenariosRung is the name of the scenarios rung on a loop's ladder: its findings' source, its log's and its ledger
	// line's, and the check name of its typed result.
	ScenariosRung = run.ScenariosCheck
	// ScenariosEnv names to the scenarios check the folder of the feature files, from the top of the snapshot.
	ScenariosEnv = "YGG_SCENARIOS"
	// ScenarioTagsEnv names to the scenarios check the tag expression that chooses the scenarios that run: the ids
	// of those that are due, such as "@S01 or @S02".
	ScenarioTagsEnv = "YGG_SCENARIO_TAGS"
	// scenariosDocs is where Odin publishes the scenarios in the project (spec §4.2): a folder of every snapshot of it.
	scenariosDocs = "docs/scenarios"
	// scenariosDir is the folder of the scenarios under a publish node's folder (its to): docs/scenarios for to: docs.
	scenariosDir = "scenarios"
)

// dueScenarios are the ids of the scenarios that are due in the loop of task (a task's slug), in the order the plan
// first names them, so S100 comes after S99 (spec §4.2): those
// whose naming tasks are all done, and those for which task is the last naming task not done, in build order, the
// order of fs. A scenario whose naming task was given up (blocked) is never due.
func dueScenarios(fs []schema.FeatureRecord, task string) []string {
	namers := map[string][]int{} // a scenario's naming tasks, by their place in fs
	var ids []string             // in the order they first appear
	for i, f := range fs {
		for _, id := range f.Scenarios {
			if namers[id] == nil {
				ids = append(ids, id)
			}
			if !slices.Contains(namers[id], i) {
				namers[id] = append(namers[id], i)
			}
		}
	}
	var due []string
	for _, id := range ids {
		at := namers[id]
		last := -1 // the last naming task not done
		givenUp := false
		for _, i := range at {
			switch fs[i].Status {
			case schema.TaskDone:
			case schema.TaskBlocked:
				givenUp = true
			default:
				last = i
			}
		}
		if !givenUp && (last < 0 || fs[last].Slug() == task) {
			due = append(due, id)
		}
	}
	return due
}

// scenarioTags is the tag expression that chooses the scenarios ids.
func scenarioTags(ids []string) string {
	return "@" + strings.Join(ids, " or @")
}

// scenariosTimeout is how long one run of loop n's scenarios check may take: the build and start of the whole product
// and every scenario that is due, which may not fit the ladder's ExecTimeout (spec §9.5). It is the loop's
// scenarios_timeout, which the graph's parameter scenarios-timeout sets; Gungnir gives a loop that sets none its
// DefaultScenariosTimeout when it parses the graph, and a node built otherwise takes the same default here.
func scenariosTimeout(n schema.Node) time.Duration {
	if n.ScenariosTimeout > 0 {
		return time.Duration(n.ScenariosTimeout)
	}
	return time.Duration(schema.DefaultScenariosTimeout)
}

// scenariosSpec is the scenarios check of loop n, argv being the realm's command: typed, within scenariosTimeout.
func scenariosSpec(argv []string, n schema.Node) checks.Spec {
	return checks.Spec{Name: ScenariosRung, Argv: argv, Timeout: scenariosTimeout(n), Typed: true}
}

// scenariosFolder is the folder of the scenarios' feature files that the scenarios check reads, from the top of the
// snapshot of the project: where Odin publishes them, scenarios/ under the folder of the publish node of the scenarios
// step (docs/scenarios, scenariosDocs, when it has none). The snapshot holds the project's committed files, so the
// check reads the scenarios as the project's HEAD holds them, never as a leaf does.
func scenariosFolder(r *run.Run) string {
	if node := scenariosNode(r); node != "" {
		for _, n := range r.Nodes() {
			if n.Kind == schema.KindPublish && n.From == node {
				return path.Join(n.To, scenariosDir)
			}
		}
	}
	return scenariosDocs
}

// scenarios runs the scenarios rung of attempt, whose log is rel, from the run folder. With none due, it is skipped:
// it passes, and its ledger line says why; no sandbox starts. A rung that cannot run (no realm runs scenarios, no
// sandbox, a snapshot that can't be made) fails the node: the implementer can fix none of it.
func (l *loopSteps) scenarios(ctx context.Context, attempt int, rel string) (jormungandr.CheckOutcome, error) {
	r, n := l.r, l.n
	if slices.Contains(n.Checks, ScenariosRung) {
		return jormungandr.CheckOutcome{}, &nodeFailure{fmt.Errorf("the realm of %s names a leaf check %s, which is the name of the scenarios rung", n.Repo, ScenariosRung)}
	}
	due := dueScenarios(r.State.Features, n.Task)
	if len(due) == 0 {
		if err := r.Log(gungnir.Event{Name: gungnir.EventCheckResult, Node: n.ID, Attempt: attempt, Result: ScenariosRung + ": skipped", Note: "no scenario is due"}); err != nil {
			return jormungandr.CheckOutcome{}, err
		}
		l.forgetCheck(attempt, ScenariosRung) // a skipped rung tells the sessions nothing
		return jormungandr.CheckOutcome{Passed: true, Check: ScenariosRung, Proof: fmt.Sprintf("no scenario was due in attempt %d: the rung was skipped", attempt)}, nil
	}
	rl, err := r.Setup.ScenariosRealm()
	if err != nil {
		return jormungandr.CheckOutcome{}, &nodeFailure{err}
	}
	if r.Sandbox == nil {
		return jormungandr.CheckOutcome{}, &nodeFailure{fmt.Errorf("node %s runs the scenarios, which run in a snapshot sandbox, and this run has none", n.ID)}
	}
	commit, err := leafHead(ctx, r, n.Repo)
	if err != nil {
		return jormungandr.CheckOutcome{}, err
	}
	runner, err := r.SnapshotRunner(ctx, n.ID, rl, map[string]string{n.Repo: commit})
	var se *run.SnapshotError
	if errors.As(err, &se) {
		return jormungandr.CheckOutcome{}, &nodeFailure{err}
	} else if err != nil {
		return jormungandr.CheckOutcome{}, sandboxStart(err)
	}
	if runner, err = withBound(r, n.ID, runner); err != nil {
		return jormungandr.CheckOutcome{}, err
	}
	runner = envRunner{runner, map[string]string{ScenariosEnv: scenariosFolder(r), ScenarioTagsEnv: scenarioTags(due)}}
	res, err := runOn(ctx, runner, scenariosSpec(rl.Pack.Scenarios.Check, n), filepath.Join(r.Dir, rel))
	if err != nil {
		return jormungandr.CheckOutcome{}, err
	}
	return l.judge(ctx, nil, attempt, ScenariosRung, rel, res, fmt.Sprintf("ran %s in the snapshot of %s", strings.Join(due, ", "), rl.Name), run.FormFull)
}

// downScenarios stops the snapshot sandboxes of loop n's scenarios rung (snapshot/<loop>/<realm>), whatever the
// loop's outcome: each loop's rung starts its own, with the services of the whole product, so only one runs at a time.
// The context may have ended: the sandbox is stopped all the same.
func downScenarios(ctx context.Context, r *run.Run, n schema.Node) error {
	if !n.Scenarios {
		return nil
	}
	var errs []error
	for _, key := range slices.Sorted(maps.Keys(r.State.Sandboxes)) {
		if strings.HasPrefix(key, "snapshot/"+n.ID+"/") {
			errs = append(errs, r.DownSandbox(context.WithoutCancel(ctx), key))
		}
	}
	return errors.Join(errs...)
}

// scenariosInput is the section of the input scenarios of loop n's sessions: the feature files of the scenarios its
// task names, which it writes into files, the session's input folder in its leaf (.ygg-inputs/scenarios/ for the
// implementer), and the ids of those scenarios and of the ones its scenarios rung runs on the work. The files are the
// ones the scenarios step wrote, as Odin kept them, and only those that hold a scenario the task names. They are not
// part of the leaf: the folder is one git ignores, and Odin removes it after the session, so nothing of it is committed.
func scenariosInput(r *run.Run, n schema.Node, who string, files *inputFolder) (string, error) {
	var named []string
	if i := slices.IndexFunc(r.State.Features, func(f schema.FeatureRecord) bool { return f.Slug() == n.Task }); i >= 0 {
		named = r.State.Features[i].Scenarios
	}
	var b strings.Builder
	if len(named) == 0 {
		b.WriteString(mdsafe.Text("This task names no scenario.") + "\n")
	} else {
		docs, missing, err := namedFeatures(r, named)
		if err != nil {
			return "", &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, schema.SourceScenarios, err)}
		}
		at, err := files.writeFolder(schema.SourceScenarios, docs)
		if err != nil {
			return "", &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, schema.SourceScenarios, err)}
		}
		paths := make([]string, len(docs))
		for i, d := range docs {
			paths[i] = path.Join(at, d.path)
		}
		b.WriteString(mdsafe.Text("The scenarios this task unblocks, by id:") + "\n\n" + mdsafe.Bullets(named) + "\n" +
			mdsafe.Text("The feature files that hold them are in your leaf, as the scenarios step wrote them and a person approved them:") + "\n\n" +
			mdsafe.Bullets(paths) + "\n" +
			mdsafe.Text("Odin wrote them for this session. They are not part of the leaf: the product's scenarios live in the project, never in a leaf. "+
				"Do not change them, copy them into the leaf or link to them. They are removed after the session.") + "\n")
		if len(missing) > 0 {
			b.WriteString("\n" + mdsafe.Text("The scenarios hold none of these ids that the task names: "+strings.Join(missing, ", ")+".") + "\n")
		}
	}
	due := dueScenarios(r.State.Features, n.Task)
	if len(due) == 0 {
		return b.String() + "\n" + mdsafe.Text("No scenario runs on this task's work.") + "\n", nil
	}
	return b.String() + "\n" + mdsafe.Text("The scenarios that run on this task's work, against the whole product, after the leaf's checks pass, by id:") + "\n\n" + mdsafe.Bullets(due), nil
}

// namedFeatures are the feature files of the run's scenarios that hold a scenario of ids, in the order the scenarios
// step wrote them, each named by its file name; missing are the ids no file holds.
func namedFeatures(r *run.Run, ids []string) (docs []document, missing []string, err error) {
	node := scenariosNode(r)
	if node == "" {
		return nil, nil, fmt.Errorf("no node of the graph writes the scenarios (%s)", schema.ContractScenarios)
	}
	sc, err := loadOutput[schema.Scenarios](r, node)
	if err != nil {
		return nil, nil, err
	}
	if sc.Blocked != nil {
		return nil, nil, fmt.Errorf("the scenarios %s wrote are blocked: %s", node, sc.Blocked.Reason)
	}
	read, err := sc.Read(nil)
	if err != nil {
		return nil, nil, err
	}
	fileOf := map[string]string{}
	for _, s := range read {
		fileOf[s.ID] = s.File
	}
	want := map[string]bool{}
	for _, id := range ids {
		if f, ok := fileOf[id]; ok {
			want[f] = true
		} else {
			missing = append(missing, id)
		}
	}
	for _, f := range sc.Files {
		if want[f.Name] {
			docs = append(docs, document{f.Name, []byte(f.Text)})
		}
	}
	return docs, missing, nil
}

// The files of the scenarios step's workspace that ygg-submit's rules of the scenarios read (CS-T09): the step
// patterns of its input scenario_steps, as the realm holds them, and the OpenAPI text of the binding contract it reads.
// They are gleipnir/submit's ScenarioStepsFile and BoundContractFile, under the folder of a scratch session's inputs.
const (
	scenarioStepsFile = scratchInputs + "/scenario_steps.txt"
	boundContractFile = scratchInputs + "/contract.yaml"
)

// maxStepPatterns is the most bytes of a realm's step patterns file that Odin reads.
const maxStepPatterns = 64 << 10

// scenariosRealmFor is the realm whose leaf runs the scenarios, for session n: of the realms of the project's leaves
// and of the leaves of the spec n reads (the web leaf's, before a kickstart run's init makes it), the one whose
// pack.yaml has scenarios. None, or more than one, fails the node: the step patterns are one realm's.
func scenariosRealmFor(r *run.Run, n schema.Node) (*realm.Realm, error) {
	spec, err := specLeaves(r, n)
	if err != nil {
		return nil, &nodeFailure{err}
	}
	runs, err := scenariosLeaves(r, spec)
	if err != nil {
		return nil, err
	}
	switch len(runs) {
	case 0:
		return nil, &nodeFailure{fmt.Errorf("node %s needs the step patterns of the scenarios, and no leaf of the project or of its spec is of a realm that runs scenarios (scenarios in its pack.yaml)", n.ID)}
	case 1:
		return runs[0].realm, nil
	}
	return nil, &nodeFailure{fmt.Errorf("node %s needs the step patterns of the scenarios, and the realms %s of the leaves each run scenarios, and a run's scenarios run in one", n.ID, realmNames(runs))}
}

// scenariosRealm is a realm that runs the scenarios (scenarios in its pack.yaml), with the paths of the leaves of it.
type scenariosRealm struct {
	realm  *realm.Realm
	leaves []string
}

// scenariosLeaves are the realms that run the scenarios, by name, of the project's leaves and of those of the leaves
// file spec (nil for none), each with its leaves, sorted.
func scenariosLeaves(r *run.Run, spec *schema.Leaves) ([]scenariosRealm, error) {
	realmOf := map[string]string{}
	if u := r.Setup.Project.Umbrella; u != nil {
		for _, p := range u.Paths() {
			if u.Children[p].Kind == schema.ChildLeaf {
				realmOf[p] = u.Children[p].Realm
			}
		}
	}
	var pins []schema.Pin
	if spec != nil {
		for _, p := range spec.Paths() {
			realmOf[p] = spec.Leaves[p].Realm
		}
		pins = leavesPins(spec)
	}
	rs, _, err := r.PlanRealms(pins)
	if err != nil {
		return nil, &nodeFailure{err}
	}
	var runs []scenariosRealm
	for _, p := range slices.Sorted(maps.Keys(realmOf)) {
		rl := rs.Realms[realmOf[p]]
		if realmOf[p] == "" && r.Setup.GraphPack.Pack.HoldsRecipe() { // a leaf that pins no realm is the graph pack's (Setup.RealmOf)
			rl = r.Setup.GraphPack
		}
		if rl == nil || rl.Pack.Scenarios == nil {
			continue
		}
		if i := slices.IndexFunc(runs, func(s scenariosRealm) bool { return s.realm.Name == rl.Name }); i >= 0 {
			runs[i].leaves = append(runs[i].leaves, p)
		} else {
			runs = append(runs, scenariosRealm{rl, []string{p}})
		}
	}
	slices.SortFunc(runs, func(a, b scenariosRealm) int { return strings.Compare(a.realm.Name, b.realm.Name) })
	return runs, nil
}

// realmNames are the names of runs, joined.
func realmNames(runs []scenariosRealm) string {
	names := make([]string, len(runs))
	for i, s := range runs {
		names[i] = s.realm.Name
	}
	return strings.Join(names, ", ")
}

// scenariosReadiness is readiness's option for the run's scenarios (Gungnir's WithScenarios, CS-T10): the scenarios
// the run kept, as Scenarios.Read returns them, and the web leaf, the one leaf of the project or of the leaves file
// spec whose realm runs them. A run whose graph writes no scenarios, or has not kept them, gives nil, and readiness
// reads no task's scenarios. The web leaf is Odin's to find, never the planner's: no leaf (the empty web leaf, which
// CheckReady refuses with ErrWebLeaf), two realms, or two leaves of the realm fail the node.
func scenariosReadiness(r *run.Run, spec *schema.Leaves) (schema.ReadyOption, error) {
	node := scenariosNode(r)
	if _, kept := r.State.Outputs[node]; node == "" || !kept {
		return nil, nil
	}
	sc, err := loadOutput[schema.Scenarios](r, node)
	if err != nil {
		return nil, &nodeFailure{fmt.Errorf("the scenarios %s wrote can't be read: %w", node, err)}
	}
	if sc.Blocked != nil {
		return nil, nil
	}
	scenarios, err := sc.Read(nil) // the scenarios step's answer was held to the step patterns and the contract already
	if err != nil {
		return nil, &nodeFailure{fmt.Errorf("the scenarios %s wrote can't be read: %w", node, err)}
	}
	runs, err := scenariosLeaves(r, spec)
	if err != nil {
		return nil, err
	}
	web := ""
	switch {
	case len(runs) > 1:
		return nil, &nodeFailure{fmt.Errorf("the run's scenarios need one web leaf, and the realms %s of the leaves each run scenarios", realmNames(runs))}
	case len(runs) == 1 && len(runs[0].leaves) > 1:
		return nil, &nodeFailure{fmt.Errorf("the run's scenarios need one web leaf, and the leaves %s are each of the realm %s, which runs them", strings.Join(runs[0].leaves, ", "), runs[0].realm.Name)}
	case len(runs) == 1:
		web = runs[0].leaves[0]
	}
	return schema.WithScenarios(web, scenarios), nil
}

// stepPatterns is the step patterns file of realm rl (pack.yaml scenarios.steps), as it is: every step of a scenario
// must match one of its patterns. Gungnir held the file to the realm's checks folder when it loaded the pack.
func stepPatterns(rl *realm.Realm) ([]byte, error) {
	file := filepath.Join(rl.Dir, filepath.FromSlash(rl.Pack.Scenarios.Steps))
	st, err := os.Stat(file)
	if err != nil {
		return nil, fmt.Errorf("the step patterns of the realm %s: %w", rl.Name, err)
	}
	if st.Size() > maxStepPatterns {
		return nil, fmt.Errorf("the step patterns of the realm %s (%s) are %d bytes, over %d", rl.Name, rl.Pack.Scenarios.Steps, st.Size(), maxStepPatterns)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("the step patterns of the realm %s: %w", rl.Name, err)
	}
	return b, nil
}

// scenarioStepsInput is the section of the input scenario_steps of session n: the step patterns of the realm that runs
// the scenarios, which every step must match, and the file of the workspace that holds them.
func scenarioStepsInput(r *run.Run, n schema.Node) (string, error) {
	rl, err := scenariosRealmFor(r, n)
	if err != nil {
		return "", err
	}
	b, err := stepPatterns(rl)
	if err != nil {
		return "", &nodeFailure{err}
	}
	return mdsafe.Text(fmt.Sprintf("The step patterns of the realm %s, whose leaf runs the scenarios: every step of a scenario must match one of them, "+
		"as a Cucumber Expression matches ({string} is a text in quotes, {int} a whole number). Lines that start with # are comments. "+
		"Your workspace holds the file as it is, at %s, and check and submit read it.", rl.Name, scenarioStepsFile)) + "\n\n" + mdsafe.Fenced("text", string(b)), nil
}

// writeScenarioInputs writes, into the workspace of scratch node n, the files ygg-submit's rules of the scenarios read:
// scenarioStepsFile when n declares the input scenario_steps, and boundContractFile when it reads the binding contract,
// each as it is. promptFor empties the folder of a scratch session's inputs, so they are written after it, on every
// try: the first, a retry that reseeds the workspace, and a session run again after a rejection.
func writeScenarioInputs(r *run.Run, n schema.Node) error {
	if !n.Scratch {
		return nil
	}
	inputs := sessionInputs(n, nil)
	files := map[string][]byte{}
	if slices.Contains(inputs, schema.SourceScenarioSteps) {
		rl, err := scenariosRealmFor(r, n)
		if err != nil {
			return err
		}
		if files[scenarioStepsFile], err = stepPatterns(rl); err != nil {
			return &nodeFailure{err}
		}
	}
	readsContract := slices.ContainsFunc(r.Nodes(), func(m schema.Node) bool {
		return schema.Contract(m.Output) == schema.ContractAPI && slices.Contains(inputs, m.ID)
	})
	if readsContract { // the contract step itself reads no contract, and has none yet
		b, err := bindingOf(r)
		if err != nil {
			return err
		}
		files[boundContractFile] = b.text
	}
	if len(files) == 0 {
		return nil
	}
	root, err := os.OpenRoot(r.ScratchDir(n.ID))
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Mkdir(scratchInputs, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := root.WriteFile(name, files[name], 0o644); err != nil {
			return fmt.Errorf("writing %s for %s: %w", name, n.ID, err)
		}
	}
	return nil
}

// verifyScenarios is Odin's own check of the scenarios step's answer, which its output's check cannot make: Gungnir's
// CheckAnswer, given the step patterns of the realm whose leaf runs the scenarios and the binding contract's operation
// ids. A step line no pattern matches, or an "I call" of an operation the contract lacks, is refused at the step that
// wrote it, and its session is asked once more with the problems, as for an answer that breaks its contract. An answer
// the adapter read from a features_dir (gleipnir's submit.Document) is the same document. Without the patterns or the
// contract the check cannot run, which fails the node: it is the run's mistake, never the step's.
func verifyScenarios(r *run.Run, n schema.Node) func([]byte, bool) error {
	return func(raw []byte, _ bool) error {
		sc, err := schema.Decode[schema.Scenarios](schema.ContractScenarios, raw)
		if err != nil || sc.Blocked != nil {
			return err
		}
		steps, ops, err := answerCheckInputs(r, n)
		if err != nil {
			return &verifyStop{err}
		}
		return sc.CheckAnswer(steps, ops)
	}
}

// answerCheckInputs are the step patterns and the binding contract's operation ids that the scenarios step's answer is
// held to.
func answerCheckInputs(r *run.Run, n schema.Node) ([]schema.StepPattern, []string, error) {
	rl, err := scenariosRealmFor(r, n)
	if err != nil {
		return nil, nil, err
	}
	text, err := stepPatterns(rl)
	if err != nil {
		return nil, nil, &nodeFailure{err}
	}
	steps, err := schema.ParseStepPatterns(string(text))
	if err != nil {
		return nil, nil, &nodeFailure{fmt.Errorf("the step patterns of the realm %s: %w", rl.Name, err)}
	}
	b, err := bindingOf(r)
	if err != nil {
		return nil, nil, err
	}
	if b == nil {
		return nil, nil, &nodeFailure{fmt.Errorf("node %s writes the scenarios, which call the binding contract's operations, and no node of the graph writes a binding contract (%s)", n.ID, schema.ContractAPI)}
	}
	ops := make([]string, len(b.ops))
	for i, o := range b.ops {
		ops[i] = o.ID
	}
	return steps, ops, nil
}

// scenariosNode is the node of the run's graph that writes the scenarios (ygg.scenarios/v1), found by its output and
// never by its id; "" for none. The graph loads with one at most (run.checkScenarios).
func scenariosNode(r *run.Run) string {
	for _, n := range r.Nodes() {
		if schema.Contract(n.Output) == schema.ContractScenarios {
			return n.ID
		}
	}
	return ""
}

// scenariosGateSection is what the scenarios approval point's page shows beyond the gate's own lines (spec §7.1): the
// binding contract beside the scenarios, since the contract binds every task and this is the first approval point
// after it is written; then the closing summary of the scenarios step's last session. A file answer carries no
// notes, so a rule of the spec the step left out reaches the approver only there.
func scenariosGateSection(r *run.Run) (string, error) {
	var b strings.Builder
	where := func(node string) string {
		if v := r.State.Outputs[node].View; v != "" {
			return ", published to " + v
		}
		return ""
	}
	b.WriteString("\n## The binding contract\n\n")
	bnd, err := bindingOf(r)
	switch {
	case err != nil:
		return "", err
	case bnd == nil:
		b.WriteString("None: no node of the graph writes a binding contract.\n")
	default:
		rejection := "a rejection runs the scenarios again, not the contract."
		if r.State.Dispute != nil { // a ruling on a disputed contract is in hand: its own section says what a rejection runs
			rejection = "while a ruling is in hand, a rejection runs the contract and the scenarios again."
		}
		b.WriteString(mdsafe.Text(fmt.Sprintf("The API's whole contract, which binds every task: %s wrote it%s. This is the first approval point after it was written, "+
			"so approving the scenarios approves it too; %s", bnd.node, where(bnd.node), rejection)) + "\n\n" +
			mdsafe.Fenced("yaml", string(bnd.text)))
	}
	b.WriteString("\n## The scenarios\n\n")
	node := scenariosNode(r)
	if _, kept := r.State.Outputs[node]; node == "" || !kept {
		b.WriteString("None: no node of the graph has written scenarios.\n")
		return b.String(), nil
	}
	sc, err := loadOutput[schema.Scenarios](r, node)
	if err != nil {
		return "", err
	}
	if sc.Blocked != nil {
		b.WriteString(mdsafe.Text("The scenarios step is blocked: "+sc.Blocked.Reason) + "\n")
	} else {
		count := ""
		if read, err := sc.Read(nil); err == nil {
			count = fmt.Sprintf("%d scenarios in ", len(read))
		}
		b.WriteString(mdsafe.Text(fmt.Sprintf("%s wrote %s%d feature files%s.", node, count, len(sc.Files), where(node))) + "\n")
		for _, f := range sc.Files {
			b.WriteString("\n### " + mdsafe.Line(f.Name) + "\n\n" + mdsafe.Fenced("gherkin", f.Text))
		}
	}
	b.WriteString("\n## What the scenarios step said as it ended\n\n" + mdsafe.Text("Its answer is feature files, which carry no notes: this is the closing summary of "+
		"its last session, as its agent wrote it (an adapter keeps the first 1000 characters). A rule of the spec the step left out is said here.") + "\n\n")
	if summary := strings.TrimSpace(r.State.Summaries[node]); summary != "" {
		b.WriteString(mdsafe.Text(summary) + "\n")
	} else {
		b.WriteString("None: the session said nothing.\n")
	}
	return b.String(), nil
}

// moveScenarios is what the scenarios check of pointer node n's acceptance is given: the ids that are due at the move,
// and the time limit of its task's loop that runs the scenarios (Gungnir's default for a task with none). At the move
// the task is not done yet, so dueScenarios gives the ids its loop ran: those whose naming tasks are all done, the
// moving task counted as done, and none of them given up (spec §9.5: the move runs the same scenarios).
func moveScenarios(r *run.Run, n schema.Node) (due []string, timeout time.Duration) {
	timeout = scenariosTimeout(schema.Node{})
	for _, m := range r.Nodes() {
		if m.Task == n.Task && m.Kind == schema.KindLoop && m.Scenarios {
			timeout = scenariosTimeout(m)
			break
		}
	}
	return dueScenarios(r.State.Features, n.Task), timeout
}
