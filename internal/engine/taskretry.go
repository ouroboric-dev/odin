package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/leaf"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A given-up task is taken up again (spec §7.3, change given-up-tasks). ygg run retry puts a blocked task, and the tasks
// blocked only because of it, back to "to do", and the walk then builds them: nextTodo takes it to the first task
// that is to do, in the plan's order, and past the tasks that are done.

// Retriable finds the task of s that ygg run retry may take up again: the task with the id as ygg view status prints it, which
// must be blocked because it was given up itself. It refuses a task the plan lacks, a task that is not blocked, and a
// task that is blocked only because a task it depends on is blocked; that refusal names the task to take up in its
// place. It reads s and changes nothing, so a command can ask before it opens the run.
func Retriable(s *run.State, id string) (int, error) {
	i := slices.IndexFunc(s.Features, func(f schema.FeatureRecord) bool { return f.ID == id })
	if i < 0 {
		var blocked []string
		for _, f := range s.Features {
			if f.Status == schema.TaskBlocked && blockedDependency(s, f) < 0 {
				blocked = append(blocked, f.ID)
			}
		}
		if len(blocked) == 0 {
			return 0, fmt.Errorf("run %s has no task %s, and no task of it was given up", s.ID, id)
		}
		return 0, fmt.Errorf("run %s has no task %s; the tasks it gave up are: %s", s.ID, id, strings.Join(blocked, ", "))
	}
	f := s.Features[i]
	if f.Status != schema.TaskBlocked {
		return 0, fmt.Errorf("task %s is %s, not blocked: ygg run retry takes up a task that the run gave up", id, f.Status)
	}
	if dep := blockedDependency(s, f); dep >= 0 {
		// The task that was given up itself is at the top of the chain: a task starts only when all it depends on is done.
		root := dep
		for up := blockedDependency(s, s.Features[root]); up >= 0; up = blockedDependency(s, s.Features[root]) {
			root = up
		}
		return 0, fmt.Errorf("task %s is blocked only because it depends on %s, which is blocked. Take up %s, the task that was given up, and %s is to do again with it: %s",
			id, s.Features[dep].ID, s.Features[root].ID, id, s.Command("run retry", s.Features[root].ID))
	}
	return i, nil
}

// blockedDependency is the index of the first blocked task that f depends on, or -1. A task with one never started,
// so it is blocked only because of it: a task starts once every task it depends on is done, and a done task stays done.
func blockedDependency(s *run.State, f schema.FeatureRecord) int {
	return slices.IndexFunc(s.Features, func(g schema.FeatureRecord) bool {
		return g.Status == schema.TaskBlocked && slices.Contains(f.DependsOn, g.ID)
	})
}

// Retry takes up again the blocked task id of run r, opened with run.OpenForRetry (spec §7.3). The task becomes "to
// do", and so does each task that is blocked only because of it, down the chain; a task that also depends on another
// blocked task stays blocked. reason, when given, is the rejection input of the task's loop, as after a rejection at
// an escalation gate, and follows the rules of a rejection's reason; it is not an owner decision. The loop gets its
// attempts again with no finding open, and its attempts are numbered on from the ones it had, so no log of the
// given-up attempts is written over. The ref that keeps the given-up work is left as it is. The ledger gets
// task_retried, with the reason and the ids of the tasks that became "to do", in the plan's order.
//
// Retry starts nothing and passes no stop but part-done, where no task is in hand and the walk asks again: Advance then
// goes on with the run. A run that waits at another approval point still waits there, and builds the task after the task in
// hand ends. In a run whose walk had gone past its tasks,
// the nodes after them run again once the tasks are built, so what they wrote before (the outputs they kept, the
// score, the record) is copied first into a folder of the run, kept, beside the new; kept is "" when nothing was.
//
// A refusal changes nothing: Retriable's, and a reason that breaks the rules.
func Retry(ctx context.Context, r *run.Run, id, reason string) (todo []string, kept string, err error) {
	s := r.State
	i, err := Retriable(s, id)
	if err != nil {
		return nil, "", err
	}
	var rejection string
	if strings.TrimSpace(reason) != "" {
		d := Reason(reason)
		if err := checkGiven(r, d, true); err != nil {
			return nil, "", fmt.Errorf("the reason: %w", err)
		}
		if rejection, err = rejectionText(r, d, "", false); err != nil {
			return nil, "", err
		}
	} else {
		reason = ""
	}
	nodes := r.Nodes()
	slug := s.Features[i].Slug()
	if kept, err = keepEarlier(r, nodes); err != nil {
		return nil, "", err
	}
	parted := s.PendingGate == gungnir.GatePartDone
	if s.Pending == "" || parted {
		// The run goes on with this command, as with a resume: the time since it stopped or ended is not work.
		note := "ygg run retry " + id
		if len(r.Saved) > 0 {
			note += "; " + strings.Join(r.Saved, "; ")
		}
		if err := r.Resumed(note); err != nil {
			return nil, "", err
		}
	}
	todo = retake(s, i)
	startOver(s, nodes, slug, rejection)
	if err := writeFeatures(r); err != nil {
		return nil, "", err
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventTaskRetried, Task: slug, Note: reason, Result: strings.Join(todo, " ")}); err != nil {
		return nil, "", err
	}
	if parted {
		leavePart(s)
	}
	return todo, kept, r.Save()
}

