package runview

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runname"
)

// runsFolder is the folder of a project's runs, from the project.
var runsFolder = filepath.Join(".factory", "runs")

// runRecord is the part of run.json the list reads. It is read loosely, as metrics reads a run: a run of a newer build is
// listed.
type runRecord struct {
	Schema       string    `json:"schema"`
	Status       string    `json:"status"`
	Graph        string    `json:"graph"`
	GraphVersion string    `json:"graph_version"`
	Created      time.Time `json:"created"`
	Updated      time.Time `json:"updated"`
	Brief        string    `json:"brief"`
	Reference    string    `json:"reference"`
	Title        string    `json:"title"`
	Name         string    `json:"name"`
	Usage        *struct {
		CostUSD *float64 `json:"cost_usd"`
	} `json:"usage"`
	Leaves map[string]struct { // what delivery.Undelivered reads of them
		Base       string `json:"base"`
		Checkpoint string `json:"checkpoint"`
		Landed     string `json:"landed"`
	} `json:"leaves"`
}

// listed is what List read of a run.json: the file's Lstat before the read, and the record, or why it has none.
type listed struct {
	info fs.FileInfo
	rec  runRecord
	// heading is the first heading of the run's brief, read when the run.json was read.
	heading string
	err     string
}

// List gives the runs of project (spec §3.6). It reads a run.json again only when its size or time changed. A project
// with no runs folder has an empty list.
func (r *Reader) List(project string) (*schema.RunList, error) {
	abs, err := filepath.Abs(project)
	if err != nil {
		return nil, err
	}
	out := &schema.RunList{Project: abs, Runs: []schema.RunListEntry{}}
	f, err := openIn(abs, runsFolder, folder)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := f.ReadDir(-1)
	f.Close()
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	was, now := r.listed[abs], map[string]*listed{}
	var runs, broken []schema.RunListEntry
	for _, e := range entries {
		id := e.Name()
		if !run.ValidID(id) {
			broken = append(broken, schema.RunListEntry{ID: metrics.Clean(id), Error: metrics.Clean(fmt.Sprintf("%s is not a run id", id))})
			continue
		}
		l := readListed(abs, id, was[id])
		if l.err != "" {
			broken = append(broken, schema.RunListEntry{ID: id, Error: l.err})
			continue
		}
		now[id] = l
		e := listEntry(id, l.rec, l.heading, filepath.Join(abs, runsFolder, id, "lock"))
		r.addUndelivered(&e, l.rec, filepath.Join(abs, runsFolder, id))
		runs = append(runs, e)
	}
	r.listed[abs] = now
	sortRuns(runs)
	slices.SortFunc(broken, func(a, b schema.RunListEntry) int { return strings.Compare(a.ID, b.ID) })
	out.Runs = append(append(out.Runs, runs...), broken...)
	return out, nil
}

// RunRef is a run an index names: Dir is <project>/.factory/runs/<id>; the rest is what the index holds of it, empty
// when it holds none.
type RunRef struct{ Dir, Product, Leaf, Brief string }

// maxListedRuns is the most run folders ListRuns keeps a read of.
var maxListedRuns = 4096

