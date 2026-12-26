package engine

import (
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/leaf"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A task that is given up takes its own work off the leaf's main, and never a commit that is not the task's.

// givenUpAfterItsLand is a run whose only task lands, is refused by the acceptance checks of its pointer move, and then gives
// up in its loop. before is what a person does while the checks of the loop run, so before the land, and after while the
// acceptance checks do: shell commands in the leaf's folder, each done once.
func givenUpAfterItsLand(t *testing.T, before, after string, lands bool, change ...func(lead *realmFiles, steps *string)) *run.Run {
	t.Helper()
	shape := strings.Replace(taskShape, "realm: leaf, role: implementer, input:", "realm: leaf, role: implementer, attempts: 2, input:", 1)
	shape = strings.Replace(shape, "      - { id: move, kind: pointer, realm: leaf }\n", "      - { id: move, kind: pointer, realm: leaf, acceptance: [accept], back_to: implement }\n", 1)
	shape = strings.Replace(shape, "id: land, kind: merge, realm: leaf", "id: land, kind: merge, realm: leaf, back_to: implement", 1)
	lead := recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt.")
	person := func(when, commands string) string {
		if commands == "" {
			return "false"
		}
		dir := t.TempDir()
		script := filepath.Join(dir, when+".sh")
		text := "[ -e " + dir + "/done ] && exit 1\ntouch " + dir + "/done\n[ ! -d repos/web ] || cd repos/web\n" + commands + "\nexit 1\n"
		if err := os.WriteFile(script, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return "sh " + script
	}
	lead.pack = strings.Replace(lead.pack, "checks:\n", "checks:\n  accept: [sh, -c, \""+person("after", after)+"\"]\n", 1)
	lead.pack = strings.Replace(lead.pack, "test -f web.txt", person("before", before)+"; test -f web.txt", 1)
	script := "steps:\n  p-t001-implement:\n" + writesWeb("done") + removesWeb + strings.Repeat(idleStep, 6)
	if !lands {
		script = "steps:\n  p-t001-implement:\n" + strings.Repeat(idleStep, 6)
	}
	for _, f := range change {
		f(&lead, &script)
	}
	r := startRealms(t, realmsSetup{mode: "unattended", nodes: shape, script: withPlan(planOf(taskOf("p-T001", "repos/web", "S")), script), realms: []realmFiles{lead},
		leaves: map[string]string{"repos/web": "midgard-react"}})
	return r
}

// landsOf counts the lands that the ledger of r tells of.
func landsOf(t *testing.T, r *run.Run) int {
	t.Helper()
	n := 0
	for _, e := range eventsNamed(t, r, gungnir.EventNodeFinished) {
		if e.Result == "merged into main" {
			n++
		}
	}
	return n
}

// removesWeb and writesWeb are steps of an implementer.
const removesWeb = "    - actions: [ { remove: web.txt } ]\n      result: { status: ok, summary: removed web.txt, output: '{\"summary\": \"done\"}' }\n"

func writesWeb(text string) string {
	return "    - actions: [ { write: { path: web.txt, content: \"" + text + "\\n\" } } ]\n      result: { status: ok, summary: wrote web.txt, output: '{\"summary\": \"done\"}' }\n"
}

const personCommits = `git -c user.name=p -c user.email=p@example.test commit-tree -p main -m 'by a person' main^{tree} | xargs git update-ref refs/heads/main`

func TestATaskGivenUpNeverDropsAnothersCommit(t *testing.T) {
	t.Parallel()
	r := givenUpAfterItsLand(t, "", personCommits, true)
	out, err := Advance(bg, r)
	if err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() = %+v, %v; want the run stopped for a person", out, err)
	}
	web, _ := r.Leaf("repos/web")
	main, _ := web.Rev(bg, "main")
	theirs := git1(t, web.Dir(), "log", "-1", "--format=%h %s", "main")
	if !strings.HasSuffix(theirs, "by a person") {
		t.Fatalf("main is at %q, want the person's commit", theirs)
	}
	landed := r.State.Leaves["repos/web"].Landed
	for _, want := range []string{theirs, landed[:7] + " ", main, "repos/web", "resume the run"} {
		if !strings.Contains(r.State.Error, want) {
			t.Errorf("the run says %q; want it to name %q", r.State.Error, want)
		}
	}
	if refs := git1(t, web.Dir(), "for-each-ref", "refs/ygg/"+r.State.ID+"/blocked"); refs != "" || r.State.Features[0].Status == schema.TaskBlocked {
		t.Errorf("the stop changed something: refs %q, task %s", refs, r.State.Features[0].Status)
	}
	// It stops again while the commit is there, and goes on once a person has moved main back.
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusFailed {
		t.Fatalf("Advance() again = %+v, %v", out, err)
	}
	if now, _ := web.Rev(bg, "main"); now != main {
		t.Error("main moved")
	}
	git1(t, web.Dir(), "update-ref", "refs/heads/main", landed)
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone || r.State.Features[0].Status != schema.TaskBlocked {
		t.Fatalf("Advance() after main went back = %+v, %v (task %s)", out, err, r.State.Features[0].Status)
	}
	if now, _ := web.Rev(bg, "main"); now != r.State.Leaves["repos/web"].Base {
		t.Errorf("main is at %s, want it where the task found it", now)
	}
}

// What came to main before the task's first land is kept there, and no person is asked.
func TestATaskGivenUpKeepsWhatWasOnMainBeforeItsLand(t *testing.T) {
	t.Parallel()
	for name, lands := range map[string]bool{"a task that landed": true, "a task that landed nothing": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := givenUpAfterItsLand(t, personCommits, "", lands)
			if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone || r.State.Features[0].Status != schema.TaskBlocked {
				t.Fatalf("Advance() = %+v, %v (task %s); want the task given up", out, err, r.State.Features[0].Status)
			}
			if got := landsOf(t, r) != 0; got != lands {
				t.Fatalf("landed: %v, want %v", got, lands)
			}
			if got := r.State.Leaves["repos/web"].Landed; got != "" {
				t.Errorf("Landed = %s after the task was taken back, want none, as before its land", got)
			}
			web, _ := r.Leaf("repos/web")
			if got := git1(t, web.Dir(), "log", "--format=%s", r.State.Leaves["repos/web"].Base+"..main"); got != "by a person" {
				t.Errorf("main holds %q after the task, want the person's commit alone", got)
			}
		})
	}
}

