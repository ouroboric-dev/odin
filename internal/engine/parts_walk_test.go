package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// buildSteps are the sessions of an implementer for each task of p, each of which writes a file of its own and built.txt.
func buildSteps(p schema.Plan) string {
	var b strings.Builder
	for _, f := range schema.FeaturesFromPlan(p) {
		fmt.Fprintf(&b, "  %s-implement:\n    - actions: [ %s, %s ]\n      result: { status: ok, summary: wrote it, output: '{\"summary\": \"wrote it\"}' }\n",
			f.Slug(), write("built.txt", f.ID), write(f.Slug()+".txt", "x"))
	}
	return b.String()
}

// standsAt advances r and wants it to stop at part-done before part, for the parts of on.
func standsAt(t *testing.T, r *run.Run, part string, on ...string) Outcome {
	t.Helper()
	out, err := Advance(bg, r)
	var got []string
	for _, w := range out.Waits { // the shortest form is one line with the command of the whole one
		command := w.Do[strings.LastIndex(w.Do, "un: ")+1:]
		if strings.Contains(w.Short, "\n") || w.Short != "" && !strings.HasSuffix(w.Short, command) || len(w.Short) > len(w.Do) {
			t.Errorf("the short form %q is not that of %q", w.Short, w.Do)
		}
	}
	for _, w := range out.Waits {
		got = append(got, w.Repository)
	}
	got = slices.Compact(got) // a repository can have more than one line
	if err != nil || out.Status != run.StatusStopped || out.Gate != "part-done" || out.Part != part || !slices.Equal(got, on) || r.State.PendingGate != gungnir.GatePartDone {
		t.Fatalf("Advance() = %+v, %v; want a stop at part-done before %s for %q\n%s", out, err, part, on, ledgerText(t, r))
	}
	return out
}

func ends(t *testing.T, r *run.Run) {
	t.Helper()
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want the run done\n%s", out, err, ledgerText(t, r))
	}
}

// isMerged records the merge of repository, and the word that it is live, as an answer at the gate does.
func isMerged(t *testing.T, r *run.Run, repository string) {
	t.Helper()
	gitOut(t, filepath.Join(r.Operator, repository), "update-ref", "refs/remotes/origin/main", r.State.Leaves[repository].Landed)
	i := slices.IndexFunc(r.State.Parts, func(p run.PartRecord) bool { return p.Repository == repository })
	r.State.Parts[i].Merged = r.State.Leaves[repository].Landed
	for j, p := range r.State.Parts {
		for _, n := range p.Needs {
			if n.Repository == repository && n.Live != "" {
				r.State.Parts[j].Words = append(r.State.Parts[j].Words, run.LiveWord{Repository: repository, Asked: n.Live, At: time.Now().UTC()})
			}
		}
	}
}

func partFile(t *testing.T, r *run.Run, name string) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(r.Dir, "gates", name))
	if err != nil {
		t.Fatal(err)
	}
	return unseen(string(text))
}

// fourInOrder is a plan whose order is api, web, lib and report, and only report waits.
func fourInOrder() schema.Plan {
	return planInParts(partOf(report, needs(api, "openapi.yaml")), partOf(api), partOf(web, needs(api)), partOf(lib))
}

