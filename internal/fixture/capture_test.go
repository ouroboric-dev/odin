package fixture

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
)

// tinyOptions is what tiny's fixture.yaml says that its run cannot: its name, its description and comment, its state
// and the operator's last look.
func tinyOptions(t *testing.T) Options {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(tiny, "fixture.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var comment []string
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "#") {
			break
		}
		comment = append(comment, strings.TrimPrefix(strings.TrimPrefix(line, "#"), " "))
	}
	tpl := loadTiny(t)
	return Options{ID: tpl.ID, Version: tpl.Version, Description: tpl.Description, Comment: strings.Join(comment, "\n"),
		State: tinyState, Since: tpl.States[tinyState].Since, LastVisit: tpl.States[tinyState].LastVisit,
		LastVisitAt: tpl.LastVisits[tpl.States[tinyState].LastVisit]}
}

// generated generates tiny into a folder of the test's own and returns it.
func generated(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out")
	generate(t, out, -1, clock)
	return out
}

// capture captures tiny's run from out, a generation of it, into a new folder, and returns the folder.
func capture(t *testing.T, out, store string, o Options) string {
	t.Helper()
	fixture := filepath.Join(t.TempDir(), "tiny", "1")
	var warnings bytes.Buffer
	o.Warn = &warnings
	if err := Capture(filepath.Join(out, "proj"), tinyRun, store, fixture, o); err != nil {
		t.Fatalf("Capture = %v", err)
	}
	if warnings.Len() > 0 {
		t.Logf("warnings:\n%s", warnings.String())
	}
	return fixture
}

// fixtureFiles reads every file and folder of a fixture by its path from the fixture: a file's entry is whether it
// is executable and its bytes.
func fixtureFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || rel == "." {
			return err
		}
		if d.IsDir() {
			files[filepath.ToSlash(rel)+"/"] = "folder"
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		exec := "file"
		if info.Mode()&0o111 != 0 {
			exec = "executable"
		}
		files[filepath.ToSlash(rel)] = exec + "\n" + string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// TestCaptureRoundTrip captures a generation of tiny and wants tiny's fixture back, byte for byte, and the generation
// as it was.
func TestCaptureRoundTrip(t *testing.T) {
	out := generated(t)
	before := snapshot(t, out)
	fixture := capture(t, out, filepath.Join(out, "store"), tinyOptions(t))
	sameFiles(t, fixtureFiles(t, tiny), fixtureFiles(t, fixture))
	after := snapshot(t, out)
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("capture wrote %s into the run it captured", p)
		}
	}
	for p, x := range before {
		if after[p] != x {
			t.Errorf("capture changed %s in the run it captured", p)
		}
	}
	if _, err := Load(fixture); err != nil {
		t.Errorf("Load of the captured fixture = %v", err)
	}
}