// Taking a task back takes its land out of the leaf's record too: Landed is again what the last land before the task left,
// whether the task landed something, landed nothing new, or did not land.
func TestLandedGoesBackWithTheTask(t *testing.T) {
	t.Parallel()
	r := initRun(t, galleryLeaves)
	wantDone(t, r)
	api, err := r.Leaf("repos/api")
	if err != nil {
		t.Fatal(err)
	}
	earlier := git1(t, api.Dir(), "rev-parse", "main")
	rec := r.State.Leaves["repos/api"]
	rec.Landed = earlier // a land of an earlier task, after which a person's commit came to main
	r.State.Leaves["repos/api"] = rec
	commit := func(message string) string {
		git1(t, api.Dir(), "-c", "user.name=p", "-c", "user.email=p@example.test", "commit", "-q", "--allow-empty", "-m", message)
		return git1(t, api.Dir(), "rev-parse", "HEAD")
	}
	person := commit("by a person")
	git1(t, api.Dir(), "update-ref", "refs/heads/main", person)
	work := commit("by the task")
	n := schema.Node{Repo: "repos/api", Task: "gallery-t001"}
	r.State.Position = 0 // at the task
	for _, merged := range []string{work, person, ""} {
		r.State.Features = []schema.FeatureRecord{{Feature: schema.Feature{ID: "gallery-T001", Layer: "repos/api"}, Status: schema.TaskTodo}}
		stale := r.State.Leaves["repos/api"]
		stale.TaskLands = []run.TaskLand{{Base: earlier, Head: person}} // of a task that is done
		r.State.Leaves["repos/api"] = stale
		if err := startTask(bg, r, []schema.Node{n}); err != nil {
			t.Fatal(err)
		}
		if merged != "" { // what land records
			rec := r.State.Leaves["repos/api"]
			if err := recordLand(bg, api, &rec, person, merged); err != nil {
				t.Fatal(err)
			}
			git1(t, api.Dir(), "update-ref", "refs/heads/main", merged)
			rec.Checkpoint, rec.Landed = merged, merged
			r.State.Leaves["repos/api"] = rec
		}
		if _, err := putTaskBack(bg, r, n, "blocked"); err != nil {
			t.Fatal(err)
		}
		if got := r.State.Leaves["repos/api"]; got.Landed != earlier || got.LandedBefore != nil {
			t.Errorf("after a land of %q, Landed = %s (%v), want %s, what it was before the task", merged, got.Landed, got.LandedBefore, earlier)
		}
		if main := git1(t, api.Dir(), "rev-parse", "main"); main != person {
			t.Errorf("after a land of %q, main is at %s, want the person's commit %s", merged, main, person)
		}
	}
}

