package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/backlog"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runname"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// readItem reads the ready tracker item that --item names, while run.Start prepares the run (Options.ReadItem): a
// refusal leaves nothing behind.
func (c *command) readItem(f *flags) (*run.Item, *itemTracker, int) {
	key := f.item
	refuse := func(format string, a ...any) (*run.Item, *itemTracker, int) {
		shell.Tell(c.err, "ygg run: "+format+"\n", a...)
		return nil, nil, ExitRefused
	}
	cfg, err := c.trackerConfig(f.project, f.project, f.config)
	if err != nil {
		return refuse("%v", err)
	}
	desc, err := cfg.Describe(c.ctx)
	if err != nil {
		return refuse("item %s: %v", key, err)
	}
	ans, err := cfg.Do(c.ctx, gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: key})
	printNews(c.err, "ygg: item "+spaced(key)+": ", ans)
	if err != nil {
		return refuse("item %s: %v", key, err)
	}
	if ans.Item == nil {
		return refuse("item %s: the adapter's answer to get holds no item", key)
	}
	it, err := cfg.Tracker.Stages.Apply(*ans.Item)
	if err != nil {
		return refuse("item %s is in the state %s, which the stage map does not name", key, backlog.Tame(ans.Item.State))
	}
	if it.Stage != gungnir.TrackerStageReady {
		return refuse("item %s is in stage %s, not ready: a run takes only a ready item", key, it.Stage)
	}
	// Without both fields the adapter cannot tell whether the item is blocked
	// or an epic, and a run takes neither: refuse before the run is made.
	var missing []string
	if !slices.Contains(desc.Fields, "blocked_by") {
		missing = append(missing, "blocked_by")
	}
	if !slices.Contains(desc.Fields, "type") {
		missing = append(missing, "type")
	}
	if len(missing) > 0 {
		return refuse("item %s: the adapter cannot tell whether it is blocked or an epic: describe does not name %s", key, strings.Join(missing, " and "))
	}
	if len(ans.Item.BlockedBy) > 0 {
		return refuse("item %s is blocked by %s", key, strings.Join(ans.Item.BlockedBy, ", "))
	}
	if ans.Item.Type == "epic" {
		return refuse("item %s is an epic: a run takes a single item, not an epic", key)
	}
	if !runname.Valid(it.Key, run.CurrentUser()) {
		return refuse("item %s: the key is not valid as the name of a run", key)
	}
	b, err := json.MarshalIndent(it, "", "  ")
	if err != nil {
		return refuse("item %s: %v", key, err)
	}
	return &run.Item{Key: it.Key, Title: backlog.Title(it.Title), State: it.State, Body: ans.Item.Body, Revision: gungnir.TrackerRevision(ans.Item.Title, ans.Item.Body),
		JSON: append(backlog.EscapeJSON(b), '\n')}, &itemTracker{cfg: cfg, can: desc.Can, public: desc.Public, moves: cfg.Tracker.Moves, private: privateProject(f.project), folder: f.project}, ExitDone
}

// itemTracker is what a run started with --item needs to tell the tracker about it.
type itemTracker struct {
	cfg     *backlog.Config
	can     *gungnir.TrackerCan // describe's can; nil is nothing
	public  string              // describe's public: yes, no or unknown
	moves   bool                // the umbrella's tracker block says moves: true
	private bool                // the umbrella or a child says visibility: private
	folder  string              // holds the run's records: the project, which cfg names, or the run's copy of it
	state   *run.State
	gone    bool // the run's folder is removed: nothing is saved or kept in it
}

// takes gives the tracker the run it is of: its state, and the folder that holds its records.
func (t *itemTracker) takes(folder string, s *run.State) { t.folder, t.state = folder, s }

// trackerConfig is backlog.Resolve for a run of the operator's project, with the config at path. folder is where the run
// works, the project or a copy of it: a config in any copy, which a run could change, is refused as one in the project is.
func (c *command) trackerConfig(project, folder, path string) (*backlog.Config, error) {
	if folder != project {
		if err := backlog.CheckOutside("the project", folder, path); err != nil {
			return nil, err
		}
	}
	if work, err := copiesFolder(); err == nil && work != "" {
		copies := runcopy.Copies(work)
		if _, err := os.Stat(copies); err == nil {
			if err := backlog.CheckOutside("the folder of the runs' copies", copies, path); err != nil {
				return nil, err
			}
		}
	}
	load := func(path string) (*schema.Factory, error) {
		if f := c.settled[path]; f != nil {
			return f, nil // the one that the answer was asked about: the file may be edited while the run works
		}
		return c.load(path)
	}
	return backlog.Resolve(c.ctx, project, path, c.env(), load, c.trackerToken(path), c.trackerEnvValues(path))
}

