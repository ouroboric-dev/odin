package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/routing"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// Before the first task of a part that needs something which is not there yet, the run stops at part-done (change
// changes-across-repositories, R8). This file says what the part waits for, and what a person does about it.

// Wait is a part that the next part waits for.
type Wait struct {
	Repository string
	Do         string // what a person does, with the command
}

// Line is the wait on one line, which the gate file, the terminal and a view show as it is.
func (w Wait) Line() string { return fmt.Sprintf("%q: %s", w.Repository, w.Do) }

// partRecords are the parts of p in the order in which they are built, nil for a plan of one repository.
func partRecords(u *schema.Umbrella, p schema.Plan) []run.PartRecord {
	if !severalRepositories(p) {
		return nil
	}
	var out []run.PartRecord
	for _, part := range orderParts(u, p.Parts) {
		out = append(out, run.PartRecord{Part: part})
	}
	return out
}

// partToStart is the index in run.json's parts of the part of the task that the walk starts next, -1 when it starts none.
func partToStart(s *run.State, nodes []schema.Node) int {
	if len(s.Parts) == 0 || s.Position >= len(nodes) || nodes[s.Position].Task == "" {
		return -1
	}
	i := slices.IndexFunc(s.Features, func(f schema.FeatureRecord) bool {
		return f.Slug() == nodes[s.Position].Task && f.Status == schema.TaskTodo
	})
	if i < 0 {
		return -1
	}
	return slices.IndexFunc(s.Parts, func(p run.PartRecord) bool { return p.Repository == s.Features[i].Layer })
}

// partAt is the repository of that part, "" when there is none.
func partAt(s *run.State, nodes []schema.Node) string {
	if at := partToStart(s, nodes); at >= 0 {
		return s.Parts[at].Repository
	}
	return ""
}

// waitsFor is what the part of the next task waits for, nothing when it can go on. Whether a part is merged or live is read in
// run.json alone (R11). delivery.json says only why a delivery failed.
func waitsFor(ctx context.Context, r *run.Run, nodes []schema.Node) ([]Wait, error) {
	s := r.State
	at := partToStart(s, nodes)
	if at < 0 {
		return nil, nil
	}
	part := s.Parts[at]
	var waits []Wait
	seen := map[string]bool{}
	for _, need := range part.Needs {
		if seen[need.Repository] {
			continue
		}
		seen[need.Repository] = true
		more, err := waitFor(ctx, r, part, need.Repository)
		if err != nil {
			return nil, err
		}
		waits = append(waits, more...)
	}
	return waits, nil
}

// waitFor is what part waits for in the part of repository, nothing when each of its needs there is met. Each line has one command
// at most, at its end. What has to be put right first comes first.
func waitFor(ctx context.Context, r *run.Run, part run.PartRecord, repository string) ([]Wait, error) {
	s := r.State
	do := func(sentences ...string) []Wait {
		return []Wait{{Repository: repository, Do: strings.Join(sentences, " ")}}
	}
	if tasks := givenUpIn(s, repository); len(tasks) > 0 {
		what := fmt.Sprintf("the task %s was given up, and %q needs all of this part. To take it up again and go on, run:", tasks[0], part.Repository)
		if len(tasks) > 1 {
			what = fmt.Sprintf("the tasks %s were given up, and %q needs all of this part. Take them up one after the other. For the first, run:",
				strings.Join(tasks, ", "), part.Repository)
		}
		return do(what, s.Command("run retry", tasks[0])), nil
	}
	var files, live []string
	merge := false
	for _, n := range part.Needs {
		if n.Repository == repository && waitsForMerge(r.Setup.Project.Umbrella, part.Repository, n) {
			merge = true
			files = append(files, n.Files...)
			if n.Live != "" {
				live = append(live, n.Live)
			}
		}
	}
	i := slices.IndexFunc(s.Parts, func(p run.PartRecord) bool { return p.Repository == repository })
	if !merge || i < 0 {
		return nil, nil
	}
	leaf := s.Leaves[repository]
	merged := s.Parts[i].Merged != "" || leaf.Landed == "" || leaf.Landed == leaf.Base // a part that changed nothing has nothing to merge
	isLive := len(live) == 0 || !s.Parts[i].LiveAt.IsZero()
	approve := s.Command("run approve", string(gungnir.GatePartDone))
	untilLive := ""
	if !isLive {
		approve = s.Command("run approve", string(gungnir.GatePartDone), "--live", repository)
		untilLive = "Wait until this is live: " + spoken(live...)
	}
	switch {
	case merged && isLive:
		return nil, nil
	case merged:
		return do("nothing of it is left to merge.", untilLive, "Then run:", approve), nil
	}
	branch := run.Branch(s.ID)
	entries, err := delivery.Recorded(r.Dir, s.ID)
	if err != nil {
		return nil, err
	}
	switch e := entries[repository]; {
	case e.State == partKept:
		return do("its work stays in the run's copy:", spoken(e.Reason), "This run cannot go on with its next part: start a new run."), nil
	case e.State != partDelivered:
		return do(fmt.Sprintf("its work is not on the branch %s of your repository:", branch), spoken(cmp.Or(e.Reason, "it was not delivered")),
			"Once that is put right, run:", s.Command("run approve", string(gungnir.GatePartDone))), nil
	}
	theirs, err := operatorsPin(ctx, r, repository)
	if err != nil {
		return nil, err
	}
	next, err := operatorsPin(ctx, r, part.Repository)
	if err != nil {
		return nil, err
	}
	pinned, err := requiresModuleOf(ctx, next, theirs)
	if err != nil {
		return nil, err
	}
	waits, err := checkOutFirst(r, repository)
	if err != nil {
		return nil, err
	}
	if delivery.BranchGone(entries[repository], s.ID) {
		waits = append(waits, do(fmt.Sprintf("the branch %s is not there any more. If its work is not merged yet, put the branch back first. Run:", branch),
			shell.Line("git", "-C", folderOf(r, repository), "branch", branch, entries[repository].Landed))...)
	}
	folder := metrics.Clean(strconv.Quote(folderOf(r, repository)))
	steps := []string{fmt.Sprintf("merge the branch %s into %s in %s.", branch, cmp.Or(quotedName(theirs.Default), "the default branch"), folder)}
	if theirs.Origin {
		steps[0] = fmt.Sprintf("push the branch %s from %s, open a pull request there and merge it.", branch, folder)
	}
	commands := fetchOf(r, repository, theirs)
	if pinned {
		by := ""
		if next.Origin {
			by = " by a pull request of its own"
		}
		steps = append(steps, fmt.Sprintf("The go.mod of %q requires this module: after that merge, move the pin there%s, and merge that too.", part.Repository, by))
		commands = append(commands, fetchOf(r, part.Repository, next)...)
		more, err := checkOutFirst(r, part.Repository)
		if err != nil {
			return nil, err
		}
		waits = append(waits, more...)
	}
	if len(files) > 0 {
		slices.Sort(files)
		steps = append(steps, fmt.Sprintf("%q gets these files from it: %s.", part.Repository, metrics.Clean(quoted(slices.Compact(files)))))
	}
	if untilLive != "" {
		steps = append(steps, untilLive)
	}
	return append(waits, do(append(steps, "Then run:", inOrder(append(commands, approve)))...)...), nil
}

