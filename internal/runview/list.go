package runview

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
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
}

// listed is what List read of a run.json: the file's Lstat before the read, and the record, or why it has none.
type listed struct {
	info fs.FileInfo
	rec  runRecord
	err  string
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
		runs = append(runs, listEntry(id, l.rec, filepath.Join(abs, runsFolder, id, "lock")))
	}
	r.listed[abs] = now
	slices.SortFunc(runs, func(a, b schema.RunListEntry) int {
		return cmp.Or(cmp.Compare(rank(*a.State), rank(*b.State)), b.Updated.Compare(*a.Updated), strings.Compare(a.ID, b.ID))
	})
	slices.SortFunc(broken, func(a, b schema.RunListEntry) int { return strings.Compare(a.ID, b.ID) })
	out.Runs = append(append(out.Runs, runs...), broken...)
	return out, nil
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
func listEntry(id string, rec runRecord, lockPath string) schema.RunListEntry {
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
	return schema.RunListEntry{ID: id, Graph: &graph, GraphVersion: &version, Status: &status, State: &state, Created: &created,
		Updated: &updated, Live: &live}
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