// privateProject says whether a repository of project's tree is private. An umbrella that cannot be read counts as private.
func privateProject(project string) bool {
	u, err := schema.LoadUmbrella(project)
	if err != nil {
		return true
	}
	if u.Visibility == gungnir.VisibilityPrivate {
		return true
	}
	for path, ch := range u.Children {
		if ch.Visibility == gungnir.VisibilityPrivate || ch.Kind == schema.ChildUmbrella && privateProject(filepath.Join(project, path)) {
			return true
		}
	}
	return false
}

// warnCannot says on standard error what the tracker cannot do for this run. It never fails the run.
func (t *itemTracker) warnCannot(w io.Writer) {
	key := t.state.Item
	if t.can == nil || !t.can.Comment {
		shell.Tell(w, "tracker cannot comment: the run sends no comment to %s\n", key)
	}
	if t.moves && (t.can == nil || !t.can.State) {
		shell.Tell(w, "tracker cannot change state: the run moves %s nowhere\n", key)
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
	ans, err := t.cfg.Do(ctx, req)
	printNews(w, "ygg: item "+spaced(s.Item)+": ", ans)
	if err == nil {
		if canMove && !t.gone {
			s.ItemState = to
			return s.Save(run.Dir(t.folder, s.ID))
		}
		return nil
	}
	skipped, ok := refusedMove(err, req)
	if !ok {
		return t.kept(req, err)
	}
	var more string
	if canComment {
		more = comment(append(append([]string(nil), lines...), skipped))
	}
	if req, err = resendComment(ctx, t.cfg, w, req, skipped, more); err != nil {
		return t.kept(req, err)
	}
	return nil
}

// kept keeps req in the run's folder, unless the folder is gone: err then goes back as it is.
func (t *itemTracker) kept(req gungnir.TrackerRequest, err error) error {
	if t.gone {
		return err
	}
	return t.keep(req, err)
}

// started sends the started update of a run, and only warns when it fails.
func (t *itemTracker) started(ctx context.Context, w io.Writer) {
	t.warnCannot(w)
	if err := t.send(ctx, w, "started", gungnir.TrackerStageActive, []string{spaced(run.ShownName(t.state))}); err != nil {
		shell.Tell(w, "ygg: warning: item %s: %v\n", t.state.Item, err)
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

const (
	itemNeedsYou  = "needs you"
	itemDelivered = "delivered"
)

// once sends one moment of the run, unless sent, which names the stop, is what the last send already told. A `needs you`
// first looks for a change of the item. What was sent is kept in run.json, in dir, once the send succeeded.
func (t *itemTracker) once(ctx context.Context, w io.Writer, moment string, stage *gungnir.TrackerStage, sent string, lines []string, dir string) {
	if err := t.tell(ctx, w, moment, stage, sent, lines, dir); err != nil {
		shell.Tell(w, "ygg: warning: item %s: %v\n", t.state.Item, err)
	}
}

// tell is once with the error in place of the warning.
func (t *itemTracker) tell(ctx context.Context, w io.Writer, moment string, stage *gungnir.TrackerStage, sent string, lines []string, dir string) error {
	s := t.state
	if s.ItemSent == sent {
		return nil
	}
	if moment == itemNeedsYou {
		t.warnChanged(ctx, w)
	}
	st := gungnir.TrackerStage("")
	if stage != nil {
		st = *stage
	}
	if err := t.send(ctx, w, moment, st, lines); err != nil {
		return err
	}
	s.ItemSent = sent
	return s.Save(dir)
}

// warnChanged asks the tracker for the item and says on w when its title or body differ from the copy. It rewrites nothing.
func (t *itemTracker) warnChanged(ctx context.Context, w io.Writer) {
	key := t.state.Item
	ans, err := t.cfg.Do(ctx, gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: key})
	printNews(w, "ygg: item "+spaced(key)+": ", ans)
	if err == nil && ans.Item == nil {
		err = errors.New("the adapter's answer to get holds no item")
	}
	if err != nil {
		what := err.Error()
		var ae *backlog.AnswerError
		if errors.As(err, &ae) {
			what = string(ae.Err.Kind)
		}
		shell.Tell(w, "ygg: warning: item %s: %s\n", key, spaced(what))
		return
	}
	if gungnir.TrackerRevision(ans.Item.Title, ans.Item.Body) != t.state.ItemRevision {
		shell.Tell(w, "item %s changed since the run started (its title or body); the run works from its copy in item.json\n", key)
	}
}

// moment is what the tracker is told of a run where it stopped: the words, the stage to move to, nil for none, the lines below, and
// sent, which names the stop (once).
type moment struct {
	name  string
	stage *gungnir.TrackerStage
	lines []string
	sent  string
}

// momentOfRun is the moment of the run s that a command left with the exit code code, nil for none.
func momentOfRun(s *run.State, code int) *moment {
	m := &moment{name: itemNeedsYou}
	givenUp := func() {
		var ids []string
		for _, f := range s.Features {
			if f.Status == schema.TaskBlocked {
				ids = append(ids, oneLine(f.ID))
			}
		}
		if len(ids) > 0 {
			m.lines = append(m.lines, "tasks given up: "+strings.Join(ids, ", "))
		}
	}
	undelivered := ""
	switch {
	case code == ExitStopped:
		m.lines = []string{"stopped at " + string(s.PendingGate)}
	case code == ExitPaused || (code == ExitFailed && s.Status == run.StatusFailed):
	case code == ExitFailed && s.Status == run.StatusDone:
		givenUp()
		m.lines = append(m.lines, "its work is not delivered: "+run.Command("", "run resume", s.ID))
		undelivered = " undelivered"
	case code == ExitBlocked:
		givenUp()
	case code == ExitDone:
		m.name = itemDelivered
		review := gungnir.TrackerStageReview
		m.stage = &review
	default:
		return nil
	}
	where := string(s.PendingGate)
	if where == "" {
		where = s.Pending
	}
	m.sent = fmt.Sprintf("%s %s %s %d%s", m.name, s.Status, where, s.Position, undelivered)
	return m
}

// itemMoment tells the tracker where advance left a run started with --item. It never changes the exit code.
func (c *command) itemMoment(r *run.Run, code int) {
	s := r.State
	if s.Item == "" {
		return
	}
	m := momentOfRun(s, code)
	if m == nil {
		return
	}
	t, err := c.trackerOf(r)
	if err != nil {
		shell.Tell(c.err, "ygg: warning: item %s: %v\n", s.Item, err)
		return
	}
	t.once(c.ctx, c.err, m.name, m.stage, m.sent, m.lines, r.Dir)
}

// keepMoment keeps, for a command that may ask for the tracker's credential, what the tracker is to be told of the done run s in dir,
// which a delivery left with the exit code code. It reads no config, so what is kept is the moment alone, and sendKept makes the
// update of it. It reports whether it kept one: not when the tracker knows.
func keepMoment(s *run.State, dir string, code int) (bool, error) {
	if s.Item == "" {
		return false, nil
	}
	m := momentOfRun(s, code)
	if m == nil || m.sent == s.ItemSent {
		return false, nil
	}
	b, err := json.MarshalIndent(pendingRequest{TrackerRequest: gungnir.TrackerRequest{Op: gungnir.TrackerOpUpdate, Key: s.Item, ID: "ygg-run-" + s.ID}, Exit: &code}, "", "  ")
	if err == nil {
		err = writePending(dir, filepath.Join(dir, pendingFile), append(b, '\n'))
	}
	return err == nil, err
}

// trackerOf rebuilds what a run started with --item needs to tell the tracker about it, from the run's own record.
func (c *command) trackerOf(r *run.Run) (*itemTracker, error) {
	done, err := run.KeptConfig(r.State)
	if err != nil {
		return nil, err
	}
	defer done()
	project := cmp.Or(r.Operator, r.Project)
	cfg, err := c.trackerConfig(project, r.Project, r.State.ConfigPath)
	if err != nil {
		return nil, err
	}
	desc, err := cfg.Describe(c.ctx)
	if err != nil {
		return nil, err
	}
	return &itemTracker{cfg: cfg, can: desc.Can, public: desc.Public, moves: cfg.Tracker.Moves, private: privateProject(project) || privateProject(r.Project),
		folder: r.Project, state: r.State}, nil
}

// env is the environment the adapter runs with.
func (c *command) env() []string {
	if c.environ != nil {
		return c.environ()
	}
	return os.Environ()
}

// refusedMove says, for the answer err to req, that the tracker refused its move with moved, unknown_state or
// transition_refused, and gives the line that says the move was skipped.
func refusedMove(err error, req gungnir.TrackerRequest) (string, bool) {
	var ae *backlog.AnswerError
	if err == nil || req.State == "" || !errors.As(err, &ae) {
		return "", false
	}
	switch ae.Err.Kind {
	case gungnir.TrackerErrorMoved, gungnir.TrackerErrorUnknownState, gungnir.TrackerErrorTransitionRefused:
		seen := req.Expected
		if ae.Err.Kind == gungnir.TrackerErrorMoved {
			seen = ae.Err.State
		}
		return backlog.Tame("move to " + req.State + " skipped: the item is in " + seen), true
	}
	return "", false
}

// resendComment prints skipped, drops the move from req and sends the comment alone, when there is one. It returns the
// request it sent.
func resendComment(ctx context.Context, cfg *backlog.Config, w io.Writer, req gungnir.TrackerRequest, skipped, comment string) (gungnir.TrackerRequest, error) {
	shell.Tell(w, "%s\n", skipped)
	req.State, req.Expected, req.Comment = "", "", comment
	if comment == "" {
		return req, nil
	}
	ans, err := cfg.Do(ctx, req)
	printNews(w, "ygg: item "+spaced(req.Key)+": ", ans)
	return req, err
}

const pendingFile = "tracker-pending.json"

// keptError is the error of an update the tracker did not take and that is now kept in the run folder.
type keptError struct {
	kind string
	path string
}

func (e *keptError) Error() string { return e.kind + "; the update is kept in " + e.path }

// errKind is the kind of the tracker's answer in err, or err's text on one line.
func errKind(err error) string {
	var ae *backlog.AnswerError
	if errors.As(err, &ae) {
		return spaced(string(ae.Err.Kind))
	}
	return spaced(err.Error())
}

// keep writes req, which failed with err, into the run's tracker-pending.json, in place of the request that was there. The
// old request's State and Expected stay when req has none. The file holds neither the version, the target nor a credential.
func (t *itemTracker) keep(req gungnir.TrackerRequest, err error) error {
	dir := run.Dir(t.folder, t.state.ID)
	path := filepath.Join(dir, pendingFile)
	if old, rerr := readPending(path); rerr == nil && req.State == "" && old.State != "" && old.Expected != "" {
		req.State, req.Expected = old.State, old.Expected
	}
	req.Target = nil
	b, merr := json.MarshalIndent(pendingRequest{TrackerRequest: req}, "", "  ")
	if merr == nil {
		merr = writePending(dir, path, append(b, '\n'))
	}
	if merr != nil {
		return fmt.Errorf("%w (the update could not be kept: %w)", err, merr)
	}
	return &keptError{kind: errKind(err), path: path}
}

// pendingRequest is a request as tracker-pending.json holds it: the nil Version shadows the request's, so it is left out.
type pendingRequest struct {
	gungnir.TrackerRequest
	Version *int `json:"version,omitempty"`
	// Exit is the exit code of the delivery whose moment is to be told, in place of the request's text (keepMoment).
	Exit *int `json:"exit,omitempty"`
}

func readPending(path string) (pendingRequest, error) {
	var req pendingRequest
	b, err := os.ReadFile(path) //nolint:gosec // the path is in a run folder of this project
	if err != nil {
		return req, err
	}
	err = json.Unmarshal(b, &req)
	return req, err
}

// writePending writes data to path atomically: a temp file in dir, then a rename.
func writePending(dir, path string, data []byte) error {
	f, err := os.CreateTemp(dir, pendingFile+".*.tmp")
	if err != nil {
		return err
	}
	name := f.Name()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o600)
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}

// checkThenSendPending is sendPending for a command that takes the run up again, goesOn for a retry: such a command
// refuses a changed config (continued) and a credential with no source before anything is sent or written, so the check
// of the open is made first. With no update kept there is nothing more to come before the open. done ends the hold on
// the config's bytes.
func (c *command) checkThenSendPending(f *flags, id string, goesOn bool) (done func(), err error) {
	done, err = c.continued(f, id)
	if err != nil || !run.ValidID(id) {
		return done, err
	}
	if _, err := os.Stat(filepath.Join(run.Dir(f.project, id), pendingFile)); err != nil {
		return done, nil //nolint:nilerr // nothing is kept
	}
	holder, err := c.holderFor(f.config)
	if err == nil {
		err = run.CheckCredentials(c.ctx, f.project, id, goesOn, c.hooks, run.WithOperator(operatorOf(f.place)), run.WithCredentials(holder), run.WithConfig(f.config), run.WithServe(f.serve), run.WithCommandProject(f.named()))
	}
	if err != nil {
		done()
		return nil, err
	}
	c.sendPending(f.project, id)
	return done, nil
}

// sendPending sends the update that run id of project kept in tracker-pending.json, once, before the command does its
// work. It removes the file when the tracker takes the update, and warns and keeps it when not. It never changes the exit code.
func (c *command) sendPending(project, id string) {
	if item, err := c.sendKept(project, id); err != nil {
		shell.Tell(c.err, "ygg: warning: item %s: %v\n", item, err)
	}
}

// sendKept is sendPending without the warning: the error, a keptError, is why the update of item is still kept.
func (c *command) sendKept(project, id string) (item string, err error) {
	if !run.ValidID(id) {
		return "", nil
	}
	if project, err = filepath.Abs(project); err != nil {
		return "", nil
	}
	dir := run.Dir(project, id)
	path := filepath.Join(dir, pendingFile)
	if _, err := os.Stat(path); err != nil {
		return "", nil
	}
	s, err := run.LoadState(dir)
	if err != nil || s.Item == "" {
		return "", nil
	}
	kept := func(err error) (string, error) { return s.Item, &keptError{kind: errKind(err), path: path} }
	pending, err := readPending(path)
	if err != nil {
		return kept(err)
	}
	if pending.Exit != nil {
		return s.Item, c.sendMoment(s, dir, *pending.Exit, path)
	}
	req := pending.TrackerRequest
	req.Op, req.Key = gungnir.TrackerOpUpdate, s.Item
	done, err := run.KeptConfig(s)
	if err != nil {
		return kept(err)
	}
	defer done()
	place, err := placeOf(dir)
	if err != nil {
		return kept(err)
	}
	cfg, err := c.trackerConfig(place.Project, place.Dir, s.ConfigPath)
	if err != nil {
		return kept(err)
	}
	ans, err := cfg.Do(c.ctx, req)
	printNews(c.err, "ygg: item "+spaced(s.Item)+": ", ans)
	if skipped, ok := refusedMove(err, req); ok {
		req, err = resendComment(c.ctx, cfg, c.err, req, skipped, req.Comment)
	}
	if err != nil {
		return kept(err)
	}
	if err := os.Remove(path); err != nil {
		return kept(err)
	}
	if req.State != "" {
		s.ItemState = req.State
		if err := s.Save(dir); err != nil {
			shell.Tell(c.err, "ygg: warning: item %s: %v\n", s.Item, err)
		}
	}
	return s.Item, nil
}

// sendMoment sends the moment that keepMoment kept at path for the run s in dir, and removes the file once it is sent. When the tracker
// does not take the update, the file holds the update itself after that (keep).
func (c *command) sendMoment(s *run.State, dir string, code int, path string) error {
	place, err := placeOf(dir)
	if err != nil {
		return &keptError{kind: errKind(err), path: path}
	}
	m := momentOfRun(s, code)
	if m != nil && m.sent != s.ItemSent {
		t, err := c.trackerOf(&run.Run{Project: place.Dir, Operator: place.Project, State: s})
		if err != nil {
			return &keptError{kind: errKind(err), path: path}
		}
		if err := t.tell(c.ctx, c.err, m.name, m.stage, m.sent, m.lines, dir); err != nil {
			return err
		}
	}
	if err := os.Remove(path); err != nil {
		return &keptError{kind: errKind(err), path: path}
	}
	return nil
}