// startOver readies the nodes of task slug to be built again (a retry, or a ruling on a contract its implementer
// disputed). What earlier attempts left with them goes: a refusal sent back, how often one went back, and a waiver or
// a verdict a person gave for a land or a move of that work. Each loop gets a full set of attempts with no finding open,
// numbered on from the ones it had, so no log of an earlier attempt is written over; rejection, when given, is its
// rejection input.
func startOver(s *run.State, nodes []schema.Node, slug, rejection string) {
	for _, n := range nodes {
		if n.Task != slug {
			continue
		}
		delete(s.Refusals, n.ID)
		delete(s.Returns, n.ID)
		delete(s.Waived, n.ID)
		delete(s.GuardWaived, n.ID)
		delete(s.GuardShown, n.ID)
		delete(s.Judged, n.ID)
		if n.Kind != schema.KindLoop {
			continue
		}
		dropLoopReasons(s, n)
		if rejection != "" {
			s.Reasons[n.ID] = rejection
		}
		first := 1 // a loop that never ran starts at its first attempt
		if rec := s.Loops[n.ID]; rec != nil {
			s.Loops[n.ID] = &run.LoopRecord{State: again(rec.State, loopConfig(n))}
			first = s.Loops[n.ID].State.Attempt
		}
		if rejection != "" {
			// The reason was given before the loop's next attempt: a later one reads it as an earlier ruling (change
			// review-loop, §7.2).
			givenBefore(&s.ReasonsGiven, n.ID, first)
		}
	}
}

// retake sets task i of s to "to do", and each blocked task that depended on a task set so and depends on no task
// that is still blocked. The tasks are in the order they are built, a task after all it depends on, so one pass
// follows every chain. It returns the ids of the tasks it set, in that order.
func retake(s *run.State, i int) []string {
	set := map[string]bool{}
	var ids []string
	take := func(j int) {
		s.Features[j].Status, s.Features[j].Why = schema.TaskTodo, ""
		set[s.Features[j].ID] = true
		ids = append(ids, s.Features[j].ID)
	}
	take(i)
	for j, f := range s.Features {
		if f.Status != schema.TaskBlocked || blockedDependency(s, f) >= 0 {
			continue
		}
		if slices.ContainsFunc(f.DependsOn, func(dep string) bool { return set[dep] }) {
			take(j)
		}
	}
	// A task that stays blocked says which task still blocks it, not the one that is to do again.
	for j, f := range s.Features {
		if dep := blockedDependency(s, f); f.Status == schema.TaskBlocked && dep >= 0 {
			s.Features[j].Why = dependsWhy(s.Features[dep].ID)
		}
	}
	return ids
}

// again is the state of a loop whose task is taken up again: a full set of attempts, no finding, and the first of
// them numbered after the last attempt the loop had.
func again(old jormungandr.State, cfg jormungandr.Config) jormungandr.State {
	st := *jormungandr.NewState(cfg)
	st.Attempt = min(old.Attempt, old.Limit) + 1
	st.Limit = st.Attempt + cfg.Attempts - 1
	return st
}

