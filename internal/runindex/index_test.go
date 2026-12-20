package runindex

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	id1 = "20261220-090000-a1b2c3"
	id2 = "20261220-090100-d4e5f6"
	id3 = "20261220-090200-0a0b0c"
)

func line(event, id, ws string) Line {
	return Line{Event: event, Run: id, Workspace: ws, Dir: "/w/p/.factory/runs/" + id, Time: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC),
		Graph: "software", Brief: "Build the thing", Org: "example-org", Product: "example-studio"}
}

func TestAppendAndFold(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	i := Open(cfg)
	if refs, err := i.Runs("es"); err != nil || len(refs) != 0 {
		t.Fatalf("a missing index: %v, %v; want none and no error", refs, err)
	}
	end := line("end", id1, "es")
	end.Leaf = "repos/app"
	for _, l := range []Line{line("start", id1, "es"), line("start", id2, "es"), line("start", id3, ""), end} {
		if err := i.Append(l); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(cfg, "index.jsonl")
	st, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
	// A line of another shape and a torn last line are skipped; an append after a torn line still reads.
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(f, "not json\n[1,2]\n{\"event\":\"start\",\"run\":\"../../etc\",\"dir\":\"/x\"}\n{\"event\":\"start\",\"run\":\""+id2+"\",\"workspace\":\"other\"")
	f.Close()
	if refs, err := i.Runs("es"); err != nil || len(refs) != 2 {
		t.Fatalf("runs with a torn last line: %v, %v; want 2", refs, err)
	}
	if err := i.Append(line("start", "20261220-090300-abcdef", "es")); err != nil {
		t.Fatal(err)
	}
	refs, err := i.Runs("es")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Ref{}
	for _, r := range refs {
		got[r.Run] = r
	}
	if len(got) != 3 {
		t.Fatalf("runs of es: %+v; want 3", refs)
	}
	want := Ref{Run: id1, Workspace: "es", Dir: "/w/p/.factory/runs/" + id1, Graph: "software", Brief: "Build the thing",
		Org: "example-org", Product: "example-studio", Leaf: "repos/app", Ended: true}
	if !reflect.DeepEqual(got[id1], want) {
		t.Errorf("folded run:\n got %+v\nwant %+v", got[id1], want)
	}
	if got[id2].Ended {
		t.Error("a run with only a start line is ended")
	}
	if un, _ := i.Runs(""); len(un) != 1 || un[0].Run != id3 {
		t.Errorf("unassigned runs: %+v", un)
	}
	// The last line wins: a start after an end makes the run live again, and a line of another workspace moves it.
	if err := i.Append(line("start", id1, "es")); err != nil {
		t.Fatal(err)
	}
	if err := i.Append(line("start", id2, "other")); err != nil {
		t.Fatal(err)
	}
	refs, _ = i.Runs("es")
	for _, r := range refs {
		if r.Run == id1 && r.Ended {
			t.Error("the last line, a start, did not win")
		}
		if r.Run == id2 {
			t.Error("the run moved to another workspace is still listed under es")
		}
	}
	if l, ok := i.Last("/w/p/.factory/runs/" + id2); !ok || l.Workspace != "other" {
		t.Errorf("Last: %+v %v", l, ok)
	}
	if _, ok := i.Last("/w/p/.factory/runs/20261220-235959-ffffff"); ok {
		t.Error("Last found a run the index does not hold")
	}
}

func TestEmptyIndexFile(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, "index.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if refs, err := Open(cfg).Runs(""); err != nil || len(refs) != 0 {
		t.Errorf("an empty index: %v, %v", refs, err)
	}
}

func TestAppendMakesTheFolder(t *testing.T) {
	t.Parallel()
	cfg := filepath.Join(t.TempDir(), "made", "ygg")
	if err := Open(cfg).Append(line("start", id1, "")); err != nil {
		t.Fatal(err)
	}
	if refs, _ := Open(cfg).Runs(""); len(refs) != 1 {
		t.Errorf("refs %v", refs)
	}
}

