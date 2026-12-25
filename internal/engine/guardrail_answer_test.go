package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// A person, or a ygg that was killed, may have put the approved work on main already: then nothing is left to land.
func TestAnApprovedLandWithNothingLeftToLandIsDone(t *testing.T) {
	t.Parallel()
	for name, onto := range map[string]func(t *testing.T, r *run.Run, dir string){
		"a fast-forward while the run waits": func(t *testing.T, r *run.Run, dir string) {
			git1(t, dir, "update-ref", "refs/heads/main", "HEAD")
		},
		"a squash while the run waits": func(t *testing.T, r *run.Run, dir string) {
			git1(t, dir, "update-ref", "refs/heads/main", git1(t, dir, "commit-tree", "HEAD^{tree}", "-p", "main", "-m", "squashed"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := movedRun(t, guardOutTxt)
			onto(t, r, r.RepoDir("repos/app"))
			landed(t, approvedAgain(t, r), "out.txt")
		})
	}
	t.Run("a kill after main moved", func(t *testing.T) {
		t.Parallel()
		r := approvedAgain(t, movedRun(t, guardOutTxt)) // run.json now says approved and running
		dir := r.RepoDir("repos/app")
		git1(t, dir, "update-ref", "refs/heads/main", "HEAD")
		r, err := openMoved(t, r)
		if err != nil {
			t.Fatal(err)
		}
		landed(t, r, "out.txt")
	})
}

func stopsAtShrink(t *testing.T, r *run.Run) {
	t.Helper()
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusStopped || out.Gate != "move" || r.State.PendingGate != gungnir.GateShrinkGuard {
		t.Fatalf("Advance() = %+v, %v (pending %s); want the move stopped at shrink-guard", out, err, r.State.PendingGate)
	}
}

// shrunkMove stops at the guard of a move whose INDEX.md also lost most of its rows.
func shrunkMove(t *testing.T, list string) *run.Run {
	t.Helper()
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardedMove, script: okScript})
	guardProject(t, r, list)
	commitInLeaf(t, r.Project, "INDEX.md", strings.Repeat("| row |\n", 10))
	inProject(t, r, "INDEX.md", "| one |\n")
	inProject(t, r, projectNotes, "a note\n")
	stopsAt(t, r, "move")
	return r
}

func TestAMoveThatStopsAtBothGuardsIsDoneAfterOneApprovalOfEach(t *testing.T) {
	t.Parallel()
	for name, list := range map[string]string{
		"the index guarded":   guardIndex,
		"the pointer guarded": "version: 1\nguarded:\n  - path: repos/app\n    why: the release\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := approvedAt(t, shrunkMove(t, list), "move")
			stopsAtShrink(t, r)
			movedProject(t, approvedAt(t, r, "move"), "| one |")
		})
	}
}

func TestAGuardedChangeThatDiffersAfterAShrinkStopStopsAgain(t *testing.T) {
	t.Parallel()
	r := approvedAt(t, shrunkMove(t, guardIndex), "move")
	stopsAtShrink(t, r)
	inProject(t, r, "INDEX.md", "| two |\n")
	r = approvedAt(t, r, "move")
	stopsAt(t, r, "move")
	r = approvedAt(t, r, "move")
	stopsAtShrink(t, r) // the approval of a shrunk file was for the move before
	movedProject(t, approvedAt(t, r, "move"), "| two |")
}

// A guarded generated file that only the acceptance checks make: the first stop names it, the second shows it.
func TestAGuardedFileThatTheChecksMakeIsShownBeforeItIsCommitted(t *testing.T) {
	t.Parallel()
	pack := strings.Replace(packChecks, "e2e: [test, -f, umbrella.yaml]", "e2e: [sh, -c, \"echo made > INDEX.md\"]", 1)
	nodes := strings.Replace(guardedMove, "checks: [unit], generated", "checks: [unit], acceptance: [e2e], generated", 1)
	r := startWith(t, setup{mode: "unattended", pack: pack, nodes: nodes, script: okScript})
	guardProject(t, r, guardIndex)
	inProject(t, r, projectNotes, "a note\n")
	stopsAt(t, r, "move")
	r = approvedAt(t, r, "move")
	stopsAt(t, r, "move")
	if got := shownBy(t, r, "move-2.md"); !strings.Contains(got, "+made") {
		t.Errorf("the command of the second stop shows %q; want the file the checks made", got)
	}
	movedProject(t, approvedAt(t, r, "move"), "made")
}

