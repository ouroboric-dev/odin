package engine

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// pushed is a commit of somebody else on the default branch of repository, as last fetched, that writes the file name.
func pushed(t *testing.T, r *run.Run, repository, name, body string) string {
	t.Helper()
	return fetched(t, r, repository, func(in func(...string) string, put func(string, string)) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(in("rev-parse", "--show-toplevel"), name)), 0o755); err != nil {
			t.Fatal(err)
		}
		put(name, body)
		in("commit", "-q", "-m", "more of "+name)
	})
}

// startsAt wants the part of repository to have started from commit, with its work on top of that alone.
func startsAt(t *testing.T, r *run.Run, repository, commit string) {
	t.Helper()
	leaf := r.State.Leaves[repository]
	if got := partRecord(r, repository).Start; got != commit || leaf.Base != commit {
		t.Errorf("%s started from %q, with the base %q; want %q", repository, got, leaf.Base, commit)
	}
	if got := gitOut(t, filepath.Join(r.Project, repository), "rev-list", "--ancestry-path", "--reverse", commit+".."+leaf.Landed); got == "" ||
		gitOut(t, filepath.Join(r.Project, repository), "rev-parse", strings.Fields(got)[0]+"^") != commit {
		t.Errorf("what landed in %s, %q, is not on top of %s", repository, leaf.Landed, commit)
	}
}