// ListRuns gives the runs of refs as a list of workspaceDir (spec §3.4): each entry is what List makes of the run, with
// the product, leaf and brief of its ref when they are not empty, ranked as List ranks. A ref whose folder is gone, or
// whose folder is no run folder, has an entry with an error. A run is its folder: a folder named twice has one entry,
// the first ref's, and the same id in two projects is two entries, one per folder, as the index keeps them (the loop
// experiments resume one frozen run in a copy of the project per cell). The cache has one entry per run folder, apart
// from List's, shared by every workspace; an entry goes when its folder is gone, and past maxListedRuns the entries
// this call did not name go first.
func (r *Reader) ListRuns(workspaceDir string, refs []RunRef) *schema.RunList {
	out := &schema.RunList{Project: workspaceDir, Runs: []schema.RunListEntry{}}
	r.mu.Lock()
	defer r.mu.Unlock()
	named := map[string]bool{}
	var runs, broken []schema.RunListEntry
	for _, ref := range refs {
		if ref.Dir == "" {
			continue
		}
		var e schema.RunListEntry
		at, err := locate(ref.Dir)
		if err != nil {
			abs, aerr := filepath.Abs(ref.Dir)
			if aerr != nil {
				continue
			}
			if named[abs] {
				continue
			}
			named[abs] = true
			broken = append(broken, schema.RunListEntry{ID: metrics.Clean(filepath.Base(abs)), Error: metrics.Clean(err.Error())})
			continue
		}
		if named[at.dir] {
			continue
		}
		named[at.dir] = true
		if _, serr := os.Lstat(at.dir); errors.Is(serr, fs.ErrNotExist) {
			delete(r.byDir, at.dir)
			broken = append(broken, schema.RunListEntry{ID: at.id, Error: "the run's folder is gone"})
			continue
		}
		l := readListed(at.project, at.id, r.byDir[at.dir])
		if l.err != "" {
			delete(r.byDir, at.dir)
			broken = append(broken, schema.RunListEntry{ID: at.id, Error: l.err})
			continue
		}
		r.byDir[at.dir] = l
		e = listEntry(at.id, l.rec, l.heading, filepath.Join(at.dir, "lock"))
		r.addUndelivered(&e, l.rec, at.dir)
		for _, f := range []struct {
			from string
			to   **string
		}{{ref.Product, &e.Product}, {ref.Leaf, &e.Leaf}, {ref.Brief, &e.Brief}} {
			if f.from != "" {
				v := metrics.Clean(f.from)
				*f.to = &v
			}
		}
		runs = append(runs, e)
	}
	r.trimListed(named)
	sortRuns(runs)
	slices.SortFunc(broken, func(a, b schema.RunListEntry) int { return strings.Compare(a.ID, b.ID) })
	out.Runs = append(append(out.Runs, runs...), broken...)
	return out
}

// With adds to l, a list that List made, the runs of refs as ListRuns reads them and the entries of broken, and ranks the
// whole as List does.
func (r *Reader) With(l *schema.RunList, refs []RunRef, broken []schema.RunListEntry) *schema.RunList {
	out := &schema.RunList{Project: l.Project, Runs: []schema.RunListEntry{}}
	var runs []schema.RunListEntry
	for _, e := range append(slices.Clone(l.Runs), r.ListRuns(l.Project, refs).Runs...) {
		if e.Error != "" {
			broken = append(broken, e)
		} else {
			runs = append(runs, e)
		}
	}
	sortRuns(runs)
	slices.SortStableFunc(broken, func(a, b schema.RunListEntry) int { return strings.Compare(a.ID, b.ID) })
	out.Runs = append(append(out.Runs, runs...), broken...)
	return out
}

// trimListed brings byDir to at most maxListedRuns entries, dropping first those whose folder is not in named.
func (r *Reader) trimListed(named map[string]bool) {
	for pass := 0; pass < 2 && len(r.byDir) > maxListedRuns; pass++ {
		for dir := range r.byDir {
			if len(r.byDir) <= maxListedRuns {
				break
			}
			if pass == 1 || !named[dir] {
				delete(r.byDir, dir)
			}
		}
	}
}

// sortRuns ranks the entries of runs as the list does.
func sortRuns(runs []schema.RunListEntry) {
	slices.SortFunc(runs, func(a, b schema.RunListEntry) int {
		return cmp.Or(cmp.Compare(rank(*a.State), rank(*b.State)), b.Updated.Compare(*a.Updated), strings.Compare(a.ID, b.ID))
	})
}

// readListed reads the run.json of the run id, unless it is the file, of the size and time, that was was read from.
// A run.json replaced between its look and its open is opened once more.
func readListed(project, id string, was *listed) *listed {
	rel := filepath.Join(runsFolder, id, "run.json")
	name := filepath.Join(project, rel)
	info, err := look(project, rel, maxState)
	if err != nil {
		return &listed{err: metrics.Clean(err.Error())}
	}
	if was != nil && unchanged(info, was.info) {
		return was
	}
	f, err := openAgain(project, rel, maxState)
	if err != nil {
		return &listed{err: metrics.Clean(err.Error())}
	}
	defer f.Close()
	// What is kept is the look at the file that is read: it may have been replaced since the look above.
	l := &listed{}
	l.info, err = f.Stat()
	if err != nil {
		return &listed{err: metrics.Clean(err.Error())}
	}
	b, err := readAll(f, name, maxState)
	if err == nil {
		err = decodeRecord(name, b, &l.rec)
	}
	if err != nil {
		return &listed{err: metrics.Clean(err.Error())}
	}
	// A brief that is not an absolute path gives no heading.
	if filepath.IsAbs(l.rec.Brief) {
		l.heading = runname.HeadingOfFile(l.rec.Brief)
	}
	return l
}