// nextTodo moves the walk, at the edge of a task, to the task it builds next when that is not the one it stands at:
// back to the first task that is "to do" before it, which a retry made so; or past the task it stands at, when that
// task is done and was passed before. It moves nothing while the task it stands in is being built, so a task taken
// up again waits for the task in hand, and starts where that task left the leaf. It returns whether it moved.
func nextTodo(r *run.Run, nodes []schema.Node) (bool, error) {
	s := r.State
	status := func(slug string) schema.TaskStatus {
		if i := slices.IndexFunc(s.Features, func(f schema.FeatureRecord) bool { return f.Slug() == slug }); i >= 0 {
			return s.Features[i].Status
		}
		return ""
	}
	first := func(i int) bool { return nodes[i].Task != "" && (i == 0 || nodes[i-1].Task != nodes[i].Task) }
	here := ""
	if s.Position < len(nodes) {
		here = nodes[s.Position].Task
	}
	if here != "" && (status(here) == schema.TaskDoing || !first(s.Position)) {
		return false, nil
	}
	for i := 0; i < s.Position && i < len(nodes); i++ {
		if first(i) && status(nodes[i].Task) == schema.TaskTodo {
			s.Position = i
			return true, r.Save()
		}
	}
	if here == "" || status(here) != schema.TaskDone {
		return false, nil
	}
	for s.Position < len(nodes) && nodes[s.Position].Task == here {
		s.Position++
	}
	return true, r.Save()
}

// earlierDir is the folder of a run that keeps what the nodes after its tasks wrote before a retry ran them again:
// earlier/1 for the first such retry, earlier/2 for the next.
const earlierDir = "earlier"

// keepEarlier copies what the nodes after the tasks wrote, when the walk has gone past the tasks: the output each
// kept (a retrospective's), the score and the grader's log of a grade, and the record of the run as it stood. They
// run again after the retried tasks and write those files again. It returns the folder, or "" when the walk has not
// passed the tasks or there was nothing to copy. The project a grade exported is not copied: it is the leaves' git.
func keepEarlier(r *run.Run, nodes []schema.Node) (string, error) {
	s := r.State
	last := -1
	for i, n := range nodes {
		if n.Task != "" {
			last = i
		}
	}
	if last < 0 || s.Position <= last {
		return "", nil
	}
	files := []string{metrics.RecordFile}
	for _, n := range nodes[last+1:] {
		if ref, ok := s.Outputs[n.ID]; ok {
			files = append(files, ref.Path)
		}
		if n.Kind == schema.KindGrade {
			files = append(files, "score.json", "grade/grade.log")
		}
	}
	n := 1
	for ; ; n++ {
		if _, err := os.Lstat(filepath.Join(r.Dir, earlierDir, strconv.Itoa(n))); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return "", err
		}
	}
	dir, copied := filepath.Join(r.Dir, earlierDir, strconv.Itoa(n)), false
	for _, rel := range files {
		from := filepath.Join(r.Dir, filepath.FromSlash(rel))
		st, err := os.Lstat(from)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !st.Mode().IsRegular() {
			return "", fmt.Errorf("%s is not a regular file, so it can't be kept before the retry writes it again", from)
		}
		data, err := os.ReadFile(from)
		if err != nil {
			return "", err
		}
		to := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(to, data, st.Mode().Perm()); err != nil {
			return "", err
		}
		copied = true
	}
	if !copied {
		return "", nil
	}
	return dir, nil
}

// taskRef is the ref that keeps what a task did when it was put back to where it started: given up (why "blocked",
// refs/ygg/<run>/blocked/<task>), or started again after a ruling on the contract it disputed (why "disputed"). A
// task put back again the same way gets the same with -2, then -3: the work of an earlier time is never moved off
// its ref.
func taskRef(ctx context.Context, l *leaf.Leaf, runID, why, task string) (string, error) {
	base := "refs/ygg/" + runID + "/" + why + "/" + task
	have, err := l.Git(ctx, "for-each-ref", "--format=%(refname)", "refs/ygg/"+runID+"/"+why+"/")
	if err != nil {
		return "", err
	}
	taken := strings.Split(have, "\n")
	ref := base
	for n := 2; slices.Contains(taken, ref); n++ {
		ref = base + "-" + strconv.Itoa(n)
	}
	return ref, nil
}