// Each part of a run of several starts from the default branch of its repository as last fetched, the first one too.
func TestAPartStartsFromTheDefaultBranch(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(web, needs(api)), partOf(report, needs(api, "built.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	pin := r.State.Leaves[api].Base
	first := pushed(t, r, api, "theirs.txt", "a colleague's")
	out := standsAt(t, r, report, api)
	startsAt(t, r, api, first)
	if first == pin || gitOut(t, filepath.Join(r.Project, api), "show", r.State.Leaves[api].Landed+":theirs.txt") != "a colleague's" {
		t.Errorf("api was built with no file of the colleague, at %s", r.State.Leaves[api].Landed)
	}
	startsAt(t, r, web, gitOut(t, filepath.Join(r.Operator, web), "rev-parse", "refs/remotes/origin/main"))
	if e, _, _ := entries(t, r); e[api].Base != first || e[api].Landed != r.State.Leaves[api].Landed || branchIn(t, r, api) != e[api].Landed {
		t.Errorf("api was delivered as %+v, want it on top of %s", e[api], first)
	}
	if on := partRecord(r, web).On; !slices.Equal(on, []string{api}) || partRecord(r, api).On != nil {
		t.Errorf("run.json says that web was built on %q", on)
	}
	// It is said, with the word that nothing was fetched for it.
	said := strings.Join(out.Starts, "\n")
	for _, want := range []string{`the part "repos/api" started from ` + first[:12], `the part "repos/web" started from `, `, the head of "origin/main" as last fetched`} {
		if !strings.Contains(said, want) {
			t.Errorf("the start does not say %q:\n%s", want, said)
		}
	}
	started := eventsNamed(t, r, gungnir.EventTaskStarted)
	if len(started) != 2 || started[0].Repository != api || started[0].Commit != first || !strings.Contains(started[0].Result, `the head of "origin/main" as last fetched`) {
		t.Errorf("the ledger has the starts %+v", started)
	}

	// The part that waited takes along what came to its own repository meanwhile.
	squashed(t, r, api)
	later := pushed(t, r, report, "meanwhile.txt", "x")
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	ends(t, r)
	startsAt(t, r, report, later)
	if head := gitOut(t, r.Project, "rev-parse", "HEAD:"+api); head != r.State.Leaves[api].Landed {
		t.Errorf("the project's copy has %s of api, want what landed, %s", head, r.State.Leaves[api].Landed)
	}
}

// A repository with a part of its history, as a fetch with a depth leaves it, gives the copy one that git can read.
func TestAPartStartsFromAShallowRepository(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(lib))
	r := runInParts(t, "unattended", p, buildSteps(p))
	var cut string
	first := fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
		in("checkout", "-q", "-b", "side")
		for _, body := range []string{"one\n", "two\n", "three\n"} {
			put("side.txt", body)
			in("commit", "-q", "-m", body)
		}
		cut = in("rev-parse", "HEAD~")
		in("checkout", "-q", "work")
		in("merge", "-q", "--no-ff", "-m", "the side", "side")
	})
	if err := os.WriteFile(filepath.Join(gitOut(t, filepath.Join(r.Operator, api), "rev-parse", "--absolute-git-dir"), "shallow"), []byte(cut+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ends(t, r)
	startsAt(t, r, api, first)
	gitOut(t, filepath.Join(r.Project, api), "rev-list", "HEAD")
}

// When the default branch was renamed at origin and the old one pruned, git still takes the old name for the default one. The line has
// the command that asks origin.
func TestAStartWhoseDefaultBranchIsGone(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "built.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	squashed(t, r, api)
	dir := filepath.Join(r.Operator, report)
	head := gitOut(t, dir, "rev-parse", "refs/remotes/origin/main")
	gitOut(t, dir, "update-ref", "refs/remotes/origin/trunk", head)
	gitOut(t, dir, "update-ref", "-d", "refs/remotes/origin/main")
	pin, err := operatorsPin(bg, r, report)
	if err != nil {
		t.Fatal(err)
	}
	command := shell.Line("git", "-C", dir, "remote", "set-head", "origin", "--auto")
	if waits := cannotStart(r, report, pin); len(waits) != 1 || !strings.Contains(waits[0].Do, "Then run: "+command+" && ygg run approve") {
		t.Errorf("cannotStart() = %+v, want the command %s", waits, command)
	}
	if _, err := pinOfPart(bg, r, report); err == nil || !strings.HasSuffix(err.Error(), "Run: "+command) {
		t.Errorf("pinOfPart() = %v, want the command %s", err, command)
	}
	gitOut(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/trunk") // what the command does
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusDone || !strings.Contains(strings.Join(out.Starts, "\n"), `the head of "origin/trunk" as last fetched`) {
		t.Errorf("Advance() = %+v, %v", out, err)
	}
}

// The name of a branch can hold a quote mark. It is quoted as the other names of the line are, so where it ends can be told.
func TestALineOfAPartThatCannotStartQuotesTheBranch(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "built.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	dir := filepath.Join(r.Operator, report)
	pinned := func() string {
		t.Helper()
		pin, err := operatorsPin(bg, r, report)
		if err != nil {
			t.Fatal(err)
		}
		waits := cannotStart(r, report, pin)
		if len(waits) != 1 {
			t.Fatalf("cannotStart() = %+v", waits)
		}
		return waits[0].Do
	}
	gitOut(t, dir, "symbolic-ref", "refs/remotes/origin/HEAD", `refs/remotes/origin/ma"in`)
	const gone = `has no "remotes/origin/ma\"in"`
	if _, err := pinOfPart(bg, r, report); err == nil || !strings.Contains(err.Error(), gone+", so its part cannot start.") {
		t.Errorf("pinOfPart() = %v", err)
	}
	if pin, err := operatorsPin(bg, r, report); err != nil {
		t.Fatal(err)
	} else if _, err := hasWork(bg, pin, run.LeafRecord{}, "", pin.Head); err == nil || err.Error() != "the repository "+gone {
		t.Errorf("hasWork() = %v", err)
	}
	if do := pinned(); !strings.HasPrefix(do, `it has no "remotes/origin/ma\"in", so its part cannot start.`) {
		t.Errorf("the branch is gone: %s", do)
	}
	other := gitOut(t, dir, "commit-tree", "-m", "no parent", "HEAD^{tree}")
	gitOut(t, dir, "update-ref", `refs/remotes/origin/ma"in`, other)
	if do := pinned(); !strings.Contains(do, `, which the project pins, in "remotes/origin/ma\"in" as last fetched, so its part cannot start.`) {
		t.Errorf("the branch lacks the pin: %s", do)
	}
}

// A run of one part starts from the pin, as any other run.
func TestOnePartStartsFromThePin(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api))
	r := runInParts(t, "unattended", p, buildSteps(p))
	pin := gitOut(t, r.Project, "rev-parse", "HEAD:"+api)
	pushed(t, r, api, "theirs.txt", "a colleague's")
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone || len(out.Starts) != 0 {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	if got := r.State.Leaves[api].Base; got != pin {
		t.Errorf("the run started from %s, want the pin %s", got, pin)
	}
}

// Two runs work on the same repositories. Neither takes the merged work of the other for its own, and a part that starts after the
// merge of the other run takes that merge along.
func TestAPartStartsFromTheDefaultBranchWithTheWorkOfAnotherRun(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "built.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	// The other run changed a file of its own, and then the same file as this one.
	aside := pushed(t, r, api, "other.txt", "the other run's")
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	standsAt(t, r, report, api)
	refusedAt(t, r, PartAnswer{Merged: map[string]string{api: aside}}, `--merged is refused for "repos/api"`, "does not have the work of this part now")
	same := pushed(t, r, api, "built.txt", "the other run's\n")
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	standsAt(t, r, report, api)
	if lines := linesAt(t, r); partRecord(r, api).Merged != "" || !strings.Contains(lines, "These commits change its files: "+same[:12]) {
		t.Errorf("the merge is recorded as %q, and the lines are\n%s", partRecord(r, api).Merged, lines)
	}
	merged := fetched(t, r, api, func(in func(...string) string, _ func(string, string)) {
		in("merge", "-q", "--squash", "-X", "theirs", "part")
		in("commit", "-q", "-m", "the part")
	})
	others := pushed(t, r, report, "other.txt", "the other run's")
	answersPart(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: merged}})
	ends(t, r)
	startsAt(t, r, report, others)
}

