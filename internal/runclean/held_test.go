package runclean

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return treetest.Git(t, dir, args...)
}

// The real probe: the run's lock, the leaves it landed in run.json with their git dirs, prs.txt and origin/main.
func TestRealProbe(t *testing.T) {
	t.Parallel()
	project := treetest.Project(t, "repos/app", "repos/web")
	gitIn(t, project, "submodule", "update", "--init", "-q", "--", "repos/app", "repos/web")
	app := filepath.Join(project, "repos", "app")
	onMain := gitIn(t, app, "rev-parse", "HEAD")
	write(t, filepath.Join(app, "main.go"), "package main\n")
	gitIn(t, app, "add", "main.go")
	gitIn(t, app, "commit", "-q", "-m", "the run's change")
	landed := gitIn(t, app, "rev-parse", "HEAD")
	web := gitIn(t, filepath.Join(project, "repos", "web"), "rev-parse", "HEAD")

	dir := run.Dir(project, idA)
	write(t, filepath.Join(dir, "run.json"), `{"schema":"ygg.run/v3","id":"`+idA+`","status":"done","leaves":{`+
		`"repos/app":{"branch":"ygg/`+idA+`","base":"`+onMain+`","landed":"`+landed+`"},`+
		`"repos/web":{"branch":"ygg/`+idA+`","base":"`+web+`","landed":"`+web+`"}}}`)
	p := NewProbe()

	if running, known := p.Running(dir); running || !known {
		t.Errorf("Running of a run no process holds: %v %v", running, known)
	}
	release, err := lock.Take(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	if running, _ := p.Running(dir); !running {
		t.Error("Running of a held lock: false")
	}
	release()

	ls, err := p.Landed(dir)
	if err != nil {
		t.Fatal(err)
	}
	wantGit := filepath.Join(project, ".git", "modules", "repos", "app")
	if len(ls) != 1 || ls[0].Leaf != "repos/app" || ls[0].Commit != landed || ls[0].GitDir != wantGit || ls[0].Dir != app {
		t.Fatalf("Landed = %+v; want repos/app at %s, git dir %s (a leaf whose landed is its base landed nothing)", ls, landed, wantGit)
	}
	l := ls[0]
	work := filepath.Dir(project)
	if held, err := p.Held(work, l); err != nil || held {
		t.Errorf("Held with no prs.txt, not on origin/main: %v %v", held, err)
	}
	prs := filepath.Join(work, "prs.txt")
	write(t, prs, "repos/web example-studio https://example.com/pr/1 backlog/B-001-x "+onMain+"\n")
	if held, err := p.Held(work, l); err != nil || held {
		t.Errorf("Held with a prs.txt naming another commit: %v %v", held, err)
	}
	write(t, prs, "\nrepos/app example-studio https://example.com/pr/2 backlog/B-001-x "+landed+"\n")
	if held, err := p.Held(work, l); err != nil || !held {
		t.Errorf("Held with a prs.txt naming it: %v %v", held, err)
	}
	if held, err := p.Held("", l); err != nil || held {
		t.Errorf("Held with no work folder reads prs.txt: %v %v", held, err)
	}
	if busy, known := p.Busy(project); busy || !known {
		t.Errorf("Busy of a project no ygg advances: %v %v", busy, known)
	}
	releaseRuns, err := lock.Take(run.RunsLock(project))
	if err != nil {
		t.Fatal(err)
	}
	if busy, _ := p.Busy(project); !busy {
		t.Error("Busy with the runs lock held: false")
	}
	releaseRuns()
	if err := os.Remove(prs); err != nil {
		t.Fatal(err)
	}
	// On origin/main, as after a fast-forward merge.
	if held, err := p.Held(work, Landed{Leaf: l.Leaf, Commit: onMain, GitDir: l.GitDir, Dir: l.Dir}); err != nil || !held {
		t.Errorf("Held of a commit on origin/main: %v %v", held, err)
	}
	// A commit the leaf does not have, and a leaf whose git dir is not known, cannot be told.
	if _, err := p.Held(work, Landed{Leaf: l.Leaf, Commit: "2222222222222222222222222222222222222222", GitDir: l.GitDir, Dir: l.Dir}); err == nil {
		t.Error("Held of an unknown commit: no error")
	}
	if _, err := p.Held(work, Landed{Leaf: l.Leaf, Commit: landed}); err == nil {
		t.Error("Held with no git dir: no error")
	}
	if _, err := p.Held(work, Landed{Leaf: l.Leaf, Commit: "--output=x", GitDir: l.GitDir, Dir: l.Dir}); err == nil {
		t.Error("Held of a commit that is not a hex id: no error")
	}
}

// When the lock cannot be read, run.json decides: running is running, anything else is not.
func TestRunningWhenTheLockCannotBeRead(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), ".factory", "runs", idA)
	p := probe{locked: func(string) (bool, bool) { return false, false }}
	write(t, filepath.Join(dir, "run.json"), `{"schema":"ygg.run/v3","id":"`+idA+`","status":"running"}`)
	if running, known := p.Running(dir); !running || known {
		t.Errorf("unknown lock, running: %v %v", running, known)
	}
	write(t, filepath.Join(dir, "run.json"), `{"schema":"ygg.run/v3","id":"`+idA+`","status":"done"}`)
	if running, known := p.Running(dir); running || known {
		t.Errorf("unknown lock, done: %v %v", running, known)
	}
	if err := os.Remove(filepath.Join(dir, "run.json")); err != nil {
		t.Fatal(err)
	}
	if running, _ := p.Running(dir); !running {
		t.Error("unknown lock, no run.json: not running; want it taken as running")
	}
}