// TestCaptureRefusesHome adds a transcript that names a home folder outside the given folders to the run: capture
// refuses it, names the file and the line, and writes nothing.
func TestCaptureRefusesHome(t *testing.T) {
	for name, text := range map[string]string{
		"a home folder":                 "read /home/alice/x\n",
		"a home folder on macOS":        "read /Users/alice/x\n",
		"the user's home":               "read " + os.Getenv("HOME") + "/x\n",
		"a session id":                  "session " + strings.Repeat("a", 8) + "-" + strings.Repeat("b", 4) + "-" + strings.Repeat("c", 4) + "-" + strings.Repeat("d", 4) + "-" + strings.Repeat("e", 12) + "\n",
		"a scratchpad path":             "wrote " + "/tmp/" + "claude-1000/x\n",
		"the bare user's home":          `{"cwd":"` + os.Getenv("HOME") + `"}` + "\n",
		"a bare home folder":            `{"env":"HOME=/home/alice"}` + "\n",
		"a link to the web app":         "see https://" + "claude" + ".ai/x\n",
		"a file URL of a home":          "open file:///home/alice/x\n",
		"a file URL of the user's home": "open file://" + os.Getenv("HOME") + "/x\n",
	} {
		t.Run(name, func(t *testing.T) {
			if strings.Contains(name, "user's home") && (os.Getenv("HOME") == "" || os.Getenv("HOME") == "/") {
				t.Skip("no HOME")
			}
			out := generated(t)
			transcript := filepath.Join(run.Dir(filepath.Join(out, "proj"), tinyRun), "transcript.jsonl")
			if err := os.WriteFile(transcript, []byte("first line\n"+text), 0o644); err != nil {
				t.Fatal(err)
			}
			parent := t.TempDir()
			fixture := filepath.Join(parent, "1")
			err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), fixture, tinyOptions(t))
			if err == nil {
				t.Fatal("Capture: no error")
			}
			t.Log(err)
			if want := "proj/.factory/runs/" + tinyRun + "/transcript.jsonl:2"; !strings.Contains(err.Error(), want) {
				t.Errorf("the refusal does not name %s", want)
			}
			if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
				t.Errorf("the folder of the fixture holds %v, %v; want nothing written", entries, err)
			}
		})
	}
}

