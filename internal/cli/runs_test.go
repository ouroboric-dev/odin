package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

const (
	rmA = "20261201-090000-a1b2c3"
	rmB = "20261210-090000-d4e5f6"
	rmC = "20261215-090000-0a0b0c"
	rmD = "20261219-090000-abcdef"

	rmCommit = "1111111111111111111111111111111111111111"
	rmBase   = "2222222222222222222222222222222222222222"
)

// rmWorld is the operator's config folder of a test of ygg run rm, a temp folder named by YGG_HOME, and its
// run index. Tests that make one are serial.
type rmWorld struct {
	cfg string
	ix  *runindex.Index
}

func newRmWorld(t *testing.T) *rmWorld {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("YGG_HOME", filepath.Join(cfg, "ygg"))
	return &rmWorld{cfg: cfg, ix: runindex.Open(filepath.Join(cfg, "ygg"))}
}

// rmRun is a fixture run: its status, its last update (none when zero), the commit it landed (none when ""), its
// workspace, the config it ran with (none recorded when "") and whether the index marks its project a disposable clone.
type rmRun struct {
	id, ws, status, landed, config string
	updated                        time.Time
	disposable                     bool
}

// add writes the run's folder in project, as ygg run leaves it (run.json, an output, its lock and the project's runs
// lock), and its start and end lines in the index. It returns the run's folder.
func (w *rmWorld) add(t *testing.T, project string, r rmRun) string {
	t.Helper()
	dir := run.Dir(project, r.id)
	if r.status == "" {
		r.status = "done"
	}
	times := ""
	if !r.updated.IsZero() {
		times = fmt.Sprintf(`,"created":%q,"updated":%q`, r.updated.Add(-time.Hour).Format(time.RFC3339), r.updated.Format(time.RFC3339))
	}
	leaves := ""
	if r.landed != "" {
		leaves = `,"leaves":{"repos/app":{"branch":"ygg/` + r.id + `","base":"` + rmBase + `","checkpoint":"` + r.landed + `","landed":"` + r.landed + `"}}`
	}
	config := ""
	if r.config != "" {
		config = `,"config_path":"` + r.config + `"`
	}
	rmWrite(t, filepath.Join(dir, "run.json"), `{"schema":"ygg.run/v3","id":"`+r.id+`","status":"`+r.status+`","since_endpoints":true`+times+leaves+config+`}`)
	rmWrite(t, filepath.Join(dir, "outputs", "plan.json"), "{}")
	rmWrite(t, filepath.Join(dir, "lock"), "")
	rmWrite(t, run.RunsLock(project), "")
	w.index(t, r, dir)
	return dir
}

// index writes the start and end lines of r at dir.
func (w *rmWorld) index(t *testing.T, r rmRun, dir string) {
	t.Helper()
	for _, ev := range []string{runindex.EventStart, runindex.EventEnd} {
		l := runindex.Line{Event: ev, Run: r.id, Workspace: r.ws, Dir: dir, Time: time.Now().UTC(), Disposable: r.disposable}
		if err := w.ix.Append(l); err != nil {
			t.Fatal(err)
		}
	}
}

// held reports whether the index holds the run folder dir.
func (w *rmWorld) held(t *testing.T, dir string) bool {
	t.Helper()
	_, ok := w.ix.Last(dir)
	return ok
}

func rmWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// rmProject makes a project the operator made: a folder with a file of its own.
func rmProject(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	rmWrite(t, filepath.Join(p, "README.md"), "Example Studio\n")
	return p
}

