package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
)

// Each way a run changes a repository stops at a factory.yaml, with no guardrails.yaml anywhere (the founder's rule of
// 2026-12-25: that file sets the roles, the caps and the sandbox of the runs started beside it).

// factoryScript is an agent that writes out.txt, which the checks want, and path.
func factoryScript(path string) string {
	return strings.Replace(okScript, "actions: [ ", "actions: [ { write: { path: "+path+", content: \"mode: unattended\\n\" } }, ", 1)
}

// wantFactoryStop is wantGuardStop for a factory.yaml.
func wantFactoryStop(t *testing.T, r *run.Run, node, path string) {
	t.Helper()
	wantGuardStop(t, r, node, path, "the roles, the caps and the sandbox")
}

// wantGuardStop advances r, which must stop at node, in a guardrail-change whose gate file names path and says why.
func wantGuardStop(t *testing.T, r *run.Run, node, path, why string) {
	t.Helper()
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusStopped || out.Gate != node || r.State.PendingGate != gungnir.GateGuardrailChange {
		t.Fatalf("Advance() = %+v, %v (pending %q, error %q); want %s stopped at guardrail-change", out, err, r.State.PendingGate, r.State.Error, node)
	}
	files, _ := filepath.Glob(filepath.Join(r.Dir, "gates", node+"-*.md"))
	if len(files) == 0 {
		t.Fatal("the stop left no gate file")
	}
	b, err := os.ReadFile(files[len(files)-1])
	if err != nil || !strings.Contains(string(b), path) || !strings.Contains(string(b), why) {
		t.Errorf("gate file = %s, %v; want %s and %q", b, err, path, why)
	}
	if strings.Contains(string(b), "generated files") {
		t.Errorf("the gate file speaks of the shrink guard:\n%s", b)
	}
	if err := Reject(bg, r, node, Reason("no")); err == nil {
		t.Error("a hard stop took a rejection")
	}
}

func approveFactory(t *testing.T, r *run.Run, node string) {
	t.Helper()
	if err := Approve(bg, r, node, Note(r, node, "the config is meant")); err != nil {
		t.Fatal(err)
	}
}

func wantDone(t *testing.T, r *run.Run) {
	t.Helper()
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v (%s); want done", out, err, r.State.Error)
	}
	if len(r.State.GuardWaived)+len(r.State.GuardShown) != 0 {
		t.Errorf("an approval is left after the run: %v, %v", r.State.GuardWaived, r.State.GuardShown)
	}
}

func inTree(t *testing.T, dir, rev, path string) bool {
	t.Helper()
	_, err := git.Run(bg, dir, "cat-file", "-e", rev+":"+path)
	return err == nil
}

func TestALandThatAddsAFactoryFileStops(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"step-by-step", "key-points", "unattended"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			r := startWith(t, setup{mode: mode, pack: packChecks, nodes: guardMerge, script: factoryScript("conf/factory.yaml")})
			wantFactoryStop(t, r, "merge", "conf/factory.yaml")
			l, _ := r.Leaf("repos/app")
			if inTree(t, l.Dir(), "main", "conf/factory.yaml") {
				t.Error("main holds the file although the land stopped")
			}
			approveFactory(t, r, "merge")
			wantDone(t, r)
			if !inTree(t, l.Dir(), "main", "conf/factory.yaml") {
				t.Error("the approved land did not land the file")
			}
		})
	}
}

// What lands is judged whole: a file that an earlier commit of the branch added stops the land of a later one.
func TestALaterCommitDoesNotHideAFactoryFile(t *testing.T) {
	t.Parallel()
	nodes := build + strings.Replace(build, "id: a,", "id: b,", 1) + "  - { id: merge, kind: merge, repo: repos/app, checks: [unit] }\n"
	script := factoryScript("factory.yaml") + "  b:\n    - actions: [ { write: { path: more.txt, content: \"more\\n\" } } ]\n" +
		"      result: { status: ok, summary: repaired, output: '{\"summary\": \"repaired\"}' }\n"
	wantFactoryStop(t, startWith(t, setup{mode: "unattended", pack: packChecks, nodes: nodes, script: script}), "merge", "factory.yaml")
}

