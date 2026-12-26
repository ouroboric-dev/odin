package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// bare gives the folder dir the records of run id, which the run index does not hold, and returns their folder.
func bare(t *testing.T, dir, id string) string {
	t.Helper()
	records := run.Dir(dir, id)
	rmWrite(t, filepath.Join(records, "run.json"), `{"schema":"ygg.run/v3","id":"`+id+`","status":"running"}`)
	rmWrite(t, filepath.Join(records, "lock"), "")
	rmWrite(t, run.RunsLock(dir), "")
	return records
}

// The labels of a container name the run's id alone, so a run that is live in one of the two places of its id keeps
// the containers of that id, whichever of them is cleaned.
//
// serial: sets YGG_HOME and PATH.
func TestALiveRunOfTheSameIDKeepsItsContainers(t *testing.T) {
	for name, c := range map[string]struct {
		// other makes the other run of that id and returns the lock that its ygg holds.
		other func(t *testing.T, w *copyWorld) string
		id    string
		args  func(w *copyWorld) []string
	}{
		"run rm in place with a live copy": {func(t *testing.T, w *copyWorld) string {
			return filepath.Join(bare(t, copied(t, w.work, w.q, rmB), rmB), "lock")
		}, rmB, func(w *copyWorld) []string {
			return []string{"run", "rm", rmB, "--project", w.p, "--config", w.config, "--apply"}
		}},
		"run rm in place with a ygg in the copy": {func(t *testing.T, w *copyWorld) string {
			dir := copied(t, w.work, w.q, rmB)
			bare(t, dir, rmB)
			return run.RunsLock(dir)
		}, rmB, func(w *copyWorld) []string {
			return []string{"run", "rm", rmB, "--project", w.p, "--config", w.config, "--apply"}
		}},
		"run rm of a copy with a live run in place": {func(t *testing.T, w *copyWorld) string {
			return filepath.Join(bare(t, w.p, rmA), "lock")
		}, rmA, func(w *copyWorld) []string {
			return []string{"run", "rm", rmA, "--project", filepath.Dir(filepath.Dir(filepath.Dir(w.dirs[rmA]))), "--config", w.config, "--apply", "--discard-unpushed"}
		}},
		"run clean --workspace": {func(t *testing.T, w *copyWorld) string {
			return filepath.Join(bare(t, copied(t, w.work, w.q, rmB), rmB), "lock")
		}, rmB, func(*copyWorld) []string { return []string{"run", "clean", "--workspace", "unassigned", "--apply"} }},
		"run clean --project": {func(t *testing.T, w *copyWorld) string {
			return filepath.Join(bare(t, copied(t, w.work, w.q, rmB), rmB), "lock")
		}, rmB, func(w *copyWorld) []string {
			return []string{"run", "clean", "--project", w.p, "--config", w.config, "--apply"}
		}},
		"run clean --project of a copy with a live run in another project": {func(t *testing.T, w *copyWorld) string {
			bare(t, copied(t, w.work, w.q, rmB), rmB)
			return filepath.Join(w.dirs[rmB], "lock")
		}, rmB, func(w *copyWorld) []string {
			return []string{"run", "clean", "--project", w.q, "--config", w.config, "--apply"}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, live := range []bool{true, false} {
				log := stubEngine(t)
				w := newCopyWorld(t)
				release, err := lock.Take(c.other(t, w))
				if err != nil {
					t.Fatal(err)
				}
				if live {
					defer release()
				} else {
					release()
				}
				stubSays(t, log, "left", leftoverJSON(c.id, "repos/app", "ygg-p1"))
				stubSays(t, log, "pods", podJSON(podOf(c.id)))
				code, out, errOut := ygg(t, c.args(w)...)
				if code != ExitDone {
					t.Fatalf("live %v: exit %d:\n%s%s", live, code, out, errOut)
				}
				calls := engineCalls(t, log)
				if live && calls != "" {
					t.Errorf("the containers of a live run went:\n%s\n%s%s", calls, out, errOut)
				}
				if live && !strings.Contains(out, c.id) {
					t.Errorf("nothing says what was left alone:\n%s", out)
				}
				if !live && (!strings.Contains(calls, "podman rm") || !strings.Contains(calls, "podman pod rm")) {
					t.Errorf("the containers of an ended run stay:\n%s\n%s%s", calls, out, errOut)
				}
			}
		})
	}
}

// Without the run index nobody can tell whether a run of that id is live in another project.
//
// serial: sets YGG_HOME and PATH.
func TestAnIndexThatCannotBeReadKeepsTheContainers(t *testing.T) {
	log := stubEngine(t)
	w := newCopyWorld(t)
	file := filepath.Join(w.cfg, "ygg", "index.jsonl")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0o755); err != nil {
		t.Fatal(err)
	}
	stubSays(t, log, "left", leftoverJSON(rmB, "repos/app", "ygg-p1"))
	code, out, errOut := ygg(t, "run", "clean", "--project", w.p, "--config", w.config, "--apply")
	if code != ExitRefused || !strings.Contains(errOut, "index.jsonl") {
		t.Errorf("exit %d, want a refusal that names the index:\n%s%s", code, out, errOut)
	}
	if calls := engineCalls(t, log); calls != "" {
		t.Errorf("containers that may be of a live run went:\n%s", calls)
	}
}