func TestALeftoverOfAKilledYggDoesNotStopAMove(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardedMove, script: okScript})
	guardProject(t, r, guardIndex)
	inProject(t, r, "INDEX.md", "| shown |\n")
	inProject(t, r, projectNotes, "a note\n")
	for _, f := range []string{"guard.index", "guard.index.lock"} {
		if err := os.WriteFile(filepath.Join(r.Dir, f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stopsAt(t, r, "move")
	movedProject(t, approvedAt(t, r, "move"), "| shown |")
	if left, _ := filepath.Glob(filepath.Join(r.Dir, "guard-*")); len(left) != 0 {
		t.Errorf("the move left %v in the run's folder", left)
	}
}

// shownBy runs the git command that a gate file gives the person, as they would, and returns what it prints.
func shownBy(t *testing.T, r *run.Run, file string) string {
	t.Helper()
	line := commandOf(t, gateText(t, r, file))
	out, err := exec.Command("sh", "-c", line).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", line, err, out)
	}
	return string(out)
}

// commandOf is the git command in text, without the less that shows it.
func commandOf(t *testing.T, text string) string {
	t.Helper()
	line := regexp.MustCompile(`(?m)^    (git .*) \| less\b.*$`).FindStringSubmatch(text)
	if line == nil {
		t.Fatalf("no git command in:\n%s", text)
	}
	return line[1]
}

func gateText(t *testing.T, r *run.Run, file string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.Dir, "gates", file))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const nowAnother = "is now another one"

func TestAStopGivesTheCommandThatShowsTheGuardedChange(t *testing.T) {
	t.Parallel()
	t.Run("a land", func(t *testing.T) {
		t.Parallel()
		r := movedRun(t, guardOutTxt)
		if got := shownBy(t, r, "merge-1.md"); !strings.Contains(got, "+done") || strings.Contains(got, "long.txt") {
			t.Errorf("the command shows %q; want the change of out.txt alone", got)
		}
		if strings.Contains(gateText(t, r, "merge-1.md"), nowAnother) {
			t.Error("a first stop speaks of an earlier approval")
		}
	})
	t.Run("a move", func(t *testing.T) {
		t.Parallel()
		r := stoppedMove(t)
		// Attributes and settings of the project hide nothing, and git's clean-up takes nothing away.
		inProject(t, r, ".gitattributes", "INDEX.md -diff\n")
		git1(t, r.Project, "reflog", "expire", "--expire=now", "--all")
		git1(t, r.Project, "gc", "-q", "--prune=now")
		if got := shownBy(t, r, "move-1.md"); !strings.Contains(got, "+| shown |") {
			t.Errorf("the command shows %q; want the index as it was at the stop", got)
		}
		inProject(t, r, "INDEX.md", "| other |\n")
		r = approvedAt(t, r, "move")
		stopsAt(t, r, "move")
		if got := gateText(t, r, "move-2.md"); !strings.Contains(got, nowAnother) {
			t.Errorf("the second stop = %s; want it to say that the approved change is another one", got)
		}
		if got := shownBy(t, r, "move-2.md"); !strings.Contains(got, "+| other |") {
			t.Errorf("the command shows %q; want the new index", got)
		}
		movedProject(t, approvedAt(t, r, "move"), "| other |")
		if refs := git1(t, r.Project, "for-each-ref", "refs/ygg"); refs != "" {
			t.Errorf("the move left %q in the project", refs)
		}
	})
	t.Run("a pointer", func(t *testing.T) {
		t.Parallel()
		r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: guardMove, script: okScript})
		guardProject(t, r, "version: 1\nguarded:\n  - path: repos/app\n    why: the release\n")
		stopsAt(t, r, "move")
		if got := shownBy(t, r, "move-1.md"); !strings.Contains(got, "+Subproject commit "+git1(t, r.RepoDir("repos/app"), "rev-parse", "main")) {
			t.Errorf("the command shows %q; want the pointer's new commit", got)
		}
	})
}

