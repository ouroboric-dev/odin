package runview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const answerStamp = "2026-12-19T10:00:00Z"

// answerRun is a copy of the Gate run with the file name holding body, and the project it is in.
func answerRun(t *testing.T, name, body string) (dir, project string) {
	t.Helper()
	project = t.TempDir()
	dir = place(t, fixture(t, "Gate"), project, "20261219-100000-000001", nil)
	if body != "" {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, project
}

func TestARunWithNoAnswerLogHasNoAnswers(t *testing.T) {
	dir, _ := answerRun(t, "", "")
	v := viewOf(t, NewReader(1), dir)
	if v.Answers != nil {
		t.Errorf("answers = %+v; want none", v.Answers)
	}
}

// A command that fails before its first ledger line (a held lock) leaves only its words.
func TestTheWordsOfAnAnswerThatFailedBeforeTheLedgerAreInTheView(t *testing.T) {
	_, project := answerRun(t, "", "")
	dir := filepath.Join(project, ".factory", "runs", "20261219-100000-000001")
	if err := os.WriteFile(filepath.Join(dir, "answer-design-gate.log"), []byte("--- approve "+answerStamp+
		"\nygg: run 20261219-100000-000001 is locked by another process ("+project+"/.factory/runs/x/lock)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v := viewOf(t, NewReader(1), dir)
	if len(v.Answers) != 1 {
		t.Fatalf("answers = %+v; want one", v.Answers)
	}
	a := v.Answers[0]
	if a.Gate != "design-gate" || a.Verb != "approve" || a.State != "ended" || a.Since == nil || a.Since.Format("2006-01-02T15:04:05Z") != answerStamp {
		t.Errorf("answer = %+v", a)
	}
	if !strings.Contains(a.Text, "is locked by another process") || strings.Contains(a.Text, project) {
		t.Errorf("text = %q; want the words with the project path stripped", a.Text)
	}
}

// When it cannot be told whether a process holds the run, the newest answer is not called ended.
func TestTheNewestAnswerIsNotEndedWhenTheLockCannotTell(t *testing.T) {
	dir, _ := answerRun(t, "answer-design-gate.log", "--- approve "+answerStamp+"\nwords\n")
	path := filepath.Join(dir, "lock")
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path); err != nil { // a link to itself cannot be looked at
		t.Fatal(err)
	}
	if a := viewOf(t, NewReader(1), dir).Answers; len(a) != 1 || a[0].State != "running" {
		t.Errorf("answers = %+v; want one, running", a)
	}
}

func TestOnlyTheLastAnswerOfAGateShowsAndItsTextIsCleaned(t *testing.T) {
	var lines []string
	for i := 0; i < 20; i++ {
		lines = append(lines, "line "+string(rune('a'+i)))
	}
	body := "--- reject 2026-12-19T09:00:00Z\nold words\n--- approve " + answerStamp + "\n\x1b[31mred\x1b[0m \u202eevil\u202c\n" +
		strings.Join(lines, "\n") + "\n"
	dir, _ := answerRun(t, "answer-design-gate.log", body)
	a := viewOf(t, NewReader(1), dir).Answers
	if len(a) != 1 || a[0].Verb != "approve" {
		t.Fatalf("answers = %+v; want the approve", a)
	}
	for _, bad := range []string{"old words", "\x1b", "\u202e", "\u202c", "[31m"} {
		if strings.Contains(a[0].Text, bad) {
			t.Errorf("text holds %q: %q", bad, a[0].Text)
		}
	}
	if got := strings.Count(a[0].Text, "\n") + 1; got > 8 || !strings.HasSuffix(a[0].Text, "line t") {
		t.Errorf("text has %d lines and ends %q; want the last 8", got, a[0].Text[max(0, len(a[0].Text)-12):])
	}
}

func TestTheTextOfAnAnswerIsCapped(t *testing.T) {
	body := "--- approve " + answerStamp + "\n" + strings.Repeat("x", 30000) + "\n"
	dir, _ := answerRun(t, "answer-design-gate.log", body)
	a := viewOf(t, NewReader(1), dir).Answers
	if len(a) != 1 {
		t.Fatalf("answers = %+v; want one", a)
	}
	if len(a[0].Text) > 2000 || a[0].Text == "" {
		t.Fatalf("text is %d bytes; want 1..2000", len(a[0].Text))
	}
}

func TestAnAnswerLogThatIsALinkIsNeverFollowed(t *testing.T) {
	dir, _ := answerRun(t, "", "")
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("--- approve "+answerStamp+"\nTOPSECRET\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "answer-design-gate.log")); err != nil {
		t.Fatal(err)
	}
	v := viewOf(t, NewReader(1), dir)
	if len(v.Answers) != 0 {
		t.Errorf("answers = %+v; want none: a link is not read", v.Answers)
	}
}

func TestAnAnswerLogThatIsNotARegularFileIsSkipped(t *testing.T) {
	dir, _ := answerRun(t, "", "")
	if err := os.Mkdir(filepath.Join(dir, "answer-x.log"), 0o755); err != nil {
		t.Fatal(err)
	}
	if v := viewOf(t, NewReader(1), dir); len(v.Answers) != 0 {
		t.Errorf("answers = %+v; want none", v.Answers)
	}
}
