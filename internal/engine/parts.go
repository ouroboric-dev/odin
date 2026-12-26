package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/routing"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// A plan that changes several repositories has a part for each (change changes-across-repositories). This file checks the
// parts, puts them in order, and says at the plan gate what a person confirms.

// errPartsInPlace is the failure of the node that reads a plan of several repositories in a run with no copy of its own.
var errPartsInPlace = errors.New("the plan changes several repositories, and this run works in the project itself and delivers nothing, so its parts could never be merged one after the other. No other plan would help: start a new run without --disposable-clone")

// severalRepositories reports whether p changes more than one repository.
func severalRepositories(p schema.Plan) bool {
	return len(p.Parts) > 1 || len(repositoriesOf(p)) > 1
}

// repositoriesOf is each repository that p has a task in, sorted.
func repositoriesOf(p schema.Plan) []string {
	var all []string
	for _, t := range p.Tasks {
		all = append(all, t.Layer)
	}
	slices.Sort(all)
	return slices.Compact(all)
}

// waitsForMerge reports whether need n of the part of repository is met by the merge of the other part. The landed commit
// is enough when repository is built on it, which is what consumes says in their umbrella, and nothing has to be live.
func waitsForMerge(u *schema.Umbrella, repository string, n schema.Need) bool {
	return n.Live != "" || !consumes(u, repository, n.Repository)
}

func consumes(u *schema.Umbrella, repository, other string) bool {
	return u != nil && slices.Contains(u.Children[repository].Consumes, other)
}

// orderParts is the order in which the parts are built: each after all that it needs. Of those that can come next, one that
// waits for no merge, itself or through what it needs, comes first, and then the plan's own order decides.
func orderParts(u *schema.Umbrella, parts []schema.Part) []schema.Part {
	placed, waiting := map[string]bool{}, map[string]bool{} // waiting: of the placed ones
	var out []schema.Part
	left := slices.Clone(parts)
	for len(left) > 0 {
		next, waits := -1, false
		for i, p := range left {
			if slices.ContainsFunc(p.Needs, func(n schema.Need) bool { return !placed[n.Repository] }) {
				continue
			}
			w := slices.ContainsFunc(p.Needs, func(n schema.Need) bool { return waiting[n.Repository] || waitsForMerge(u, p.Repository, n) })
			if next < 0 || waits && !w {
				next, waits = i, w
			}
		}
		if next < 0 {
			return append(out, left...) // a ring, which schema.CheckParts refused
		}
		p := left[next]
		placed[p.Repository], waiting[p.Repository] = true, waits
		out, left = append(out, p), slices.Delete(left, next, next+1)
	}
	return out
}

// inParts checks the parts of p, a plan for a graph that asks for them, and returns its tasks fs in the order of the parts.
// What the planner can mend is a refusal. What a person has to mend is a *nodeFailure, so the run stops before the plan
// gate and goes on with ygg run resume. A plan of one repository needs no part, and its tasks stay as they are.
func inParts(ctx context.Context, r *run.Run, p schema.Plan, fs []schema.Feature) (ordered []schema.Feature, refusal string, err error) {
	if !severalRepositories(p) {
		return fs, "", nil
	}
	if len(p.Parts) == 0 {
		return nil, fmt.Sprintf("the plan changes the repositories %s, so it needs parts: one for each, with why it is safe to merge alone and what it needs of the others",
			quoted(repositoriesOf(p))), nil
	}
	if r.Sandbox == nil {
		return nil, "", &nodeFailure{errors.New("the plan changes several repositories, and a run with no sandbox pushes nothing, so its parts could never be merged one after the other: add a sandbox section to factory.yaml and start a new run")}
	}
	pins := map[string]runcopy.Pin{}
	var stops []error
	for _, part := range p.Parts {
		pin, err := pinOfPart(ctx, r, part.Repository)
		if err != nil {
			stops = append(stops, err)
		}
		pins[part.Repository] = pin
	}
	if len(stops) > 0 {
		return nil, "", &nodeFailure{fmt.Errorf("%w\nThen go on with: %s", errors.Join(stops...), r.State.Command("run resume"))}
	}
	problems, err := needProblems(ctx, r.Setup.Project.Umbrella, p.Parts, pins)
	if err != nil {
		return nil, "", &nodeFailure{err}
	}
	if len(problems) > 0 {
		return nil, "the parts of the plan are not ready:\n- " + strings.Join(problems, "\n- "), nil
	}
	at := map[string]int{}
	for i, part := range orderParts(r.Setup.Project.Umbrella, p.Parts) {
		at[part.Repository] = i
	}
	fs = slices.Clone(fs)
	slices.SortStableFunc(fs, func(a, b schema.Feature) int { return cmp.Compare(at[a.Layer], at[b.Layer]) })
	return fs, "", nil
}

