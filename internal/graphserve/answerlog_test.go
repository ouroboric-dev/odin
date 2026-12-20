package graphserve

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

func logOf(t *testing.T, project, id, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(run.Dir(project, id), name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// printAndClose is what the process does: writes to its output and ends; the server closes its end after.
func printAndClose(t *testing.T, out *os.File, text string) {
	t.Helper()
	if _, err := io.WriteString(out, text); err != nil {
		t.Fatal(err)
	}
	out.Close()
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out: %s", what)
}

func TestAnswerLogKeepsWhatTheProcessPrinted(t *testing.T) {
	project := t.TempDir()
	id := runID(910)
	copyRun(t, fixture(t, "Gate"), project, id, nil)
	out, err := AnswerLog(project, id, "design-gate", "approve")
	if err != nil {
		t.Fatal(err)
	}
	printAndClose(t, out, "ygg: run is locked\n")
	waitFor(t, "the words", func() bool {
		b, _ := os.ReadFile(filepath.Join(run.Dir(project, id), "answer-design-gate.log"))
		return strings.Contains(string(b), "ygg: run is locked")
	})
	got := logOf(t, project, id, "answer-design-gate.log")
	if !strings.HasPrefix(got, "--- approve 20") {
		t.Errorf("log = %q; want a separator line with the verb and a time first", got)
	}
	if info, _ := os.Stat(filepath.Join(run.Dir(project, id), "answer-design-gate.log")); info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v; want 0600", info.Mode().Perm())
	}
	// A second answer appends after its own separator.
	out, err = AnswerLog(project, id, "design-gate", "reject")
	if err != nil {
		t.Fatal(err)
	}
	printAndClose(t, out, "second\n")
	waitFor(t, "the second", func() bool { return strings.Contains(logOf(t, project, id, "answer-design-gate.log"), "second") })
	got = logOf(t, project, id, "answer-design-gate.log")
	if strings.Count(got, "--- ") != 2 || !strings.Contains(got, "--- reject ") || !strings.Contains(got, "locked") {
		t.Errorf("log = %q; want both answers, each after its separator", got)
	}
}

func TestAnswerLogStaysInTheRunsFolder(t *testing.T) {
	project := t.TempDir()
	id := runID(911)
	dir := copyRun(t, fixture(t, "Gate"), project, id, nil)
	for _, gate := range []string{"../../../x", "a/b", "..", ".", "", "a\x00b", "../answer-evil", strings.Repeat("g", 500)} {
		out, err := AnswerLog(project, id, gate, "approve")
		if err != nil {
			continue
		}
		out.Close()
	}
	var names []string
	filepath.WalkDir(project, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(p, "answer-") {
			rel, _ := filepath.Rel(dir, p)
			names = append(names, rel)
			if strings.Contains(rel, string(filepath.Separator)) || len(rel) > 80 {
				t.Errorf("answer log %q is not a short name in the run's folder", rel)
			}
		}
		return nil
	})
	if len(names) == 0 {
		t.Error("no answer log was made")
	}
	if entries, _ := os.ReadDir(filepath.Dir(project)); len(entries) > 0 {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "x") || strings.Contains(e.Name(), "answer") {
				t.Errorf("%s was made outside the project", e.Name())
			}
		}
	}
}

func TestAnswerLogNeverFollowsALink(t *testing.T) {
	project := t.TempDir()
	id := runID(912)
	dir := copyRun(t, fixture(t, "Gate"), project, id, nil)
	outside := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "answer-design-gate.log")); err != nil {
		t.Fatal(err)
	}
	if out, err := AnswerLog(project, id, "design-gate", "approve"); err == nil {
		printAndClose(t, out, "overwritten\n")
		time.Sleep(50 * time.Millisecond)
		t.Error("AnswerLog opened a link; want an error")
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep" {
		t.Errorf("the file behind the link is %q; want it untouched", b)
	}

	// A run folder that is itself a link is refused.
	id2 := runID(913)
	real := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".factory", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, run.Dir(project, id2)); err != nil {
		t.Fatal(err)
	}
	if out, err := AnswerLog(project, id2, "g", "approve"); err == nil {
		out.Close()
		t.Error("AnswerLog opened a log in a run folder that is a link")
	}
	if entries, _ := os.ReadDir(real); len(entries) != 0 {
		t.Errorf("a file was made behind the link: %v", entries)
	}
}

