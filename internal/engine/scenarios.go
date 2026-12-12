package engine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gleipnir/checks"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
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
	ScenariosRung = "scenarios"
	// ScenariosEnv names to the scenarios check the folder of the feature files, from the top of the snapshot.
	ScenariosEnv = "YGG_SCENARIOS"
	// ScenarioTagsEnv names to the scenarios check the tag expression that chooses the scenarios that run: the ids
	// of those that are due, such as "@S01 or @S02".
	ScenarioTagsEnv = "YGG_SCENARIO_TAGS"
	// scenariosDocs is where Odin publishes the scenarios in the project (spec §4.2): a folder of every snapshot of it.
	scenariosDocs = "docs/scenarios"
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
// snapshot of the project: where Odin publishes them (scenariosDocs). The snapshot holds the project's committed
// files, so the check reads the scenarios as the project's HEAD holds them, never as a leaf does.
func scenariosFolder(*run.Run) string { return scenariosDocs }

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
	return l.judge(ctx, nil, attempt, ScenariosRung, rel, res, fmt.Sprintf("ran %s in the snapshot of %s", strings.Join(due, ", "), rl.Name))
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

// scenariosInput is the section of the input scenarios of loop n's sessions: the scenarios its task names, and those
// that its scenarios rung runs on the work, by id.
func scenariosInput(r *run.Run, n schema.Node) string {
	var named []string
	if i := slices.IndexFunc(r.State.Features, func(f schema.FeatureRecord) bool { return f.Slug() == n.Task }); i >= 0 {
		named = r.State.Features[i].Scenarios
	}
	var b strings.Builder
	if len(named) == 0 {
		b.WriteString(mdsafe.Text("This task names no scenario.") + "\n")
	} else {
		b.WriteString(mdsafe.Text("The scenarios this task unblocks, by id:") + "\n\n" + mdsafe.Bullets(named))
	}
	due := dueScenarios(r.State.Features, n.Task)
	if len(due) == 0 {
		return b.String() + "\n" + mdsafe.Text("No scenario runs on this task's work.") + "\n"
	}
	return b.String() + "\n" + mdsafe.Text("The scenarios that run on this task's work, against the whole product, after the leaf's checks pass, by id:") + "\n\n" + mdsafe.Bullets(due)
}