// pinOfPart is the pin of repository, where its part is planned, and how far the start of the part is from it: the default
// branch of the operator's repository as last fetched. It is an error, with the command to run, when no part can start.
func pinOfPart(ctx context.Context, r *run.Run, repository string) (runcopy.Pin, error) {
	operator := cmp.Or(r.Operator, r.Project)
	pin, err := runcopy.PinOf(ctx, r.Setup.Project.GitDir, operator, repository)
	switch {
	case err != nil:
		return pin, fmt.Errorf("the repository %q: %w", repository, err)
	case pin.GitDir == "":
		return pin, fmt.Errorf("the repository %q is not checked out, so its part cannot start. Run: %s",
			repository, shell.Line("git", "-C", operator, "submodule", "update", "--init", "--", repository))
	case pin.Fetch != "":
		return pin, fmt.Errorf("the repository %q %s, so its part cannot start. Run: %s. If the commit is still not there, it was never merged: merge it first",
			repository, pin.Lacks, shell.Line(slices.Concat([]string{"git", "-C", filepath.Join(operator, repository)}, strings.Fields(pin.Fetch))...))
	case pin.HeadGone():
		return pin, fmt.Errorf("the repository %q %s, so its part cannot start. Its default branch may have another name now, which this asks. Run: %s",
			repository, pin.Lacks, shell.Line(slices.Concat([]string{"git", "-C", filepath.Join(operator, repository)}, runcopy.SetHead)...))
	case pin.Lacks != "":
		return pin, fmt.Errorf("the repository %q %s, so its part cannot start: mend that in %s", repository, pin.Lacks, shell.Shown(filepath.Join(operator, repository)))
	}
	return pin, nil
}

// needProblems is what the planner has to mend in the needs: one that waits for a merge and says nothing that would reach
// the next part, and two repositories that are joined with no need between them, so that nothing gives their order.
func needProblems(ctx context.Context, u *schema.Umbrella, parts []schema.Part, pins map[string]runcopy.Pin) ([]string, error) {
	var problems []string
	needed := map[[2]string]bool{}
	modules, requires := map[string]string{}, map[string][]string{} // by repository
	for _, p := range parts {
		for _, n := range p.Needs {
			needed[[2]string{p.Repository, n.Repository}] = true
			if waitsForMerge(u, p.Repository, n) && len(n.Files) == 0 && n.Live == "" {
				problems = append(problems, fmt.Sprintf("%q needs %q and waits for its merge, but nothing of it would reach that part: name the files that it reads there in files, or what has to be live in live",
					p.Repository, n.Repository))
			}
		}
		mod, err := pins[p.Repository].FileAt(ctx, "go.mod")
		if err != nil {
			return nil, fmt.Errorf("the go.mod of %q can't be read: %w", p.Repository, err)
		}
		modules[p.Repository], requires[p.Repository] = routing.GoRequires(mod)
	}
	for _, p := range parts {
		for _, other := range parts {
			a, b := p.Repository, other.Repository
			if a == b || needed[[2]string{a, b}] || needed[[2]string{b, a}] {
				continue
			}
			why := ""
			switch {
			case consumes(u, a, b):
				why = fmt.Sprintf("%q consumes %q", a, b)
			case modules[b] != "" && slices.Contains(requires[a], modules[b]):
				why = fmt.Sprintf("the go.mod of %q requires %q", a, b)
			default:
				continue
			}
			problems = append(problems, why+", and neither part needs the other: say in needs which of them comes first, and why")
		}
	}
	return problems, nil
}

