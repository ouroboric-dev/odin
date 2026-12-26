// Package tracker is the local tracker of spec §10.4: it projects the factory's state one way, into a board.
// It reads .factory/features.json, the run that file names and the project's other runs, and it writes nothing.
package tracker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// Local is the tracker of a project folder.
type Local struct {
	Project string
	// Runs is the runs of the project, in place and in copies, as runcopy.RunsOf lists them. With none the board shows
	// the run that the project's features.json names.
	Runs []runcopy.Run
}

var _ gungnir.Tracker = Local{}

// planned is a run with tasks.
type planned struct {
	id, dir string
	tasks   []schema.FeatureRecord
	state   *run.State // nil when its run.json cannot be read
}

// Board puts each task of the newest run that has tasks, and of each older one that is not done, in a column, the newest
// run first. A project with no plan yet has an empty board, which is not an error. A run.json that cannot be read leaves
// the run to the statuses of features.json alone. Two runs can hold a task of one id, so the board as a whole does not
// pass gungnir's Board.Validate, which knows one run: the cards of each run do.
func (l Local) Board(ctx context.Context) (gungnir.Board, error) {
	b := gungnir.Board{Project: l.Project}
	open, err := l.open()
	if err != nil {
		return b, err
	}
	for _, r := range open {
		one := gungnir.Board{Project: l.Project}
		for _, t := range r.tasks {
			col, why := place(t, r.state)
			one.Cards = append(one.Cards, gungnir.Card{Task: t.ID, Title: t.Title, Leaf: t.Layer, Column: col, Why: why, Run: r.id})
		}
		b.Cards = append(b.Cards, one.Cards...)
		if err := one.Validate(); err != nil {
			return b, err
		}
	}
	return b, nil
}