// lab is a leaf with commits by name, and what became of a task that started when main was at "start".
type lab struct {
	t   *testing.T
	r   *run.Run
	l   *leaf.Leaf
	ids map[string]string
	rec run.LeafRecord
}

// newLab makes, on start: t1, then t2, the task's; p, then q, a person's; tp, a merge of p into t1; pt, a merge of t1 into p.
// Each commit adds a file of its own, and a merge holds those of both. The rest are what a person makes of the task's work:
// t1r is t1 rebased onto p, t2r a merge of t2 into it, t1m is t1 with another message and t1c with another content. e and
// pe are empty commits, the task's and a person's.
func newLab(t *testing.T) *lab {
	t.Helper()
	r := initRun(t, galleryLeaves)
	wantDone(t, r)
	l, err := r.Leaf("repos/api")
	if err != nil {
		t.Fatal(err)
	}
	b := &lab{t: t, r: r, l: l, ids: map[string]string{"": "", "start": git1(t, l.Dir(), "rev-parse", "main")}}
	trees := map[string]map[string]string{"start": {}}
	owns := map[string][2]string{"t1r": {"t1.txt", "t1"}, "t1m": {"t1.txt", "t1"}, "t1c": {"t1.txt", "other"}, "e": {"start.txt", ""}, "pe": {"start.txt", ""}}
	for _, c := range [][]string{{"t1", "start"}, {"t2", "t1"}, {"p", "start"}, {"q", "p"}, {"tp", "t1", "p"}, {"tp2", "tp"}, {"pt", "p", "t1"}, {"after", "t1"}, {"p2", "start"},
		{"t1r", "p"}, {"t2r", "t1r", "t2"}, {"t1m", "start"}, {"t1c", "start"}, {"e", "start"}, {"pe", "start"}} {
		args := []string{"-c", "user.name=p", "-c", "user.email=p@example.test", "commit-tree", "-m", "commit " + c[0]}
		for _, parent := range c[1:] {
			args = append(args, "-p", b.ids[parent])
		}
		files := map[string]string{}
		for _, parent := range c[1:] {
			maps.Copy(files, trees[parent])
		}
		if own, ok := owns[c[0]]; ok {
			files[own[0]] = own[1]
		} else if len(c) == 2 {
			files[c[0]+".txt"] = c[0]
		}
		trees[c[0]] = files
		b.ids[c[0]] = git1(t, l.Dir(), append(args, labTree(t, l.Dir(), files))...)
	}
	before := ""
	b.rec = run.LeafRecord{TaskBase: b.ids["start"], Checkpoint: b.ids["start"], LandedBefore: &before}
	return b
}

