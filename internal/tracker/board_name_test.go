package tracker

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

func boardText(t *testing.T, dir string) string {
	t.Helper()
	l := Local{Project: dir}
	b, err := l.Board(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var w bytes.Buffer
	WriteBoardNames(&w, b, l.RunNames())
	return w.String()
}

func TestBoardShowsRunName(t *testing.T) {
	tasks := []schema.FeatureRecord{task("g-T1", "repos/api", schema.TaskDone, "")}
	dir := project(t, tasks, func(s *run.State) { s.Name = "My named run" })
	out := boardText(t, dir)
	if !strings.Contains(out, "title of g-T1  "+runID+" My named run") {
		t.Errorf("the card shows no run id and name:\n%s", out)
	}
	if strings.Contains(out, "My named run  ") {
		t.Errorf("the name is not cleaned:\n%q", out)
	}

	// WriteBoard, with no names, shows the id alone.
	l := Local{Project: dir}
	b, _ := l.Board(context.Background())
	var w bytes.Buffer
	WriteBoard(&w, b)
	if strings.Contains(w.String(), "My named run") || !strings.Contains(w.String(), runID) {
		t.Errorf("WriteBoard:\n%s", w.String())
	}

	// A long name is clipped.
	dir = project(t, tasks, func(s *run.State) { s.Name = strings.Repeat("x", 80) })
	if out := boardText(t, dir); strings.Contains(out, strings.Repeat("x", 70)) {
		t.Errorf("the name is not clipped:\n%s", out)
	}
}

func TestBoardShowsTheIdAloneWhenRunJSONCannotBeRead(t *testing.T) {
	dir := project(t, []schema.FeatureRecord{task("g-T1", "repos/api", schema.TaskDone, "")}, nil)
	if err := os.WriteFile(filepath.Join(dir, ".factory", "runs", runID, "run.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := (Local{Project: dir}).RunNames(); len(n) != 0 {
		t.Errorf("RunNames = %v, want none", n)
	}
	out := boardText(t, dir)
	if !strings.Contains(out, "title of g-T1  "+runID+"\n") {
		t.Errorf("the card does not show the id alone:\n%s", out)
	}
}