// rmClone makes <work>/project as ygg-backlog-run.sh leaves it, with the files ygg-run-prs.sh writes beside it, and
// returns the project.
func rmClone(t *testing.T, prs string) string {
	t.Helper()
	work := filepath.Join(t.TempDir(), "backlog-B-001-x")
	project := filepath.Join(work, "project")
	rmWrite(t, filepath.Join(project, "README.md"), "Example Studio\n")
	for _, f := range []string{"brief.md", "run.txt", "pr-app.md", "umbrella-pr.txt"} {
		rmWrite(t, filepath.Join(work, f), f+"\n")
	}
	rmWrite(t, filepath.Join(work, "prs.txt"), prs)
	rmWrite(t, filepath.Join(work, "project", "umbrella.yaml"), "root: true\nowner: acme\nvisibility: private\nchildren: {}\n")
	rmWrite(t, filepath.Join(work, "project", ".git", "HEAD"), "ref: refs/heads/main\n") // the least that git takes for a repository
	for _, d := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(work, "project", ".git", d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return project
}

// tree is every path under the roots with its size and, for a file, its bytes.
func rmTree(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range roots {
		err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			v := fmt.Sprintf("%v %d", info.Mode(), info.Size())
			if info.Mode().IsRegular() {
				b, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				v += " " + string(b)
			}
			out[p] = v
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func rmSame(t *testing.T, what string, before, after map[string]string) {
	t.Helper()
	for p, v := range before {
		if after[p] != v {
			t.Errorf("%s changed %s: %q, was %q", what, p, after[p], v)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s made %s", what, p)
		}
	}
}

func gone(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

func wants(t *testing.T, what, text string, words ...string) {
	t.Helper()
	for _, w := range words {
		if !strings.Contains(text, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, text)
		}
	}
}

// noConfig is a --config with no sandbox section: the runs' containers are not cleaned.
func noConfig(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "factory.yaml")
	rmWrite(t, p, "roles:\n  planner: { agent: scripted, model: none, options: { script: "+filepath.Join(t.TempDir(), "script.yaml")+" } }\n"+
		"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n")
	return p
}

// sandboxConfig is a --config with a sandbox section on engine.
func sandboxConfig(t *testing.T, engine string) string {
	t.Helper()
	p := noConfig(t)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	rmWrite(t, p, string(b)+"sandbox:\n  engine: "+engine+"\n")
	return p
}

// serial: sets YGG_HOME.
func TestRunsRmDryRunAndYes(t *testing.T) {
	w := newRmWorld(t)
	project := rmProject(t, "slotbook")
	a := w.add(t, project, rmRun{id: rmA, ws: "es", updated: time.Now().Add(-48 * time.Hour)})
	b := w.add(t, project, rmRun{id: rmB, ws: "es", updated: time.Now().Add(-48 * time.Hour)})
	before := rmTree(t, project, w.cfg)

	t.Run("a dry run prints the plan and changes nothing", func(t *testing.T) {
		code, out, errOut := ygg(t, "run", "rm", rmA, "--dry-run", "--no-containers")
		if code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		wants(t, "the plan", out, rmA, "level run", "ok", project, " B", "dry run")
		rmSame(t, "a dry run", before, rmTree(t, project, w.cfg))
	})

	t.Run("--dry-run with --yes is still a dry run", func(t *testing.T) {
		code, out, errOut := ygg(t, "run", "rm", rmA, "--dry-run", "--apply", "--no-containers")
		if code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		wants(t, "the plan", out, "dry run")
		rmSame(t, "--dry-run --yes", before, rmTree(t, project, w.cfg))
	})

	t.Run("without --yes it prints the plan, exits 3 and changes nothing", func(t *testing.T) {
		code, out, errOut := ygg(t, "run", "rm", rmA, "--no-containers")
		if code != ExitStopped {
			t.Fatalf("exit %d, want 3:\n%s%s", code, out, errOut)
		}
		wants(t, "the output", out+errOut, rmA, "ok", "--apply")
		rmSame(t, "a clean with no --yes", before, rmTree(t, project, w.cfg))
	})

	t.Run("with --yes it removes the run and its lines, and nothing else", func(t *testing.T) {
		code, out, errOut := ygg(t, "run", "rm", rmA, "--apply", "--no-containers")
		if code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		wants(t, "the output", out, "not cleaned", "removed run "+rmA)
		if !gone(t, a) || w.held(t, a) {
			t.Errorf("run %s: folder gone %v, still in the index %v", rmA, gone(t, a), w.held(t, a))
		}
		if gone(t, b) || !w.held(t, b) || gone(t, filepath.Join(project, "README.md")) {
			t.Errorf("the clean of %s took more than it: %s gone %v, in the index %v", rmA, b, gone(t, b), w.held(t, b))
		}
	})
}

// serial: sets YGG_HOME.
func TestRunsRmRefusals(t *testing.T) {
	w := newRmWorld(t)
	project := rmProject(t, "slotbook")
	a := w.add(t, project, rmRun{id: rmA, ws: "es"})
	b := w.add(t, project, rmRun{id: rmB, ws: "es"})
	release, err := lock.Take(filepath.Join(a, "lock")) // a live ygg runs A
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	before := rmTree(t, project, w.cfg)

	t.Run("a refused run removes nothing, with --yes too", func(t *testing.T) {
		code, out, errOut := ygg(t, "run", "rm", rmA, rmB, "--apply", "--no-containers")
		if code != ExitRefused {
			t.Fatalf("exit %d, want 2:\n%s%s", code, out, errOut)
		}
		wants(t, "the output", out+errOut, "refused", "ygg view status "+rmA, "--skip-refused")
		rmSame(t, "a refused clean", before, rmTree(t, project, w.cfg))
	})

	t.Run("a refused dry run exits 2", func(t *testing.T) {
		code, out, errOut := ygg(t, "run", "rm", rmA, rmB, "--dry-run", "--no-containers")
		if code != ExitRefused {
			t.Fatalf("exit %d, want 2:\n%s%s", code, out, errOut)
		}
		rmSame(t, "a refused dry run", before, rmTree(t, project, w.cfg))
	})

	t.Run("--skip-refused removes the rest", func(t *testing.T) {
		code, out, errOut := ygg(t, "run", "rm", rmA, rmB, "--apply", "--skip-refused", "--no-containers")
		if code != ExitDone {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		if gone(t, a) || !w.held(t, a) || !gone(t, b) || w.held(t, b) {
			t.Errorf("A gone %v held %v; B gone %v held %v: want A kept, B removed", gone(t, a), w.held(t, a), gone(t, b), w.held(t, b))
		}
	})

	t.Run("an id the index does not hold", func(t *testing.T) {
		code, out, errOut := ygg(t, "run", "rm", rmD, "--apply", "--no-containers")
		if code != ExitRefused {
			t.Fatalf("exit %d, want 2:\n%s%s", code, out, errOut)
		}
		wants(t, "the output", out+errOut, rmD, "not in the index")
		code, out, errOut = ygg(t, "run", "rm", "../etc", "--apply", "--no-containers")
		if code != ExitRefused || !strings.Contains(out, "not a run id") {
			t.Errorf("a word that is no run id: exit %d\n%s", code, errOut)
		}
	})

	t.Run("--level clone of a project with no marker", func(t *testing.T) {
		c := w.add(t, project, rmRun{id: rmC, ws: "es"})
		snap := rmTree(t, project, w.cfg)
		code, out, errOut := ygg(t, "run", "rm", rmC, "--level", "clone", "--apply", "--no-containers")
		if code != ExitRefused {
			t.Fatalf("exit %d, want 2:\n%s%s", code, out, errOut)
		}
		wants(t, "the output", out, "not a disposable clone", "--level run")
		rmSame(t, "a refused clone", snap, rmTree(t, project, w.cfg))
		if gone(t, c) {
			t.Error("the run went")
		}
	})
}

// serial: sets YGG_HOME.
func TestRunsRmUsage(t *testing.T) {
	w := newRmWorld(t)
	project := rmProject(t, "slotbook")
	w.add(t, project, rmRun{id: rmA, ws: "es", updated: time.Now().Add(-48 * time.Hour)})
	before := rmTree(t, project, w.cfg)
	for name, args := range map[string][]string{
		"no verb":                       {"runs"},
		"an unknown verb":               {"runs", "ls"},
		"no run and no selection":       {"run", "rm", "--apply"},
		"a level that is not one":       {"run", "rm", rmA, "--level", "all"},
		"a state the list does not use": {"run", "rm", "--state", "finished"},
		"a duration that is not one":    {"run", "rm", "--older-than", "soon"},
		"a duration of nothing":         {"run", "rm", "--older-than", "0s"},
		"an id with a selection flag":   {"run", "rm", rmA, "--state", "done"},
		"a selection that selects none": {"run", "rm", "--workspace", "nobody", "--apply"},
		"--mode":                        {"run", "rm", rmA, "--mode", "unattended"},
		"a --config that is not there":  {"run", "rm", rmA, "--apply", "--config", filepath.Join(t.TempDir(), "factory.yaml")},
	} {
		code, out, errOut := ygg(t, args...)
		if code != ExitRefused {
			t.Errorf("%s: exit %d, want 2:\n%s%s", name, code, out, errOut)
		}
	}
	_, _, errOut := ygg(t, "run", "rm", "--state", "finished")
	wants(t, "the refusal of an unknown state", errOut, "running", "interrupted", "unknown", "stopped", "failed", "paused", "done")
	rmSame(t, "a refused command", before, rmTree(t, project, w.cfg))
}

// planned is the ids the plan's lines name, in order.
func planned(out string) []string {
	var ids []string
	for _, l := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(l, "run "); ok && strings.Contains(l, ": ok") {
			ids = append(ids, strings.Fields(rest)[0])
		}
	}
	return ids
}

// serial: sets YGG_HOME.
func TestRunsRmSelects(t *testing.T) {
	w := newRmWorld(t)
	now := time.Now()
	p1, p2, p3 := rmProject(t, "slotbook"), rmProject(t, "ledger"), rmProject(t, "loose")
	w.add(t, p1, rmRun{id: rmA, ws: "es", status: "done", updated: now.Add(-20 * 24 * time.Hour)})
	w.add(t, p1, rmRun{id: rmB, ws: "es", status: "failed", updated: now.Add(-2 * 24 * time.Hour)})
	w.add(t, p2, rmRun{id: rmC, ws: "other", status: "done", updated: now.Add(-3 * 24 * time.Hour)})
	w.add(t, p3, rmRun{id: rmD, status: "done", updated: now.Add(-time.Hour)})
	before := rmTree(t, p1, p2, p3, w.cfg)

	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"older than a day":           {[]string{"--older-than", "24h"}, rmA + " " + rmB + " " + rmC},
		"older than a week, in days": {[]string{"--older-than", "7d"}, rmA},
		"done":                       {[]string{"--state", "done"}, rmA + " " + rmC + " " + rmD},
		"a workspace":                {[]string{"--workspace", "es"}, rmA + " " + rmB},
		"no workspace":               {[]string{"--workspace", "unassigned"}, rmD},
		"a project":                  {[]string{"--project", p2}, rmC},
		"the flags together":         {[]string{"--older-than", "24h", "--state", "done", "--workspace", "es"}, rmA},
	} {
		args := append([]string{"run", "rm", "--dry-run", "--no-containers"}, c.args...)
		code, out, errOut := ygg(t, args...)
		if code != ExitDone {
			t.Errorf("%s: exit %d:\n%s%s", name, code, out, errOut)
			continue
		}
		if got := strings.Join(planned(out), " "); got != c.want {
			t.Errorf("%s: selected %q, want %q:\n%s", name, got, c.want, out)
		}
	}
	code, out, errOut := ygg(t, "run", "rm", "--older-than", "1000h", "--workspace", "es", "--no-containers")
	if code != ExitRefused {
		t.Errorf("a selection of none: exit %d, want 2:\n%s%s", code, out, errOut)
	}
	rmSame(t, "the selections", before, rmTree(t, p1, p2, p3, w.cfg))

	t.Run("a run with no update, or whose run.json is gone, is skipped and said so", func(t *testing.T) {
		p4 := rmProject(t, "bare")
		e := "20261219-100000-feed00"
		f := "20261219-110000-feed01"
		w.add(t, p4, rmRun{id: e, ws: "bare", status: "done"})
		fd := w.add(t, p4, rmRun{id: f, ws: "bare", status: "done", updated: now.Add(-48 * time.Hour)})
		if err := os.Remove(filepath.Join(fd, "run.json")); err != nil {
			t.Fatal(err)
		}
		code, out, errOut := ygg(t, "run", "rm", "--workspace", "bare", "--older-than", "1h", "--dry-run", "--no-containers")
		if code != ExitRefused {
			t.Fatalf("exit %d, want 2 (none selected):\n%s%s", code, out, errOut)
		}
		wants(t, "the output", out+errOut, "skipped", e, "no last update", f)
		code, out, errOut = ygg(t, "run", "rm", "--workspace", "bare", "--state", "done", "--dry-run", "--no-containers")
		if code != ExitDone || strings.Join(planned(out), " ") != e {
			t.Errorf("--state done of bare: exit %d, selected %q, want %s:\n%s%s", code, planned(out), e, out, errOut)
		}
		wants(t, "the output", out, "skipped", f)
	})
}

// serial: sets YGG_HOME.
func TestRunsRmAmbiguousID(t *testing.T) {
	w := newRmWorld(t)
	p1, p2 := rmProject(t, "cell-a"), rmProject(t, "cell-b")
	d1 := w.add(t, p1, rmRun{id: rmA, ws: "lab"})
	d2 := w.add(t, p2, rmRun{id: rmA, ws: "lab"})
	before := rmTree(t, p1, p2, w.cfg)
	code, out, errOut := ygg(t, "run", "rm", rmA, "--apply", "--no-containers")
	if code != ExitRefused {
		t.Fatalf("exit %d, want 2:\n%s%s", code, out, errOut)
	}
	wants(t, "the output", out+errOut, "more than one project", p1, p2, "--project")
	rmSame(t, "an ambiguous id", before, rmTree(t, p1, p2, w.cfg))

	// The doctor's sweep finds containers by the run id alone: with a config it would sweep, the twin is refused.
	code, out, errOut = ygg(t, "run", "rm", rmA, "--project", p2, "--apply", "--config", sandboxConfig(t, "unix:///run/es.sock"))
	if code != ExitRefused {
		t.Fatalf("--project with a sandbox config: exit %d, want 2:\n%s%s", code, out, errOut)
	}
	wants(t, "the output", out, "another run folder holds the same run id", d1, "--no-containers")
	rmSame(t, "a twin with a sandbox config", before, rmTree(t, p1, p2, w.cfg))

	code, out, errOut = ygg(t, "run", "rm", rmA, "--project", p2, "--apply", "--no-containers")
	if code != ExitDone {
		t.Fatalf("--project: exit %d:\n%s%s", code, out, errOut)
	}
	if gone(t, d1) || !w.held(t, d1) || !gone(t, d2) || w.held(t, d2) {
		t.Errorf("--project %s took the wrong run: %s gone %v, %s gone %v", p2, d1, gone(t, d1), d2, gone(t, d2))
	}
	code, out, errOut = ygg(t, "run", "rm", rmA, "--project", p2, "--apply", "--no-containers")
	if code != ExitRefused || !strings.Contains(out, "not in the index") {
		t.Errorf("a run --project does not hold: exit %d\n%s", code, errOut)
	}
}

// serial: sets YGG_HOME.
func TestRunsRmUnpushedAndClone(t *testing.T) {
	w := newRmWorld(t)
	project := rmClone(t, "")
	dir := w.add(t, project, rmRun{id: rmA, ws: "es", landed: rmCommit, disposable: true})
	work := filepath.Dir(project)
	before := rmTree(t, work, w.cfg)
	code, out, errOut := ygg(t, "run", "rm", rmA, "--level", "clone", "--apply", "--no-containers")
	if code != ExitRefused {
		t.Fatalf("exit %d, want 2:\n%s%s", code, out, errOut)
	}
	wants(t, "the output", out, rmCommit, "--discard-unpushed")
	rmSame(t, "an unpushed run", before, rmTree(t, work, w.cfg))

	t.Run("forget does not ask for --discard-unpushed", func(t *testing.T) {
		code, out, errOut := ygg(t, "run", "rm", rmA, "--level", "forget", "--dry-run", "--no-containers")
		if code != ExitDone || len(planned(out)) != 1 {
			t.Errorf("exit %d:\n%s%s", code, out, errOut)
		}
	})

	t.Run("prs.txt that names the commit holds it", func(t *testing.T) {
		rmWrite(t, filepath.Join(work, "prs.txt"), "repos/app example-studio https://example.com/pr/1 backlog/B-001-x "+rmCommit+"\n")
		code, out, errOut := ygg(t, "run", "rm", rmA, "--level", "clone", "--dry-run", "--no-containers")
		if code != ExitDone || len(planned(out)) != 1 {
			t.Errorf("exit %d:\n%s%s", code, out, errOut)
		}
		// Phase 2 of ygg-run-prs.sh has not run: the clone holds the documents of the umbrella's pull request.
		umbrella := filepath.Join(work, "umbrella-pr.txt")
		if err := os.Remove(umbrella); err != nil {
			t.Fatal(err)
		}
		code, out, errOut = ygg(t, "run", "rm", rmA, "--level", "clone", "--dry-run", "--no-containers")
		if code != ExitRefused {
			t.Errorf("no umbrella-pr.txt: exit %d, want 2:\n%s%s", code, out, errOut)
		}
		wants(t, "the output", out, "scripts/ygg-run-prs.sh --after-merge", "--discard-unpushed")
		rmWrite(t, umbrella, "umbrella-pr.txt\n")
		rmWrite(t, filepath.Join(work, "prs.txt"), "")
	})

	code, out, errOut = ygg(t, "run", "rm", rmA, "--level", "clone", "--discard-unpushed", "--apply", "--no-containers")
	if code != ExitDone {
		t.Fatalf("--discard-unpushed: exit %d:\n%s%s", code, out, errOut)
	}
	if !gone(t, dir) || !gone(t, work) || w.held(t, dir) {
		t.Errorf("the clone: run gone %v, work folder gone %v, in the index %v", gone(t, dir), gone(t, work), w.held(t, dir))
	}
	wants(t, "the output", out, "removed the clone "+project)
}

// serial: sets YGG_HOME.
func TestRunsRmForgetsARunWhoseFolderIsGone(t *testing.T) {
	w := newRmWorld(t)
	project := rmProject(t, "slotbook")
	dir := w.add(t, project, rmRun{id: rmA, ws: "es"})
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := ygg(t, "run", "rm", rmA, "--no-containers", "--apply")
	if code != ExitRefused || !strings.Contains(out, "--level forget") {
		t.Errorf("level run of a gone folder: exit %d, want 2 naming --level forget:\n%s%s", code, out, errOut)
	}
	code, out, errOut = ygg(t, "run", "rm", rmA, "--level", "forget", "--apply")
	if code != ExitDone || w.held(t, dir) {
		t.Errorf("forget: exit %d, in the index %v:\n%s%s", code, w.held(t, dir), out, errOut)
	}
	if strings.Contains(out, "containers") {
		t.Errorf("forget speaks of containers, which it never touches:\n%s", out)
	}
}

// serial: sets YGG_HOME and PATH.
func TestRunsRmStopsTheContainersFirst(t *testing.T) {
	log := stubEngine(t)
	w := newRmWorld(t)
	_, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	project := rmProject(t, "slotbook")
	dir := w.add(t, project, rmRun{id: rmA, ws: "es", config: config})

	t.Run("an engine that is not rootless keeps everything", func(t *testing.T) {
		stubSays(t, log, "rootless", "false")
		defer os.Remove(filepath.Join(filepath.Dir(log), "rootless"))
		before := rmTree(t, project, w.cfg)
		code, out, errOut := ygg(t, "run", "rm", rmA, "--apply", "--config", config)
		if code != ExitFailed {
			t.Fatalf("exit %d, want 1:\n%s%s", code, out, errOut)
		}
		wants(t, "the error", errOut, "rootful", project, "nothing of it removed")
		rmSame(t, "a clean whose containers could not go", before, rmTree(t, project, w.cfg))
	})

	stubSays(t, log, "left", leftoverJSON(rmA, "repos/app", "ygg-p1"))
	code, out, errOut := ygg(t, "run", "rm", rmA, "--apply", "--config", config)
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	got, _ := os.ReadFile(log)
	if !strings.Contains(string(got), "podman rm -f -v -t 2 --depend c1") {
		t.Errorf("the run's leftover container was not stopped:\n%s", got)
	}
	wants(t, "the output", out, "left the sandbox of repos/app", "removed run "+rmA)
	if !gone(t, dir) || w.held(t, dir) {
		t.Errorf("run: gone %v, in the index %v", gone(t, dir), w.held(t, dir))
	}
}

// serial: sets YGG_HOME.
// At levels run and clone the containers are stopped on the engine of --config, so the config the run recorded must
// name the same engine: a copy of it elsewhere will do, another engine or a config that is not known refuses the run,
// and --no-containers lifts that.
func TestRunsRmTiesTheConfigToTheRunsEngine(t *testing.T) {
	w := newRmWorld(t)
	project := rmProject(t, "slotbook")
	ran := sandboxConfig(t, "unix:///run/es.sock")
	dir := w.add(t, project, rmRun{id: rmA, ws: "es", config: ran})
	copyOf := sandboxConfig(t, "unix:///run/es.sock")
	other := sandboxConfig(t, "unix:///run/other.sock")
	w.add(t, project, rmRun{id: rmB, ws: "es"}) // no config recorded
	clone := rmClone(t, "")
	w.add(t, clone, rmRun{id: rmC, ws: "es", config: ran, disposable: true})
	before := rmTree(t, project, filepath.Dir(clone), w.cfg)
	for lvl, id := range map[string]string{"run": rmA, "clone": rmC} {
		code, out, errOut := ygg(t, "run", "rm", id, "--level", lvl, "--dry-run", "--config", other)
		if code != ExitRefused {
			t.Errorf("%s on another engine: exit %d, want 2:\n%s%s", lvl, code, out, errOut)
		}
		wants(t, "the output", out, "unix:///run/other.sock", "unix:///run/es.sock", "--config "+ran, "--no-containers")
		if code, out, errOut := ygg(t, "run", "rm", id, "--level", lvl, "--dry-run", "--config", copyOf); code != ExitDone {
			t.Errorf("%s on the same engine through another file: exit %d, want 0:\n%s%s", lvl, code, out, errOut)
		}
	}
	code, out, errOut := ygg(t, "run", "rm", rmA, "--dry-run", "--no-containers")
	if code != ExitDone {
		t.Errorf("--no-containers: exit %d, want 0:\n%s%s", code, out, errOut)
	}
	if err := os.Remove(ran); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = ygg(t, "run", "rm", rmA, "--dry-run", "--config", copyOf)
	if code != ExitRefused {
		t.Errorf("the recorded config is gone: exit %d, want 2:\n%s%s", code, out, errOut)
	}
	wants(t, "the output", out, ran, "--no-containers")
	code, out, errOut = ygg(t, "run", "rm", rmB, "--dry-run", "--config", copyOf)
	if code != ExitRefused {
		t.Errorf("no config recorded: exit %d, want 2:\n%s%s", code, out, errOut)
	}
	wants(t, "the output", out, "records no config", "--no-containers")
	rmSame(t, "a dry run", before, rmTree(t, project, filepath.Dir(clone), w.cfg))
	if gone(t, dir) {
		t.Error("the run went")
	}
}

// serial: sets YGG_HOME and changes the process's folder.
func TestRunsRmNeedsASandboxConfigOrNoContainers(t *testing.T) {
	w := newRmWorld(t)
	t.Chdir(t.TempDir()) // no factory.yaml here
	project := rmClone(t, "")
	dir := w.add(t, project, rmRun{id: rmA, ws: "es", disposable: true})
	bad := filepath.Join(t.TempDir(), "factory.yaml")
	rmWrite(t, bad, "roles: [ this is not a factory\n")
	before := rmTree(t, filepath.Dir(project), w.cfg)
	for name, c := range map[string]struct {
		args  []string
		words []string
	}{
		"no factory.yaml here":            {[]string{"--apply"}, nil},
		"no factory.yaml here, clone":     {[]string{"--level", "clone", "--apply"}, nil},
		"a dry run with no factory.yaml":  {[]string{"--dry-run"}, nil},
		"a config with no sandbox":        {[]string{"--apply", "--config", noConfig(t)}, []string{"no sandbox section"}},
		"a config that does not load":     {[]string{"--apply", "--config", bad}, []string{"--level forget"}},
		"a --config that is not there":    {[]string{"--apply", "--config", filepath.Join(t.TempDir(), "factory.yaml")}, []string{"--level forget"}},
		"--no-containers with a --config": {[]string{"--apply", "--no-containers", "--config", noConfig(t)}, nil},
	} {
		args := append([]string{"run", "rm", rmA}, c.args...)
		code, out, errOut := ygg(t, args...)
		if code != ExitRefused {
			t.Errorf("%s: exit %d, want 2:\n%s%s", name, code, out, errOut)
			continue
		}
		wants(t, name, errOut, append([]string{"--config", "--no-containers"}, c.words...)...)
		rmSame(t, name, before, rmTree(t, filepath.Dir(project), w.cfg))
	}
	code, out, errOut := ygg(t, "run", "rm", rmA, "--level", "forget", "--apply")
	if code != ExitDone || w.held(t, dir) || gone(t, dir) {
		t.Errorf("forget needs no config: exit %d, in the index %v, folder gone %v:\n%s%s", code, w.held(t, dir), gone(t, dir), out, errOut)
	}
}

// Without --config the config that the run recorded names the engine, as for ygg run approve and resume, from any folder.
// serial: sets YGG_HOME and PATH, and changes the process's folder.
func TestRunsRmFindsTheConfigOfTheRun(t *testing.T) {
	log := stubEngine(t)
	w := newRmWorld(t)
	_, plain := project(t, "script.yaml", "")
	config := withSandbox(t, plain)
	project := rmProject(t, "slotbook")
	dir := w.add(t, project, rmRun{id: rmA, ws: "es", config: config})
	other := sandboxConfig(t, "unix:///run/other.sock")
	w.add(t, project, rmRun{id: rmB, ws: "es", config: other})
	lost := filepath.Join(t.TempDir(), "factory.yaml")
	w.add(t, project, rmRun{id: rmC, ws: "es", config: lost})

	here := t.TempDir()
	t.Chdir(here)
	before := rmTree(t, project, w.cfg)
	for name, c := range map[string]struct {
		args  []string
		code  int
		words []string
	}{
		"by its id":                {[]string{rmA}, ExitDone, []string{config}},
		"with its project":         {[]string{rmA, "--project", project}, ExitDone, []string{config}},
		"selected":                 {[]string{"--project", project, "--skip-refused"}, ExitDone, []string{"run " + rmA, "run " + rmB}},
		"one of another engine":    {[]string{rmA, rmB}, ExitRefused, []string{config, "unix:///run/other.sock", "--config " + other}},
		"one whose config is gone": {[]string{rmC}, ExitRefused, []string{lost, "no factory.yaml here", "--no-containers"}},
		"with --no-containers":     {[]string{rmC, "--no-containers"}, ExitDone, []string{"not cleaned"}},
	} {
		code, out, errOut := ygg(t, append([]string{"run", "rm", "--dry-run"}, c.args...)...)
		if code != c.code {
			t.Errorf("%s: exit %d, want %d:\n%s%s", name, code, c.code, out, errOut)
		}
		wants(t, name, out+errOut, c.words...)
	}
	rmSame(t, "a dry run", before, rmTree(t, project, w.cfg))

	rmWrite(t, filepath.Join(here, "factory.yaml"), "roles: [ this is not a factory\n") // the run's own comes first
	stubSays(t, log, "left", leftoverJSON(rmA, "repos/app", "ygg-p1"))
	code, out, errOut := ygg(t, "run", "rm", rmA, "--apply")
	if code != ExitDone || !gone(t, dir) {
		t.Fatalf("exit %d, gone %v:\n%s%s", code, gone(t, dir), out, errOut)
	}
	if got, _ := os.ReadFile(log); !strings.Contains(string(got), "podman rm -f -v -t 2 --depend c1") {
		t.Errorf("the run's leftover container was not stopped:\n%s", got)
	}
}

// A config inside a project is taken only as the run knew it: a session of a run may have changed it.
// serial: sets YGG_HOME, and changes the process's folder.
func TestRunsRmTakesNoChangedConfigOfAProject(t *testing.T) {
	w := newRmWorld(t)
	t.Chdir(t.TempDir())
	project := rmClone(t, "")
	config := filepath.Join(project, "factory.yaml")
	b, err := os.ReadFile(sandboxConfig(t, "unix:///run/es.sock"))
	if err != nil {
		t.Fatal(err)
	}
	rmWrite(t, config, string(b))
	w.add(t, project, rmRun{id: rmA, ws: "es", config: config}) // no hash recorded, so its bytes are not known to be the run's
	code, out, errOut := ygg(t, "run", "rm", rmA, "--dry-run")
	if code != ExitRefused {
		t.Errorf("exit %d, want 2:\n%s%s", code, out, errOut)
	}
	wants(t, "the refusal", errOut, config, "--config", "--no-containers")
}

// serial: sets YGG_HOME and the command's clock.
func TestRunsRmOlderThanIsStrictlyOlder(t *testing.T) {
	w := newRmWorld(t)
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	was := runsNow
	runsNow = func() time.Time { return now }
	defer func() { runsNow = was }()
	project := rmProject(t, "slotbook")
	w.add(t, project, rmRun{id: rmA, ws: "es", updated: now.Add(-48 * time.Hour)})
	w.add(t, project, rmRun{id: rmB, ws: "es", updated: now.Add(-48*time.Hour - time.Second)})
	code, out, errOut := ygg(t, "run", "rm", "--older-than", "48h", "--dry-run", "--no-containers")
	if code != ExitDone || strings.Join(planned(out), " ") != rmB {
		t.Errorf("exit %d, selected %q, want only %s (a run exactly 48h old is not older than 48h):\n%s%s", code, planned(out), rmB, out, errOut)
	}
}

// serial: sets YGG_HOME.
func TestRunsRmEscapesWhatItPrints(t *testing.T) {
	w := newRmWorld(t)
	forged := "es\nrun " + rmB + " (/x), level run: ok, 0 B\x1b[2J"
	project := rmProject(t, forged)
	w.add(t, project, rmRun{id: rmA, ws: "es"})
	for _, args := range [][]string{
		{"run", "rm", rmA, "--dry-run", "--no-containers"},
		{"run", "rm", rmA, "bad\x1bid", "--dry-run", "--no-containers"},
		{"run", "rm", rmA, "--apply", "--no-containers"},
	} {
		_, out, errOut := ygg(t, args...)
		all := out + errOut
		if strings.Contains(all, "\x1b") {
			t.Errorf("%v: an ESC reached the terminal:\n%q", args, all)
		}
		for _, l := range strings.Split(all, "\n") {
			if strings.HasPrefix(l, "run "+rmB) || strings.HasPrefix(l, " (/x)") || strings.HasPrefix(l, "run "+rmA+" (/x)") {
				t.Errorf("%v: a forged line %q:\n%s", args, l, all)
			}
		}
		wants(t, fmt.Sprint(args), all, `\n`)
	}
}

// serial: sets YGG_HOME.
func TestRunsRmPlanShowsTheShownName(t *testing.T) {
	w := newRmWorld(t)
	project := rmProject(t, "slotbook")
	a := w.add(t, project, rmRun{id: rmA, ws: "es", updated: time.Now().Add(-48 * time.Hour)})
	b := w.add(t, project, rmRun{id: rmB, ws: "es", updated: time.Now().Add(-48 * time.Hour)})
	rmWrite(t, filepath.Join(a, "run.json"), `{"schema":"ygg.run/v3","id":"`+rmA+`","status":"done","name":"Shiny run"}`)
	rmWrite(t, filepath.Join(b, "run.json"), `{not json`)

	code, out, errOut := ygg(t, "run", "rm", rmA, rmB, "--dry-run", "--no-containers")
	if code == ExitDone {
		t.Fatalf("exit %d: the unreadable run should be refused, as before:\n%s%s", code, out, errOut)
	}
	if !strings.Contains(out, "run "+rmA+" Shiny run ("+project+"), level run: ok") {
		t.Errorf("the plan line of %s carries no name:\n%s", rmA, out)
	}
	if !strings.Contains(out, "run "+rmB+", level run: refused") {
		t.Errorf("the plan line of %s is not its id alone:\n%s", rmB, out)
	}
}
