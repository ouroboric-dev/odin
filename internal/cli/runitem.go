package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/backlog"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runname"
)

// readItem reads the ready tracker item that --item names, before the run's folder exists, so a refusal creates nothing.
func (c *command) readItem(f *flags) (*run.Item, *itemTracker, int) {
	key := f.item
	refuse := func(format string, a ...any) (*run.Item, *itemTracker, int) {
		fmt.Fprintf(c.err, "ygg run: "+format+"\n", a...)
		return nil, nil, ExitRefused
	}
	environ := os.Environ
	if c.environ != nil {
		environ = c.environ
	}
	cfg, err := backlog.Resolve(c.ctx, f.project, f.config, environ(), loadFactory)
	if err != nil {
		return refuse("%v", err)
	}
	desc, err := cfg.Describe(c.ctx)
	if err != nil {
		return refuse("item %s: %v", key, err)
	}
	ans, err := cfg.Do(c.ctx, gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: key})
	if err != nil {
		return refuse("item %s: %v", key, err)
	}
	if ans.Item == nil {
		return refuse("item %s: the adapter's answer to get holds no item", key)
	}
	it, err := cfg.Tracker.Stages.Apply(*ans.Item)
	if err != nil {
		return refuse("item %s is in the state %s, which the stage map does not name", key, ans.Item.State)
	}
	if it.Stage != gungnir.TrackerStageReady {
		return refuse("item %s is in stage %s, not ready: a run takes only a ready item", key, it.Stage)
	}
	if !runname.Valid(it.Key, run.CurrentUser()) {
		return refuse("item %s: the key is not valid as the name of a run", key)
	}
	b, err := json.MarshalIndent(it, "", "  ")
	if err != nil {
		return refuse("item %s: %v", key, err)
	}
	return &run.Item{Key: it.Key, Title: spaced(it.Title), State: it.State, Body: ans.Item.Body, Revision: gungnir.TrackerRevision(ans.Item.Title, ans.Item.Body),
		JSON: append(b, '\n')}, &itemTracker{cfg: cfg, can: desc.Can, public: desc.Public, moves: cfg.Tracker.Moves, private: privateProject(f.project), project: f.project}, ExitDone
}

// itemTracker is what a run started with --item needs to tell the tracker about it.
type itemTracker struct {
	cfg     *backlog.Config
	can     *gungnir.TrackerCan // describe's can; nil is nothing
	public  string              // describe's public: yes, no or unknown
	moves   bool                // the umbrella's tracker block says moves: true
	private bool                // the umbrella or a child says visibility: private
	project string
	state   *run.State
}

// privateProject says whether the umbrella of project or any of its children is private. An umbrella that cannot be read counts as private.
func privateProject(project string) bool {
	u, err := schema.LoadUmbrella(project)
	if err != nil {
		return true
	}
	if u.Visibility == gungnir.VisibilityPrivate {
		return true
	}
	for _, ch := range u.Children {
		if ch.Visibility == gungnir.VisibilityPrivate {
			return true
		}
	}
	return false
}

// warnCannot says on standard error what the tracker cannot do for this run. It never fails the run.
func (t *itemTracker) warnCannot(w io.Writer) {
	key := t.state.Item
	if t.can == nil || !t.can.Comment {
		fmt.Fprintf(w, "tracker cannot comment: the run sends no comment to %s\n", key)
	}
	if t.moves && (t.can == nil || !t.can.State) {
		fmt.Fprintf(w, "tracker cannot change state: the run moves %s nowhere\n", key)
	}
}

// send sends one update about the run: a comment that starts with the moment, and a move to the first state of stage
// when the umbrella allows moves and stage is not empty. A move the tracker answers moved, unknown_state or
// transition_refused is skipped, and the comment goes alone with a line that says so.
func (t *itemTracker) send(ctx context.Context, w io.Writer, moment string, stage gungnir.TrackerStage, lines []string) error {
	s := t.state
	canComment := t.can != nil && t.can.Comment
	canMove := t.moves && stage != "" && t.can != nil && t.can.State
	if !canComment && !canMove {
		return nil
	}
	req := gungnir.TrackerRequest{Op: gungnir.TrackerOpUpdate, Key: s.Item, ID: "ygg-run-" + s.ID}
	comment := func(more []string) string {
		first := "ygg run " + s.ID + ": " + moment
		if !canComment {
			return ""
		}
		if t.private && t.public != "no" {
			return first
		}
		return strings.Join(append([]string{first}, more...), "\n")
	}
	req.Comment = comment(lines)
	var to string
	if canMove {
		var err error
		if to, err = t.cfg.Tracker.Stages.State(stage); err != nil {
			return err
		}
		req.State, req.Expected = to, s.ItemState
	}
	_, err := t.cfg.Do(ctx, req)
	if err == nil {
		if canMove {
			s.ItemState = to
			return s.Save(run.Dir(t.project, s.ID))
		}
		return nil
	}
	var ae *backlog.AnswerError
	if !canMove || !errors.As(err, &ae) {
		return err
	}
	seen := s.ItemState
	switch ae.Err.Kind {
	case gungnir.TrackerErrorMoved:
		seen = ae.Err.State
	case gungnir.TrackerErrorUnknownState, gungnir.TrackerErrorTransitionRefused:
	default:
		return err
	}
	skipped := "move to " + to + " skipped: the item is in " + seen
	fmt.Fprintln(w, skipped)
	if !canComment {
		return nil
	}
	req.State, req.Expected = "", ""
	req.Comment = comment(append(append([]string(nil), lines...), skipped))
	_, err = t.cfg.Do(ctx, req)
	return err
}

// started sends the started update of a run, and only warns when it fails.
func (t *itemTracker) started(ctx context.Context, w io.Writer) {
	t.warnCannot(w)
	if err := t.send(ctx, w, "started", gungnir.TrackerStageActive, []string{spaced(run.ShownName(t.state))}); err != nil {
		fmt.Fprintf(w, "ygg: warning: item %s: %v\n", t.state.Item, err)
	}
}

// spaced makes every line break and control character of s a space.
func spaced(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) {
			return ' '
		}
		return r
	}, s)
}