// Three parts are built and delivered with no stop. The fourth needs a file of the first, so the run waits for the merge.
func TestStopBeforeAPartThatWaits(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	r := runInParts(t, "unattended", p, buildSteps(p))
	out := standsAt(t, r, report, api)
	if _, all, _ := entries(t, r); all != "repos/api delivered, repos/lib delivered, repos/web delivered" || partsDelivered(t, r) != "repos/api, repos/web, repos/lib" {
		t.Errorf("delivery.json has %q, and the ledger %q", all, partsDelivered(t, r))
	}
	wantStatuses(t, r, "at the stop", map[string]schema.TaskStatus{"p-T001": schema.TaskTodo, "p-T002": schema.TaskDone, "p-T003": schema.TaskDone, "p-T004": schema.TaskDone})
	if r.State.Attempts["p-t001-implement"] != 0 {
		t.Error("a session of the part that waits ran")
	}
	pending := eventsNamed(t, r, gungnir.EventGatePending)
	if len(pending) != 1 || pending[0].Node != "p-t001-implement" || pending[0].Gate != "part-done" || pending[0].GateFile != "gates/part-done-4.md" {
		t.Errorf("the ledger has %+v", pending)
	}

	// The lines, in the file and on the terminal, hold the whole commands: the push, and what comes after the merge.
	text := partFile(t, r, "part-done-4.md")
	wantRecorded(t, wantStopRecord(t, r), gungnir.SeenGateFile, "gates/part-done-4.md")
	if len(out.Waits) != 2 || !strings.Contains(text, "\n- "+out.Waits[0].Line()+"\n- "+out.Waits[1].Line()+"\n\n") {
		t.Fatalf("the gate file has not the two lines %+v\n%s", out.Waits, text)
	}
	theirs := filepath.Join(r.Operator, api)
	upstream := filepath.Join(t.TempDir(), "api.git")
	gitOut(t, theirs, "clone", "-q", "--bare", ".", upstream)
	gitOut(t, theirs, "remote", "set-url", "origin", upstream)
	gitOut(t, upstream, "update-ref", "refs/heads/main", "refs/heads/"+run.Branch(r.State.ID)) // the merge
	_, command, _ := strings.Cut(out.Waits[1].Line(), "Then run: ")
	pasted, err := exec.Command("sh", "-c", `ygg() { printf '%s\n' "$@"; }`+"\n"+command).Output()
	if want := "run\napprove\n" + r.State.ID + "\npart-done\n"; err != nil || string(pasted) != want {
		t.Errorf("%s: ygg gets %q, %v; want %q", command, pasted, err, want)
	}
	if got := gitOut(t, theirs, "rev-parse", "refs/remotes/origin/main"); got != r.State.Leaves[api].Landed {
		t.Errorf("after the command origin/main is at %s, want what was merged, %s", got, r.State.Leaves[api].Landed)
	}

	isMerged(t, r, api)
	leavePart(r.State)
	ends(t, r)
	wantStatuses(t, r, "at the end", map[string]schema.TaskStatus{"p-T001": schema.TaskDone})
}

// A part with a task that was given up meets no need, not even one that the landed commit would meet.
func TestAGivenUpTaskMeetsNoNeed(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(web, needs(api)))
	p.Tasks = append(p.Tasks, taskOf("p-T003", api, "S", "p-T001"), taskOf("p-T004", api, "S", "p-T003"), taskOf("p-T005", web, "S", "p-T004"))
	p.Tasks[1].DependsOn = []string{"p-T004"} // the first task of the part that waits, too
	steps := strings.Replace(buildSteps(p), "  p-t003-implement:\n", brokenSteps("p-t003-implement"), 1)
	r := runInParts(t, "unattended", p, steps)
	out := standsAt(t, r, web, api)
	line := out.Waits[0].Line()
	if want := r.State.Command("run retry", "p-T003"); !strings.HasSuffix(line, " run: "+want) || !strings.Contains(line, "the task p-T003 was given up") || strings.Contains(line, "T004") {
		t.Errorf("the line is %q; want the task, and %s", line, want)
	}
	wantStatuses(t, r, "at the stop", map[string]schema.TaskStatus{"p-T001": schema.TaskDone, "p-T003": schema.TaskBlocked, "p-T004": schema.TaskBlocked, "p-T002": schema.TaskTodo, "p-T005": schema.TaskTodo})

	operator := r.Operator
	r = reopenForRetry(t, r)
	r.Operator = operator
	if _, _, err := Retry(bg, r, "p-T003", ""); err != nil {
		t.Fatal(err)
	}
	if r.State.Pending != "" || len(eventsNamed(t, r, gungnir.EventRunResumed)) != 1 {
		t.Errorf("after the retry the run waits at %q, and the ledger has %+v", r.State.Pending, eventsNamed(t, r, gungnir.EventRunResumed))
	}
	ends(t, r)
	var built []string
	for _, e := range eventsNamed(t, r, gungnir.EventTaskDone) {
		built = append(built, e.Task)
	}
	if got := strings.Join(built, " "); got != "p-t001 p-t003 p-t004 p-t002 p-t005" {
		t.Errorf("the tasks were done in the order %s", got)
	}
	if _, all, _ := entries(t, r); all != api+" delivered" {
		t.Errorf("delivery.json has %q", all)
	}
}