const (
	mergedNodes = `  - id: tasks
    kind: foreach
    over: tasks
    nodes:
      - { id: implement, kind: loop, realm: leaf, role: implementer, input: [merged_files, rejection, refusal], output: ygg.implement/v1,
          reviewers: [ { id: spec, role: reviewer, prompt: p.md, input: [change, merged_files, rejection], output: ygg.review/v1 } ] }
      - { id: feature-gate, kind: gate, gate: feature }
      - { id: land, kind: merge, realm: leaf }
      - { id: move, kind: pointer, realm: leaf }
`
	mergedFolder = ".ygg-inputs/merged_files/repos/api/"
)

// inToySandbox gives a run a sandbox that runs the commands on this machine.
func inToySandbox(o *realmsSetup) {
	o.sandbox = &sandboxfake.Sandbox{}
	o.realms[0].pack += strings.TrimPrefix(sandboxLeaves[strings.Index(sandboxLeaves, "\nsandbox:"):], "\n")
}

// Each session of a part gets the files that the part needs, as they were merged, and they are in no commit.
func TestMergedFiles(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "built.txt", "docs/the api.md"), needs(api, "built.txt"), needsLive(api)))
	script := act("p-t001-implement", "echo first > built.txt && mkdir -p docs && echo paper > 'docs/the api.md'", implemented) + act("p-t001-implement-spec", "true", noFindings) +
		act("p-t002-implement", "cat "+mergedFolder+"built.txt '"+mergedFolder+"docs/the api.md' > seen.txt && find .ygg-inputs/merged_files -type f | wc -l >> seen.txt && echo x > built.txt", implemented) +
		act("p-t002-implement-spec", "grep -q first .ygg-inputs/spec/merged_files/repos/api/built.txt", noFindings)
	r := runInParts(t, "unattended", p, script, func(o *realmsSetup) {
		inToySandbox(o)
		o.nodes, o.leafFiles = strings.Replace(o.nodes, partNodes, mergedNodes, 1), nil
	})
	standsAt(t, r, report, api)
	if prompt := promptOf(t, r, "p-t001-implement-1"); !strings.Contains(prompt, "## Input: merged_files\n\nNone: ") {
		t.Errorf("the part that needs nothing is told of files:\n%s", prompt)
	}
	merged := squashed(t, r, api)
	pushed(t, r, api, "built.txt", "moved on\n")
	answersPart(t, r, schema.Decisions{}, PartAnswer{Live: []string{api}, Merged: map[string]string{api: merged}})
	ends(t, r)
	leaf := filepath.Join(r.Project, report)
	if got := gitOut(t, leaf, "show", "HEAD:seen.txt"); got != "first\npaper\n2" {
		t.Errorf("the session found %q, want the files as they were merged", got)
	}
	if files := gitOut(t, leaf, "log", "--name-only", "--format=", "HEAD"); strings.Contains(files, ".ygg-inputs") {
		t.Errorf("the input was committed:\n%s", files)
	}
	if _, err := os.Lstat(filepath.Join(leaf, ".ygg-inputs")); !os.IsNotExist(err) {
		t.Errorf("the input folder is still in the leaf: %v", err)
	}
	for _, session := range []string{"p-t002-implement-1", "p-t002-implement-spec-1"} {
		prompt := promptOf(t, r, session)
		for _, want := range []string{"## Input: merged_files", `"repos/api"`, merged[:12], "merged_files/repos/api/docs/the api.md", "removed after the session"} {
			if !strings.Contains(prompt, want) {
				t.Errorf("the prompt of %s lacks %q:\n%s", session, want, prompt)
			}
		}
	}
}