// labTree is the tree of start with files, by name; one with no text is left out.
func labTree(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	in := func(stdin string, args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	list := git1(t, dir, "ls-tree", "main") + "\n"
	for name, text := range files {
		if text != "" {
			list += "100644 blob " + in(text+"\n", "hash-object", "-w", "--stdin") + "\t" + name + "\n"
		}
	}
	return in(list, "mktree")
}

func (b *lab) land(work, base, head string) {
	b.t.Helper()
	b.rec.Checkpoint = b.ids[work]
	if err := settleLands(bg, b.l, &b.rec, b.ids[base]); err != nil {
		b.t.Fatal(err)
	}
	if err := recordLand(bg, b.l, &b.rec, b.ids[base], b.ids[head]); err != nil {
		b.t.Fatal(err)
	}
}

func TestWhereMainGoesWhenATaskIsTakenBack(t *testing.T) {
	t.Parallel()
	const stop = "a stop"
	for name, c := range map[string]struct {
		lands      [][3]string // each the task's work, what main was, and the head that lands
		main, want string
	}{
		"no land":                                 {nil, "start", "start"},
		"no land, and a person's commit":          {nil, "p", "p"},
		"one land":                                {[][3]string{{"t1", "start", "t1"}}, "t1", "start"},
		"two lands":                               {[][3]string{{"t1", "start", "t1"}, {"t2", "t1", "t2"}}, "t2", "start"},
		"the first of two, once more":             {[][3]string{{"t1", "start", "t1"}, {"t1", "t1", "t1"}, {"t2", "t1", "t2"}}, "t2", "start"},
		"a land that did not move main":           {[][3]string{{"t1", "start", "t1"}}, "start", "start"},
		"a land that did not, then one that did":  {[][3]string{{"t1", "start", "t1"}, {"t2", "start", "t2"}}, "t2", "start"},
		"a person's commit before the land":       {[][3]string{{"t1", "p", "tp"}}, "tp", "p"},
		"a person's commit after the land":        {[][3]string{{"t1", "start", "t1"}}, "after", stop},
		"a person's commit between two lands":     {[][3]string{{"t1", "start", "t1"}, {"t2", "after", "t2"}}, "t2", stop},
		"the second land taken off by a person":   {[][3]string{{"t1", "start", "t1"}, {"t2", "t1", "t2"}}, "t1", "start"},
		"all lands taken off by a person":         {[][3]string{{"t1", "start", "t1"}, {"t2", "t1", "t2"}}, "p2", "p2"},
		"the work that a person merged":           {[][3]string{{"t1", "pt", "pt"}}, "pt", stop},
		"the work that a person moved main to":    {[][3]string{{"t1", "t1", "t1"}}, "t1", stop},
		"a land with no work of the task":         {[][3]string{{"start", "p", "p"}}, "p", "p"},
		"the land rebased by a person":            {[][3]string{{"t1", "start", "t1"}}, "t1r", stop},
		"its message amended by a person":         {[][3]string{{"t1", "start", "t1"}}, "t1m", stop},
		"rebased, then a second land":             {[][3]string{{"t1", "start", "t1"}, {"t2", "t1r", "t2r"}}, "t2r", stop},
		"its content amended, which is not seen":  {[][3]string{{"t1", "start", "t1"}}, "t1c", "t1c"},
		"an empty commit, and a person's":         {[][3]string{{"e", "start", "e"}}, "pe", "pe"},
		"two lands taken off, then the same work": {[][3]string{{"t1", "start", "t1"}, {"t2", "t1", "t2"}, {"t1m", "start", "t1m"}}, "t1m", "start"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newLab(t)
			for _, l := range c.lands {
				b.land(l[0], l[1], l[2])
			}
			got, err := mainBefore(bg, b.l, "repos/api", b.rec, b.ids[c.main])
			var stopped *nodeFailure
			if c.want == stop {
				if !errors.As(err, &stopped) {
					t.Fatalf("main goes to %q, %v; want a stop for a person", got, err)
				}
				return
			}
			if err != nil || got != b.ids[c.want] {
				t.Errorf("main goes to %q, %v; want %s, at %s", got, err, c.want, b.ids[c.want])
			}
		})
	}
}

// Main that moved since it was read stays where it is.
func TestMainMovesOnlyFromWhereItWasRead(t *testing.T) {
	t.Parallel()
	b := newLab(t)
	git1(t, b.l.Dir(), "update-ref", "refs/heads/main", b.ids["after"])
	if err := moveMain(bg, b.l, b.ids["start"], b.ids["t1"]); err == nil {
		t.Error("main was moved from a commit where it is not")
	}
	if got := git1(t, b.l.Dir(), "rev-parse", "main"); got != b.ids["after"] {
		t.Errorf("main is at %s", got)
	}
}

