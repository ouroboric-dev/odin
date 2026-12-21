package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

// The change checks-run-once (CO-T01): Odin keeps a record of each check of a loop's ladder that passed, in the
// leaf's run record, with what the check read. Nothing reads the records yet.

// checkedNames is the names of the checks the leaf repo has records of on its commit now, in the order they were
// written. A full record of an earlier commit stays and is not counted.
func checkedNames(r *run.Run, repo string) []string {
	var names []string
	head := ""
	if l, err := r.Leaf(repo); err == nil {
		head, _ = l.Head(context.Background())
	}
	for _, c := range r.State.Leaves[repo].Checked {
		if c.Commit != head {
			continue
		}
		names = append(names, c.Check)
	}
	return names
}

// wantRecords checks that each record of leaf repo is of the loop's attempt, on its commit, with the leaf's main, the
// realm's hash and the run's design hash as they are now, the contract given, and an end between began and now.
func wantRecords(t *testing.T, r *run.Run, repo, loop string, attempt int, contract string, began time.Time) {
	t.Helper()
	ctx := context.Background()
	l, err := r.Leaf(repo)
	if err != nil {
		t.Fatal(err)
	}
	head, err := l.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	main, err := l.Rev(ctx, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	rl, err := r.Setup.NodeRealm(schema.Node{ID: loop, Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	if c := r.State.Loops[loop].Commits[attempt]; c != head {
		t.Fatalf("the leaf is at %.12s, and attempt %d committed %.12s", head, attempt, c)
	}
	for _, c := range r.State.Leaves[repo].Checked {
		if c.Commit != head {
			continue // a full record of an earlier commit stays with its commit
		}
		if c.Main != main || c.RealmSHA256 != rl.Hash || rl.Hash == "" || c.DesignSHA256 != r.State.DesignSHA256 ||
			c.Contract != contract || c.Loop != loop || c.Attempt != attempt || c.Ended.Before(began) || c.Ended.After(time.Now()) {
			t.Errorf("record %+v; want commit %.12s, main %.12s, realm %.12s, design %q, contract %q, loop %s, attempt %d, ended since %s",
				c, head, main, rl.Hash, r.State.DesignSHA256, contract, loop, attempt, began)
		}
	}
	saved, err := run.LoadState(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := saved.Leaves[repo].Checked, r.State.Leaves[repo].Checked; len(got) != len(want) || !slices.EqualFunc(got, want, func(a, b run.CheckRecord) bool {
		return a.Check == b.Check && a.Commit == b.Commit && a.Ended.Equal(b.Ended)
	}) {
		t.Errorf("run.json holds the records %+v; want %+v", got, want)
	}
}

// After a loop passes, each check of its last attempt has a record on that attempt's commit. lint passed in the first
// attempt too, on another commit: that full record stays with its commit and is not counted here.
func TestAfterALoopPassesEachCheckOfItsLastAttemptHasARecordOnItsCommit(t *testing.T) {
	t.Parallel()
	script := "steps:\n  build:\n" +
		"    - actions: [ " + write("build.txt", "tidy todo") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
		"    - actions: [ " + write("build.txt", "tidy done") + " ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n" +
		"  build-spec:\n    - result: { status: ok, report: [] }\n  build-quality:\n    - result: { status: ok, report: [] }\n"
	r := startWith(t, setup{mode: "key-points", pack: lintAndUnit, nodes: twoChecksTwoReviewers, script: script})
	began := time.Now()
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone || r.State.Loops["build"].State.Attempt != 2 {
		t.Fatalf("Advance() = %+v, %v; want a pass in attempt 2", out, err)
	}
	if got := checkedNames(r, "repos/app"); !slices.Equal(got, []string{"lint", "unit"}) {
		t.Fatalf("the leaf has records of %q; want lint and unit", got)
	}
	wantRecords(t, r, "repos/app", "build", 2, "", began)
}

// A check that failed has no record: the loop gave up with unit failing in every attempt, and only lint passed in the
// last one.
func TestACheckThatFailedHasNoRecord(t *testing.T) {
	t.Parallel()
	began := time.Now()
	r, _ := gaveUp(t, [3]string{"tidy todo one", "tidy todo two", "tidy todo three"})
	if got := checkedNames(r, "repos/app"); !slices.Equal(got, []string{"lint"}) {
		t.Fatalf("the leaf has records of %q; want lint alone", got)
	}
	wantRecords(t, r, "repos/app", "build", 3, "", began)
}

// modeCheck is the typed realm check unit that passes, fails or finds its service down, as the file mode (outside the
// leaf) says: pass, fail or service.
func modeCheck(t *testing.T) (line, mode string) {
	t.Helper()
	doc := func(r schema.CheckResult) string {
		b, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	pass := doc(schema.CheckResult{Check: "unit", Passed: true, DurationMS: 1, PassedTests: []string{"TestBuild"}})
	fail := doc(schema.CheckResult{Check: "unit", ExitCode: 1, DurationMS: 1, Failures: []schema.CheckFailure{{Kind: "test", Test: "TestBuild", Message: "the work is not done"}}})
	down := doc(schema.CheckResult{Check: "unit", ExitCode: 1, DurationMS: 1, Failures: []schema.CheckFailure{{Kind: schema.FailureService, Message: serviceDown}}})
	mode = filepath.Join(t.TempDir(), "mode")
	setMode(t, mode, "pass")
	script := `case "$(cat ` + mode + `)" in pass) printf '%s' '` + pass + `' > "$YGG_CHECK_RESULT";; ` +
		`service) printf '%s' '` + down + `' > "$YGG_CHECK_RESULT"; exit 1;; ` +
		`*) printf '%s' '` + fail + `' > "$YGG_CHECK_RESULT"; exit 1;; esac`
	return "  unit: [sh, -c, '" + strings.ReplaceAll(script, "'", "''") + "']\n", mode
}

func setMode(t *testing.T, file, mode string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(mode), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A check run again on the same commit keeps only its last result: a pass replaces the record, and a failure, or a
// service that did not answer, drops it.
func TestACheckRunAgainInTheSameAttemptKeepsOnlyItsLastResult(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	check, mode := modeCheck(t)
	r, _ := startTyped(t, check, reviewLoop, builtOnce)
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if got := checkedNames(r, "repos/app"); !slices.Equal(got, []string{"unit"}) {
		t.Fatalf("the leaf has records of %q; want unit", got)
	}
	first := r.State.Leaves["repos/app"].Checked[0]
	steps := &loopSteps{r: r, n: schema.Node{ID: "build", Kind: schema.KindLoop, Repo: "repos/app", Checks: []string{"unit"}}, rec: r.State.Loops["build"]}

	setMode(t, mode, "fail")
	if out, err := steps.Check(ctx, 1, "unit"); err != nil || out.Passed {
		t.Fatalf("Check() = %+v, %v; want a failure", out, err)
	}
	if got := r.State.Leaves["repos/app"].Checked; len(got) != 0 {
		t.Errorf("after unit failed on the same commit, the leaf has the records %+v; want none", got)
	}

	setMode(t, mode, "pass")
	began := time.Now()
	if out, err := steps.Check(ctx, 1, "unit"); err != nil || !out.Passed {
		t.Fatalf("Check() = %+v, %v; want a pass", out, err)
	}
	got := r.State.Leaves["repos/app"].Checked
	if len(got) != 1 || got[0].Commit != first.Commit || got[0].Ended.Before(began) {
		t.Errorf("after unit passed again, the leaf has the records %+v; want one, on %.12s, ended since %s", got, first.Commit, began)
	}

	setMode(t, mode, "service")
	if out, err := steps.Check(ctx, 1, "unit"); err != nil || out.Unavailable == "" {
		t.Fatalf("Check() = %+v, %v; want its service unavailable", out, err)
	}
	if got := r.State.Leaves["repos/app"].Checked; len(got) != 0 {
		t.Errorf("after unit's service did not answer, the leaf has the records %+v; want none", got)
	}
}

// A record names the commit the project records for the consumed API leaf, whose contract the web leaf's contract
// check compares with; a leaf that consumes no contract has none.
func TestARecordNamesTheConsumedContractsCommit(t *testing.T) {
	t.Parallel()
	web := "test -f .ygg-inputs/api_contract/openapi.yaml && echo ok > web.txt"
	script := "steps:\n" + act("api", "echo ok > api.txt", implemented) + act("web", web, implemented) + act("web-spec", "true", noFindings)
	r := startRealms(t, realmsSetup{nodes: apiContractNodes, realms: contractRealms("test -f .ygg-inputs/api_contract/openapi.yaml"), script: script, sandbox: &sandboxfake.Sandbox{},
		leaves:    map[string]string{"repos/web": "midgard-react", "repos/api": "helheim-go"},
		consumes:  map[string][]string{"repos/web": {"repos/api"}},
		leafFiles: map[string]map[string]string{"repos/api": {"openapi.yaml": recordedContract}}})
	began := time.Now()
	ctx := context.Background()
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	recorded, err := git.Run(ctx, r.Project, "rev-parse", "HEAD:repos/api")
	if err != nil {
		t.Fatal(err)
	}
	if got := checkedNames(r, "repos/web"); !slices.Equal(got, []string{"contract"}) {
		t.Fatalf("the web leaf has records of %q; want contract", got)
	}
	wantRecords(t, r, "repos/web", "web", 1, recorded, began)
	if got := checkedNames(r, "repos/api"); !slices.Equal(got, []string{"unit"}) {
		t.Fatalf("the API leaf has records of %q; want unit", got)
	}
	wantRecords(t, r, "repos/api", "api", 1, "", began)
}

// A record holds the run's design hash, which every check in a leaf's sandbox is given.
func TestARecordHoldsTheRunsDesignHash(t *testing.T) {
	t.Parallel()
	dir, in := designFixture(t)
	r, _ := designChecked(t, dir)
	got := r.State.Leaves["repos/web"].Checked
	if len(got) != 1 || got[0].Check != "unit" || got[0].DesignSHA256 != in.SHA256 {
		t.Errorf("the leaf has the records %+v; want unit's, with the design hash %s", got, in.SHA256)
	}
}

// A full record of an earlier commit stays when the next commit is checked: the records of commit A and commit B
// are both held, and each is full. A check that then fails on B drops B's record and keeps A's.
func TestCheckedFullRecordHeldAfterNextCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	check, mode := modeCheck(t)
	r, _ := startTyped(t, check, reviewLoop, builtOnce)
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	const repo = "repos/app"
	lf, err := r.Leaf(repo)
	if err != nil {
		t.Fatal(err)
	}
	a, err := lf.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	steps := &loopSteps{r: r, n: schema.Node{ID: "build", Kind: schema.KindLoop, Repo: repo, Checks: []string{"unit"}}, rec: r.State.Loops["build"]}

	if err := os.WriteFile(filepath.Join(lf.Dir(), "next.txt"), []byte("the next commit"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := lf.Git(ctx, "add", "next.txt"); err != nil {
		t.Fatal(err)
	}
	if _, err := lf.Git(ctx, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-m", "next"); err != nil {
		t.Fatal(err)
	}
	b, err := lf.Head(ctx)
	if err != nil || a == b {
		t.Fatalf("head after the commit = %q, %v; want a commit other than %q", b, err, a)
	}
	if out, err := steps.Check(ctx, 1, "unit"); err != nil || !out.Passed {
		t.Fatalf("Check() = %+v, %v; want a pass", out, err)
	}
	commits := func() []string {
		var got []string
		for _, c := range r.State.Leaves[repo].Checked {
			if !c.Full() || c.Form != run.FormFull {
				t.Errorf("record %+v; want Form full", c)
			}
			got = append(got, c.Commit)
		}
		return got
	}
	if got := commits(); !slices.Equal(got, []string{a, b}) {
		t.Fatalf("the records are of %q; want %q", got, []string{a, b})
	}

	setMode(t, mode, "fail")
	if out, err := steps.Check(ctx, 1, "unit"); err != nil || out.Passed {
		t.Fatalf("Check() = %+v, %v; want a failure", out, err)
	}
	if got := commits(); !slices.Equal(got, []string{a}) {
		t.Errorf("after a failure on the next commit the records are of %q; want %q", got, []string{a})
	}
	setMode(t, mode, "pass")
	if out, err := steps.Check(ctx, 1, "unit"); err != nil || !out.Passed {
		t.Fatalf("Check() = %+v, %v; want a pass", out, err)
	}
	setMode(t, mode, "service")
	if out, err := steps.Check(ctx, 1, "unit"); err != nil || out.Unavailable == "" {
		t.Fatalf("Check() = %+v, %v; want its service unavailable", out, err)
	}
	if got := commits(); !slices.Equal(got, []string{a}) {
		t.Errorf("after an unanswered service the records are of %q; want %q", got, []string{a})
	}
}

// The check_result event of a check ends its note with the form, joined to any other note with "; ".
func TestCheckResultNoteNamesTheForm(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	check, mode := modeCheck(t)
	r, _ := startTyped(t, check, reviewLoop, builtOnce)
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	steps := &loopSteps{r: r, n: schema.Node{ID: "build", Kind: schema.KindLoop, Repo: "repos/app", Checks: []string{"unit"}}, rec: r.State.Loops["build"]}
	setMode(t, mode, "service")
	if _, err := steps.Check(ctx, 1, "unit"); err != nil {
		t.Fatal(err)
	}
	var notes []string
	for _, ln := range strings.Split(ledgerText(t, r), "\n") {
		var raw map[string]any
		if json.Unmarshal([]byte(ln), &raw) == nil && raw["event"] == "check_result" {
			notes = append(notes, asString(raw["ygg.note"]))
		}
	}
	if len(notes) < 2 {
		t.Fatalf("notes %q; want at least two check_result events", notes)
	}
	if got := notes[0]; got != "form: full" {
		t.Errorf("a passed check's note = %q; want %q", got, "form: full")
	}
	if got := notes[len(notes)-1]; !strings.HasPrefix(got, "a service did not answer: ") || !strings.HasSuffix(got, "; form: full") {
		t.Errorf("an unanswered check's note = %q; want it to end with %q", got, "; form: full")
	}
}