func TestConcurrentAppend(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	i := Open(cfg)
	var wg sync.WaitGroup
	errs := make(chan error, 50)
	for n := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l := line("start", fmt.Sprintf("20261220-090000-%06x", n), "es")
			l.Brief = strings.Repeat("b", 120)
			errs <- Open(cfg).Append(l)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	f, err := os.Open(filepath.Join(cfg, "index.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	count := 0
	for sc.Scan() {
		var l Line
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Errorf("line %d does not parse: %v: %q", count+1, err, sc.Text())
		}
		count++
	}
	if count != 50 {
		t.Errorf("%d lines, want 50", count)
	}
	if refs, _ := i.Runs("es"); len(refs) != 50 {
		t.Errorf("%d runs, want 50", len(refs))
	}
}

func TestForget(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	i := Open(cfg)
	for _, l := range []Line{line("start", id1, "es"), line("start", id2, "other"), line("end", id1, "es"), line("start", id3, "")} {
		if err := i.Append(l); err != nil {
			t.Fatal(err)
		}
	}
	if err := i.Forget("es"); err != nil {
		t.Fatal(err)
	}
	if refs, _ := i.Runs("es"); len(refs) != 0 {
		t.Errorf("es still has %v", refs)
	}
	if refs, _ := i.Runs("other"); len(refs) != 1 {
		t.Errorf("other lost its run: %v", refs)
	}
	if refs, _ := i.Runs(""); len(refs) != 1 {
		t.Errorf("unassigned lost its run: %v", refs)
	}
	st, err := os.Stat(filepath.Join(cfg, "index.jsonl"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("after Forget: %v %v", st, err)
	}
	if err := Open(t.TempDir()).Forget("es"); err != nil {
		t.Errorf("Forget with no index: %v", err)
	}
}

// snapshot is every path under root with its size and mode, and the bytes of each file.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		v := fmt.Sprintf("%v %d %v", info.Mode(), info.Size(), info.ModTime().UnixNano())
		if d.Type().IsRegular() {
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
	return out
}

func writeRun(t *testing.T, project, id, body string) {
	t.Helper()
	dir := filepath.Join(project, ".factory", "runs", id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReindex(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	cfg := t.TempDir()
	a := filepath.Join(root, "a", "project")
	writeRun(t, a, id1, `{"schema":"ygg.run/v3","id":"`+id1+`","status":"done","graph":"software","leaves":{"repos/app":{}}}`)
	writeRun(t, a, id2, `{"schema":"ygg.run/v3","id":"`+id2+`","status":"stopped","graph":"change"}`)
	writeRun(t, a, "not-a-run-id", `{}`)
	writeRun(t, filepath.Join(root, "1", "2", "3", "4", "5"), id3, `{}`) // deeper than 4
	before := snapshot(t, root)
	i := Open(cfg)
	added, err := i.Reindex("es", root)
	if err != nil || added != 2 {
		t.Fatalf("first reindex: %d, %v; want 2", added, err)
	}
	added, err = i.Reindex("es", root)
	if err != nil || added != 0 {
		t.Fatalf("second reindex: %d, %v; want 0", added, err)
	}
	if after := snapshot(t, root); !reflect.DeepEqual(before, after) {
		t.Error("reindex changed the tree it scanned")
	}
	refs, err := i.Runs("es")
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(refs, func(x, y int) bool { return refs[x].Run < refs[y].Run })
	if len(refs) != 2 || refs[0].Run != id1 || refs[1].Run != id2 {
		t.Fatalf("refs %+v", refs)
	}
	if refs[0].Dir != filepath.Join(a, ".factory", "runs", id1) || refs[0].Graph != "software" || refs[0].Leaf != "repos/app" || refs[0].Ended {
		t.Errorf("reindexed line: %+v", refs[0])
	}
	// A run folder indexed under another workspace is held already.
	other := Open(t.TempDir())
	held := line("start", id1, "x")
	held.Dir = filepath.Join(a, ".factory", "runs", id1)
	if err := other.Append(held); err != nil {
		t.Fatal(err)
	}
	if added, _ := other.Reindex("es", root); added != 1 {
		t.Errorf("reindex with one run held: added %d, want 1", added)
	}
	if _, err := i.Reindex("es", filepath.Join(root, "missing")); err == nil {
		t.Error("a missing root is not an error")
	}
}

// A lock that another process holds for longer than the wait makes Append fail after about lockWait, so ygg run only
// warns, and never hangs.
func TestAppendGivesUpOnAHeldLock(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	i := Open(cfg)
	if err := i.Append(line("start", id1, "es")); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(cfg, "index.jsonl"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- i.Append(line("start", id2, "es")) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("Append wrote while another held the lock")
		}
		if waited := time.Since(start); waited < time.Second {
			t.Errorf("Append gave up after %v, want about %v", waited, lockWait)
		}
	case <-time.After(lockWait + 5*time.Second):
		t.Fatal("Append still waits for the lock")
	}
	syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	if refs, _ := i.Runs("es"); len(refs) != 1 {
		t.Errorf("refs %+v, want only the first run", refs)
	}
}

// A line longer than any scanner buffer is skipped alone: the lines after it still fold.
func TestAHugeLineSkipsOnlyItself(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	i := Open(cfg)
	if err := i.Append(line("start", id1, "es")); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(cfg, "index.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(f, "{\"event\":\"start\",\"run\":%q,\"brief\":%q}\n", id3, strings.Repeat("x", 3<<20/2))
	f.Close()
	if err := i.Append(line("start", id2, "es")); err != nil {
		t.Fatal(err)
	}
	if err := i.Append(line("end", id1, "es")); err != nil {
		t.Fatal(err)
	}
	refs, err := i.Runs("es")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0].Run != id1 || !refs[0].Ended || refs[1].Run != id2 {
		t.Errorf("refs %+v; want %s ended and %s", refs, id1, id2)
	}
}

// A start line that another process appends while Reindex scans is seen by Reindex, which then adds no line of its
// own for that run: the run keeps the workspace the other line gave it.
func TestReindexSeesALineAppendedWhileItScans(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeRun(t, filepath.Join(root, "p"), id1, `{}`)
	writeRun(t, filepath.Join(root, "p"), id2, `{}`)
	i := Open(t.TempDir())
	i.afterScan = func() {
		l := line("start", id1, "other")
		l.Dir = filepath.Join(root, "p", ".factory", "runs", id1)
		if err := Open(i.dir).Append(l); err != nil {
			t.Error(err)
		}
	}
	added, err := i.Reindex("es", root)
	if err != nil || added != 1 {
		t.Fatalf("reindex: %d, %v; want 1", added, err)
	}
	if refs, _ := i.Runs("other"); len(refs) != 1 || refs[0].Run != id1 {
		t.Errorf("the other line was overwritten: other holds %+v", refs)
	}
}

// Two projects can hold a run of one id: the loop experiments copy a frozen project into each cell and resume the
// same run in each. The index keeps them apart by folder: each is listed, each line folds into its own folder, and
// Last of one folder never gives the other's line.
func TestTheSameIDInTwoProjects(t *testing.T) {
	t.Parallel()
	i := Open(t.TempDir())
	a, b := line("start", id1, "es"), line("start", id1, "es")
	a.Dir, b.Dir = "/w/cell-a/project/.factory/runs/"+id1, "/w/cell-b/project/.factory/runs/"+id1
	endA := a
	endA.Event = EventEnd
	for _, l := range []Line{a, b, endA} {
		if err := i.Append(l); err != nil {
			t.Fatal(err)
		}
	}
	refs, err := i.Runs("es")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0].Dir != a.Dir || !refs[0].Ended || refs[1].Dir != b.Dir || refs[1].Ended {
		t.Fatalf("refs %+v; want %s ended, then %s running", refs, a.Dir, b.Dir)
	}
	other := b
	other.Workspace = "other"
	if err := i.Append(other); err != nil {
		t.Fatal(err)
	}
	if l, ok := i.Last(a.Dir); !ok || l.Dir != a.Dir || l.Workspace != "es" || l.Event != EventEnd {
		t.Errorf("Last of %s: %+v %v", a.Dir, l, ok)
	}
	if l, ok := i.Last(b.Dir); !ok || l.Dir != b.Dir || l.Workspace != "other" {
		t.Errorf("Last of %s: %+v %v", b.Dir, l, ok)
	}
	if refs, _ := i.Runs("es"); len(refs) != 1 || refs[0].Dir != a.Dir {
		t.Errorf("es after the move of one folder: %+v", refs)
	}
}

// Reindex adds a run of each folder, when two projects hold the same id.
func TestReindexTheSameIDInTwoProjects(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, cell := range []string{"cell-a", "cell-b"} {
		writeRun(t, filepath.Join(root, cell, "project"), id1, `{}`)
	}
	i := Open(t.TempDir())
	if added, err := i.Reindex("es", root); err != nil || added != 2 {
		t.Fatalf("reindex: %d, %v; want 2", added, err)
	}
	refs, _ := i.Runs("es")
	if len(refs) != 2 || refs[0].Dir == refs[1].Dir {
		t.Errorf("refs %+v; want one per folder", refs)
	}
	if added, err := i.Reindex("es", root); err != nil || added != 0 {
		t.Errorf("second reindex: %d, %v; want 0", added, err)
	}
}

// Reindex reads each run and looks up each project's chain before it takes the lock: an Append made while those slow
// reads go on does not wait for them, so it never gives up.
func TestReindexHoldsTheLockOnlyToWrite(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	const n = 30
	for k := range n {
		writeRun(t, filepath.Join(root, fmt.Sprintf("p%02d", k)), fmt.Sprintf("20261220-100000-%06x", k), `{}`)
	}
	i := Open(t.TempDir())
	var once sync.Once
	appended := make(chan error, 1)
	i.chain = func(string) (string, string, string) {
		once.Do(func() { go func() { appended <- Open(i.dir).Append(line("start", id2, "other")) }() })
		time.Sleep(100 * time.Millisecond) // n of these is longer than lockWait
		return "", "", ""
	}
	if added, err := i.Reindex("es", root); err != nil || added != n {
		t.Fatalf("reindex: %d, %v; want %d", added, err, n)
	}
	if err := <-appended; err != nil {
		t.Errorf("an Append during the reindex failed: %v", err)
	}
}

// Reindex looks up the chain of a project once, however many runs it holds.
func TestReindexLooksUpEachProjectOnce(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for _, id := range []string{id1, id2, id3} {
		writeRun(t, filepath.Join(root, "a"), id, `{}`)
	}
	writeRun(t, filepath.Join(root, "b"), "20261220-090300-abcdef", `{}`)
	i := Open(t.TempDir())
	var mu sync.Mutex
	calls := map[string]int{}
	i.chain = func(project string) (string, string, string) {
		mu.Lock()
		calls[project]++
		mu.Unlock()
		return "example-org", "", filepath.Base(project)
	}
	if added, err := i.Reindex("es", root); err != nil || added != 4 {
		t.Fatalf("reindex: %d, %v; want 4", added, err)
	}
	if len(calls) != 2 || calls[filepath.Join(root, "a")] != 1 || calls[filepath.Join(root, "b")] != 1 {
		t.Errorf("chain lookups %v; want one per project", calls)
	}
	refs, _ := i.Runs("es")
	for _, r := range refs {
		if r.Org != "example-org" || r.Product != filepath.Base(ProjectOf(r.Dir)) {
			t.Errorf("ref %+v does not carry its project's chain", r)
		}
	}
}

func TestDisposableFolds(t *testing.T) {
	t.Parallel()
	i := Open(t.TempDir())
	start := line("start", id1, "es")
	start.Disposable = true
	end := start // the end line copies the last line of the run's folder
	end.Event = "end"
	plain := line("start", id2, "es")
	other := line("start", id1, "es") // the same id in another folder, not disposable
	other.Dir = "/w/q/.factory/runs/" + id1
	for _, l := range []Line{start, plain, other, end} {
		if err := i.Append(l); err != nil {
			t.Fatal(err)
		}
	}
	refs, err := i.Runs("es")
	if err != nil || len(refs) != 3 {
		t.Fatalf("runs: %v, %v; want 3", refs, err)
	}
	for _, r := range refs {
		want := r.Dir == start.Dir
		if r.Disposable != want {
			t.Errorf("%s: disposable %v, want %v", r.Dir, r.Disposable, want)
		}
	}
	if b, _ := json.Marshal(plain); strings.Contains(string(b), "disposable") {
		t.Errorf("a line without the marker holds the field: %s", b)
	}
	// Reindex never writes it.
	root, cfg := t.TempDir(), t.TempDir()
	writeRun(t, filepath.Join(root, "p"), id3, `{"schema":"ygg.run/v3","id":"`+id3+`","status":"done","graph":"software"}`)
	j := Open(cfg)
	if added, err := j.Reindex("es", root); err != nil || added != 1 {
		t.Fatalf("reindex: %d, %v", added, err)
	}
	if l, ok := j.Last(filepath.Join(root, "p", ".factory", "runs", id3)); !ok || l.Disposable {
		t.Errorf("reindexed line %+v, want it not disposable", l)
	}
}

// RemoveDirs drops every line of the run folders it is given, and only those: the same id in another folder, a line
// it cannot read and the other runs stay, under the lock and with the file's mode.
func TestRemoveDirs(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	i := Open(cfg)
	other := line("start", id1, "es")
	other.Dir = "/w/q/.factory/runs/" + id1
	for _, l := range []Line{line("start", id1, "es"), line("start", id2, "es"), other, line("end", id1, "es"), line("start", id3, "")} {
		if err := i.Append(l); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(cfg, "index.jsonl")
	f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(f, "not json\n")
	f.Close()
	if err := i.RemoveDirs([]string{"/w/p/.factory/runs/" + id1, "/w/p/.factory/runs/" + id3 + "/"}); err != nil {
		t.Fatal(err)
	}
	refs, err := i.Runs("es")
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 2 || refs[0].Dir != other.Dir || refs[1].Run != id2 {
		t.Errorf("es after RemoveDirs: %+v; want %s and %s", refs, other.Dir, id2)
	}
	if refs, _ := i.Runs(""); len(refs) != 0 {
		t.Errorf("unassigned kept %+v", refs)
	}
	data, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(data), "not json\n") {
		t.Errorf("the line it cannot read went: %q %v", data, err)
	}
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("after RemoveDirs: %v %v", st, err)
	}
	if err := i.RemoveDirs(nil); err != nil {
		t.Errorf("RemoveDirs of nothing: %v", err)
	}
	if err := Open(t.TempDir()).RemoveDirs([]string{other.Dir}); err != nil {
		t.Errorf("RemoveDirs with no index: %v", err)
	}
}

// A workspace added through a symlinked path, while its runs were indexed through the real path, holds the same run
// folders under other names: reindex must see they are held (os.SameFile) and add nothing.
func TestReindexThroughASymlinkedPathAddsNothing(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	real := filepath.Join(base, "real")
	writeRun(t, filepath.Join(real, "ws", "p"), id1, `{}`)
	writeRun(t, filepath.Join(real, "ws", "p"), id2, `{}`)
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	i := Open(t.TempDir())
	if added, err := i.Reindex("es", filepath.Join(real, "ws")); err != nil || added != 2 {
		t.Fatalf("reindex through the real path: %d, %v; want 2", added, err)
	}
	added, err := i.Reindex("es", filepath.Join(link, "ws"))
	if err != nil || added != 0 {
		t.Fatalf("reindex through the symlink: %d, %v; want 0", added, err)
	}
	if refs, _ := i.Runs("es"); len(refs) != 2 {
		t.Errorf("the index holds %d runs, want 2: %+v", len(refs), refs)
	}
}

// All is the runs of every workspace, and of none, one for each run folder, sorted by id and then by folder: the runs
// ygg runs rm looks an id up in.
func TestAll(t *testing.T) {
	t.Parallel()
	i := Open(t.TempDir())
	if refs, err := i.All(); err != nil || len(refs) != 0 {
		t.Fatalf("All of a missing file: %+v %v", refs, err)
	}
	a, b, c := line("start", id2, "es"), line("start", id1, ""), line("start", id1, "other")
	c.Dir = "/w/q/.factory/runs/" + id1
	moved := a
	moved.Workspace, moved.Event = "other", EventEnd
	for _, l := range []Line{a, b, c, moved} {
		if err := i.Append(l); err != nil {
			t.Fatal(err)
		}
	}
	refs, err := i.All()
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(refs))
	for _, r := range refs {
		got = append(got, fmt.Sprintf("%s %s %q %v", r.Run, r.Dir, r.Workspace, r.Ended))
	}
	want := []string{
		fmt.Sprintf("%s %s %q false", id1, b.Dir, ""),
		fmt.Sprintf("%s %s %q false", id1, c.Dir, "other"),
		fmt.Sprintf("%s %s %q true", id2, a.Dir, "other"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("All:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