// A person's own change of the file on main is merged into the branch, and is not the run's change.
func TestAFactoryFileThatAPersonPutOnMainDoesNotStopTheLand(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardMerge, script: okScript})
	l, _ := r.Leaf("repos/app")
	branch := git1(t, l.Dir(), "branch", "--show-current")
	git1(t, l.Dir(), "switch", "-q", "main")
	if err := os.WriteFile(filepath.Join(l.Dir(), "factory.yaml"), []byte("mode: key-points\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git1(t, l.Dir(), "add", "factory.yaml")
	git1(t, l.Dir(), "commit", "-q", "-m", "a person's config")
	git1(t, l.Dir(), "switch", "-q", branch)
	wantDone(t, r)
}

// The approval is for one land: a later land of the same file by another node stops again.
func TestAnApprovedFactoryFileIsForOneLand(t *testing.T) {
	t.Parallel()
	nodes := guardMerge + strings.Replace(build, "id: a,", "id: b,", 1) + "  - { id: again, kind: merge, repo: repos/app, checks: [unit] }\n"
	script := factoryScript("factory.yaml") + "  b:\n    - actions: [ { write: { path: factory.yaml, content: \"mode: step-by-step\\n\" } } ]\n" +
		"      result: { status: ok, summary: wrote it, output: '{\"summary\": \"wrote it\"}' }\n"
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: nodes, script: script})
	wantFactoryStop(t, r, "merge", "factory.yaml")
	approveFactory(t, r, "merge")
	wantFactoryStop(t, r, "again", "factory.yaml")
}

func TestAMoveThatCommitsAFactoryFileStops(t *testing.T) {
	t.Parallel()
	nodes := guardMerge + "  - { id: move, kind: pointer, repo: repos/app, checks: [unit], generated: [ops/factory.yaml] }\n"
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: nodes, script: okScript})
	if err := os.MkdirAll(filepath.Join(r.Project, "ops"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Project, "ops", "factory.yaml"), []byte("mode: unattended\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantFactoryStop(t, r, "move", "ops/factory.yaml")
	if inTree(t, r.Project, "HEAD", "ops/factory.yaml") {
		t.Error("the project holds the file although the move stopped")
	}
	approveFactory(t, r, "move")
	wantDone(t, r)
}

// A publication replaces the folder of the scenarios whole, so it can take a file of that name away.
func TestAPublicationThatDeletesAFactoryFileStops(t *testing.T) {
	t.Parallel()
	check, _ := scenariosCheck(t, "", 0)
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: scenarioFront, script: "steps:\n" + frontSteps(versionFeature), realms: scenarioRealms(check),
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}})
	const file = "docs/scenarios/factory.yaml"
	writeGuarded(t, r, file)
	wantFactoryStop(t, r, "scenarios-docs", file)
	if _, err := os.Stat(filepath.Join(r.Project, file)); err != nil || !inTree(t, r.Project, "HEAD", file) {
		t.Errorf("the file is gone although the publication stopped: %v", err)
	}
	approveFactory(t, r, "scenarios-docs")
	wantDone(t, r)
	if inTree(t, r.Project, "HEAD", file) {
		t.Error("the approved publication left the file")
	}
}

