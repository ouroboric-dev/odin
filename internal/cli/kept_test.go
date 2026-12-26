package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// A person who comes back to a run after a realm moved on reads which one the run goes on with, at each command that takes it up and in
// the status while it waits. What guards stops it, and the status says so too.
func TestARunThatWaitsSaysWhatItKept(t *testing.T) {
	t.Parallel()
	dir, id, runDir, merge := waitsBeforeAPart(t, "")
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	source := s.Realms["helheim-toy"].Dir
	replace := func(name, was, now string) {
		t.Helper()
		file := filepath.Join(source, name)
		raw, err := os.ReadFile(file)
		if err != nil || !strings.Contains(string(raw), was) {
			t.Fatalf("%s has no %q: %v", file, was, err)
		}
		if err := os.WriteFile(file, []byte(strings.Replace(string(raw), was, now, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	says := func(want int, has, hasNot string, args ...string) {
		t.Helper()
		code, out, errOut := ygg(t, append(args, "--project", dir)...)
		if code != want || !strings.Contains(out+errOut, has) || hasNot != "" && strings.Contains(out+errOut, hasNot) {
			t.Errorf("%v: exit %d, want %d and %q, and not %q:\n%s%s", args, code, want, has, hasNot, out, errOut)
		}
	}
	says(ExitDone, "waiting:", "keeps:", "view", "status", id)
	replace("pack.yaml", "version: 0.1.0", "version: 0.2.0")
	line := "Run " + id + " goes on with the realm helheim-toy 0.1.0, with which it began. It is 0.2.0 now, and a new run takes that.\n"
	says(ExitDone, "keeps:    "+line, "stuck:", "view", "status", id)
	says(ExitDone, "part:     repos/api: waiting", "helheim-toy 0.1.0, with", "run", "report", "--redact", id)
	says(ExitStopped, line, "", "run", "approve", id, "part-done")
	says(ExitStopped, line, "", "run", "resume", id)

	replace("pack.yaml", "test, -f, api.txt", "test, -s, api.txt")
	says(ExitDone, "stuck:    the realm helheim-toy changed since the run started, in what guards: checks.unit (", "keeps:", "view", "status", id)
	says(ExitRefused, "A run does not go on with older guards. Put it back until the run is done: mv ", "", "run", "approve", id, "part-done")
	// The lines of the part name the command that is refused, so what stops it comes before them. The text that a person pastes says it with no folder.
	_, out, _ := ygg(t, "view", "status", id, "--project", dir)
	if stuck, part := strings.Index(out, "stuck: "), strings.Index(out, "part: "); stuck < 0 || part < stuck {
		t.Errorf("the status says first what to do, and then that it is refused:\n%s", out)
	}
	says(ExitDone, "stuck:    what guards the run changed, or can't be read (ygg view status says what)\n", source, "run", "report", "--redact", id)
	// A resume looks for the merge and records it, but not in a run that it refuses.
	merge()
	before := read(t, filepath.Join(runDir, "run.json"))
	says(ExitRefused, "in what guards: checks.unit (", "", "run", "resume", id)
	if after := read(t, filepath.Join(runDir, "run.json")); after != before {
		t.Errorf("a refused resume wrote to run.json:\n%s", after)
	}
	replace("pack.yaml", "test, -s, api.txt", "test, -f, api.txt")
	says(ExitStopped, "its merge is there", "", "run", "resume", id)
	if after := read(t, filepath.Join(runDir, "run.json")); after == before {
		t.Error("the resume that was not refused recorded nothing")
	}
	says(ExitDone, line, "", "run", "approve", id, "part-done")
	says(ExitDone, "status:   done", "keeps:", "view", "status", id)
}

// The status of a run that gave up a task says that it can't be taken up again, before a person tries it.
func TestTheStatusSaysThatARetryIsRefused(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _, _ := givenUpGallery(t)
	status := func() string {
		t.Helper()
		code, out, errOut := ygg(t, "view", "status", id, "--project", dir)
		if code != ExitDone || !strings.Contains(out, "status:   done") {
			t.Fatalf("exit %d:\n%s%s", code, out, errOut)
		}
		return out
	}
	if out := status(); strings.Contains(out, "stuck:") {
		t.Errorf("nothing changed:\n%s", out)
	}
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.Realms["helheim-toy"].Dir, "pack.yaml")
	put(t, file, strings.Replace(read(t, file), "test, -f, api.txt", "test, -s, api.txt", 1))
	if out := status(); strings.Count(out, "stuck:") != 1 || !strings.Contains(out, "stuck:    ygg run retry is refused: the realm helheim-toy changed since the run started, in what guards: checks.unit (") {
		t.Errorf("another check:\n%s", out)
	}
	const short = "stuck:    what guards the run changed, or can't be read (ygg view status says what)\n"
	if code, out, errOut := ygg(t, "run", "report", "--redact", id, "--project", dir); code != ExitDone || strings.Count(out, "stuck:") != 1 || !strings.Contains(out, short) {
		t.Errorf("the evidence: exit %d, want %q:\n%s%s", code, short, out, errOut)
	}
	if code, out, errOut := ygg(t, "run", "retry", id, "gallery-T002", "--project", dir); code != ExitRefused || !strings.Contains(errOut, "in what guards: checks.unit (") {
		t.Errorf("run retry: exit %d:\n%s%s", code, out, errOut)
	}
}

// The copies go with the run, and are no work of a person that a removal stops at.
func TestRunRmTakesTheCopiesAlong(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _, _ := givenUpGallery(t)
	if _, err := os.Stat(filepath.Join(runDir, "kept", "realms", "helheim-toy", "pack.yaml")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := ygg(t, "run", "rm", id, "--no-containers", "--discard-unpushed", "--apply", "--project", dir)
	if strings.Contains(out+errOut, "what the run kept") || strings.Contains(out+errOut, "/kept") {
		t.Errorf("run rm names the copies:\n%s%s", out, errOut)
	}
	if _, err := os.Lstat(runDir); code != ExitDone || !os.IsNotExist(err) {
		t.Errorf("run rm: exit %d, and the folder: %v\n%s%s", code, err, out, errOut)
	}
}

// What the operator's project pins is read where a new run would start: at the head of the run's branch, or at the commit of --from.
//
// serial: sets HOME and YGG_HOME.
func TestARunInACopyReadsThePinsWhereANewOneWouldStart(t *testing.T) {
	for name, c := range map[string]struct {
		from  bool
		stuck string
	}{
		"the default branch":   {false, "stuck:    what the project pins changed since the run started, in what guards: graph (was none, is other) ("},
		"a commit with --from": {true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			work := workFolder(t)
			dir, _ := leafProject(t, nil)
			args := []string{"run", "--project", dir, "--config", scriptedConfig(t, builtNow, ""), "--graph", "../../testdata/toy", "--mode", "step-by-step", "--brief", writeFile(t, "brief.md", "Write build.txt.\n")}
			if c.from {
				args = append(args, "--from", gitIn(t, dir, "rev-parse", "HEAD"))
			}
			if code, out, errOut := ygg(t, args...); code != ExitStopped {
				t.Fatalf("exit %d:\n%s%s", code, out, errOut)
			}
			_, id := onlyRun(t, work)
			file := filepath.Join(dir, "umbrella.yaml")
			put(t, file, read(t, file)+"graph: other\ngraph_version: 0.1.0\n")
			gitIn(t, dir, "commit", "-q", "-am", "pin")
			_, out, errOut := ygg(t, "view", "status", id, "--project", dir)
			if !strings.Contains(out, "waiting:") || !strings.Contains(out, c.stuck) || c.stuck == "" && strings.Contains(out, "stuck:") {
				t.Errorf("the status, want %q:\n%s%s", c.stuck, out, errOut)
			}
			want := ExitStopped
			if c.stuck != "" {
				want = ExitRefused
			}
			if code, out, errOut := ygg(t, "run", "approve", id, "design-gate", "--project", dir); code != want {
				t.Errorf("approve: exit %d, want %d:\n%s%s", code, want, out, errOut)
			}
		})
	}
}

// The output of a refused command names the folders that the config and the run have of realms, graphs and libraries. A person pastes it, so
// they are cut, wherever they lie.
func TestTheEvidenceCutsTheFoldersOfTheRealms(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _ := waitsBeforeAPart(t, "")
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	source := s.Realms["helheim-toy"].Dir
	put(t, filepath.Join(source, "pack.yaml"), strings.Replace(read(t, filepath.Join(source, "pack.yaml")), "test, -f, api.txt", "test, -s, api.txt", 1))
	code, out, errOut := ygg(t, "run", "approve", id, "part-done", "--project", dir)
	if code != ExitRefused || !strings.Contains(errOut, source) {
		t.Fatalf("approve: exit %d:\n%s%s", code, out, errOut)
	}
	// The config names another store by now: the folders are those that the run recorded.
	store := filepath.Dir(source)
	put(t, s.ConfigPath, strings.ReplaceAll(read(t, s.ConfigPath), store, t.TempDir()))
	more := "\nconfig: " + s.ConfigPath + "\ngraph: " + s.GraphDir + "/graph.yaml\n"
	code, out, errOut = ygg(t, "run", "report", "--redact", id, "--output", writeFile(t, "out.txt", out+errOut+more), "--project", dir)
	if code != ExitDone || !strings.Contains(out, "in what guards: checks.unit (") {
		t.Fatalf("report: exit %d:\n%s%s", code, out, errOut)
	}
	_, said, _ := strings.Cut(out, "## run output")
	for _, folder := range []string{source, filepath.Dir(source), filepath.Dir(s.ConfigPath), s.GraphDir, runDir} {
		if strings.Contains(said, folder) {
			t.Errorf("the evidence names %s:\n%s", folder, said)
		}
	}
}