func TestAnswerLogIsCapped(t *testing.T) {
	project := t.TempDir()
	id := runID(914)
	copyRun(t, fixture(t, "Gate"), project, id, nil)
	name := "answer-design-gate.log"
	for i := 0; i < 6; i++ { // each answer prints far more than the cap
		out, err := AnswerLog(project, id, "design-gate", "approve")
		if err != nil {
			t.Fatal(err)
		}
		printAndClose(t, out, strings.Repeat("x", 500<<10)+"\nEND\n")
		waitFor(t, "the copy to end", func() bool {
			b, _ := os.ReadFile(filepath.Join(run.Dir(project, id), name))
			return strings.Contains(string(b), "cut")
		})
		time.Sleep(50 * time.Millisecond)
		if info, _ := os.Stat(filepath.Join(run.Dir(project, id), name)); info.Size() > 2*maxAnswerLog {
			t.Fatalf("after %d answers the log is %d bytes; want at most %d", i+1, info.Size(), 2*maxAnswerLog)
		}
	}
}

// The sink, the server and the run view together: a command that fails before its first ledger line (a held lock).
func TestAnAnswerThatFailsLeavesItsWordsInTheRunView(t *testing.T) {
	project := t.TempDir()
	id := runID(915)
	dir := copyRun(t, fixture(t, "Gate"), project, id, nil)
	start := func(c Command) (func() error, error) {
		io.WriteString(c.Out, "ygg: run "+id+" is locked by another process\n")
		return func() error { return nil }, nil
	}
	s := newServer(t, Options{Config: &schema.Factory{}, ConfigPath: "factory.yaml", Project: project, Start: start, Output: AnswerLog})
	if w := post(s, "approve", id, `{"gate":"design-gate"}`, nil); w.Code != 202 {
		t.Fatalf("= %d: %s", w.Code, w.Body)
	}
	waitFor(t, "the view to show the words", func() bool {
		v, err := s.runs.View(dir)
		return err == nil && len(v.Answers) == 1 && strings.Contains(v.Answers[0].Text, "is locked by another process")
	})
	v, _ := s.runs.View(dir)
	if a := v.Answers[0]; a.Gate != "design-gate" || a.Verb != "approve" || a.State != "ended" {
		t.Errorf("answer = %+v", a)
	}
}

// TestAnswerLogOfAClean: the process of a clean (RC-T05) prints to clean.log of the run's folder, which no gate's log
// can be; a clean names no gate, and a verb that is none of approve, reject and clean is refused.
func TestAnswerLogOfAClean(t *testing.T) {
	project := t.TempDir()
	id := runID(914)
	dir := copyRun(t, fixture(t, "Gate"), project, id, nil)
	before := snapshot(t, dir)
	for _, c := range [][2]string{{"design-gate", "clean"}, {"", "delete"}, {"", "rm"}, {"design-gate", "Clean"}} {
		if out, err := AnswerLog(project, id, c[0], c[1]); err == nil {
			out.Close()
			t.Errorf("AnswerLog(gate %q, verb %q) opened a log", c[0], c[1])
		}
	}
	if snapshot(t, dir) != before {
		t.Error("a refused log changed the run's folder")
	}
	out, err := AnswerLog(project, id, "", "clean")
	if err != nil {
		t.Fatal(err)
	}
	printAndClose(t, out, "removed run "+id+"\n")
	waitFor(t, "the words", func() bool {
		b, _ := os.ReadFile(filepath.Join(dir, "clean.log"))
		return strings.Contains(string(b), "removed run")
	})
	if got := logOf(t, project, id, "clean.log"); !strings.HasPrefix(got, "--- clean 20") {
		t.Errorf("clean.log = %q", got)
	}
}