// An agent names the files, and a person pastes the command into a shell of their own: a name is a word of it and
// nothing else, or is not in it. (A shell with -c has no history, so ! is held by the list of characters alone.)
func TestTheCommandOfAStopRunsNothingOfAFileName(t *testing.T) {
	t.Parallel()
	names := map[string]bool{ // whether the command holds the name
		"plain.md": true, "a b.md": true, "it's.md": true, "$(touch PWN)": true, "$HOME": true, "-x": true, "--output=PWN": true,
		":(exclude)y": true, "*": true, "~": true, "[id].tsx": true, "x'; touch PWN; #": true, "\u00e9.md": true,
		`x\'; touch PWN; #`: false, `x\`: false, `\`: false, "`touch PWN`": false, "!!": false, "a!b": false, `"; touch PWN; "`: false,
		"a\ntouch PWN\n": false, "a\rb": false, "a\x1b[2Jb": false, "a\x9bb": false, "a\u202eb": false, "a\u200fb": false, "a\u2066b": false,
	}
	dir := t.TempDir()
	git1(t, dir, "init", "-q")
	git1(t, dir, "commit", "-q", "--allow-empty", "-m", "base")
	base := git1(t, dir, "rev-parse", "HEAD")
	n := 0
	mark := map[string]string{}
	for name := range names {
		n++
		mark[name] = fmt.Sprintf("+content %d.", n)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(mark[name][1:]+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git1(t, dir, "add", "-A")
	git1(t, dir, "commit", "-q", "-m", "names")
	head := git1(t, dir, "rev-parse", "HEAD")
	for _, sh := range [][]string{{"bash", "--norc", "-c"}, {"zsh", "-f", "-c"}, {"fish", "--no-config", "-c"}} {
		t.Run(sh[0], func(t *testing.T) {
			if _, err := exec.LookPath(sh[0]); err != nil {
				t.Skip(sh[0] + " is not installed")
			}
			home := t.TempDir()
			for name, named := range names {
				line := commandOf(t, (&shownGuard{dir: dir, base: base, to: head, paths: []string{name}}).shows())
				at := t.TempDir()
				cmd := exec.Command(sh[0], append(sh[1:], line)...)
				cmd.Dir, cmd.Env = at, append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+home, "XDG_DATA_HOME="+home, "XDG_CACHE_HOME="+home, "XDG_STATE_HOME="+home)
				out, err := cmd.CombinedOutput()
				if err != nil || !strings.Contains(string(out), mark[name]) {
					t.Errorf("%q: %v; the command does not show its change:\n%s\n%.300s", name, err, line, out)
				}
				if got := strings.Count(string(out), "+content "); (got == 1) != named {
					t.Errorf("%q: the command shows %d files; named alone: want %v", name, got, named)
				}
				if left, _ := os.ReadDir(at); len(left) != 0 {
					t.Errorf("%q: the command made %v", name, left)
				}
			}
		})
	}
}

func TestAStopGivesNoCommandForAFolderThatAShellMayReadAsMore(t *testing.T) {
	t.Parallel()
	for _, dir := range []string{`/work/x\'; touch PWN; #`, "/work/a\nb", "/work/a\x1b[2J", "/work/a\u202eb", "/work/`id`", "/work/!!"} {
		got := (&shownGuard{dir: dir, base: "b1", to: "t2", paths: []string{"a.md"}}).shows()
		if strings.Contains(got, "    git") || strings.Contains(got, dir) || !strings.Contains(got, "no command") || !strings.Contains(got, "b1") || !strings.Contains(got, "t2") {
			t.Errorf("%q: %s; want the two commits and why there is no command", dir, got)
		}
	}
}

// What less draws needs a terminal, so this holds the options alone: they undo an -R or -r of the person's LESS, and
// have a backspace, a carriage return and a formatting character drawn as text.
func TestTheCommandOfAStopHasLessDrawControlCharactersAsText(t *testing.T) {
	t.Parallel()
	if got := (&shownGuard{dir: "/work", base: "b1", to: "t2", paths: []string{"a.md"}}).shows(); !strings.Contains(got, " | less -+R -+r -U\n") {
		t.Errorf("the stop gives %q", got)
	}
}

func TestTheCommandOfAStopShowsTheCommitsThemselves(t *testing.T) {
	t.Parallel()
	r := movedRun(t, guardOutTxt)
	dir := r.RepoDir("repos/app")
	git1(t, dir, "replace", "HEAD", "main")
	if got := shownBy(t, r, "merge-1.md"); !strings.Contains(got, "+done") {
		t.Errorf("the command shows %q; want the change of out.txt", got)
	}
}

func TestAGuardedNameHidesNothingInTheGateFile(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{mode: "unattended", pack: packChecks, nodes: strings.ReplaceAll(guardedMove, "INDEX.md", "'<!-- x.md'"), script: okScript})
	guardProject(t, r, "version: 1\nguarded:\n  - path: \"<!-- x.md\"\n    why: the index\n")
	inProject(t, r, "<!-- x.md", "text\n")
	inProject(t, r, projectNotes, "a note\n")
	stopsAt(t, r, "move")
	if got := gateText(t, r, "move-1.md"); !strings.Contains(got, "```\nthe change touches guarded paths:\n  <!-- x.md (the index)\n```\n") {
		t.Errorf("the gate file = %s; want the paths in a code block", got)
	}
}

func TestATaskThatStartsOverHasNoApprovalOfItsEarlierWork(t *testing.T) {
	t.Parallel()
	s := &run.State{GuardWaived: map[string]bool{"a-land": true, "b-land": true}, GuardShown: map[string]string{"a-land": "x", "b-land": "y"}}
	startOver(s, []schema.Node{{ID: "a-land", Kind: schema.KindMerge, Task: "a"}, {ID: "b-land", Kind: schema.KindMerge, Task: "b"}}, "a", "")
	if s.GuardWaived["a-land"] || s.GuardShown["a-land"] != "" {
		t.Errorf("the task that starts over keeps %v, %v", s.GuardWaived, s.GuardShown)
	}
	if !s.GuardWaived["b-land"] || s.GuardShown["b-land"] != "y" {
		t.Error("another task lost its approval")
	}
}