// The land is in run.json before main moves, whatever is saved after it.
func TestALandIsSavedBeforeMainMoves(t *testing.T) {
	t.Parallel()
	b := newLab(t)
	b.rec.Checkpoint = b.ids["t1"]
	if err := saveLand(bg, b.r, b.l, "repos/api", &b.rec, b.ids["start"], b.ids["t1"]); err != nil {
		t.Fatal(err)
	}
	s, err := run.LoadStateToRead(b.r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []run.TaskLand{{Base: b.ids["start"], Head: b.ids["t1"]}}
	if got := s.Leaves["repos/api"].TaskLands; !slices.Equal(got, want) {
		t.Errorf("run.json holds the lands %+v, want %+v", got, want)
	}
}

// The stop lists the task's commits, and those that are not, and never tells a person to take one of their own off main.
func TestTheStopTellsTheTasksCommitsFromTheOthers(t *testing.T) {
	t.Parallel()
	b := newLab(t)
	b.land("t1", "p", "tp")
	b.land("tp2", "q", "tp2")
	main := git1(t, b.l.Dir(), "-c", "user.name=p", "-c", "user.email=p@example.test", "commit-tree", "-m", "commit last", "-p", b.ids["tp"], b.ids["start"]+"^{tree}")
	_, err := mainBefore(bg, b.l, "repos/api", b.rec, main)
	if err == nil {
		t.Fatal("no stop")
	}
	tasks, others, _ := strings.Cut(err.Error(), "The other commits")
	for text, wants := range map[string][]string{tasks: {"commit tp", "commit t1"}, others: {"commit p", "commit last"}} {
		for _, want := range wants {
			if !strings.Contains(text, want+"\n") {
				t.Errorf("the stop says %q; want %q in %q", err, want, text)
			}
		}
	}
	for _, want := range []string{"with git rebase or git reset", "after a git revert they are still there"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the stop says %q; want %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "given up") { // it may be disputed
		t.Errorf("the stop says %q", err)
	}
	if strings.Contains(err.Error(), "ygg ") || !strings.Contains(err.Error(), "keep the others") {
		t.Errorf("the stop says %q", err)
	}
}

// A commit of the task that a person rebased is listed as the task's.
func TestTheStopListsARebasedCommitAsTheTasks(t *testing.T) {
	t.Parallel()
	b := newLab(t)
	b.land("t1", "start", "t1")
	_, err := mainBefore(bg, b.l, "repos/api", b.rec, b.ids["t1r"])
	if err == nil {
		t.Fatal("no stop")
	}
	tasks, others, _ := strings.Cut(err.Error(), "The other commits")
	if !strings.Contains(tasks, "commit t1r\n") || strings.Contains(tasks, "commit p\n") || !strings.Contains(others, "commit p\n") || strings.Contains(others, "commit t1r") {
		t.Errorf("the stop says %q", err)
	}
}

// The last land that is on main is the leaf's last land, whatever a person put on top of it and whatever its id is now. One
// that is not on main is none, and the work that a person put on main is no land.
func TestTheLastLandOnMainIsTheLeafsLastLand(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		lands      [][3]string
		main, want string
	}{
		"main at the land":                     {[][3]string{{"t1", "start", "t1"}}, "t1", "t1"},
		"a person's commit on top":             {[][3]string{{"t1", "start", "t1"}}, "after", "t1"},
		"rebased by a person":                  {[][3]string{{"t1", "start", "t1"}}, "t1r", "t1"},
		"it did not move main":                 {[][3]string{{"t1", "start", "t1"}}, "p", ""},
		"the second did not":                   {[][3]string{{"t1", "start", "t1"}, {"t2", "t1", "t2"}}, "t1", "t1"},
		"the work that a person moved main to": {[][3]string{{"t1", "t1", "t1"}}, "t1", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newLab(t)
			for _, l := range c.lands {
				b.land(l[0], l[1], l[2])
			}
			b.rec.Landed = "" // as after a stop
			if err := settleLands(bg, b.l, &b.rec, b.ids[c.main]); err != nil {
				t.Fatal(err)
			}
			if b.rec.Landed != b.ids[c.want] {
				t.Errorf("Landed = %q, want %s at %q", b.rec.Landed, c.want, b.ids[c.want])
			}
		})
	}
}