// Of a copy that cannot be read nobody can tell whether its run is live.
//
// serial: sets YGG_HOME and PATH.
func TestACopyThatCannotBeReadKeepsTheContainersOfItsID(t *testing.T) {
	log := stubEngine(t)
	w := newCopyWorld(t)
	rmWrite(t, filepath.Join(runcopy.Root(w.work, rmB), runcopy.File), "{")
	stubSays(t, log, "left", leftoverJSON(rmB, "repos/app", "ygg-p1"))
	code, out, errOut := ygg(t, "run", "clean", "--project", w.p, "--config", w.config, "--apply")
	said := "" // the refusal, and not the warning before it
	for line := range strings.Lines(errOut) {
		if strings.HasPrefix(line, "ygg run clean: ") {
			said += line
		}
	}
	if code != ExitRefused || !strings.Contains(said, runcopy.File) || !strings.Contains(said, rmB) {
		t.Errorf("run clean: exit %d, want a refusal that names %s:\n%s%s", code, runcopy.File, out, errOut)
	}
	code, out, errOut = ygg(t, "run", "rm", rmB, "--project", w.p, "--config", w.config, "--apply")
	if code != ExitDone || !strings.Contains(out, "cannot tell whether a ygg works on run "+rmB) {
		t.Errorf("run rm: exit %d:\n%s%s", code, out, errOut)
	}
	if calls := engineCalls(t, log); calls != "" {
		t.Errorf("containers that may be of a live run went:\n%s", calls)
	}
}

func TestOneLockOfTwoIsEnough(t *testing.T) {
	t.Parallel()
	first, second := t.TempDir(), t.TempDir()
	for _, dir := range []string{first, second} {
		release, err := lock.Take(filepath.Join(dir, "lock"))
		if err != nil {
			t.Fatal(err)
		}
		if held, known := anyLocked([]string{first, second}); !held || !known {
			t.Errorf("with the lock of %s held: held %v, known %v", dir, held, known)
		}
		release()
	}
	if held, known := anyLocked([]string{first, second}); held || !known {
		t.Errorf("with none held: held %v, known %v", held, known)
	}
}

// A view that lists an id twice says where each is.
//
// serial: sets YGG_HOME and PATH.
func TestAnIDThatIsThereTwice(t *testing.T) {
	w := newCopyWorld(t)
	twin := copied(t, w.work, w.p, rmB)
	for dir, title := range map[string]string{w.p: "in place", twin: "in the copy", filepath.Dir(filepath.Dir(filepath.Dir(w.dirs[rmC]))): "alone"} {
		id := rmB
		if title == "alone" {
			id = rmC
		}
		st := &run.State{ID: id, Status: run.StatusStopped, Mode: gungnir.ModeKeyPoints, Loops: map[string]*run.LoopRecord{}, Features: []schema.FeatureRecord{
			{Feature: schema.Feature{ID: "g-T1", Title: title, Layer: "repos/app"}, Status: schema.TaskTodo}}}
		if err := os.MkdirAll(run.Dir(dir, id), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := st.Save(run.Dir(dir, id)); err != nil {
			t.Fatal(err)
		}
		rmWrite(t, filepath.Join(run.Dir(dir, id), "ledger.jsonl"), "")
	}
	put(t, filepath.Join(w.p, "umbrella.yaml"), backlogUmbrella+"root: true\n")
	list := filepath.Join(t.TempDir(), "projects.yaml")
	put(t, list, "projects:\n  - "+w.p+"\n")
	// each finds one line with the id and each of words.
	each := func(what, out string, words ...string) {
		t.Helper()
		for _, word := range words {
			n := 0
			for line := range strings.Lines(out) {
				if strings.Contains(line, rmB) && strings.HasSuffix(strings.TrimSpace(line), word) {
					n++
				}
			}
			if n != 1 {
				t.Errorf("%s: %d lines of %s end with %q, want one:\n%s", what, n, rmB, word, out)
			}
		}
		for line := range strings.Lines(out) {
			if strings.Contains(line, rmC) && strings.Contains(line, w.work) {
				t.Errorf("%s: a run that is there once has a folder: %s", what, line)
			}
		}
	}
	for _, args := range [][]string{{"--project", w.p}, {"--all", "--projects", list}} {
		code, out, errOut := ygg(t, append([]string{"view", "board"}, args...)...)
		if code != ExitDone {
			t.Fatalf("view board: exit %d:\n%s%s", code, out, errOut)
		}
		each("view board", out, "(in "+w.p+")", "(in "+twin+")")
		wants(t, "view board", out, "in place  "+rmB, "in the copy  "+rmB)
	}
	code, out, errOut := ygg(t, "view", "metrics", rmA+".."+rmC, "--project", w.p)
	if code != ExitDone {
		t.Fatalf("view metrics: exit %d:\n%s%s", code, out, errOut)
	}
	each("view metrics", out, "(in "+w.p+")", "(in "+twin+")")

	_, stop := graphServing(t, "graph", "--config", noConfig(t), "--project", w.p)
	_, errOut = stop()
	wants(t, "graph", errOut, "run "+rmB, "in place", w.p, twin)
	if strings.Contains(errOut, rmC) {
		t.Errorf("graph names a run that is there once:\n%s", errOut)
	}
}