// The real probe's engine: run.json's config_path, and the sandbox engine of that config as it loads now.
func TestRealProbeEngine(t *testing.T) {
	t.Parallel()
	project := filepath.Join(t.TempDir(), "p")
	dir := run.Dir(project, idA)
	config := filepath.Join(t.TempDir(), "factory.yaml")
	state := func(configPath string) {
		write(t, filepath.Join(dir, "run.json"), `{"schema":"ygg.run/v3","id":"`+idA+`","status":"done","config_path":"`+configPath+`"}`)
	}
	const base = "roles:\n  planner: { agent: scripted, model: none, options: { script: script.yaml } }\n" +
		"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n"
	state(config)
	write(t, config, base+"sandbox:\n  engine: unix:///run/es.sock\n")
	if c, e, err := NewProbe().Engine(dir, ""); c != config || e != "unix:///run/es.sock" || err != nil {
		t.Errorf("Engine = %q, %q, %v; want %s on unix:///run/es.sock", c, e, err, config)
	}
	write(t, config, base)
	if c, _, err := NewProbe().Engine(dir, ""); c != config || err == nil || !strings.Contains(err.Error(), "no sandbox section") {
		t.Errorf("a config with no sandbox: %q, %v", c, err)
	}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	if c, _, err := NewProbe().Engine(dir, ""); c != config || err == nil {
		t.Errorf("a config that is gone: %q, %v", c, err)
	}
	state("")
	if c, _, err := NewProbe().Engine(dir, ""); c != "" || err == nil || !strings.Contains(err.Error(), "records no config") {
		t.Errorf("no config recorded: %q, %v", c, err)
	}
	if err := os.Remove(filepath.Join(dir, "run.json")); err != nil {
		t.Fatal(err)
	}
	if c, _, err := NewProbe().Engine(dir, ""); c != "" || err == nil {
		t.Errorf("no run.json: %q, %v", c, err)
	}
}

// The engine of a config that names a credential's command inside a repository is not taken.
func TestRealProbeEngineRefusesACredentialCommandInsideARepository(t *testing.T) {
	t.Parallel()
	dir := run.Dir(filepath.Join(t.TempDir(), "p"), idA)
	repo := t.TempDir()
	config := filepath.Join(repo, "factory.yaml")
	write(t, filepath.Join(repo, ".git"), "gitdir: elsewhere\n")
	write(t, config, "endpoints:\n  claude:\n    credential:\n      command: [op]\n"+
		"roles:\n  planner: { agent: scripted, model: none, options: { script: script.yaml } }\n"+
		"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n"+
		"sandbox:\n  engine: unix:///run/es.sock\n")
	write(t, filepath.Join(dir, "run.json"), `{"schema":"ygg.run/v3","id":"`+idA+`","status":"done","config_path":"`+config+`"}`)
	_, engine, err := NewProbe().Engine(dir, "")
	if engine != "" || err == nil || !strings.Contains(err.Error(), "a credential's command may only be named") {
		t.Errorf("Engine = %q, %v; want the refusal", engine, err)
	}
}