// A run saved before the lands were recorded goes by its last land, and only such a run does.
func TestMainOfARunSavedBeforeTheLandsWereRecorded(t *testing.T) {
	t.Parallel()
	b := newLab(t)
	b.rec.Landed = b.ids["t1"]
	if got, err := mainBefore(bg, b.l, "repos/api", b.rec, b.ids["t1"]); err != nil || got != b.ids["t1"] {
		t.Errorf("a run that records its lands, and none of this task: main goes to %q, %v; want it to stay", got, err)
	}
	b.rec.LandedBefore = nil
	if got, err := mainBefore(bg, b.l, "repos/api", b.rec, b.ids["t1"]); err != nil || got != b.ids["start"] {
		t.Errorf("a run from before: main goes to %q, %v; want %s", got, err, b.ids["start"])
	}
	if _, err := mainBefore(bg, b.l, "repos/api", b.rec, b.ids["after"]); err == nil {
		t.Error("a run from before, with a person's commit on main: no stop")
	}
}

// A land that is stopped after main moved, before the run recorded it, is known when the run goes on. The checks of the first
// land close the run's folder, so nothing can be saved in it from there on, as after a kill.
func TestALandThatWasStoppedAfterMainMoved(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root writes in a closed folder")
	}
	for name, c := range map[string]struct {
		again string // how the checks of the repeated land end
		steps string // the loop's steps after the first
		moves string // how the pointer's acceptance checks end
		lands int
		done  bool
	}{
		"the land is repeated and succeeds":                  {again: "true", steps: "", moves: "true", lands: 2, done: true},
		"its checks fail, and the loop gives up":             {again: "false", steps: "remove", moves: "true", lands: 1},
		"its checks fail, a second land, and it is given up": {again: "false", steps: "write remove", moves: "false", lands: 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			script := filepath.Join(dir, "checks.sh")
			r := givenUpAfterItsLand(t, "", "", true, func(lead *realmFiles, steps *string) {
				// The leaf is a website with no design/ on main, so nothing holds the task to one, and its land brings one.
				lead.pack = strings.Replace(lead.pack, "leaf:\n", "leaf:\n  ui: true\n", 1)
				lead.pack = strings.Replace(lead.pack, "test -f web.txt", "sh "+script, 1)
				lead.pack = strings.Replace(lead.pack, "accept: [sh, -c, \"false\"]", "accept: [sh, -c, \""+c.moves+"\"]", 1)
				*steps = "steps:\n  p-t001-implement:\n" + strings.Replace(writesWeb("done"), "actions: [ ", "actions: [ "+write("design/page.html", "the task's")+", ", 1)
				for _, s := range strings.Fields(c.steps) {
					if s == "write" {
						*steps += writesWeb("more")
					} else {
						*steps += removesWeb
					}
				}
				*steps += strings.Repeat(idleStep, 6)
			})
			// The first run of the checks is the loop's, the second the land's, the third the repeated land's. The run records
			// the process of a check just after it started it, so the second waits for that before it closes the folder.
			recorded := "read -r _ _ _ _ group _ </proc/$$/stat\ni=0\nuntil grep -q \"\\\"pgid\\\": $group,\" " + r.Dir + "/run.json; do\n" +
				"i=$((i + 1))\n[ $i -lt 3000 ] || exit 1\nsleep 0.01\ndone\n"
			text := "echo x >>" + dir + "/runs\ncase $(wc -l <" + dir + "/runs) in\n2) " + recorded + "chmod a-w " + r.Dir + " ;;\n3) " + c.again + " || exit 1 ;;\nesac\n[ ! -d repos/web ] || cd repos/web\ntest -f web.txt\n"
			if err := os.WriteFile(script, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			_, stopped := Advance(bg, r)
			if cerr := os.Chmod(r.Dir, 0o700); cerr != nil { //nolint:gosec // a folder
				t.Fatal(cerr)
			}
			if stopped == nil {
				t.Fatal("the run went on")
			}
			web, _ := r.Leaf("repos/web")
			base := r.State.Leaves["repos/web"].Base
			first, _ := web.Rev(bg, "main")
			r = reopen(t, r)
			if first == base || r.State.Leaves["repos/web"].Landed != "" {
				t.Fatalf("main is at %s, the record says %q; want main moved, and not recorded; the run stopped with: %v",
					first, r.State.Leaves["repos/web"].Landed, stopped)
			}
			out, err := Advance(bg, r)
			if err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v (%s)", out, err, r.State.Error)
			}
			if n := landsOf(t, r); n != c.lands {
				t.Errorf("%d lands in the ledger, want %d", n, c.lands)
			}
			main, _ := web.Rev(bg, "main")
			if c.done {
				if main != first || r.State.Features[0].Status != schema.TaskDone {
					t.Errorf("main is at %s and the task %s; want it done, at %s", main, r.State.Features[0].Status, first)
				}
				return
			}
			if main != base || r.State.Features[0].Status != schema.TaskBlocked || r.State.Leaves["repos/web"].Landed != "" {
				t.Errorf("main is at %s, the task %s, landed %q; want nothing of the task left on main, at %s", main, r.State.Features[0].Status, r.State.Leaves["repos/web"].Landed, base)
			}
		})
	}
}