// decodeRecord reads b loosely into rec, and refuses a record that is not a run of a graph: another schema, a run of
// ygg.run/v2, or a status the list does not know.
func decodeRecord(name string, b []byte, rec *runRecord) error {
	if err := json.Unmarshal(b, rec); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	switch {
	case rec.Schema == "ygg.run/v2":
		return fmt.Errorf("%s: a run led by a realm (schema %s), from before graphs", name, rec.Schema)
	case !strings.HasPrefix(rec.Schema, "ygg.run/"):
		return fmt.Errorf("%s: schema %q is not a ygg run record", name, rec.Schema)
	}
	switch run.Status(rec.Status) {
	case run.StatusRunning, run.StatusStopped, run.StatusFailed, run.StatusPaused, run.StatusDone:
		return nil
	}
	return fmt.Errorf("%s: the status %q is not one this build knows", name, rec.Status)
}

// listEntry is the list's entry of a run: its record, and its state with the answer of its lock.
func listEntry(id string, rec runRecord, heading, lockPath string) schema.RunListEntry {
	held, known := lockHeld(lockPath)
	answer := "unknown"
	if known && held {
		answer = "held"
	} else if known {
		answer = "free"
	}
	state := runState(run.Status(rec.Status), answer)
	live := known && held
	graph, version, status := metrics.Clean(rec.Graph), metrics.Clean(rec.GraphVersion), rec.Status
	created, updated := rec.Created, rec.Updated
	e := schema.RunListEntry{ID: id, Graph: &graph, GraphVersion: &version, Status: &status, State: &state, Created: &created,
		Updated: &updated, Live: &live}
	if rec.Usage != nil && rec.Usage.CostUSD != nil {
		cost := *rec.Usage.CostUSD
		e.CostUSD = &cost
	}
	user := run.CurrentUser()
	for _, f := range []struct {
		from string
		to   **string
	}{{rec.Reference, &e.Reference}, {rec.Title, &e.Title}} {
		if v := metrics.Clean(f.from); v != "" && runname.Valid(v, user) {
			*f.to = &v
		}
	}
	if n := runname.Shown(runname.Inputs{Rename: metrics.Clean(rec.Name), Reference: metrics.Clean(rec.Reference),
		Title: metrics.Clean(rec.Title), Heading: metrics.Clean(heading)}, user); n != "" {
		e.Name = &n
	}
	return e
}

// addUndelivered gives e, the entry of the run in dir with the record rec, the command that delivers its work: when it is done in a
// copy, the work is not all delivered, and no ygg works on it. A delivery writes no run.json, so each list looks again.
func (r *Reader) addUndelivered(e *schema.RunListEntry, rec runRecord, dir string) {
	if r.Work == "" || run.Status(rec.Status) != run.StatusDone || *e.Live {
		return
	}
	place, err := runcopy.At(r.Work, dir)
	if err != nil || !place.InCopy() {
		return // which project a damaged copy is of cannot be told, and ygg doctor says so
	}
	s := &run.State{ID: e.ID, Status: run.StatusDone, Leaves: map[string]run.LeafRecord{}}
	for path, l := range rec.Leaves {
		s.Leaves[path] = run.LeafRecord{Base: l.Base, Checkpoint: l.Checkpoint, Landed: l.Landed}
	}
	if open, _ := delivery.Undelivered(place, s, dir); open {
		command := run.Command("", "run resume", e.ID)
		e.Undelivered = &command
	}
}

// rank is the group of a state in the list (spec §3.6): what runs, what waits for a person or the provider, what
// stopped with no word, what ended.
func rank(state string) int {
	switch state {
	case stRunning:
		return 0
	case string(run.StatusStopped), stPaused:
		return 1
	case "unknown", stInterrupted:
		return 2
	}
	return 3
}
