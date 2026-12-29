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
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/routing"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runclean"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// Before the first task of a part that needs something which is not there yet, the run stops at part-done (change
// changes-across-repositories, R8). This file says what the part waits for, and what a person does about it.

// Wait is a part that the next part waits for.
type Wait = run.PartWait

// partRecords are the parts of p in the order in which they are built, nil for a plan of one repository.
func partRecords(consumed consumer, p schema.Plan) []run.PartRecord {
	if !severalRepositories(p) {
		return nil
	}
	var out []run.PartRecord
	for _, part := range orderParts(consumed, p.Parts) {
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
	at := partToStart(r.State, nodes)
	if at < 0 {
		return nil, nil
	}
	part := r.State.Parts[at]
	own, err := operatorsPin(ctx, r, part.Repository)
	if err != nil {
		return nil, err
	}
	waits, _, err := waitsOf(ctx, r, part, own)
	return waits, err
}

// waitsOf is what part waits for, when own is how its own repository stands, and where the files of its needs are read. A part that has
// begun has them on record. The go.mod that is looked at is the one of the commit that the part would start from.
func waitsOf(ctx context.Context, r *run.Run, part run.PartRecord, own runcopy.Pin) (waits []Wait, reads []run.PartRead, err error) {
	for _, repository := range neededRepositories(part) {
		more, err := waitFor(ctx, r, part, own, repository)
		if err != nil {
			return nil, nil, err
		}
		for _, w := range more {
			if !slices.Contains(waits, w) { // two needs can lead to one thing to do
				waits = append(waits, w)
			}
		}
	}
	if hasBegun(r.State, part) {
		return waits, part.Reads, nil
	}
	if !slices.ContainsFunc(waits, func(w Wait) bool { return w.Repository == part.Repository }) {
		waits = append(waits, cannotStart(r, part.Repository, own)...)
	}
	if len(waits) > 0 {
		return waits, nil, nil
	}
	return filesOf(ctx, r, part)
}

// neededRepositories are the repositories that part needs, each once, in the order of its needs.
func neededRepositories(part run.PartRecord) []string {
	var all []string
	for _, n := range part.Needs {
		if !slices.Contains(all, n.Repository) {
			all = append(all, n.Repository)
		}
	}
	return all
}

// standing is how the part of a repository stands for another part that needs it.
type standing struct {
	wait   *Wait       // what comes before any merge: a given-up task, or a delivery that failed
	merge  bool        // the merge has to be there
	merged bool        // and it is, or there is nothing to merge
	commit string      // the merge that run.json has
	unread error       // why nobody can tell whether the default branch still has it
	theirs runcopy.Pin // of the repository, when something of it has to be merged
	files  []string    // the files that the other part gets from the merge
	live   []string    // what the other part asks to be live
	unsaid []string    // and of which no person said that it is
}

// standingOf is how the part of repository stands for part. A merge that is recorded counts while the default branch has the work, as
// last fetched, until part begins.
func standingOf(ctx context.Context, r *run.Run, part run.PartRecord, repository string) (st standing, err error) {
	s := r.State
	if tasks := givenUpIn(s, repository); len(tasks) > 0 {
		what := fmt.Sprintf("the task %s was given up, and %q needs all of this part. To take it up again and go on, run:", tasks[0], part.Repository)
		if len(tasks) > 1 {
			what = fmt.Sprintf("the tasks %s were given up, and %q needs all of this part. Take them up one after the other. For the first, run:",
				strings.Join(tasks, ", "), part.Repository)
		}
		st.wait = &Wait{Repository: repository, Do: what + " " + s.Command("run retry", tasks[0])}
	}
	for _, n := range part.Needs {
		if n.Repository != repository || !waitsForMerge(r.Setup.Consumes, part.Repository, n) {
			continue
		}
		st.merge = true
		st.files = append(st.files, n.Files...)
		if n.Live == "" || slices.Contains(st.live, n.Live) {
			continue
		}
		st.live = append(st.live, n.Live)
		if !slices.ContainsFunc(part.Words, func(w run.LiveWord) bool { return w.Repository == repository && w.Asked == n.Live }) {
			st.unsaid = append(st.unsaid, n.Live)
		}
	}
	slices.Sort(st.files)
	st.files = slices.Compact(st.files)
	i := slices.IndexFunc(s.Parts, func(p run.PartRecord) bool { return p.Repository == repository })
	if i < 0 {
		st.merge = false
	}
	if !st.merge || st.wait != nil {
		return st, nil
	}
	leaf := s.Leaves[repository]
	if leaf.Landed == "" || leaf.Landed == leaf.Base { // a part that changed nothing has nothing to merge
		st.merged = true
		return st, nil
	}
	if st.theirs, err = operatorsPin(ctx, r, repository); err != nil {
		return st, err
	}
	if st.commit = s.Parts[i].Merged; st.commit != "" {
		if hasBegun(s, part) {
			st.merged = true
			return st, nil
		}
		if st.merged, st.unread = hasWork(ctx, st.theirs, leaf, st.commit, st.theirs.Head); !st.merged && st.unread == nil {
			st.unsaid = st.live // what was live went with the merge
		}
		return st, ctx.Err()
	}
	entries, err := delivery.Recorded(r.Dir, s.ID)
	if err != nil {
		return st, err
	}
	switch e := entries[repository]; {
	case e.State == partKept:
		st.wait = &Wait{Repository: repository, Do: "its work stays in the run's copy: " + spoken(e.Reason) + " This run cannot go on with its next part: start a new run."}
	case e.State != partDelivered:
		st.wait = &Wait{Repository: repository, Do: fmt.Sprintf("its work is not on the branch %s of your repository: %s Once that is put right, run: %s", run.Branch(s.ID),
			spoken(cmp.Or(e.Reason, "it was not delivered")), s.Command("run approve", string(gungnir.GatePartDone)))}
	}
	return st, nil
}

// hasBegun reports whether part started, or a task of it.
func hasBegun(s *run.State, part run.PartRecord) bool {
	return part.Start != "" || slices.ContainsFunc(s.Features, func(f schema.FeatureRecord) bool {
		return f.Layer == part.Repository && f.Status != schema.TaskTodo
	})
}

// hasWork reports whether the commit in of the repository of pin has the work of leaf now, which came to the default branch with merge.
func hasWork(ctx context.Context, pin runcopy.Pin, leaf run.LeafRecord, merge, in string) (bool, error) {
	if pin.GitDir == "" {
		return false, errors.New("the repository is not there")
	}
	if in == "" {
		return false, fmt.Errorf("the repository %s", cmp.Or(pin.Lacks, "has no default branch"))
	}
	return runclean.HasWork(ctx, pin.GitDir, leaf.Base, leaf.Landed, merge, in)
}

// lookForMerge looks for the merge of the part of leaf in what was fetched. back says that it was found, and taken back since.
func lookForMerge(ctx context.Context, r *run.Run, pin runcopy.Pin, leaf run.LeafRecord) (m delivery.Merge, back bool, err error) {
	if m, err = delivery.FindMerge(ctx, pin.GitDir, leaf.Base, leaf.Landed, run.Branch(r.State.ID)); err != nil || m.Commit == "" {
		return m, false, err
	}
	has, err := hasWork(ctx, pin, leaf, m.Commit, pin.Head)
	return m, err == nil && !has, err
}

// waitFor is what part waits for in the part of repository, nothing when each of its needs there is met. Each line has one command
// at most, at its end. What has to be put right first comes first. After an approval that found something missing it looks for the
// merge, and has a second line for one that git cannot tell.
func waitFor(ctx context.Context, r *run.Run, part run.PartRecord, next runcopy.Pin, repository string) ([]Wait, error) {
	s := r.State
	st, err := standingOf(ctx, r, part, repository)
	if err != nil {
		return nil, err
	}
	if st.wait != nil {
		return []Wait{*st.wait}, nil
	}
	if !st.merge {
		return nil, nil
	}
	line := func(sentences ...string) Wait {
		return Wait{Repository: repository, Do: strings.Join(sentences, " ")}
	}
	inShort := func(w Wait, sentences ...string) Wait {
		w.Short = strings.Join(sentences, " ")
		return w
	}
	answer := []string{string(gungnir.GatePartDone)}
	var untilLive []string // one sentence, or none
	if len(st.unsaid) > 0 {
		answer = append(answer, "--live", repository, "--part", part.Repository)
		untilLive = []string{"Wait until this is live: " + spoken(st.unsaid...)}
	}
	approve := s.Command("run approve", answer...)
	leaf, theirs, branch := s.Leaves[repository], st.theirs, run.Branch(s.ID)
	module, version, replaced, err := requiresModuleOf(ctx, next, theirs)
	if err != nil {
		return nil, err
	}
	pinned := version != ""
	by := ""
	if next.Origin {
		by = " by a pull request of its own"
	}
	fetch := fetchOf(r, repository, theirs)
	if pinned {
		fetch = append(fetch, fetchOf(r, part.Repository, next)...)
	}
	if st.merged {
		if pinned && st.commit != "" && !hasBegun(s, part) {
			lacks, err := pinLacks(ctx, theirs, leaf, st.commit, version)
			if err != nil {
				return nil, err
			}
			if lacks != "" {
				first, err := checkOutFirst(r, part.Repository)
				if err != nil {
					return nil, err
				}
				said := []string{fmt.Sprintf("its merge is there, as %.12s. The go.mod of %q, as last fetched, requires %s %s. Move the pin there to that merge or a later commit%s, and merge that.",
					st.commit, part.Repository, metrics.Clean(strconv.Quote(module)), lacks, by)}
				end := append(slices.Clip(untilLive), "Then run:", inOrder(append(fetch, approve)))
				return append(first, inShort(line(append(said, end...)...),
					append([]string{fmt.Sprintf("it is merged. Move its version in the go.mod of %q to that merge, and merge that.", part.Repository)}, end...)...)), nil
			}
		}
		if len(st.unsaid) == 0 {
			return nil, nil
		}
		merged := "it is merged."
		if st.commit == "" {
			merged = "nothing of it is left to merge."
		}
		return []Wait{line(append(append([]string{merged}, untilLive...), "Then run:", approve)...)}, nil
	}

	first, err := checkOutFirst(r, repository)
	if err != nil {
		return nil, err
	}
	var also []string // what goes with the merge
	if pinned {
		also = append(also, fmt.Sprintf("The go.mod of %q requires this module: after that merge, move the pin there%s, and merge that too.", part.Repository, by))
		more, err := checkOutFirst(r, part.Repository)
		if err != nil {
			return nil, err
		}
		first = append(first, more...)
	}
	if replaced {
		also = append(also, fmt.Sprintf("The go.mod of %q replaces this module: ygg does not check which version it uses.", part.Repository))
	}
	if len(st.files) > 0 {
		also = append(also, fmt.Sprintf("%q gets these files from it: %s.", part.Repository, metrics.Clean(quoted(st.files))))
	}
	also = slices.Clip(append(also, untilLive...)) // each line below adds its own end
	end := slices.Clip(append(slices.Clip(untilLive), "Then run:", inOrder(append(fetch, approve))))
	if pinned {
		end = append([]string{fmt.Sprintf("Then move its version in the go.mod of %q to that merge, and merge that.", part.Repository)}, end...)
	}
	then := slices.Clip(append(also, "Then run:", inOrder(append(fetch, approve))))
	name := s.Command("run approve", append(answer, "--merged", repository+"=<commit>")...)
	var m delivery.Merge
	back := st.commit != "" && st.unread == nil
	looked := st.commit != "" || part.HasLooked(repository)
	if err := st.unread; looked && !back {
		if err == nil {
			m, back, err = lookForMerge(ctx, r, theirs, leaf)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil && theirs.HeadGone() { // to name the merge would not help: the default branch has to have it
			return append(first, line(append([]string{"its merge can't be looked for:", whyUnread(theirs, err), "Its default branch may have another name now, which this asks."}, then...)...)), nil
		}
		if err != nil {
			return append(first, line(append([]string{"its merge can't be looked for:", whyUnread(theirs, err), "Put that right."}, then...)...),
				line("if you know the merge, name the last commit of the change.", planHolds, "Run:", name)), nil
		}
	}
	switch found := cmp.Or(m.Commit, st.commit); {
	case back:
		return append(first, inShort(line(append([]string{removedLater(found) + ". If it was taken back, merge it again."}, then...)...),
			append([]string{"its merge was taken back or changed. If it was taken back, merge it again; if not, see below."}, end...)...),
			line(append(append([]string{"if the work is still there in another form, name the newest commit that has it.", planHolds}, untilLive...), "Then run:", name)...)), nil
	case found != "" && len(m.Ask) == 0:
		return append(first, inShort(line(append([]string{fmt.Sprintf("its merge is there, as %.12s.", found)}, append(also, "Then run:", approve)...)...),
			append([]string{"it is merged."}, end...)...)), nil
	case found != "":
		return append(first, line(fmt.Sprintf("its merge is there, as %.12s, and after it came commits that can be a reviewer's change of it: %s.", found, someOf(m.Ask)), showing(m.Diff)),
			inShort(line(append([]string{fmt.Sprintf("name the last commit of the change: %.12s when none of those belongs to it.", found), planHolds}, append(also, "Then run:", name)...)...),
				append(append([]string{"it is merged, and later commits changed its files. Name the last commit of the merge. " + planHolds}, untilLive...), "Then run:", name)...)), nil
	}

	entries, err := delivery.Recorded(r.Dir, s.ID)
	if err != nil {
		return nil, err
	}
	if delivery.BranchGone(entries[repository], s.ID) {
		gone := line(fmt.Sprintf("the branch %s is not there any more. If its work is not merged yet, put the branch back first. Run:", branch),
			shell.Line("git", "-C", folderOf(r, repository), "branch", branch, entries[repository].Landed))
		first = append(first, inShort(gone, gone.Do))
	}
	folder := metrics.Clean(strconv.Quote(folderOf(r, repository)))
	merge := fmt.Sprintf("merge the branch %s into %s in %s.", branch, cmp.Or(quotedName(theirs.Default), "the default branch"), folder)
	if theirs.Origin {
		merge = fmt.Sprintf("open a pull request for the branch %s in %s and merge it.", branch, folder)
		push := s.Command("run push")
		w := line(fmt.Sprintf("if the branch %s is not pushed yet, push it. Where ygg can't push it, this says what to do. Run:", branch), push)
		if !looked {
			w = inShort(w, "push its branch. Run:", push)
		}
		first = append(first, w)
	}
	if !looked {
		return append(first, inShort(line(append([]string{merge}, then...)...), append([]string{fmt.Sprintf("merge its branch %s.", branch)}, end...)...)), nil
	}
	toMerge := "merge its branch " + branch
	if theirs.Origin {
		toMerge = "push and " + toMerge
	}
	short := append([]string{fmt.Sprintf("no merge of it was found. If it is not merged yet, %s; if it is, see below.", toMerge)}, end...)
	waits := append(first, inShort(line(append([]string{"no merge of it was found in the default branch there, as last fetched. If it is not merged yet, " + merge}, then...)...), short...))
	other := []string{"if you did merge it, ygg can't tell which commit it was."}
	if len(m.Altered) > 0 {
		other = append(other, fmt.Sprintf("These commits change its files: %s.", someOf(m.Altered)))
		for _, p := range builtOn(r, repository) {
			other = append(other, fmt.Sprintf("%q was built on what this run delivered: check that it fits what was merged.", p))
		}
		if m.Diff != "" {
			waits = append(waits, line("to see what was changed,", "run:", m.Diff))
		}
	}
	other = append(other, "Give the last commit of that merge on the default branch.", planHolds)
	return append(waits, line(append(append(other, untilLive...), "Then run:", name)...)), nil
}

// planHolds follows each request to name a merge.
const planHolds = "With that you also say that the plan still holds."

// removedLater says of a merge that is known what the default branch says of it now.
func removedLater(merge string) string {
	return fmt.Sprintf("the merge %.12s is there, but a later commit removed or renamed some of its work", merge)
}

// pinLacks is why the version of a module in a go.mod does not have the work of leaf, which was merged as merge, to follow the name of
// the module; "" when it has it.
func pinLacks(ctx context.Context, theirs runcopy.Pin, leaf run.LeafRecord, merge, version string) (string, error) {
	commit, err := theirs.CommitOf(ctx, version)
	if err != nil {
		return "", err
	}
	name := metrics.Clean(strconv.Quote(version))
	if commit == "" {
		return "at " + name + ", which names no commit that was fetched", nil
	}
	has, err := hasWork(ctx, theirs, leaf, merge, commit)
	if err != nil || has {
		return "", err
	}
	return "at " + name + ", which does not have the work", nil
}

// showing is the end of a line with the command that shows a difference, for one that has it.
func showing(diff string) string {
	if diff == "" {
		return "Look at each of them."
	}
	return "To see what they change, run: " + diff
}

// mostNamed is how many commits a line names.
const mostNamed = 10

// someOf names commits, and says how many it leaves out.
func someOf(commits []string) string {
	var out []string
	for _, c := range commits[:min(len(commits), mostNamed)] {
		out = append(out, fmt.Sprintf("%.12s", c))
	}
	if left := len(commits) - mostNamed; left > 0 {
		out = append(out, fmt.Sprintf("and %d more, which are not listed", left))
	}
	return strings.Join(out, ", ")
}

// builtOn are the parts with landed work that were built on the landed commit of repository, and not on its merge.
func builtOn(r *run.Run, repository string) []string {
	var out []string
	for _, p := range r.State.Parts {
		leaf := r.State.Leaves[p.Repository]
		if leaf.Landed != "" && leaf.Landed != leaf.Base && slices.ContainsFunc(p.Needs, func(n schema.Need) bool {
			return n.Repository == repository && !waitsForMerge(r.Setup.Consumes, p.Repository, n)
		}) {
			out = append(out, p.Repository)
		}
	}
	return out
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

// whyUnread is a sentence with why the merge in the repository of theirs can't be looked for. That there is no default branch is said in
// ygg's own words, in which its name is quoted already, and anything else as err has it, between quote marks.
func whyUnread(theirs runcopy.Pin, err error) string {
	if theirs.Head == "" && theirs.Lacks != "" {
		return "it " + metrics.Clean(theirs.Lacks) + "."
	}
	return spoken(err.Error())
}

// spoken is what a planner or a program said, between quote marks as the name of a file is, so that nobody takes it for words of
// Odin. It ends a sentence, and is on one line, with no character that a terminal would act on.
func spoken(texts ...string) string {
	var out []string
	for _, text := range texts {
		out = append(out, metrics.Clean(text))
	}
	said := quoted(out)
	if strings.HasSuffix(said, `."`) {
		return said
	}
	return said + "."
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
// its .git, git takes the folder for a part of the project, and each command there is for the project. The same goes for a project that
// the repository is in, which is then checked out first.
func checkOutFirst(r *run.Run, repository string) ([]Wait, error) {
	above := r.Setup.Above(repository)
	var commands []string
	for i, u := range above {
		next := filepath.Join(r.Project, repository)
		if i+1 < len(above) {
			next = above[i+1].Dir
		}
		at, err := filepath.Rel(r.Project, next)
		if err != nil {
			return nil, err
		}
		if _, err := os.Lstat(filepath.Join(folderOf(r, at), ".git")); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		in, err := filepath.Rel(r.Project, u.Dir)
		if err != nil {
			return nil, err
		}
		child, err := filepath.Rel(in, at)
		if err != nil {
			return nil, err
		}
		commands = append(commands, shell.Line("git", "-C", folderOf(r, in), "submodule", "update", "--init", "--", child))
	}
	if len(commands) == 0 {
		return nil, nil
	}
	do := "it is not checked out in the project. Before all else, run: " + inOrder(commands)
	return []Wait{{Repository: repository, Do: do, Short: do}}, nil
}

// operatorsPin is the pin of repository in the project, with how the operator's repository stands to it.
func operatorsPin(ctx context.Context, r *run.Run, repository string) (runcopy.Pin, error) {
	pin, err := runcopy.PinOf(ctx, r.Setup.Above(repository), cmp.Or(r.Operator, r.Project), repository)
	if err != nil {
		return pin, fmt.Errorf("the repository %q: %w", repository, err)
	}
	return pin, nil
}

// requiresModuleOf is the module of the other repository and the version at which the go.mod of the one requires it directly, "" for
// none. It reads the default branches as last fetched, since the pins of the project are older than any merge. A module that a replace
// puts elsewhere is none, and replaced: its version says nothing.
func requiresModuleOf(ctx context.Context, one, other runcopy.Pin) (module, version string, replaced bool, err error) {
	if one.GitDir == "" || other.GitDir == "" {
		return "", "", false, nil
	}
	theirs, err := other.FetchedFile(ctx, "go.mod")
	if err != nil {
		return "", "", false, err
	}
	ours, err := one.FetchedFile(ctx, "go.mod")
	if err != nil {
		return "", "", false, err
	}
	module, _ = routing.GoRequires(theirs)
	if module == "" {
		return "", "", false, nil
	}
	_, requires := routing.GoRequires(ours)
	version = routing.GoVersionOf(ours, module)
	return module, version, version == "" && slices.Contains(requires, module), nil
}

// fetchOf is the command that fetches what was merged into repository, none when it has no origin. When git knows no default branch there
// any more, one that asks origin for its name follows.
func fetchOf(r *run.Run, repository string, pin runcopy.Pin) []string {
	if !pin.Origin {
		return nil
	}
	in := []string{"git", "-C", folderOf(r, repository)}
	commands := []string{shell.Line(append(slices.Clip(in), "fetch", "origin")...)}
	if pin.HeadGone() {
		commands = append(commands, shell.Line(append(slices.Clip(in), runcopy.SetHead...)...))
	}
	return commands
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
func stopAtPart(ctx context.Context, r *run.Run, nodes []schema.Node, waits []Wait) (Outcome, error) {
	s := r.State
	n := nodes[s.Position]
	newStop(r, n, gungnir.GatePartDone)
	file, err := writePartFile(r, nodes, waits)
	if err != nil {
		return Outcome{}, err
	}
	reached("the gate file")
	var on []string
	for _, w := range waits {
		if w.Repository != partAt(s, nodes) && !slices.Contains(on, w.Repository) { // it can have a line of its own
			on = append(on, w.Repository)
		}
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventGatePending, Node: n.ID, Gate: string(gungnir.GatePartDone), GateFile: file,
		Note: fmt.Sprintf("%s: the part %q waits for %s", gungnir.GatePartDone, partAt(s, nodes), quoted(on))}); err != nil {
		return Outcome{}, err
	}
	reached("gate_pending")
	s.Status, s.Pending, s.PendingGate = run.StatusStopped, n.ID, gungnir.GatePartDone
	if err := recordShown(ctx, r, file); err != nil {
		return Outcome{}, err
	}
	if err := r.Save(); err != nil {
		return Outcome{}, err
	}
	reached("the stop")
	return Outcome{Status: run.StatusStopped, Gate: s.WaitsAt(), Part: partAt(s, nodes), Waits: waits}, nil
}

// writePartFile writes what a person does before the next part, and returns the file's path in the run folder. A part has one such
// file, which says what it waits for now. The caller saves run.json, which gets the same lines for the status and the views.
func writePartFile(r *run.Run, nodes []schema.Node, waits []Wait) (string, error) {
	s := r.State
	at := partToStart(s, nodes)
	s.Parts[at].Waits = waits
	var b strings.Builder
	fmt.Fprintf(&b, "# The run waits before the part %q (%s)\n\n", s.Parts[at].Repository, gungnir.GatePartDone)
	fmt.Fprintf(&b, "- Run: %s\n- Mode: %s\n- Time: %s\n\n## What to do\n\n", s.ID, s.Mode, time.Now().UTC().Format(time.RFC3339))
	for _, w := range waits {
		b.WriteString("- " + s.WithCode(w.Line()) + "\n")
	}
	b.WriteString("\nThe run goes on when nothing is left to wait for. Until then nothing runs, and no later part goes ahead of this one.\n")
	b.WriteString(notesOf(s.Parts[at].Tries))
	rel := filepath.Join("gates", fmt.Sprintf("%s-%d.md", gungnir.GatePartDone, at+1))
	if err := os.MkdirAll(filepath.Join(r.Dir, "gates"), 0o755); err != nil {
		return "", err
	}
	return rel, os.WriteFile(filepath.Join(r.Dir, rel), []byte(b.String()), 0o644)
}

// notesOf is the section of the gate file with what a person gave with approvals that left the run at the stop, "" for nothing.
func notesOf(tries []run.PartTry) string {
	var b strings.Builder
	for _, try := range tries {
		if try.Note != "" {
			fmt.Fprintf(&b, "- %s: %s\n", try.At.Format(time.RFC3339), mdsafe.Line(metrics.Clean(try.Note)))
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n## Notes given while something was missing\n\n" + b.String()
}

// leavePart ends the wait at part-done. The walk asks again at the next task, so nothing is passed by.
func leavePart(s *run.State) {
	s.Status, s.Pending, s.PendingGate = run.StatusRunning, "", ""
	for i := range s.Parts {
		s.Parts[i].Waits = nil
	}
}

// waiting is the outcome of a run that stands at a stop. At part-done it looks again at what the part waits for, and saves the lines that
// are new, as the status and the views show them.
func waiting(ctx context.Context, r *run.Run) (Outcome, error) {
	out := Outcome{Status: run.StatusStopped, Gate: r.State.WaitsAt()}
	said, err := recordAgain(ctx, r)
	if err != nil {
		return Outcome{}, err
	}
	if said != "" {
		out.Warn = append(out.Warn, said)
	}
	if r.State.PendingGate != gungnir.GatePartDone {
		return out, nil
	}
	out.Part = partAt(r.State, r.Nodes())
	at := partToStart(r.State, r.Nodes())
	looked, err := firstLook(ctx, r, at)
	if err == nil {
		out.Waits, err = waitsFor(ctx, r, r.Nodes())
	}
	if err != nil {
		if ctx.Err() != nil {
			return Outcome{}, errors.Join(ctx.Err(), err)
		}
		out.Warn = append(out.Warn, fmt.Sprintf("what the next part waits for can't be read again: %v. The gate file has it as it was", err))
		return out, nil
	}
	if at < 0 {
		return out, nil
	}
	if len(out.Waits) == 0 {
		out.Waits = []Wait{{Repository: out.Part, Do: "nothing is left to wait for. Run: " + r.State.Command("run approve", out.Gate)}}
	}
	if !looked && slices.Equal(out.Waits, r.State.Parts[at].Waits) {
		return out, nil
	}
	file, err := writePartFile(r, r.Nodes(), out.Waits)
	if err != nil {
		return Outcome{}, err
	}
	if err := recordShown(ctx, r, file); err != nil {
		return Outcome{}, err
	}
	return out, r.Save()
}

// firstLook looks for the merges for which the part at index at waits, before an approval did, and records each one that is there: the lines
// say from then on what was found. It is false when nothing is new: a resume that finds no merge changes nothing.
func firstLook(ctx context.Context, r *run.Run, at int) (bool, error) {
	if at < 0 {
		return false, nil
	}
	part := &r.State.Parts[at]
	var looked []string
	for _, repository := range neededRepositories(*part) {
		st, err := standingOf(ctx, r, *part, repository)
		if err != nil {
			return false, err
		}
		if st.wait != nil || !st.merge || st.merged || part.HasLooked(repository) {
			continue
		}
		m, _, err := lookForMerge(ctx, r, st.theirs, r.State.Leaves[repository])
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if err == nil && m.Commit != "" { // an approval says why it could not look
			looked = append(looked, repository)
		}
	}
	if len(looked) > 0 {
		part.Tries = append(part.Tries, run.PartTry{At: time.Now().UTC(), Looked: looked})
	}
	return len(looked) > 0, nil
}

// Stepped is called after each node and after each write between two parts, where a kill can come. It is nil outside tests, also those of another package.
var Stepped func(step string)

func reached(step string) {
	if Stepped != nil {
		Stepped(step)
	}
}

// betweenParts delivers what is ready, says what the part of the next task waits for, and starts that part when it waits for nothing.
func betweenParts(ctx context.Context, r *run.Run, nodes []schema.Node) ([]Wait, error) {
	if err := deliverParts(ctx, r); err != nil {
		return nil, err
	}
	waits, err := waitsFor(ctx, r, nodes)
	if err != nil && ctx.Err() == nil {
		return nil, &nodeFailure{fmt.Errorf("what the next part waits for: %w", err)}
	}
	at := partToStart(r.State, nodes)
	if err != nil || len(waits) > 0 || at < 0 || hasBegun(r.State, r.State.Parts[at]) {
		return waits, err
	}
	waits, err = startPart(ctx, r, at)
	if err != nil && ctx.Err() == nil {
		return nil, &nodeFailure{fmt.Errorf("the start of the part %q: %w", r.State.Parts[at].Repository, err)}
	}
	return waits, err
}