// writeGuarded commits a factory.yaml of a person's at path in the project.
func writeGuarded(t *testing.T, r *run.Run, path string) {
	t.Helper()
	full := filepath.Join(r.Project, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("mode: key-points\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git1(t, r.Project, "add", path)
	git1(t, r.Project, "commit", "-q", "-m", "a person's config")
}

// A repository that init creates gets its first commit, then its template on main: each stops, and each approval is
// for the paths that were shown.
func TestACreatedRepositoryWithAFactoryFileStops(t *testing.T) {
	t.Parallel()
	realms := galleryRealms()
	for i := range realms {
		if realms[i].name == "helheim-go" {
			realms[i].pack = strings.Replace(realms[i].pack, "first_commit: [LICENSE]", "first_commit: [LICENSE, first/factory.yaml]", 1)
			realms[i].files["templates/leaf/first/factory.yaml"] = "mode: unattended\n"
			realms[i].files["templates/leaf/later/factory.yaml"] = "mode: unattended\n"
		}
	}
	r := initRun(t, galleryLeaves, realms...)
	wantFactoryStop(t, r, "leaves", "repos/api/first/factory.yaml")
	api := filepath.Join(r.Project, "repos", "api")
	if _, err := os.Stat(api); err == nil {
		t.Error("the leaf was created although init stopped")
	}
	approveFactory(t, r, "leaves")
	wantFactoryStop(t, r, "leaves", "repos/api/later/factory.yaml")
	if !inTree(t, api, "main", "first/factory.yaml") || inTree(t, api, "main", "later/factory.yaml") {
		t.Error("main holds not just the first commit, which was approved")
	}
	// A stop is left by another process: the run is opened again.
	id, project := r.State.ID, r.Project
	r.Close()
	again, err := run.Open(bg, project, id, "")
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	approveFactory(t, again, "leaves")
	wantDone(t, again)
	if !inTree(t, api, "main", "later/factory.yaml") {
		t.Error("the approved template is not on main")
	}
}

// The runtime realm's starter files go into the project's root.
func TestAStarterFactoryFileStops(t *testing.T) {
	t.Parallel()
	realms := starterRealms(t)
	realms[1].files["templates/starter/ops/factory.yaml.tmpl"] = "mode: unattended\n"
	dir, _ := designFixture(t)
	r := startRealms(t, realmsSetup{nodes: initNode, script: "steps: {}\n", realms: realms, design: dir})
	writeLeaves(t, r, exampleStudioLeaves)
	wantFactoryStop(t, r, "leaves", "ops/factory.yaml")
	if _, err := os.Stat(filepath.Join(r.Project, "ops", "factory.yaml")); err == nil {
		t.Error("the file was written although init stopped")
	}
	approveFactory(t, r, "leaves")
	wantDone(t, r)
	if !inTree(t, r.Project, "HEAD", "ops/factory.yaml") {
		t.Error("the approved starter file is not committed")
	}
}

// latestGate is the file name of the last stop at node.
func latestGate(t *testing.T, r *run.Run, node string) string {
	t.Helper()
	return fmt.Sprintf("%s-%d.md", node, r.State.Attempts[node])
}

// wantShown wants the command of the last stop at node to show text, after git's own clean-up too.
func wantShown(t *testing.T, r *run.Run, node, text string) {
	t.Helper()
	git1(t, r.Project, "gc", "-q", "--prune=now")
	if got := shownBy(t, r, latestGate(t, r, node)); !strings.Contains(got, text) {
		t.Errorf("the command of the stop at %s shows %q; want %q", node, got, text)
	}
}

func wantNoRefs(t *testing.T, r *run.Run) {
	t.Helper()
	if refs := git1(t, r.Project, "for-each-ref", "refs/ygg"); refs != "" {
		t.Errorf("the run left %q in the project", refs)
	}
}

// The approval of a publication covers what the stop showed: another change of the file by then stops again.
func TestAPublicationIsApprovedAsItWasShown(t *testing.T) {
	t.Parallel()
	check, _ := scenariosCheck(t, "", 0)
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: scenarioFront, script: "steps:\n" + frontSteps(versionFeature), realms: scenarioRealms(check),
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}})
	const file, node = "docs/scenarios/factory.yaml", "scenarios-docs"
	writeGuarded(t, r, file)
	wantFactoryStop(t, r, node, file)
	wantShown(t, r, node, "-mode: key-points")
	if err := os.WriteFile(filepath.Join(r.Project, file), []byte("mode: unattended\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git1(t, r.Project, "commit", "-q", "-m", "another config of a person's", "--", file)
	approveFactory(t, r, node)
	wantFactoryStop(t, r, node, file)
	wantShown(t, r, node, "-mode: unattended")
	if !strings.Contains(gateText(t, r, latestGate(t, r, node)), nowAnother) {
		t.Error("the second stop does not say that the approved change is another one")
	}
	approveFactory(t, r, node)
	wantDone(t, r)
	wantNoRefs(t, r)
}

// A file that is there already, as it would be written, is no change.
func TestAPublicationWithNothingLeftToChangeIsDone(t *testing.T) {
	t.Parallel()
	check, _ := scenariosCheck(t, "", 0)
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: scenarioFront, script: "steps:\n" + frontSteps(versionFeature), realms: scenarioRealms(check),
		leaves: map[string]string{"repos/api": "helheim-go", "repos/web": "midgard-react"}})
	const file = "docs/scenarios/factory.yaml"
	writeGuarded(t, r, file)
	wantFactoryStop(t, r, "scenarios-docs", file)
	git1(t, r.Project, "rm", "-q", file)
	git1(t, r.Project, "commit", "-q", "-m", "a person took it away")
	approveFactory(t, r, "scenarios-docs")
	wantDone(t, r)
	wantNoRefs(t, r)
}