// open is the runs that the board shows, the newest first.
func (l Local) open() ([]planned, error) {
	f, err := schema.LoadFeatures(filepath.Join(l.Project, ".factory", "features.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var all []planned
	add := func(id, dir string, f *schema.Features) {
		r := planned{id: id, dir: dir}
		if st, err := run.LoadStateToRead(run.Dir(dir, id)); err == nil {
			r.state, r.tasks = st, st.Features
		}
		if f != nil && f.Run == id {
			r.tasks = f.Tasks
		}
		if len(r.tasks) > 0 {
			all = append(all, r)
		}
	}
	listed := false
	for _, r := range l.Runs {
		own := f
		if r.Dir != l.Project {
			own, _ = schema.LoadFeatures(filepath.Join(r.Dir, ".factory", "features.json")) // run.json has the tasks too
		}
		listed = listed || r.Dir == l.Project && f != nil && r.ID == f.Run
		add(r.ID, r.Dir, own)
	}
	if f != nil && !listed {
		add(f.Run, l.Project, f)
	}
	slices.SortStableFunc(all, func(a, b planned) int { return strings.Compare(b.id, a.id) })
	var out []planned
	for i, r := range all {
		if i == 0 || r.state == nil || r.state.Status != run.StatusDone {
			out = append(out, r)
		}
	}
	return out, nil
}

// place decides the column of one task. A task that is doing is in progress while its implementer works,
// verifying once the checks and reviewers judge it or its loop has passed, and needs the person when the run
// stopped at one of its gates or stopped because something failed.
func place(t schema.FeatureRecord, st *run.State) (gungnir.Column, string) {
	switch t.Status {
	case schema.TaskDone:
		return gungnir.ColumnDone, ""
	case schema.TaskBlocked:
		if why := oneLine(t.Why); why != "" {
			return gungnir.ColumnBlocked, why
		}
		return gungnir.ColumnBlocked, "no reason recorded"
	case schema.TaskTodo:
		return gungnir.ColumnReady, ""
	}
	if st == nil {
		return gungnir.ColumnInProgress, ""
	}
	mine := func(node string) bool { return strings.HasPrefix(node, t.Slug()+"-") }
	switch st.Status {
	case run.StatusDone:
		return gungnir.ColumnNeedsYou, "the run ended with this task still doing"
	case run.StatusStopped:
		if mine(st.Pending) {
			return gungnir.ColumnNeedsYou, fmt.Sprintf("waiting at %s (%s)", oneLine(st.Pending), oneLine(string(st.PendingGate)))
		}
	case run.StatusFailed:
		return gungnir.ColumnNeedsYou, "run failed: " + oneLine(st.Error)
	case run.StatusPaused:
		if st.Paused != nil {
			return gungnir.ColumnNeedsYou, "run paused: " + oneLine(st.Paused.Reason)
		}
	}
	for id, l := range st.Loops {
		if mine(id) && (l.State.Passed || l.State.Phase == jormungandr.PhaseLadder) {
			return gungnir.ColumnVerifying, ""
		}
	}
	return gungnir.ColumnInProgress, ""
}

// oneLine is the first line of agent text, with every control and format character made a space. The text
// is cut at the first line break before it is cleaned, so a break cannot start a new line on the board.
func oneLine(s string) string {
	if i := strings.IndexFunc(s, isLineBreak); i >= 0 {
		s = s[:i]
	}
	return metrics.Clean(s)
}

func isLineBreak(r rune) bool {
	return r == '\n' || r == '\r' || r == '\u0085' || r == '\u2028' || r == '\u2029'
}

// WriteBoard writes a board as text: each column with its count and its cards in the plan's order.
func WriteBoard(w io.Writer, b gungnir.Board) { WriteBoardNames(w, b, nil) }

// RunNames is the shown name of each run the cards name, by run id. A run whose run.json cannot be read has no
// entry.
func (l Local) RunNames() map[string]string {
	names := map[string]string{}
	open, err := l.open()
	if err != nil {
		return names
	}
	for _, r := range open {
		if _, done := names[r.id]; !done && r.state != nil {
			names[r.id] = run.ShownName(r.state)
		}
	}
	return names
}

// Folders is, for each card of the board, the folder that its run is in when the project has another run of the same id,
// one in place and one in a copy, else "".
func (l Local) Folders() []string {
	times := map[string]int{}
	for _, r := range l.Runs {
		times[r.ID]++
	}
	open, err := l.open()
	if err != nil {
		return nil
	}
	var out []string
	for _, r := range open {
		dir := ""
		if times[r.id] > 1 {
			dir = r.dir
		}
		out = append(out, slices.Repeat([]string{dir}, len(r.tasks))...)
	}
	return out
}

// WriteBoardNames is WriteBoard with the shown name of each run (by run id) beside the run id of a card. A run with
// no name in the map shows its id alone. folders, when given, is Local.Folders: a card with a folder shows that in place
// of the name, since the id does not tell whose name it is.
func WriteBoardNames(w io.Writer, b gungnir.Board, names map[string]string, folders ...string) {
	fmt.Fprintf(w, "%s (%s)\n", metrics.Clean(b.Project), b.Summary())
	for _, col := range gungnir.Columns() {
		n := b.Counts()[col]
		fmt.Fprintf(w, "\n%s (%d)\n", col.Title(), n)
		for i, c := range b.Cards {
			if c.Column != col {
				continue
			}
			line := fmt.Sprintf("  %-16s %-12s %s", metrics.Clean(c.Task), metrics.Clean(c.Leaf), metrics.Clean(c.Title))
			if c.Run != "" {
				line += "  " + metrics.Clean(c.Run)
				if i < len(folders) && folders[i] != "" {
					line += " (in " + metrics.Clean(folders[i]) + ")"
				} else if n := metrics.Clean(names[c.Run]); n != "" {
					line += " " + clip(n, maxName)
				}
			}
			if c.Why != "" {
				line += "  [" + clip(c.Why, maxWhy) + "]"
			}
			fmt.Fprintln(w, strings.TrimRight(line, " "))
		}
	}
}

// maxWhy is how much of a reason the board shows; the card keeps all of it.
const maxWhy = 120

// maxName is how much of a run name the board shows.
const maxName = 60

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