// TestCaptureFileURL writes a file URL of the run's project, file:///..., as one of the fixture, file://@@ROOT@@/...,
// as it writes the bare path.
func TestCaptureFileURL(t *testing.T) {
	out := generated(t)
	notes := filepath.Join(run.Dir(filepath.Join(out, "proj"), tinyRun), "notes.txt")
	text := "open file://" + filepath.Join(out, "proj", "umbrella.yaml") + "\n"
	if err := os.WriteFile(notes, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture := capture(t, out, filepath.Join(out, "store"), tinyOptions(t))
	got, err := os.ReadFile(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "notes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "open file://@@ROOT@@/proj/umbrella.yaml\n"; string(got) != want {
		t.Errorf("notes.txt = %q; want %q", got, want)
	}
}

// TestCommittedFixturesHoldNothingForbidden scans every committed fixture, scope and state file as capture scans a
// fixture before it writes it (design §9.2: no file names a home folder, a session id or a scratchpad path). A
// fixture's states/ are written by hand, so capture never scanned them. The scan takes no $HOME: a committed file
// was captured on another machine, so the patterns are what count.
func TestCommittedFixturesHoldNothingForbidden(t *testing.T) {
	for _, root := range []string{"../../testdata/impeccable", "testdata"} {
		if _, err := os.Stat(root); err != nil {
			t.Fatal(err)
		}
		if err := refuseIn(root, ""); err != nil {
			t.Errorf("%s: %v", root, err)
		}
	}
	// The scan finds what it is for, in a file in a folder of its own.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "states"), 0o755); err != nil {
		t.Fatal(err)
	}
	planted := []byte("a\nfile:///home/alice/x\n")
	if err := os.WriteFile(filepath.Join(dir, "states", "x.jsonl"), planted, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := refuseIn(dir, ""); err == nil || !strings.Contains(err.Error(), "states/x.jsonl:2") {
		t.Errorf("refuseIn = %v; want a refusal of states/x.jsonl:2", err)
	}
}

// TestCaptureRefusesCommittedHome commits a file that names a home folder: committed files are taken as they are, so
// capture refuses.
func TestCaptureRefusesCommittedHome(t *testing.T) {
	out := generated(t)
	proj := filepath.Join(out, "proj")
	if err := os.WriteFile(filepath.Join(proj, "notes.md"), []byte("see /home/alice/notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := git(proj, "add", "--", "notes.md"); err != nil {
		t.Fatal(err)
	}
	if err := git(proj, "commit", "-q", "--no-verify", "-m", "Add notes"); err != nil {
		t.Fatal(err)
	}
	err := Capture(proj, tinyRun, filepath.Join(out, "store"), filepath.Join(t.TempDir(), "1"), tinyOptions(t))
	if err == nil || !strings.Contains(err.Error(), "proj/notes.md:1") {
		t.Fatalf("Capture = %v; want a refusal that names proj/notes.md:1", err)
	}
}

// TestCapturePackSame captures the run with a store that does not hold its pack: capture copies the pack it pinned
// into the fixture's own store, byte for byte, and points graph_dir and the realm at it.
func TestCapturePackSame(t *testing.T) {
	out := generated(t)
	store := filepath.Join(t.TempDir(), "store")
	if err := os.Mkdir(store, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture := capture(t, out, store, tinyOptions(t))
	data, err := os.ReadFile(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		GraphDir    string                     `json:"graph_dir"`
		GraphSHA256 string                     `json:"graph_sha256"`
		Realms      map[string]run.RealmRecord `json:"realms"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		t.Fatal(err)
	}
	graph, err := os.ReadFile(filepath.Join(fixture, "template", "store", "graphs", "tiny", "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(graph)
	if got := hex.EncodeToString(sum[:]); got != st.GraphSHA256 {
		t.Errorf("the captured pack's graph.yaml has sha256 %s; the run pinned %s", got, st.GraphSHA256)
	}
	if want := "@@ROOT@@/store/graphs/tiny"; st.GraphDir != want || st.Realms["tiny"].Dir != want {
		t.Errorf("graph_dir %s, the realm's dir %s; want both %s", st.GraphDir, st.Realms["tiny"].Dir, want)
	}
	// The pack, generated from the fixture, is the one the run pinned: the viewer reads it as the same.
	tpl, err := Load(fixture)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(t.TempDir(), "gen")
	if err := Generate(tpl, tinyState, -1, clock, gen); err != nil {
		t.Fatal(err)
	}
	s, err := run.LoadState(run.Dir(filepath.Join(gen, "proj"), tinyRun))
	if err != nil {
		t.Fatal(err)
	}
	if h, err := realm.Hash(s.GraphDir); err != nil || h != s.GraphPackSHA256 {
		t.Errorf("the generated pack's hash is %s, %v; the run pinned %s", h, err, s.GraphPackSHA256)
	}
}

// TestCaptureTimes captures a run whose files hold times inside and outside the run's span: those inside become
// offsets from the run's start, and those outside stay and are warned of, with their file and line.
func TestCaptureTimes(t *testing.T) {
	out := generated(t)
	start := clock.Add(-2*time.Hour - 1500*time.Millisecond) // tiny's stalled state, generated at clock
	gate := filepath.Join(run.Dir(filepath.Join(out, "proj"), tinyRun), "gate.yaml")
	text := "asked: " + start.Add(time.Second).Format(time.RFC3339Nano) + "\nolder: " + start.Add(-time.Hour).Format(time.RFC3339Nano) + "\n"
	if err := os.WriteFile(gate, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(t.TempDir(), "1")
	var warnings bytes.Buffer
	o := tinyOptions(t)
	o.Warn = &warnings
	if err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), fixture, o); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "gate.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "asked: @@T+1000@@\nolder: " + start.Add(-time.Hour).Format(time.RFC3339Nano) + "\n"; string(data) != want {
		t.Errorf("gate.yaml is captured as\n%s\nwant\n%s", data, want)
	}
	if want := "proj/.factory/runs/" + tinyRun + "/gate.yaml:2"; !strings.Contains(warnings.String(), want) {
		t.Errorf("the warnings do not name %s:\n%s", want, warnings.String())
	}
}

// TestCaptureDropsTheLoginName adds the events that name the person who answered to the run's ledger: the fixture, which
// is public, has the events and not the name.
func TestCaptureDropsTheLoginName(t *testing.T) {
	out := generated(t)
	dir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	s, err := run.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	l, err := ledger.Open(filepath.Join(dir, "ledger.jsonl"), s.Ledger)
	if err != nil {
		t.Fatal(err)
	}
	names := []gungnir.EventName{gungnir.EventGateApproved, gungnir.EventPartMerged, gungnir.EventPartLive}
	for _, name := range names {
		e := gungnir.Event{Name: name, Run: tinyRun, Repository: "repos/tiny", Commit: strings.Repeat("a", 40), Login: "sam-the-approver", Time: clock.UTC()}
		if err := l.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	files := fixtureFiles(t, capture(t, out, filepath.Join(out, "store"), tinyOptions(t)))
	for p, text := range files {
		if strings.Contains(text, "sam-the-approver") || strings.Contains(text, "ygg.person.login") {
			t.Errorf("%s holds the login name", p)
		}
	}
	led := files["template/proj/.factory/runs/"+tinyRun+"/ledger.jsonl"]
	for _, name := range names {
		if !strings.Contains(led, `"event":"`+string(name)+`"`) {
			t.Errorf("the captured ledger has no %s", name)
		}
	}
}

// TestCaptureRefusesUncommitted adds a file outside .factory/ that is not committed: the template cannot hold it, so
// capture refuses.
func TestCaptureRefusesUncommitted(t *testing.T) {
	out := generated(t)
	if err := os.WriteFile(filepath.Join(out, "proj", "draft.md"), []byte("draft\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), filepath.Join(t.TempDir(), "1"), tinyOptions(t))
	if err == nil || !strings.Contains(err.Error(), "draft.md") {
		t.Fatalf("Capture = %v; want a refusal that names draft.md", err)
	}
}

// TestCaptureDefaults captures with no since and no last visit: since is the time from the last event to now, and the
// last visit is at the last event.
func TestCaptureDefaults(t *testing.T) {
	out := generated(t)
	o := tinyOptions(t)
	o.Since, o.Now, o.LastVisit, o.LastVisitAt = -1, clock.Add(39*time.Hour+250*time.Millisecond), "", -1
	tpl, err := Load(capture(t, out, filepath.Join(out, "store"), o))
	if err != nil {
		t.Fatal(err)
	}
	// The last event is at clock - 2 h, so now is 41 h and 250 ms after it: to the second, 41 h.
	if st := tpl.States[tinyState]; st.Since != 39*time.Hour+2*time.Hour || st.LastVisit != "last-event" || tpl.LastVisits["last-event"] != 1500*time.Millisecond {
		t.Errorf("state %+v, last visits %v; want since 41h and the last visit at the last event, 1.5 s", st, tpl.LastVisits)
	}
}

// TestCaptureOutMustBeNew refuses an out that holds a file, and leaves the file.
func TestCaptureOutMustBeNew(t *testing.T) {
	out := generated(t)
	fixture := t.TempDir()
	if err := os.WriteFile(filepath.Join(fixture, "kept.txt"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), fixture, tinyOptions(t)); err == nil {
		t.Fatal("Capture into a folder that holds a file: no error")
	}
	if data, err := os.ReadFile(filepath.Join(fixture, "kept.txt")); err != nil || string(data) != "mine\n" {
		t.Errorf("the file in the folder is now %q, %v; want it as it was", data, err)
	}
}

// TestLoadRefusesPlaceholderNames refuses @@ in the name of a file or a folder of the template.
func TestLoadRefusesPlaceholderNames(t *testing.T) {
	for name, rel := range map[string]string{
		"a file":   "template/store/@@ROOT@@.txt",
		"a folder": "template/store/@@T+0@@/note.txt",
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyTiny(t)
			p := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Load(dir)
			if err == nil || !strings.Contains(err.Error(), "@@ in its name") {
				t.Fatalf("Load = %v; want a refusal of @@ in a name", err)
			}
			t.Log(err)
		})
	}
}

// TestLoadRefusesHashOfRunJSON refuses a hash placeholder of run.json: Save rewrites run.json after the hashes are
// written, so the hash would not be its own.
func TestLoadRefusesHashOfRunJSON(t *testing.T) {
	dir := copyTiny(t)
	runJSON := "proj/.factory/runs/" + tinyRun + "/run.json"
	edit := func(rel, old, new string) {
		t.Helper()
		p := filepath.Join(dir, "template", filepath.FromSlash(rel))
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(data, []byte(old)) {
			t.Fatalf("%s holds no %q", rel, old)
		}
		if err := os.WriteFile(p, bytes.ReplaceAll(data, []byte(old), []byte(new)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Neither run.json nor factory.yaml is hashed by another placeholder, so only the new rule refuses it.
	edit(runJSON, "@@SHA256:factory.yaml@@", strings.Repeat("0", 64))
	edit("proj/.factory/runs/"+tinyRun+"/ledger.jsonl", "@@SHA256:factory.yaml@@", strings.Repeat("0", 64))
	edit("factory.yaml", "mode: step-by-step", "mode: step-by-step\n# @@SHA256:"+runJSON+"@@")
	_, err := Load(dir)
	if err == nil || !strings.Contains(err.Error(), "rewrites") {
		t.Fatalf("Load = %v; want a refusal of a hash of run.json", err)
	}
	t.Log(err)
}

// TestCaptureSpanHoldsRunJSON moves run.json's created 1 s before the first event and updated 1 s after the last, as
// Odin writes them: the span runs from the earliest of the two starts to the latest of the two ends, so capture writes
// both as placeholders, with no warning, and the generator puts them back at the same distances from the events.
func TestCaptureSpanHoldsRunJSON(t *testing.T) {
	out := generated(t)
	dir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	events := readLedger(t, out)
	s, err := run.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Created, s.Updated = events[0].Time.Add(-time.Second), events[1].Time.Add(time.Second)
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(t.TempDir(), "1")
	var warnings bytes.Buffer
	o := tinyOptions(t)
	o.Warn = &warnings
	if err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), fixture, o); err != nil {
		t.Fatal(err)
	}
	if warnings.Len() > 0 {
		t.Errorf("capture warned:\n%s", warnings.String())
	}
	runJSON, err := os.ReadFile(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	ledgerText, err := os.ReadFile(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"created": "@@T+0@@"`, `"updated": "@@T+3500@@"`} {
		if !strings.Contains(string(runJSON), want) {
			t.Errorf("run.json holds no %s:\n%s", want, runJSON)
		}
	}
	for _, want := range []string{`"time":"@@T+1000@@"`, `"time":"@@T+2500@@"`} {
		if !strings.Contains(string(ledgerText), want) {
			t.Errorf("the ledger holds no %s:\n%s", want, ledgerText)
		}
	}
	tpl, err := Load(fixture)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(t.TempDir(), "gen")
	if err := Generate(tpl, tinyState, -1, clock, gen); err != nil {
		t.Fatal(err)
	}
	got := readLedger(t, gen)
	st, err := run.LoadState(run.Dir(filepath.Join(gen, "proj"), tinyRun))
	if err != nil {
		t.Fatal(err)
	}
	// since still counts from the last event; created and updated keep their distances from the events.
	if !got[1].Time.Equal(clock.Add(-2*time.Hour)) || !st.Created.Equal(got[0].Time.Add(-time.Second)) || !st.Updated.Equal(got[1].Time.Add(time.Second)) {
		t.Errorf("events at %v and %v, created %v, updated %v; want the last event 2 h before now, created 1 s before the first, updated 1 s after the last",
			got[0].Time, got[1].Time, st.Created, st.Updated)
	}
}

// TestCaptureKeepsTheRunsHome captures a run file that names the run's own home, .factory/runs/<run>/home: a folder
// named home inside a path is no home folder.
func TestCaptureKeepsTheRunsHome(t *testing.T) {
	out := generated(t)
	dir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	if err := os.WriteFile(filepath.Join(dir, "env.txt"), []byte("HOME="+filepath.Join(dir, "home", "cache")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture := capture(t, out, filepath.Join(out, "store"), tinyOptions(t))
	data, err := os.ReadFile(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "env.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "HOME=@@ROOT@@/proj/.factory/runs/" + tinyRun + "/home/cache\n"; string(data) != want {
		t.Errorf("env.txt is captured as %q, want %q", data, want)
	}
}

// TestCaptureRefusesSessionTrailer commits with a session trailer: git.yaml would carry it, so capture refuses.
func TestCaptureRefusesSessionTrailer(t *testing.T) {
	out := generated(t)
	proj := filepath.Join(out, "proj")
	if err := os.WriteFile(filepath.Join(proj, "notes.md"), []byte("notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := git(proj, "add", "--", "notes.md"); err != nil {
		t.Fatal(err)
	}
	if err := git(proj, "commit", "-q", "--no-verify", "-m", "Add notes\n\n"+"Claude-"+"Session: x"); err != nil {
		t.Fatal(err)
	}
	err := Capture(proj, tinyRun, filepath.Join(out, "store"), filepath.Join(t.TempDir(), "1"), tinyOptions(t))
	if err == nil || !strings.Contains(err.Error(), "git.yaml:") {
		t.Fatalf("Capture = %v; want a refusal that names git.yaml", err)
	}
	t.Log(err)
}

// copyDir copies the files under src to dst.
func copyDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// commitAll makes dir a git repository with every file in it committed.
func commitAll(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", "--template="}, {"add", "-A"}, {"commit", "-q", "--no-verify", "-m", "pack"}} {
		if err := git(dir, args...); err != nil {
			t.Fatal(err)
		}
	}
}

// TestCaptureLeavesPackGit makes the pinned pack a git repository, inside the store and outside it: the fixture holds
// no .git.
func TestCaptureLeavesPackGit(t *testing.T) {
	for _, inStore := range []bool{true, false} {
		t.Run(fmt.Sprintf("in the store %v", inStore), func(t *testing.T) {
			out := generated(t)
			commitAll(t, filepath.Join(out, "store", "graphs", "tiny"))
			store := filepath.Join(out, "store")
			if !inStore {
				store = t.TempDir()
			}
			fixture := capture(t, out, store, tinyOptions(t))
			for p := range fixtureFiles(t, fixture) {
				if strings.Contains("/"+p, "/.git/") || strings.HasSuffix(p, "/.git") {
					t.Errorf("the fixture holds %s", p)
				}
			}
			if _, err := os.Stat(filepath.Join(fixture, "template", "store", "graphs", "tiny", "graph.yaml")); err != nil {
				t.Errorf("the pack is not in the fixture: %v", err)
			}
		})
	}
}

// TestCaptureReusesStorePack runs a pack outside the store whose copy the store already holds, at the place capture
// would put it: the same pack is reused, and a pack that differs in a file, or has a file more, is refused.
func TestCaptureReusesStorePack(t *testing.T) {
	for name, c := range map[string]struct {
		change func(pack string) error
		refuse bool
	}{
		"the same pack": {func(string) error { return nil }, false},
		"a changed file": {func(p string) error {
			return os.WriteFile(filepath.Join(p, "prompts", "design.md"), []byte("Other.\n"), 0o644)
		}, true},
		"a file more":      {func(p string) error { return os.WriteFile(filepath.Join(p, "extra.md"), []byte("x\n"), 0o644) }, true},
		"a file less":      {func(p string) error { return os.Remove(filepath.Join(p, "prompts", "design.md")) }, true},
		"with its own git": {func(p string) error { commitAll(t, p); return nil }, false},
	} {
		t.Run(name, func(t *testing.T) {
			out := generated(t)
			store := t.TempDir()
			pack := filepath.Join(store, "graphs", "tiny")
			copyDir(t, filepath.Join(out, "store", "graphs", "tiny"), pack)
			if err := c.change(pack); err != nil {
				t.Fatal(err)
			}
			fixture := filepath.Join(t.TempDir(), "1")
			err := Capture(filepath.Join(out, "proj"), tinyRun, store, fixture, tinyOptions(t))
			if c.refuse {
				if err == nil {
					t.Fatal("Capture: no error")
				}
				t.Log(err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "run.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), `"graph_dir": "@@ROOT@@/store/graphs/tiny"`) {
				t.Errorf("graph_dir does not point at the store's pack:\n%s", data)
			}
		})
	}
}

// TestCaptureInclude captures a run whose factory.yaml names its script in a folder outside the project and the
// store: --include copies the folder into the fixture's store and writes its paths there.
func TestCaptureInclude(t *testing.T) {
	out := generated(t)
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(out, "store", "script.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(elsewhere, "script.yaml"), script, 0o644); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(out, "factory.yaml")
	cfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg = bytes.Replace(cfg, []byte(filepath.Join(out, "store", "script.yaml")), []byte(filepath.Join(elsewhere, "script.yaml")), 1)
	if err := os.WriteFile(cfgPath, cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	dir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	s, err := run.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(cfg)
	s.ConfigSHA256 = hex.EncodeToString(sum[:])
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	o := tinyOptions(t)
	o.Include = []Include{{Dir: elsewhere, Sub: "scripts"}}
	fixture := capture(t, out, filepath.Join(out, "store"), o)
	got, err := os.ReadFile(filepath.Join(fixture, "template", "factory.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `script: "@@ROOT@@/store/scripts/script.yaml"`) {
		t.Errorf("factory.yaml does not name the included script:\n%s", got)
	}
	if data, err := os.ReadFile(filepath.Join(fixture, "template", "store", "scripts", "script.yaml")); err != nil || !bytes.Equal(data, script) {
		t.Errorf("store/scripts/script.yaml = %q, %v; want the script", data, err)
	}
	runJSON, err := os.ReadFile(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(runJSON), `"config_sha256": "@@SHA256:factory.yaml@@"`) {
		t.Errorf("config_sha256 is not the hash of factory.yaml:\n%s", runJSON)
	}
	// A folder of the fixture's store is no place to include into.
	o.Include = []Include{{Dir: elsewhere, Sub: "graphs"}}
	if err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), filepath.Join(t.TempDir(), "1"), o); err == nil {
		t.Error("an include onto the store's graphs: no error")
	}
}

// TestLoadRefusesGit refuses a .git anywhere in the template: the project's history is git.yaml, and a pack's is
// none of the fixture's.
func TestLoadRefusesGit(t *testing.T) {
	for name, rel := range map[string]string{
		"a .git file":   "template/store/graphs/tiny/.git",
		"a .git folder": "template/store/graphs/tiny/.git/HEAD",
		"the project's": "template/proj/.git/HEAD",
	} {
		t.Run(name, func(t *testing.T) {
			dir := copyTiny(t)
			p := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := Load(dir)
			if err == nil || !strings.Contains(err.Error(), ".git") {
				t.Fatalf("Load = %v; want a refusal of the .git", err)
			}
			t.Log(err)
		})
	}
}

// TestCaptureEmptyRepo captures a project whose repository has no commit, with only .factory/ in it: git.yaml has
// no commits, and the fixture loads and generates.
func TestCaptureEmptyRepo(t *testing.T) {
	out := generated(t)
	proj := filepath.Join(out, "proj")
	if err := os.RemoveAll(filepath.Join(proj, ".git")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(proj, "umbrella.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := git(proj, "init", "-q", "--template=", "--initial-branch=main"); err != nil {
		t.Fatal(err)
	}
	fixture := capture(t, out, filepath.Join(out, "store"), tinyOptions(t))
	data, err := os.ReadFile(filepath.Join(fixture, "template", "git.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(data), "commits: []\n") {
		t.Errorf("git.yaml is\n%s\nwant commits: []", data)
	}
	tpl, err := Load(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := Generate(tpl, tinyState, -1, clock, filepath.Join(t.TempDir(), "gen")); err != nil {
		t.Fatal(err)
	}
}

// TestGenerateNoCommits generates a template whose git.yaml has no commits: the project is an empty repository, the
// same in two generations with the same clock, and the run is there.
func TestGenerateNoCommits(t *testing.T) {
	dir := copyTiny(t)
	if err := os.WriteFile(filepath.Join(dir, "template", "git.yaml"), []byte("commits: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tpl, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := Generate(tpl, tinyState, -1, clock, out); err != nil {
		t.Fatal(err)
	}
	first := snapshot(t, out)
	if err := os.Rename(out, out+".first"); err != nil {
		t.Fatal(err)
	}
	if err := Generate(tpl, tinyState, -1, clock, out); err != nil {
		t.Fatal(err)
	}
	sameFiles(t, first, snapshot(t, out))
	for _, p := range []string{"factory.yaml", "visit.json", "proj/.git/HEAD", "proj/umbrella.yaml",
		"proj/.factory/runs/" + tinyRun + "/ledger.jsonl", "proj/.factory/runs/" + tinyRun + "/run.json"} {
		if _, ok := first[p]; !ok {
			t.Errorf("no %s in the output", p)
		}
	}
	if _, err := ledger.Verify(filepath.Join(run.Dir(filepath.Join(out, "proj"), tinyRun), "ledger.jsonl"), mustState(t, out).Ledger); err != nil {
		t.Errorf("ledger.Verify = %v", err)
	}
}

// mustState is run.json of tiny's run generated in out.
func mustState(t *testing.T, out string) *run.State {
	t.Helper()
	s, err := run.LoadState(run.Dir(filepath.Join(out, "proj"), tinyRun))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCaptureLeavesOutWhatTheRunKept(t *testing.T) {
	out := generated(t)
	dir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	for _, name := range []string{"kept/skills.json", "kept/realms/x/pack.yaml", "kept.part/half"} {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, []byte("a skill of the private folder\n"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range fixtureFiles(t, capture(t, out, filepath.Join(out, "store"), tinyOptions(t))) {
		if strings.Contains(name, "/kept") || strings.Contains(body, "a skill of the private folder") {
			t.Errorf("the fixture has %s", name)
		}
	}
}

// TestCaptureExclude leaves a run's transcripts out: a transcript that names a home folder is refused without the
// exclude, and left out with it.
func TestCaptureExclude(t *testing.T) {
	out := generated(t)
	dir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	if err := os.MkdirAll(filepath.Join(dir, "transcripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "transcripts", "x.jsonl"), []byte("read /home/alice/y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := tinyOptions(t)
	err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), filepath.Join(t.TempDir(), "1"), o)
	if err == nil || !strings.Contains(err.Error(), "transcripts/x.jsonl:1") {
		t.Fatalf("Capture with no exclude = %v; want a refusal that names transcripts/x.jsonl:1", err)
	}
	o.Exclude = []string{"transcripts"}
	fixture := capture(t, out, filepath.Join(out, "store"), o)
	if _, err := os.Stat(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "transcripts")); !os.IsNotExist(err) {
		t.Errorf("the transcripts are in the fixture: %v", err)
	}
	for _, bad := range []string{"nothing", "../locks", "/abs", "transcripts/../..", ".", "run.json", "ledger.jsonl", ""} {
		o.Exclude = []string{bad}
		err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), filepath.Join(t.TempDir(), "1"), o)
		if err == nil {
			t.Errorf("--exclude %q: no error", bad)
			continue
		}
		t.Logf("--exclude %q: %v", bad, err)
	}
}