// No run ends with a part that is held back: it stops before the first part that needs it, and neither goes out. Whichever task is given
// up, the end of the run delivers each part with nothing left to say.
func TestNoRunEndsWithAHeldPart(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(web, needs(api)), partOf(lib, needs(web, "a.txt")), partOf(report))
	mended := "    - actions: [ " + write("built.txt", "mended") + " ]\n      result: { status: ok, summary: mended it, output: '{\"summary\": \"mended it\"}' }\n"
	for i, c := range []struct {
		held, before string // the part that is held back, and the one before which the run stops
	}{{api, web}, {web, lib}, {}, {}} {
		task := p.Tasks[i]
		t.Run(task.Layer, func(t *testing.T) {
			t.Parallel()
			var steps strings.Builder
			for _, f := range schema.FeaturesFromPlan(p) {
				if f.ID == task.ID {
					steps.WriteString(brokenSteps(f.Slug()+"-implement") + mended)
				} else {
					steps.WriteString(writeStep(f.Slug()+"-implement", "built.txt"))
				}
			}
			r := runInParts(t, "unattended", p, steps.String())
			deliver := func() map[string]schema.DeliveredRepo {
				t.Helper()
				place, err := runcopy.At(filepath.Dir(filepath.Dir(runcopy.Beside(r.Project))), r.Dir)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := delivery.Deliver(bg, place, r.State, r.Dir); err != nil {
					t.Fatal(err)
				}
				repos, _, _ := entries(t, r)
				return repos
			}
			// walk goes on to the end of the run, or to a part that waits for a given-up task, whose repository it returns.
			walk := func() string {
				t.Helper()
				for range 5 {
					out, err := Advance(bg, r)
					if err != nil || out.Err != nil {
						t.Fatalf("Advance() = %+v, %v", out, err)
					}
					if out.Status == run.StatusDone {
						return ""
					}
					if len(givenUpIn(r.State, out.Waits[0].Repository)) > 0 {
						return out.Part
					}
					isMerged(t, r, out.Waits[0].Repository)
					leavePart(r.State)
				}
				t.Fatal("the run does not end")
				return ""
			}
			if before := walk(); before != c.before {
				t.Fatalf("the run stops before %q, want %q", before, c.before)
			}
			if c.held != "" {
				repos := deliver()
				for _, path := range []string{c.held, c.before} {
					if e, ok := repos[path]; ok || branchIn(t, r, path) != "" {
						t.Errorf("%s went out while %s is held back: %+v", path, c.held, e)
					}
				}
				operator := r.Operator
				r = reopenForRetry(t, r)
				r.Operator = operator
				if _, _, err := Retry(bg, r, task.ID, ""); err != nil {
					t.Fatal(err)
				}
				if before := walk(); before != "" {
					t.Fatalf("after the retry the run stops before %q", before)
				}
			}
			repos := deliver()
			for _, part := range r.State.Parts {
				nothing := c.held == "" && part.Repository == task.Layer // its one task was given up, and nobody needs it
				if e, ok := repos[part.Repository]; ok == nothing || ok && (e.State != "delivered" || e.Reason != "" || branchIn(t, r, part.Repository) != r.State.Leaves[part.Repository].Landed) {
					t.Errorf("at the end %s is %+v", part.Repository, e)
				}
			}
		})
	}
}