// Work that a task gave up is kept on a ref of the leaf, which goes with a disposable clone: the plan and Apply name it.
func TestACloneThatKeepsGivenUpWork(t *testing.T) {
	t.Parallel()
	project := filepath.Join(t.TempDir(), "w", "project")
	write(t, filepath.Join(filepath.Dir(project), "brief.md"), "brief\n")
	gitIn(t, filepath.Dir(project), "clone", "-q", treetest.Project(t, "repos/app", "repos/web"), project)
	gitIn(t, project, "submodule", "update", "--init", "-q", "--", "repos/app", "repos/web")
	a := addRun(t, project, idA, true)
	clone, level := Request{IDs: []string{idA}, Level: Clone}, Request{IDs: []string{idA}, Level: Run}
	before := mustMake(t, []runindex.Ref{a}, clone, newProbe())
	app, web := filepath.Join(project, "repos", "app"), filepath.Join(project, "repos", "web")
	gitIn(t, web, "update-ref", "refs/ygg/"+idA+"/blocked/a-t002", "HEAD") // on origin/main
	if reason := givenUp(project, idA); reason != "" {
		t.Errorf("a ref with nothing of its own: %s", reason)
	}
	gitIn(t, app, "commit", "-q", "--allow-empty", "-m", "given up")
	for _, why := range []string{"blocked", "disputed"} {
		gitIn(t, app, "update-ref", "refs/ygg/"+idA+"/"+why+"/a-t001", "HEAD")
	}
	gitIn(t, app, "update-ref", "refs/ygg/"+idB+"/blocked/a-t001", "HEAD") // of another run
	gitIn(t, app, "reset", "-q", "--hard", "HEAD~1")
	reason := givenUp(project, idA)
	for _, want := range []string{"refs/ygg/" + idA + "/blocked/a-t001 in repos/app", "refs/ygg/" + idA + "/disputed/a-t001 in repos/app", "--discard-unpushed"} {
		if !strings.Contains(reason, want) {
			t.Errorf("the refusal says %q; want %q", reason, want)
		}
	}
	if strings.Contains(reason, idB) || strings.Contains(reason, "repos/web") {
		t.Errorf("the refusal says %q", reason)
	}
	refused(t, one(t, []runindex.Ref{a}, clone, newProbe()), "a-t001")
	if d := one(t, []runindex.Ref{a}, level, newProbe()); d.Refused {
		t.Errorf("level run is refused: %s; the refs stay in the project", d.Reason)
	}
	var doc doctor
	if _, err := Apply(before, index(t, a), newProbe(), doc.run); err == nil || !strings.Contains(err.Error(), "a-t001") {
		t.Errorf("Apply() = %v, want a refusal that names the refs", err)
	}
}

// A clone whose tree cannot be read, all of it or a part, may hold given-up work that nobody sees: it is refused.
func TestACloneWhoseTreeCannotBeRead(t *testing.T) {
	t.Parallel()
	for name, breakIt := range map[string]func(t *testing.T, project string){
		"umbrella.yaml is missing": func(t *testing.T, project string) {
			if err := os.Remove(filepath.Join(project, "umbrella.yaml")); err != nil {
				t.Fatal(err)
			}
		},
		"umbrella.yaml is no YAML": func(t *testing.T, project string) {
			write(t, filepath.Join(project, "umbrella.yaml"), "children: [\n")
		},
		"the walk stops early": func(t *testing.T, project string) {
			gitIn(t, project, "config", "-f", ".gitmodules", "--remove-section", "submodule.repos/web")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			project := filepath.Join(t.TempDir(), "w", "project")
			write(t, filepath.Join(filepath.Dir(project), "brief.md"), "brief\n")
			gitIn(t, filepath.Dir(project), "clone", "-q", treetest.Project(t, "repos/app", "repos/web"), project)
			gitIn(t, project, "submodule", "update", "--init", "-q", "--", "repos/app", "repos/web")
			a := addRun(t, project, idA, true)
			if reason := givenUp(project, idA); reason != "" {
				t.Fatalf("a whole tree is refused: %s", reason)
			}
			breakIt(t, project)
			clone := Request{IDs: []string{idA}, Level: Clone}
			refused(t, one(t, []runindex.Ref{a}, clone, newProbe()), "cannot tell whether")
			clone.DiscardUnpushed = true
			if d := one(t, []runindex.Ref{a}, clone, newProbe()); d.Refused {
				t.Errorf("--discard-unpushed is refused: %s", d.Reason)
			}
		})
	}
}

// A run from before endpoints is cleaned with the config that it recorded: nothing starts from it, so its credentials'
// commands do not count, inside a repository either.
func TestAnOldConfigIsReadToClean(t *testing.T) {
	t.Parallel()
	dir := run.Dir(filepath.Join(t.TempDir(), "p"), idA)
	repo := t.TempDir()
	config := filepath.Join(repo, "factory.yaml")
	write(t, filepath.Join(dir, "run.json"), `{"schema":"ygg.run/v3","id":"`+idA+`","status":"done","config_path":"`+config+`"}`)
	write(t, config, "credentials:\n  claude: { command: [op] }\nmodels:\n  file: /srv/models.yaml\n"+
		"roles:\n  planner: { agent: opencode, model: openrouter/made-up/model, images: true, price: { input: 1, output: 2 } }\n"+
		"  builder: { agent: pi, model: local/made-up }\n"+
		"budget:\n  per_run: { tokens: 100000, turns: 100, usd: 5 }\n  per_day: { tokens: 200000, turns: 200, usd: 10 }\n"+
		"sandbox:\n  engine: unix:///run/es.sock\n")
	for _, where := range []string{"outside every repository", "inside one"} {
		if c, e, err := NewProbe().Engine(dir, ""); c != config || e != "unix:///run/es.sock" || err != nil {
			t.Errorf("%s: Engine = %q, %q, %v; want %s on unix:///run/es.sock", where, c, e, err, config)
		}
		write(t, filepath.Join(repo, ".git"), "gitdir: elsewhere\n")
	}
}