// A website's task that landed is taken back: the next task there starts, since what came to design/ and went again is no
// person's change. A person's change of design/ after that stops the task that would start on it.
func TestATaskTakenBackIsNoPersonsDesign(t *testing.T) {
	t.Parallel()
	files, _ := ownDesign(t, "")
	for name, c := range map[string]struct {
		files map[string]string // of the website
		first string            // what the first task writes in design/
	}{
		"a website with a design":             {files, ""},
		"a website where the task brings one": {nil, "design/page.html"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			shape := strings.Replace(taskShape, "realm: leaf, role: implementer, input:", "realm: leaf, role: implementer, attempts: 2, input:", 1)
			shape = strings.Replace(shape, "kind: pointer, realm: leaf }", "kind: pointer, realm: leaf, acceptance: [accept], back_to: implement }", 1)
			dir := t.TempDir()
			script := filepath.Join(dir, "accept.sh")
			// It refuses the first task's work. While it judges the second's, a person changes design/ on main.
			text := "[ ! -d repos/web ] || cd repos/web\ngrep -q first web.txt && exit 1\n[ -e " + dir + "/done ] && exit 0\ntouch " + dir + "/done\n" +
				"b=$(git branch --show-current) && git switch -q main && mkdir -p design && echo a person >design/theirs.html && git add design &&\n" +
				"git -c user.name=p -c user.email=p@example.test commit -q -m 'by a person' && git switch -q $b\n"
			if err := os.WriteFile(script, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			lead := recipeRealm("midgard-react", "0.1.0", "web.txt", "Web implementer prompt.")
			lead.pack = strings.Replace(lead.pack, "leaf:\n", "leaf:\n  ui: true\n", 1)
			lead.pack = strings.Replace(lead.pack, "checks:\n", "checks:\n  accept: [sh, "+script+"]\n", 1)
			first := writesWeb("first")
			if c.first != "" {
				first = strings.Replace(first, "actions: [ ", "actions: [ "+write(c.first, "the task's")+", ", 1)
			}
			steps := "steps:\n  p-t001-implement:\n" + first + removesWeb + strings.Repeat(idleStep, 6) +
				"  p-t002-implement:\n" + writesWeb("second") + "  p-t003-implement:\n" + writesWeb("third")
			plan := planOf(taskOf("p-T001", "repos/web", "S"), taskOf("p-T002", "repos/web", "S"), taskOf("p-T003", "repos/web", "S"))
			r := startRealms(t, realmsSetup{mode: "unattended", nodes: shape, script: withPlan(plan, steps), realms: []realmFiles{lead},
				leaves: map[string]string{"repos/web": "midgard-react"}, leafFiles: map[string]map[string]string{"repos/web": c.files}})
			out, err := Advance(bg, r)
			if err != nil || out.Status != run.StatusFailed {
				t.Fatalf("Advance() = %+v, %v; want a stop at the third task\n%s", out, err, ledgerText(t, r))
			}
			for i, want := range []schema.TaskStatus{schema.TaskBlocked, schema.TaskDone, schema.TaskTodo} {
				if f := r.State.Features[i]; f.Status != want {
					t.Errorf("%s is %s, want %s: %s", f.ID, f.Status, want, r.State.Error)
				}
			}
			if n := landsOf(t, r); n != 2 {
				t.Errorf("%d lands, want the first task's and the second's", n)
			}
			web, _ := r.Leaf("repos/web")
			theirs := git1(t, web.Dir(), "log", "-1", "--format=%H", "--grep=by a person", "main")
			if !strings.Contains(r.State.Error, "the task did not start") || theirs == "" || !strings.Contains(r.State.Error, theirs[:12]) {
				t.Errorf("the run says %q; want it to name the person's commit %s", r.State.Error, theirs)
			}
		})
	}
}