// While it waits, a run has no sandbox and no lock. A resume says the same and changes nothing.
func TestAWaitHoldsNothing(t *testing.T) {
	t.Parallel()
	p := fourInOrder()
	fake := &sandboxfake.Sandbox{}
	r := runInParts(t, "unattended", p, buildSteps(p), func(o *realmsSetup) {
		o.sandbox = fake
		o.realms[0].pack += strings.TrimPrefix(sandboxLeaves[strings.Index(sandboxLeaves, "\nsandbox:"):], "\n")
	})
	first := standsAt(t, r, report, api)
	if len(fake.Ups) == 0 || len(fake.Ups) != len(fake.Downs) || len(r.State.Sandboxes) != 0 {
		t.Errorf("%d sandboxes were started and %d stopped; run.json has %v", len(fake.Ups), len(fake.Downs), r.State.Sandboxes)
	}
	r.Close()
	unlock, err := run.Lock(r.Dir)
	if err != nil {
		t.Fatalf("another process can't take the run: %v", err)
	}
	unlock()
	look := func() string {
		raw, err := os.ReadFile(filepath.Join(r.Dir, "run.json"))
		if err != nil {
			t.Fatal(err)
		}
		var s map[string]any
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		delete(s, "updated")
		raw, err = json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		led, err := os.ReadFile(filepath.Join(r.Dir, "ledger.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw) + string(led) + partFile(t, r, "part-done-4.md")
	}
	before, ups := look(), len(fake.Ups)
	operator := r.Operator
	again, err := run.OpenWith(bg, r.Project, r.State.ID, "", run.Hooks{NewSandbox: func(*run.SandboxSetup, string) (gungnir.Sandbox, error) { return fake, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { again.Close() })
	again.Operator = operator
	if second := standsAt(t, again, report, api); second.Waits[0].Line() != first.Waits[0].Line() {
		t.Errorf("the second line is %q, and the first was %q", second.Waits[0].Line(), first.Waits[0].Line())
	}
	if after := look(); after != before || len(fake.Ups) != ups {
		t.Errorf("the run was changed (%d sandboxes started):\n%s\nwas\n%s", len(fake.Ups)-ups, after, before)
	}
}

// Each thing that a part can wait for has a line of its own.
func TestTheLinesOfTheGate(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(lib), partOf(report, needs(api, "b.txt", "docs/a \"b\".md"), needsLive(api), needs(lib, "go.mod"), needs(api, "b.txt")))
	mod := func(name, more string) map[string]string {
		return map[string]string{"go.mod": "module example.com/" + name + "\n\ngo 1.26\n" + more}
	}
	r := runInParts(t, "unattended", p, buildSteps(p), func(o *realmsSetup) {
		o.leafFiles[lib], o.leafFiles[report] = mod("lib", ""), mod("report", "\nrequire example.com/lib v1.2.3\n")
	})
	standsAt(t, r, report, api, lib)
	id, branch := r.State.ID, run.Branch(r.State.ID)
	fetch := func(repository string) string {
		return "git -C " + shell.Line(filepath.Join(r.Operator, repository)) + " fetch origin && "
	}
	file := partFile(t, r, "part-done-3.md")
	lines := func(name string, want ...string) {
		t.Helper()
		got, err := waitsFor(bg, r, r.Nodes())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var texts []string
		for _, w := range got {
			texts = append(texts, w.Line())
		}
		if !slices.Equal(texts, want) {
			t.Errorf("%s: the lines are\n%s\nwant\n%s", name, strings.Join(texts, "\n"), strings.Join(want, "\n"))
		}
	}
	folder := func(repository string) string { return strconv.Quote(filepath.Join(r.Operator, repository)) }
	push := func(repository string) string {
		return `"` + repository + `": if the branch ` + branch + ` is not pushed yet, push it. Where ygg can't push it, this says what to do. Run: ygg run push ` + id
	}
	ofLib := `"repos/lib": open a pull request for the branch ` + branch + ` in ` + folder(lib) + ` and merge it. The go.mod of "tools/report" requires this module: after that merge, move the pin there by a pull request of its own, and merge that too. ` +
		`"tools/report" gets these files from it: "go.mod". Then run: ` + fetch(lib) + fetch(report) + "ygg run approve " + id + " part-done"
	ofAPI := `"repos/api": open a pull request for the branch ` + branch + ` in ` + folder(api) + ` and merge it. "tools/report" gets these files from it: "b.txt", "docs/a \"b\".md". ` +
		`Wait until this is live: "The new endpoint answers." Then run: ` + fetch(api) + "ygg run approve " + id + " part-done --live repos/api --part tools/report"
	lines("a merge that has to be live, and a pin", push(api), ofAPI, push(lib), ofLib)
	saved, err := run.LoadState(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	var short []string
	for _, w := range saved.Parts[2].Waits {
		short = append(short, w.ShortLine())
	}
	if want := []string{`"repos/api": push its branch. Run: ygg run push ` + id, `"repos/api": merge its branch ` + branch + `. Wait until this is live: "The new endpoint answers." Then run: ` + fetch(api) + "ygg run approve " + id + " part-done --live repos/api --part tools/report",
		`"repos/lib": push its branch. Run: ygg run push ` + id, `"repos/lib": merge its branch ` + branch + `. Then move its version in the go.mod of "tools/report" to that merge, and merge that. Then run: ` + fetch(lib) + fetch(report) + "ygg run approve " + id + " part-done"}; !slices.Equal(short, want) {
		t.Errorf("the short lines are\n%s\nwant\n%s", strings.Join(short, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(file, `"docs/a \"b\".md"`) || strings.Count(file, "\n- \"") != 4 {
		t.Errorf("the names of the files are not quoted in the gate file:\n%s", file)
	}

	theirs, landed := filepath.Join(r.Operator, api), r.State.Leaves[api].Landed
	branchIs := "git -C " + shell.Line(theirs) + " branch " + branch + " " + landed
	gitOut(t, theirs, "branch", "-D", branch)
	lines("a branch that is not there any more", `"repos/api": the branch `+branch+` is not there any more. If its work is not merged yet, put the branch back first. Run: `+branchIs, push(api), ofAPI, push(lib), ofLib)
	gitOut(t, theirs, "branch", branch, landed)
	gitOut(t, theirs, "update-ref", "refs/heads/"+branch, r.State.Leaves[api].Base)
	lines("a branch that a person moved", push(api), ofAPI, push(lib), ofLib)
	gitOut(t, theirs, "update-ref", "refs/heads/"+branch, landed)

	again := func(repository string) string {
		return `"` + repository + `": it is not checked out in the project. Before all else, run: git -C ` + shell.Line(r.Operator) + " submodule update --init -- " + repository
	}
	gitOut(t, r.Operator, "submodule", "deinit", "-f", "--", api, report)
	lines("repositories that are not checked out any more", again(api), push(api), ofAPI, again(report), push(lib), ofLib)
	gitOut(t, r.Operator, "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--", api, report)
	lines("the commands of those lines were run", push(api), ofAPI, push(lib), ofLib)

	i := slices.IndexFunc(r.State.Parts, func(p run.PartRecord) bool { return p.Repository == api })
	r.State.Parts[i].Merged = r.State.Leaves[api].Landed
	gitOut(t, theirs, "update-ref", "refs/remotes/origin/main", landed)
	lines("merged, and not live", `"repos/api": it is merged. Wait until this is live: "The new endpoint answers." Then run: ygg run approve `+id+" part-done --live repos/api --part tools/report", push(lib), ofLib)
	at := slices.IndexFunc(r.State.Parts, func(p run.PartRecord) bool { return p.Repository == report })
	was := r.State.Parts[at].Needs
	r.State.Parts[at].Needs = slices.Clone(was)
	r.State.Parts[at].Needs[1].Live = "Line one.\n\x1b[31m- \"fake\". Then run: rm"
	if got, err := waitsFor(bg, r, r.Nodes()); err != nil || !strings.Contains(got[0].Line(), `Wait until this is live: "Line one. [31m- \"fake\". Then run: rm". Then run: ygg`) {
		t.Errorf("the line is %q, %v", got[0].Line(), err)
	}
	r.State.Parts[at].Needs = was
	r.State.Parts[at].Words = []run.LiveWord{{Repository: api, Asked: "Something else."}}
	if got, err := waitsFor(bg, r, r.Nodes()); err != nil || !strings.Contains(got[0].Line(), "Wait until this is live") {
		t.Errorf("a word on something else is taken: %v, %v", got, err)
	}
	r.State.Parts[at].Words = []run.LiveWord{{Repository: api, Asked: "The new endpoint answers."}}
	lines("merged and live", push(lib), ofLib)

	gitOut(t, filepath.Join(r.Operator, report), "remote", "remove", "origin")
	gitOut(t, filepath.Join(r.Operator, lib), "remote", "remove", "origin")
	lines("no remote", `"repos/lib": merge the branch `+branch+` into "main" in `+folder(lib)+`. The go.mod of "tools/report" requires this module: after that merge, move the pin there, and merge that too. `+
		`"tools/report" gets these files from it: "go.mod". Then run: ygg run approve `+id+" part-done")

	repos, _, _ := entries(t, r)
	put := func(state, reason string) {
		t.Helper()
		e := repos[lib]
		e.State, e.Reason = state, reason
		raw, err := json.Marshal(schema.Delivery{Version: 1, Run: id, Repositories: []schema.DeliveredRepo{e}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(r.Dir, schema.DeliveryFile), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	put("pending", "the branch is at another commit.")
	lines("a delivery that failed", `"repos/lib": its work is not on the branch `+branch+` of your repository: "the branch is at another commit." Once that is put right, run: ygg run approve `+id+" part-done")
	put("kept", "it is not checked out in the project")
	lines("a repository that was not checked out", `"repos/lib": its work stays in the run's copy: "it is not checked out in the project". This run cannot go on with its next part: start a new run.`)

	rec := r.State.Leaves[lib]
	rec.Landed = rec.Base
	r.State.Leaves[lib] = rec
	lines("nothing changed in the other part")
	for j, f := range r.State.Features {
		if f.Layer == lib {
			r.State.Features[j].Status = schema.TaskBlocked
			more := f
			more.ID, more.Status = "p-T009", schema.TaskBlocked
			r.State.Features = append(r.State.Features, more)
			break
		}
	}
	lines("two tasks that were given up", `"repos/lib": the tasks p-T002, p-T009 were given up, and "tools/report" needs all of this part. Take them up one after the other. For the first, run: ygg run retry `+id+" p-T002")
}

// A repository that is not checked out has one line, also when two needs lead to it. The ledger does not say that a part waits for itself.
func TestOneLineForWhatTwoNeedsAskFor(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(lib), partOf(report, needs(api, "a.txt"), needs(lib, "b.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p), func(o *realmsSetup) {
		o.leafFiles = map[string]map[string]string{api: {"go.mod": "module example.com/api\n"}, lib: {"go.mod": "module example.com/lib\n"},
			report: {"go.mod": "module example.com/report\n\nrequire example.com/api v1.0.0\nrequire example.com/lib v1.0.0\n"}}
	})
	gitOut(t, r.Operator, "submodule", "deinit", "-f", "--", report)
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusStopped {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if lines := linesAt(t, r); strings.Count(lines, `"tools/report": it is not checked out`) != 1 {
		t.Errorf("the lines are\n%s", lines)
	}
	e := eventsNamed(t, r, gungnir.EventGatePending)
	if last := e[len(e)-1]; !strings.HasSuffix(last.Note, `the part "tools/report" waits for "repos/api", "repos/lib"`) {
		t.Errorf("the ledger says %q", last.Note)
	}
}

// What the next part waits for is read again before it starts. What cannot be read fails the run, which then starts no part.
func TestWhatCannotBeReadStartsNoPart(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "a.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	leavePart(r.State)
	gitDir := strings.TrimSpace(gitOut(t, filepath.Join(r.Operator, api), "rev-parse", "--absolute-git-dir"))
	if err := os.WriteFile(filepath.Join(gitDir, "config"), []byte("[broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := r.State.Position
	out, err := Advance(bg, r)
	if err == nil && out.Status != run.StatusFailed || r.State.Position != before || r.State.Features[1].Status != schema.TaskTodo {
		t.Fatalf("Advance() = %+v, %v at %d", out, err, r.State.Position)
	}
	if text := ledgerText(t, r); !strings.Contains(text, "what the next part waits for: ") {
		t.Errorf("Advance() = %+v, %v, and the ledger does not say what failed:\n%s", out, err, text)
	}
}

// The exit code of a child that ended at a step, as a kill does.
const killedChild = 86

// TestWalkInAChild is no test: it is the ygg that TestAKillBetweenParts ends at the first step that is not in the file of steps.
// serial: it ends the process, and it runs alone in a child.
func TestWalkInAChild(t *testing.T) {
	project, file := os.Getenv("WALK_TEST_PROJECT"), os.Getenv("WALK_TEST_STEPS")
	if project == "" {
		t.Skip("only the test of a kill starts it")
	}
	r, err := run.Open(bg, project, os.Getenv("WALK_TEST_RUN"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Operator = os.Getenv("WALK_TEST_OPERATOR")
	revert, only := os.Getenv("WALK_TEST_REVERT"), os.Getenv("WALK_TEST_ONLY")
	Stepped = func(step string) {
		if revert != "" { // no kill: the merge there is gone once the branch of the part has moved
			if step == "start: the branch moved" {
				gitOut(t, filepath.Join(r.Operator, revert), "update-ref", "refs/remotes/origin/main", "refs/remotes/origin/main~1")
			}
			return
		}
		if !strings.HasPrefix(step, only) {
			return
		}
		step += "@" + strconv.Itoa(r.State.Position) + "\n"
		done, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains("\n"+string(done), "\n"+step) {
			if err := os.WriteFile(file, append(done, step...), 0o600); err != nil {
				t.Fatal(err)
			}
			os.Exit(killedChild)
		}
	}
	defer func() { Stepped = nil }()
	if out, err := Advance(bg, r); err != nil || out.Err != nil {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
}

// A kill after each node and after each write between two parts, one after the other in the same run: no task is built twice, and none
// is skipped.
func TestAKillBetweenParts(t *testing.T) {
	t.Parallel()
	five := fourInOrder()
	five.Tasks = append(five.Tasks, taskOf("p-T005", api, "S", "p-T002"))
	for name, c := range map[string]struct {
		plan  schema.Plan
		waits []string // the parts before which the run stops
	}{
		"two parts, and no wait":         {planInParts(partOf(api), partOf(web, needs(api))), nil},
		"two parts, and a wait":          {planInParts(partOf(api), partOf(report, needs(api, "a.txt"))), []string{report}},
		"three parts, each waits":        {planInParts(partOf(api), partOf(lib, needsLive(api)), partOf(report, needs(lib, "a.txt"))), []string{lib, report}},
		"four parts, and the last waits": {five, []string{report}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := runInParts(t, "unattended", c.plan, buildSteps(c.plan))
			if err := r.Save(); err != nil {
				t.Fatal(err)
			}
			project, operator, id := r.Project, r.Operator, r.State.ID
			var order []string
			for _, f := range r.State.Features {
				order = append(order, f.Slug())
			}
			steps := filepath.Join(t.TempDir(), "steps")
			if err := os.WriteFile(steps, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			open := func() {
				t.Helper()
				var err error
				if r, err = run.Open(bg, project, id, ""); err != nil {
					t.Fatal(err)
				}
				r.Operator = operator
			}
			r.Close()
			kills, stops := 0, []string(nil)
			for {
				if kills > 100 {
					t.Fatalf("the run does not end")
				}
				child := exec.Command(os.Args[0], "-test.run=^TestWalkInAChild$")
				child.Env = append(os.Environ(), "WALK_TEST_PROJECT="+project, "WALK_TEST_OPERATOR="+operator, "WALK_TEST_RUN="+id, "WALK_TEST_STEPS="+steps)
				said, err := child.CombinedOutput()
				var exit *exec.ExitError
				if errors.As(err, &exit) && exit.ExitCode() == killedChild {
					kills++
					continue
				}
				if err != nil {
					t.Fatalf("the child: %v\n%s", err, said)
				}
				open()
				if r.State.Status == run.StatusDone {
					break
				}
				out := waitingAt(t, r)
				stops = append(stops, out.Part)
				for _, w := range out.Waits {
					isMerged(t, r, w.Repository)
				}
				leavePart(r.State)
				if err := r.Save(); err != nil {
					t.Fatal(err)
				}
				r.Close()
			}
			t.Cleanup(func() { r.Close() })
			if !slices.Equal(stops, c.waits) {
				t.Errorf("the run stopped before %q, want %q", stops, c.waits)
			}
			var built []string
			for _, e := range eventsNamed(t, r, gungnir.EventTaskDone) {
				built = append(built, e.Task)
			}
			if !slices.Equal(built, order) {
				t.Errorf("the tasks were done in the order %q, want %q", built, order)
			}
			for _, f := range r.State.Features {
				if n, l := r.State.Attempts[f.Slug()+"-implement"], r.State.Attempts[f.Slug()+"-land"]; f.Status != schema.TaskDone || n != 1 || l != 1 {
					t.Errorf("%s is %s after %d sessions and %d landings", f.ID, f.Status, n, l)
				}
			}
			for _, part := range r.State.Parts[:len(r.State.Parts)-1] {
				if at := branchIn(t, r, part.Repository); at != r.State.Leaves[part.Repository].Landed || !strings.Contains(partsDelivered(t, r), part.Repository) {
					t.Errorf("%s is delivered at %q, and %q landed", part.Repository, at, r.State.Leaves[part.Repository].Landed)
				}
			}
			killed, err := os.ReadFile(steps)
			if err != nil {
				t.Fatal(err)
			}
			for _, step := range []string{"the gate file@", "gate_pending@", "the stop@"} {
				if n := bytes.Count(killed, []byte(step)); n != len(c.waits) {
					t.Errorf("%d kills after %q, want %d:\n%s", n, step, len(c.waits), killed)
				}
			}
			if n := bytes.Count(killed, []byte("-move@")); n != len(order) {
				t.Errorf("%d kills after the last node of a task, want %d:\n%s", n, len(order), killed)
			}
		})
	}
}

// waitingAt is where a run that was opened again stands.
func waitingAt(t *testing.T, r *run.Run) Outcome {
	t.Helper()
	out, err := waiting(bg, r)
	if err != nil || out.Gate != "part-done" || len(out.Waits) == 0 {
		t.Fatalf("the run stands at %+v, %v (%s)", out, err, r.State.Error)
	}
	return out
}