// planOfParts is the plan that the plan gate at the run's position decides on, nil when it changes one repository or its
// graph asks for no parts. A plan that cannot be read is an error, never nil.
func planOfParts(r *run.Run) (*schema.Plan, error) {
	for _, n := range slices.Backward(r.Nodes()[:r.State.Position]) {
		if n.Kind != schema.KindTasks || !n.Parts {
			continue
		}
		p, err := loadOutput[schema.Plan](r, n.From)
		if err != nil {
			return nil, fmt.Errorf("the plan can't be read: %w", err)
		}
		if !severalRepositories(p) {
			return nil, nil
		}
		return &p, nil
	}
	return nil, nil
}

// partItem starts a line of the n-th part, as far in as the text after its number, so that it stays in its item.
func partItem(n int) string { return strings.Repeat(" ", len(fmt.Sprintf("%d. ", n))) + "- " }

// partsSection is the part of the gate file on the parts of p. What the planner wrote stays on one line, after words of
// Odin's own, with no character that nobody sees or that turns the text. Each path is quoted.
func partsSection(ctx context.Context, r *run.Run, p schema.Plan) (string, error) {
	u := r.Setup.Project.Umbrella
	if len(p.Parts) == 0 {
		return "", errors.New("the plan changes several repositories and has no parts, so there is nothing to confirm")
	}
	var b strings.Builder
	b.WriteString("## The parts, in their order\n\nEach part is one repository, and is merged on its own. Approving confirms this order, and answers each question here with yes.\n\n")
	for i, part := range orderParts(u, p.Parts) {
		pin, err := pinOfPart(ctx, r, part.Repository)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "%d. %q\n", i+1, part.Repository)
		item := func(prefix, text string) {
			b.WriteString(partItem(i+1) + prefix + mdsafe.Line(metrics.Clean(text)) + "\n")
		}
		item("Safe to merge alone: ", part.Alone)
		if pin.Behind > 0 {
			things := "commits"
			if pin.Behind == 1 {
				things = "commit"
			}
			item("", fmt.Sprintf("planned at %.12s, starts %d %s later", pin.Commit, pin.Behind, things))
		}
		for _, n := range part.Needs {
			item(fmt.Sprintf("needs %q: ", n.Repository), n.Reason)
			if len(n.Files) > 0 && r.Setup.VisibilityOf(n.Repository) == gungnir.VisibilityPrivate && r.Setup.VisibilityOf(part.Repository) == gungnir.VisibilityPublic {
				b.WriteString(partItem(i+1) + fmt.Sprintf("**%q is private and %q is public: the session that writes %q reads these files of %q:** ",
					n.Repository, part.Repository, part.Repository, n.Repository) + mdsafe.Line(metrics.Clean(quoted(n.Files))) + "\n")
			}
			if !waitsForMerge(u, part.Repository, n) {
				item("", "The landed commit meets it: this part waits for no merge.")
				continue
			}
			item("", "This part waits for its merge.")
			if len(n.Files) > 0 {
				item("", "Files that it gets from there: "+quoted(n.Files))
			}
			if n.Live != "" {
				item("**Will this be live by then?** ", n.Live)
			}
		}
	}
	return b.String(), nil
}

// quoted is the names, each quoted, so that a control character in one does nothing to a terminal.
func quoted(names []string) string {
	var out []string
	for _, n := range names {
		out = append(out, fmt.Sprintf("%q", n))
	}
	return strings.Join(out, ", ")
}

// mostFiles is how many files a warning names.
const mostFiles = 5

// fewOf is names, each between quote marks, and how many it leaves out.
func fewOf(names []string) string {
	if left := len(names) - mostFiles; left > 0 {
		return fmt.Sprintf("%s and %d more", quoted(names[:mostFiles]), left)
	}
	return quoted(names)
}