// The states of an entry of delivery.json that a wait asks about.
const (
	partDelivered = "delivered"
	partKept      = "kept"
)

// givenUpIn are the ids of the tasks of repository that were given up themselves, in the order in which they are built.
func givenUpIn(s *run.State, repository string) []string {
	var ids []string
	for _, f := range s.Features {
		if f.Layer == repository && f.Status == schema.TaskBlocked && blockedDependency(s, f) < 0 {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

// spoken is what a planner or a program said, between quote marks as the name of a file is, so that nobody takes it for words of
// Odin. It is on one line, with no character that a terminal would act on.
func spoken(texts ...string) string {
	var out []string
	for _, text := range texts {
		out = append(out, metrics.Clean(text))
	}
	return quoted(out)
}

// quotedName is name between quote marks, "" for none.
func quotedName(name string) string {
	if name == "" {
		return ""
	}
	return metrics.Clean(strconv.Quote(name))
}

// folderOf is the folder of repository in the operator's project.
func folderOf(r *run.Run, repository string) string {
	return filepath.Join(cmp.Or(r.Operator, r.Project), repository)
}

// checkOutFirst is the line for a repository that the project does not have checked out any more, none for one that it has. Without
// its .git, git takes the folder for a part of the project, and each command there is for the project.
func checkOutFirst(r *run.Run, repository string) ([]Wait, error) {
	if _, err := os.Lstat(filepath.Join(folderOf(r, repository), ".git")); !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return []Wait{{repository, "it is not checked out in the project. Before all else, run: " +
		shell.Line("git", "-C", cmp.Or(r.Operator, r.Project), "submodule", "update", "--init", "--", repository)}}, nil
}

// operatorsPin is the pin of repository in the project, with how the operator's repository stands to it.
func operatorsPin(ctx context.Context, r *run.Run, repository string) (runcopy.Pin, error) {
	pin, err := runcopy.PinOf(ctx, r.Setup.Project.GitDir, cmp.Or(r.Operator, r.Project), repository)
	if err != nil {
		return pin, fmt.Errorf("the repository %q: %w", repository, err)
	}
	return pin, nil
}

// requiresModuleOf reports whether the go.mod of one repository requires the module of the other one directly.
func requiresModuleOf(ctx context.Context, one, other runcopy.Pin) (bool, error) {
	if one.GitDir == "" || other.GitDir == "" {
		return false, nil
	}
	theirs, err := other.FileAt(ctx, "go.mod")
	if err != nil {
		return false, err
	}
	ours, err := one.FileAt(ctx, "go.mod")
	if err != nil {
		return false, err
	}
	module, _ := routing.GoRequires(theirs)
	_, requires := routing.GoRequires(ours)
	return module != "" && slices.Contains(requires, module), nil
}

// fetchOf is the command that fetches what was merged into repository, none when it has no origin.
func fetchOf(r *run.Run, repository string, pin runcopy.Pin) []string {
	if !pin.Origin {
		return nil
	}
	return []string{shell.Line("git", "-C", folderOf(r, repository), "fetch", "origin")}
}

// inOrder is the commands as one line for a shell, each only when the one before it went well. A phrase that stands for a command
// which nobody can type is followed by words, since no shell takes it.
func inOrder(commands []string) string {
	and := " && "
	if slices.ContainsFunc(commands, func(c string) bool { return strings.HasPrefix(c, "(") }) {
		and = ", then "
	}
	return strings.Join(commands, and)
}

// stopAtPart stops the run before the part of the task that comes next, as a gate node stops: a gate file with a line for each
// wait, gate_pending, and the run saved as stopped.
func stopAtPart(r *run.Run, nodes []schema.Node, waits []Wait) (Outcome, error) {
	s := r.State
	n := nodes[s.Position]
	file, err := writePartFile(r, nodes, waits)
	if err != nil {
		return Outcome{}, err
	}
	reached("the gate file")
	var on []string
	for _, w := range waits {
		if !slices.Contains(on, w.Repository) {
			on = append(on, w.Repository)
		}
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventGatePending, Node: n.ID, Gate: string(gungnir.GatePartDone), GateFile: file,
		Note: fmt.Sprintf("%s: the part %q waits for %s", gungnir.GatePartDone, partAt(s, nodes), quoted(on))}); err != nil {
		return Outcome{}, err
	}
	reached("gate_pending")
	s.Status, s.Pending, s.PendingGate = run.StatusStopped, n.ID, gungnir.GatePartDone
	if err := r.Save(); err != nil {
		return Outcome{}, err
	}
	reached("the stop")
	return Outcome{Status: run.StatusStopped, Gate: s.WaitsAt(), Part: partAt(s, nodes), Waits: waits}, nil
}

// writePartFile writes what a person does before the next part, and returns the file's path in the run folder. A part has one such
// file, which says what it waits for now.
func writePartFile(r *run.Run, nodes []schema.Node, waits []Wait) (string, error) {
	s := r.State
	at := partToStart(s, nodes)
	var b strings.Builder
	fmt.Fprintf(&b, "# The run waits before the part %q (%s)\n\n", s.Parts[at].Repository, gungnir.GatePartDone)
	fmt.Fprintf(&b, "- Run: %s\n- Mode: %s\n- Time: %s\n\n## What to do\n\n", s.ID, s.Mode, time.Now().UTC().Format(time.RFC3339))
	for _, w := range waits {
		b.WriteString("- " + w.Line() + "\n")
	}
	b.WriteString("\nThe run goes on when nothing is left to wait for. Until then nothing runs, and no later part goes ahead of this one.\n")
	rel := filepath.Join("gates", fmt.Sprintf("%s-%d.md", gungnir.GatePartDone, at+1))
	if err := os.MkdirAll(filepath.Join(r.Dir, "gates"), 0o755); err != nil {
		return "", err
	}
	return rel, os.WriteFile(filepath.Join(r.Dir, rel), []byte(b.String()), 0o644)
}

// leavePart ends the wait at part-done. The walk asks again at the next task, so nothing is passed by.
func leavePart(s *run.State) {
	s.Status, s.Pending, s.PendingGate = run.StatusRunning, "", ""
}

// waiting is the outcome of a run that stands at a stop. At part-done it says again what the part waits for, and changes nothing.
func waiting(ctx context.Context, r *run.Run) (Outcome, error) {
	out := Outcome{Status: run.StatusStopped, Gate: r.State.WaitsAt()}
	if r.State.PendingGate != gungnir.GatePartDone {
		return out, nil
	}
	var err error
	out.Part = partAt(r.State, r.Nodes())
	if out.Waits, err = waitsFor(ctx, r, r.Nodes()); err != nil {
		if ctx.Err() != nil {
			return Outcome{}, errors.Join(ctx.Err(), err)
		}
		out.Warn = append(out.Warn, fmt.Sprintf("what the next part waits for can't be read again: %v. The gate file has it as it was", err))
	}
	return out, nil
}

// stepped is called after each node and after each write between two parts, where a kill can come. It is nil outside tests.
var stepped func(step string)

func reached(step string) {
	if stepped != nil {
		stepped(step)
	}
}

// betweenParts delivers what is ready, and then says what the part of the next task waits for.
func betweenParts(ctx context.Context, r *run.Run, nodes []schema.Node) ([]Wait, error) {
	if err := deliverParts(ctx, r); err != nil {
		return nil, err
	}
	waits, err := waitsFor(ctx, r, nodes)
	if err != nil && ctx.Err() == nil {
		return nil, &nodeFailure{fmt.Errorf("what the next part waits for: %w", err)}
	}
	return waits, err
}
