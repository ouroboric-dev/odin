// Package tracker is the local tracker of spec §10.4: it projects the factory's state one way, into a board.
// It reads .factory/features.json and the run that file names, and it writes nothing.
package tracker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// Local is the tracker of a project folder.
type Local struct{ Project string }

var _ gungnir.Tracker = Local{}

// Board puts each task of the plan in a column. A project with no plan yet has an empty board, which is not an
// error. A run.json that cannot be read leaves the board to the statuses of features.json alone.
func (l Local) Board(ctx context.Context) (gungnir.Board, error) {
	b := gungnir.Board{Project: l.Project}
	f, err := schema.LoadFeatures(filepath.Join(l.Project, ".factory", "features.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	st, err := run.LoadStateToRead(run.Dir(l.Project, f.Run))
	if err != nil {
		st = nil
	}
	for _, t := range f.Tasks {
		col, why := place(t, st)
		b.Cards = append(b.Cards, gungnir.Card{Task: t.ID, Title: t.Title, Leaf: t.Layer, Column: col, Why: why, Run: f.Run})
	}
	return b, b.Validate()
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
	b, err := l.Board(context.Background())
	if err != nil {
		return names
	}
	for _, c := range b.Cards {
		if c.Run == "" {
			continue
		}
		if _, done := names[c.Run]; done {
			continue
		}
		if st, err := run.LoadStateToRead(run.Dir(l.Project, c.Run)); err == nil {
			names[c.Run] = run.ShownName(st)
		}
	}
	return names
}

// WriteBoardNames is WriteBoard with the shown name of each run (by run id) beside the run id of a card. A run with
// no name in the map shows its id alone.
func WriteBoardNames(w io.Writer, b gungnir.Board, names map[string]string) {
	fmt.Fprintf(w, "%s (%s)\n", metrics.Clean(b.Project), b.Summary())
	for _, col := range gungnir.Columns() {
		n := b.Counts()[col]
		fmt.Fprintf(w, "\n%s (%d)\n", col.Title(), n)
		for _, c := range b.Cards {
			if c.Column != col {
				continue
			}
			line := fmt.Sprintf("  %-16s %-12s %s", metrics.Clean(c.Task), metrics.Clean(c.Leaf), metrics.Clean(c.Title))
			if c.Run != "" {
				line += "  " + metrics.Clean(c.Run)
				if n := metrics.Clean(names[c.Run]); n != "" {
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
