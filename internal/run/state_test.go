package run

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

func TestRunIDs(t *testing.T) {
	t.Parallel()
	id, err := NewID(time.Date(2026, 10, 15, 14, 22, 33, 0, time.UTC), bytes.NewReader([]byte{0xa1, 0xb2, 0xc3}))
	if err != nil || id != "20261015-142233-a1b2c3" {
		t.Errorf("NewID() = %q, %v", id, err)
	}
	if id, err := NewIDNow(); err != nil || !ValidID(id) {
		t.Errorf("NewIDNow() = %q, %v", id, err)
	}
	for _, bad := range []string{"", "../../etc", "20261015-142233-a1b2c3/..", "20261015-142233-A1B2C3", "x"} {
		if ValidID(bad) {
			t.Errorf("ValidID(%q) = true", bad)
		}
	}
}

func TestStateSaveIsAtomicAndRoundTrips(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s := &State{ID: "20261015-142233-a1b2c3", Status: StatusStopped, Mode: gungnir.ModeKeyPoints,
		Position: 2, Attempts: map[string]int{"design": 1}, Pending: "design-gate",
		Usage: gungnir.Usage{InTok: 5, Turns: 1}}
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Pending != "design-gate" || got.Attempts["design"] != 1 || got.Usage.InTok != 5 || got.Schema != StateSchema {
		t.Errorf("LoadState() = %+v", got)
	}
	if got.Reasons == nil || got.Summaries == nil {
		t.Error("LoadState() left a map nil; the engine writes to it")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("Save() left %d files, want only run.json", len(entries))
	}
}

func TestLoadStateRefusesWhatOdinDidntWrite(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"an unknown field": `{"schema":"ygg.run/v1","id":"x","pwned":true}`,
		"another schema":   `{"schema":"ygg.run/v9","id":"x"}`,
		"not JSON":         `{`,
	} {
		os.WriteFile(filepath.Join(dir, "run.json"), []byte(body), 0o644)
		if _, err := LoadState(dir); err == nil {
			t.Errorf("%s: LoadState() = nil error", name)
		}
	}
}

func TestLockAllowsOneProcess(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	unlock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir); !errors.Is(err, ErrInUse) {
		t.Errorf("a second Lock() = %v, want ErrInUse", err)
	}
	unlock()
	if !strings.Contains(ErrInUse.Error(), "another ygg process") {
		t.Error("ErrInUse doesn't say what holds the run")
	}
}

// Locked says that a ygg holds the run, that none does, or that it cannot tell (here the lock is a link to itself).
func TestLockedHasThreeAnswers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	is := func(what string, wantHeld, wantKnown bool) {
		t.Helper()
		if held, known := Locked(dir); held != wantHeld || known != wantKnown {
			t.Errorf("%s: Locked() = %t, %t; want %t, %t", what, held, known, wantHeld, wantKnown)
		}
	}
	is("no lock file", false, true)
	unlock, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	is("held", true, true)
	unlock()
	is("released", false, true)
	path := filepath.Join(dir, "lock")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path); err != nil {
		t.Fatal(err)
	}
	is("a lock that cannot be looked at", false, false)
}

// A run of a ygg that kept the agent and the model of each role alone still reads, and goes on; it has no steps, and
// nothing makes them up.
func TestAnOlderRunHasRolesOnly(t *testing.T) {
	t.Parallel()
	o := Options{Project: treetest.Project(t, "repos/app"), Config: loopConfig(t, loopRoles), Graph: loopRealm(t, nil)}
	r, err := Start(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	id, dir := r.State.ID, r.Dir
	r.Close()
	file := filepath.Join(dir, "run.json")
	var fields map[string]any
	if err := json.Unmarshal(mustRead(t, file), &fields); err != nil {
		t.Fatal(err)
	}
	if fields["steps"] == nil {
		t.Fatal("run.json has no steps to take out")
	}
	delete(fields, "steps")
	delete(fields, "serve")
	b, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if s.Steps != nil || s.Serve != nil || s.Roles["reviewer"] != (RoleRecord{Agent: "scripted", Model: "none"}) {
		t.Errorf("an older run.json is read as steps %v, serve %v, roles %v", s.Steps, s.Serve, s.Roles)
	}
	if r, err = Open(ctx, o.Project, id, ""); err != nil {
		t.Fatalf("an older run does not go on: %v", err)
	}
	r.Close()
}

// newerRunJSON is the run.json of a saved state, with fields this build does not know, as a newer ygg would write
// them: one in a loop's state and one at the top.
func newerRunJSON(t *testing.T, dir string) {
	t.Helper()
	s := &State{ID: "20261210-010203-a1b2c3", Status: StatusStopped, Outputs: map[string]OutputRef{},
		Loops: map[string]*LoopRecord{"build": {}}}
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Replace(string(b), `"state": {`, `"state": {"next_look": 3,`, 1)
	body = strings.Replace(body, `{`, `{"newer_note": "x",`, 1)
	if body == string(b) || !strings.Contains(body, "next_look") {
		t.Fatalf("the run.json has no loop state to add a field to:\n%s", b)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAReaderReadsARunOfANewerYgg(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	newerRunJSON(t, dir)
	s, err := LoadStateToRead(dir)
	if err != nil {
		t.Fatalf("LoadStateToRead() = %v; a reader ignores the fields it does not know", err)
	}
	if s.ID != "20261210-010203-a1b2c3" || s.Loops["build"] == nil || s.Reasons == nil {
		t.Errorf("LoadStateToRead() = %+v", s)
	}
	if want := []string{"newer_note", "next_look"}; !slices.Equal(s.Unknown, want) {
		t.Errorf("Unknown = %q, want %q", s.Unknown, want)
	}
	for name, body := range map[string]string{
		"another schema": `{"schema":"ygg.run/v9","id":"x","pwned":true}`,
		"not JSON":       `{`,
	} {
		os.WriteFile(filepath.Join(dir, "run.json"), []byte(body), 0o644)
		if _, err := LoadStateToRead(dir); err == nil {
			t.Errorf("%s: LoadStateToRead() = nil error", name)
		}
	}
}

func TestAWriterRefusesARunOfANewerYggAndSaysWhy(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	newerRunJSON(t, dir)
	_, err := LoadState(dir)
	want := dir + "/run.json was written by a newer ygg (it has fields this ygg does not know: newer_note, next_look); update ygg to go on with this run"
	if err == nil || err.Error() != want {
		t.Errorf("LoadState() = %v\nwant %s", err, want)
	}
	if !errors.Is(err, ErrNewerRun) {
		t.Errorf("LoadState() = %v, want ErrNewerRun", err)
	}
}

// A state a reader read keeps the fields it did not know only in run.json: saving it would drop them, so Save refuses.
func TestAStateReadWithUnknownFieldsIsNotSaved(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	newerRunJSON(t, dir)
	before, _ := os.ReadFile(filepath.Join(dir, "run.json"))
	s, err := LoadStateToRead(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save(dir); !errors.Is(err, ErrNewerRun) {
		t.Errorf("Save() = %v, want ErrNewerRun", err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, "run.json")); !bytes.Equal(after, before) {
		t.Error("the refused Save() changed run.json")
	}
}