// A file that cannot be given stops the run at part-done, with its path and before any session. A later merge that has it goes on.
func TestAPartThatCannotStart(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		steps string // what api builds
		files []string
		want  string
	}{
		"a missing file": {"echo x > built.txt", []string{"built.txt", "none.txt"}, `"none.txt"`},
		"a link":         {"echo x > built.txt && ln -s built.txt link.txt", []string{"link.txt"}, `"link.txt"`},
		"a folder":       {"echo x > built.txt && mkdir docs && echo x > docs/a.md", []string{"docs"}, `"docs"`},
		"too much":       {"echo x > built.txt && yes 0123456789abcde | head -c 3145728 | tee one.txt > two.txt", []string{"built.txt", "one.txt", "two.txt"}, `"two.txt"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := planInParts(partOf(api), partOf(report, needs(api, c.files...)))
			r := runInParts(t, "unattended", p, act("p-t001-implement", c.steps, implemented)+writeStep("p-t002-implement", "built.txt"),
				inToySandbox, func(o *realmsSetup) { o.leafFiles = nil })
			standsAt(t, r, report, api)
			merged := squashed(t, r, api)
			answersPart(t, r, schema.Decisions{}, PartAnswer{})
			standsAt(t, r, report, api)
			lines := linesAt(t, r)
			if !strings.Contains(lines, c.want) || !strings.Contains(lines, merged[:12]) || strings.Count(lines, "\n") != 1 || r.State.Attempts["p-t002-implement"] != 0 {
				t.Errorf("after %d sessions the lines are\n%s", r.State.Attempts["p-t002-implement"], lines)
			}
			if c.want == `"two.txt"` && strings.Contains(lines, `"one.txt"`) {
				t.Errorf("the lines name a file that still fits:\n%s", lines)
			}
			if partRecord(r, api).Merged != merged || partRecord(r, report).Start != "" {
				t.Errorf("run.json has %s", partsOf(t, r))
			}
			mended := fetched(t, r, api, func(in func(...string) string, put func(string, string)) {
				for _, f := range c.files {
					if f != "built.txt" {
						in("rm", "-r", "-q", "--ignore-unmatch", "--", f)
						put(f, "small\n")
					}
				}
				in("commit", "-q", "-m", "mended")
			})
			answersPart(t, r, schema.Decisions{}, PartAnswer{Merged: map[string]string{api: mended}})
			if partRecord(r, api).Merged != mended {
				t.Errorf("run.json has %s", partsOf(t, r))
			}
			ends(t, r)
		})
	}
	t.Run("its own repository", func(t *testing.T) {
		t.Parallel()
		p := planInParts(partOf(api), partOf(lib))
		r := runInParts(t, "unattended", p, buildSteps(p))
		theirs := filepath.Join(r.Operator, api)
		was := gitOut(t, theirs, "rev-parse", "refs/remotes/origin/main")
		gitOut(t, theirs, "update-ref", "refs/remotes/origin/main", gitOut(t, theirs, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit-tree", "-m", "another start", "HEAD^{tree}"))
		standsAt(t, r, api, api)
		if lines, want := linesAt(t, r), "git -C "+shell.Line(theirs)+" fetch origin && "+r.State.Command("run approve", "part-done"); !strings.Contains(lines, was[:12]) || !strings.HasSuffix(lines, want+"\n") {
			t.Errorf("the lines are\n%s\nwant %s", lines, want)
		}
		if err := Reject(bg, r, "part-done", Reason("No.")); err == nil {
			t.Error("the rejection was taken")
		}
		gitOut(t, theirs, "update-ref", "refs/remotes/origin/main", was)
		answersPart(t, r, schema.Decisions{}, PartAnswer{})
		ends(t, r)
	})
}

// What was merged can change while a part starts. It is looked at again before the start is written.
func TestAPartThatCannotStartOnceItsNeedIsGone(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "built.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	standsAt(t, r, report, api)
	squashed(t, r, api)
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	r.Close()
	child := exec.Command(os.Args[0], "-test.run=^TestWalkInAChild$")
	child.Env = append(os.Environ(), "WALK_TEST_PROJECT="+r.Project, "WALK_TEST_OPERATOR="+r.Operator, "WALK_TEST_RUN="+r.State.ID, "WALK_TEST_REVERT="+api)
	if said, err := child.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, said)
	}
	again, err := run.Open(bg, r.Project, r.State.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { again.Close() })
	again.Operator = r.Operator
	if out := waitingAt(t, again); out.Part != report || partRecord(again, report).Start != "" || again.State.Attempts["p-t002-implement"] != 0 {
		t.Errorf("the run stands at %+v with %s", out, partsOf(t, again))
	}
}

// The go.mod that is checked and the commit that the part takes are of one look, also when somebody fetches in between.
func TestAPartStartsFromTheCommitWhosePinWasChecked(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(lib), partOf(report, needs(lib, "a.txt")))
	mod := func(commit string) string {
		return "module example.com/report\n\ngo 1.26\n\nrequire example.com/lib v0.0.0-20261226120000-" + commit[:12] + "\n"
	}
	r := runInParts(t, "unattended", p, buildSteps(p), func(o *realmsSetup) { o.leafFiles[lib]["go.mod"] = "module example.com/lib\n\ngo 1.26\n" })
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	standsAt(t, r, report, lib)
	pushed(t, r, report, "go.mod", mod(r.State.Leaves[lib].Base))
	checked := pushed(t, r, report, "go.mod", mod(squashed(t, r, lib)))
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	r.Close()
	child := exec.Command(os.Args[0], "-test.run=^TestWalkInAChild$")
	child.Env = append(os.Environ(), "WALK_TEST_PROJECT="+r.Project, "WALK_TEST_OPERATOR="+r.Operator, "WALK_TEST_RUN="+r.State.ID, "WALK_TEST_REVERT="+report)
	if said, err := child.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, said)
	}
	s, err := run.LoadState(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Parts[1].Start; got != checked || s.Status != run.StatusDone {
		t.Errorf("the run is %s, and the part started from %q; want %s", s.Status, got, checked)
	}
}

// A start never overwrites what the run has in the repository.
func TestAStartLosesNothing(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "built.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	standsAt(t, r, report, api)
	pushed(t, r, report, "theirs.txt", "x")
	dir := filepath.Join(r.Project, report)
	refused := func(want string) {
		t.Helper()
		if _, err := startPart(bg, r, 1); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), strconv.Quote(dir)) {
			t.Errorf("startPart() = %v, want %q and the folder %q", err, want, dir)
		}
		if raw, err := os.ReadFile(filepath.Join(dir, "work.txt")); err != nil || string(raw) != "work" || partRecord(r, report).Start != "" {
			t.Errorf("the work is %q, %v, and the start %q", raw, err, partRecord(r, report).Start)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "work.txt"), []byte("work"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("changes that are not committed")
	gitOut(t, dir, "add", "work.txt")
	gitOut(t, dir, "-c", "user.name=a", "-c", "user.email=a@example.com", "commit", "-q", "-m", "work")
	refused("which its default branch does not have")
}

// A kill at each step of a start ends in the same start, and loses no work.
func TestAKillWhileAPartStarts(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "built.txt")))
	r := runInParts(t, "unattended", p, buildSteps(p))
	starts := map[string]string{api: pushed(t, r, api, "theirs.txt", "x"), report: pushed(t, r, report, "theirs.txt", "x")}
	if err := r.Save(); err != nil {
		t.Fatal(err)
	}
	r.Close()
	project, operator, id := r.Project, r.Operator, r.State.ID
	steps := filepath.Join(t.TempDir(), "steps")
	if err := os.WriteFile(steps, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for kills := 0; ; {
		child := exec.Command(os.Args[0], "-test.run=^TestWalkInAChild$")
		child.Env = append(os.Environ(), "WALK_TEST_PROJECT="+project, "WALK_TEST_OPERATOR="+operator, "WALK_TEST_RUN="+id, "WALK_TEST_STEPS="+steps, "WALK_TEST_ONLY=start: ")
		said, err := child.CombinedOutput()
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == killedChild && kills < 20 {
			kills++
			continue
		}
		if err != nil {
			t.Fatalf("the child: %v\n%s", err, said)
		}
		if r, err = run.Open(bg, project, id, ""); err != nil {
			t.Fatal(err)
		}
		r.Operator = operator
		if len(r.Saved) != 0 {
			t.Errorf("a resume put work aside: %q", r.Saved)
		}
		if r.State.Status == run.StatusDone {
			break
		}
		waitingAt(t, r)
		isMerged(t, r, api)
		leavePart(r.State)
		if err := r.Save(); err != nil {
			t.Fatal(err)
		}
		r.Close()
	}
	t.Cleanup(func() { r.Close() })
	for repository, commit := range starts {
		startsAt(t, r, repository, commit)
		if refs := gitOut(t, filepath.Join(project, repository), "for-each-ref", "refs/ygg/"); strings.Contains(refs, "discarded") {
			t.Errorf("a resume put commits of %s aside:\n%s", repository, refs)
		}
	}
	for _, f := range r.State.Features {
		if n := r.State.Attempts[f.Slug()+"-implement"]; f.Status != schema.TaskDone || n != 1 {
			t.Errorf("%s is %s after %d sessions", f.ID, f.Status, n)
		}
	}
	killed, err := os.ReadFile(steps)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{"the commit is there", "the leaf is recorded", "main moved", "the branch moved", "the state is written"} {
		if n := bytes.Count(killed, []byte("start: "+step+"@")); n != 2 {
			t.Errorf("%d kills after %q, want 2:\n%s", n, step, killed)
		}
	}
}

// The design of a website is the one of the commit that its part starts from.
func TestAPartStartsFromTheDefaultBranchWithItsDesign(t *testing.T) {
	t.Parallel()
	old, oldHash := ownDesign(t, "")
	changed, newHash := ownDesign(t, "/* a newer one */\n")
	p := planInParts(partOf(web), partOf(lib))
	r := runInParts(t, "unattended", p, buildSteps(p), func(o *realmsSetup) {
		site := recipeRealm("site", "0.1.0", "built.txt", "Build it.")
		site.pack = strings.Replace(site.pack, "leaf:\n", "leaf:\n  ui: true\n", 1)
		o.realms = append(o.realms, site)
		o.leaves[web] = "site"
		o.leafFiles = map[string]map[string]string{web: old}
		o.consumes = nil
	})
	if got := r.State.Leaves[web].DesignSHA256; got != "" && got != oldHash {
		t.Fatalf("the run joined the website with the design %s", got)
	}
	start := fetched(t, r, web, func(in func(...string) string, put func(string, string)) {
		for name, body := range changed {
			if old[name] != body {
				put(name, body)
			}
		}
		in("commit", "-q", "-m", "a newer design")
	})
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	startsAt(t, r, web, start)
	if got := r.State.Leaves[web].DesignSHA256; got != newHash || newHash == oldHash {
		t.Errorf("the design of the website is %s, want %s", got, newHash)
	}
}

// A real run of a graph that asks for parts goes from the plan over the plan gate into the first part, in a copy with a sandbox. A run
// that works in the project itself delivers nothing, so no part of it could be merged: it stops at the plan.
func TestTheFirstPartOfARealRunStarts(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(report, needs(api, "built.txt")))
	o := partsSetup(t, "unattended", p, buildSteps(p), inToySandbox)
	r := startRealms(t, o)
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != "plan-gate" {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	if err := Approve(bg, r, "plan-gate", schema.Decisions{}); err != nil {
		t.Fatal(err)
	}
	standsAt(t, r, report, api)
	squashed(t, r, api)
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	ends(t, r)

	in := partsSetup(t, "unattended", p, buildSteps(p), inToySandbox)
	in.work = ""
	r = startRealms(t, in)
	out, err = Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(fmt.Sprint(out.Err), "--disposable-clone") || !NoResumeHint(out.Err) || r.State.Attempts["plan"] != 1 {
		t.Errorf("Advance() = %+v, %v", out, err)
	}
}

// What a run of parts lands is merged while it goes on: the copy has it, copy.json still names the first commit, and the operator's project
// has moved on. None of that stops the run or is worth a line, at whichever part. A pin that a person moved meanwhile does stop it.
func TestARunGoesOnAfterItsOwnMerges(t *testing.T) {
	t.Parallel()
	p := planInParts(partOf(api), partOf(web, needs(api)), partOf(report, needs(api, "built.txt")), partOf(lib, needs(report, "built.txt")))
	var o realmsSetup
	r := runInParts(t, "unattended", p, buildSteps(p), func(s *realmsSetup) { o = *s })
	operator, project, id := r.Operator, r.Project, r.State.ID
	copied, found, err := runcopy.CopyOf(o.work, id)
	if err != nil || !found {
		t.Fatalf("the copy: %v, %v", found, err)
	}
	from := run.Operator{Project: operator, Start: copied.Copy.Start, Branch: copied.Copy.Branch}
	if from.Branch == "" || from.Start != gitOut(t, operator, "rev-parse", "HEAD") {
		t.Fatalf("the copy was made from %+v", from)
	}
	opened := func(refusal string) {
		t.Helper()
		if err := r.Save(); err != nil {
			t.Fatal(err)
		}
		r.Close()
		s, err := run.LoadStateToRead(r.Dir)
		if err != nil {
			t.Fatal(err)
		}
		lines, moved := run.MovedToRead(bg, r.Dir, from, s)
		again, err := run.Open(bg, project, id, "", run.WithOperator(from))
		if refusal != "" {
			if err == nil {
				again.Close()
			}
			for _, err := range []error{moved, err} {
				if err == nil || !strings.Contains(err.Error(), refusal) {
					t.Errorf("%v, want %q", err, refusal)
				}
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { again.Close() })
		if moved != nil || len(lines) != 0 || len(again.Moved) != 0 {
			t.Errorf("the status says %q, %v, and the run %q", lines, moved, again.Moved)
		}
		r = again
	}
	// merged is the part in the operator's project, as a person has it after the merge: the pointer moves, and so does umbrella.yaml.
	merged := func(repository string) {
		t.Helper()
		commit := squashed(t, r, repository)
		gitOut(t, filepath.Join(operator, repository), "checkout", "-q", "--detach", commit)
		file := filepath.Join(operator, schema.UmbrellaFile)
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, append(raw, "# "+repository+" is merged\n"...), 0o600); err != nil {
			t.Fatal(err)
		}
		gitOut(t, operator, "add", "--", schema.UmbrellaFile, repository)
		gitOut(t, operator, "commit", "-q", "-m", "the part of "+repository)
	}
	opened("")
	standsAt(t, r, report, api)
	opened("")
	merged(api)
	opened("")
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	opened("")
	standsAt(t, r, lib, report)
	merged(report)
	opened("")
	if head := gitOut(t, project, "rev-parse", "HEAD:"+api); head != r.State.Leaves[api].Landed || head == gitOut(t, operator, "rev-parse", from.Start+":"+api) {
		t.Fatalf("the copy has api at %s, and no merged work", head)
	}

	file := filepath.Join(operator, schema.UmbrellaFile)
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, bytes.Replace(raw, []byte("visibility: private"), []byte("visibility: public"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	gitOut(t, operator, "commit", "-q", "-am", "a person's own")
	opened("what the project pins changed since the run started, in what guards: ")
	gitOut(t, operator, "revert", "--no-edit", "HEAD")
	opened("")
	answersPart(t, r, schema.Decisions{}, PartAnswer{})
	ends(t, r)
	opened("")
}