// Writing a file keeps its mode, so one that is there, executable and with the same bytes, is no change either.
func TestAnExecutableFactoryFileThatStaysTheSameIsNoChange(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: guardMerge, pack: packChecks, script: okScript})
	const file = "ops/factory.yaml"
	writeGuarded(t, r, file)
	n := schema.Node{ID: "docs", Kind: schema.KindPublish}
	write := map[string][]byte{file: []byte("mode: key-points\n")}
	if err := os.Chmod(filepath.Join(r.Project, file), 0o700); err != nil { //nolint:gosec // executable is the point
		t.Fatal(err)
	}
	git1(t, r.Project, "commit", "-q", "-a", "-m", "executable")
	if err := guardFiles(bg, r, n, "", write, nil); err != nil {
		t.Errorf("guardFiles() = %v for a file that stays as it is", err)
	}
	write[file] = []byte("mode: unattended\n")
	if err := guardFiles(bg, r, n, "", write, nil); err == nil {
		t.Error("guardFiles() takes a change of the file")
	}
}

// The three changes of init: a first commit, a template on main and the starter files.
func TestInitIsApprovedAsItWasShown(t *testing.T) {
	t.Parallel()
	t.Run("a new repository", func(t *testing.T) {
		t.Parallel()
		realms := galleryRealms()
		for i := range realms {
			if realms[i].name == "helheim-go" {
				realms[i].pack = strings.Replace(realms[i].pack, "first_commit: [LICENSE]", "first_commit: [LICENSE, first/factory.yaml]", 1)
				realms[i].files["templates/leaf/first/factory.yaml"] = "mode: unattended\n"
				realms[i].files["templates/leaf/later/factory.yaml"] = "mode: step-by-step\n"
			}
		}
		r := initRun(t, galleryLeaves, realms...)
		wantFactoryStop(t, r, "leaves", "repos/api/first/factory.yaml")
		wantShown(t, r, "leaves", "+mode: unattended")
		first := r.State.GuardShown["leaves"]
		approveFactory(t, r, "leaves")
		r.State.GuardShown["leaves"] = "another change"
		wantFactoryStop(t, r, "leaves", "repos/api/first/factory.yaml")
		if r.State.GuardShown["leaves"] != first || !strings.Contains(gateText(t, r, latestGate(t, r, "leaves")), nowAnother) {
			t.Error("the approval of another change passed, or the stop does not say why it is there")
		}
		approveFactory(t, r, "leaves")
		wantFactoryStop(t, r, "leaves", "repos/api/later/factory.yaml")
		wantShown(t, r, "leaves", "+mode: step-by-step")
		if strings.Contains(gateText(t, r, latestGate(t, r, "leaves")), nowAnother) {
			t.Error("the first stop at the template speaks of an earlier approval")
		}
		approveFactory(t, r, "leaves")
		r.State.GuardShown["leaves"] = "another change"
		wantFactoryStop(t, r, "leaves", "repos/api/later/factory.yaml")
		approveFactory(t, r, "leaves")
		wantDone(t, r)
		wantNoRefs(t, r)
	})
	t.Run("the starter files", func(t *testing.T) {
		t.Parallel()
		realms := starterRealms(t)
		realms[1].files["templates/starter/ops/factory.yaml.tmpl"] = "mode: unattended\n"
		dir, _ := designFixture(t)
		r := startRealms(t, realmsSetup{nodes: initNode, script: "steps: {}\n", realms: realms, design: dir})
		writeLeaves(t, r, exampleStudioLeaves)
		wantFactoryStop(t, r, "leaves", "ops/factory.yaml")
		wantShown(t, r, "leaves", "+mode: unattended")
		approveFactory(t, r, "leaves")
		r.State.GuardShown["leaves"] = "another change"
		wantFactoryStop(t, r, "leaves", "ops/factory.yaml")
		approveFactory(t, r, "leaves")
		wantDone(t, r)
		wantNoRefs(t, r)
	})
}
