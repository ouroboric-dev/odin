package cli

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// resumeDelivery delivers the work of run id when it is done in a copy, and ok is false for every other run. It needs the copy
// and the operator's repositories alone: it reads no config, graph or realm, and starts no engine and no credential command.
func (c *command) resumeDelivery(place runcopy.Place, id string) (code int, ok bool) {
	if !place.InCopy() {
		return 0, false
	}
	dir := run.Dir(place.Dir, id)
	s, err := run.LoadStateToRead(dir)
	if err != nil || s.Status != run.StatusDone {
		return 0, false
	}
	if err := s.Newer(dir); err != nil {
		return c.refuse(err), true
	}
	_, err = os.Lstat(filepath.Join(dir, pendingFile))
	kept := err == nil
	if kept {
		fmt.Fprint(c.err, keptUpdate(id))
	}
	if open, _ := delivery.Undelivered(place, s, dir); !open {
		return c.refuse(nothingToResume(id)), true
	}
	call(c.beforeLock)
	unlock, err := run.Lock(dir)
	if err != nil {
		return c.refuse(err), true
	}
	defer unlock()
	// Another ygg may have delivered it, or taken a task up again, before the lock was held.
	if s, err = run.LoadStateToRead(dir); err != nil {
		return c.refuse(err), true
	}
	if open, _ := delivery.Undelivered(place, s, dir); !open {
		return c.refuse(fmt.Errorf("another ygg worked on run %s meanwhile: %s shows it", id, run.Command("", "view status", id))), true
	}
	call(c.beforeDelivery)
	d, err := delivery.Deliver(c.ctx, place, s, dir)
	c.indexEnded(dir, s)
	code = c.reportDone(s, place, d, err)
	if now, err := keepMoment(s, dir, code); err != nil {
		shell.Tell(c.err, "ygg: warning: item %s: the update of the tracker could not be kept: %v\n", s.Item, err)
	} else if now && !kept {
		fmt.Fprint(c.err, keptUpdate(id))
	}
	return code, true
}

// keptUpdate says which command sends the update that is kept of run id: a resume that only delivers asks for no credential.
func keptUpdate(id string) string {
	return fmt.Sprintf("ygg: an update of the tracker is kept, and this command sends it: %s\n", run.Command("", "run report", id))
}

// call calls hook, which only a test sets.
func call(hook func()) {
	if hook != nil {
		hook()
	}
}

func nothingToResume(id string) error {
	return fmt.Errorf("run %s is done; there is nothing to resume", id)
}

// maxPlain is the most repositories that need nothing of the person and are listed one by one.
const maxPlain = 10

// copyWait bounds the look at the whole copy after a delivery that failed.
const copyWait = 30 * time.Second

// reportDone says that run s is done, with the tasks that it gave up first, and what became of its work, and returns the exit
// code. d and failed are what delivery.Deliver gave: both nil for a run in place.
func (c *command) reportDone(s *run.State, place runcopy.Place, d *schema.Delivery, failed error) int {
	if d != nil {
		var paths []string
		for _, r := range d.Repositories {
			paths = append(paths, r.Path)
		}
		defer c.bewareSpec(place, s.ID, paths) // below the lines of the repositories
	}
	code, first := ExitDone, fmt.Sprintf("Run %s is done", s.ID)
	blocked := blockedTasks(s)
	if len(blocked) > 0 {
		code = ExitBlocked
		shell.Tell(c.out, "%s, with %d task(s) given up. They are listed first, because they need you:\n%s", first, len(blocked), shell.Own(strings.Join(blocked, "")))
		shell.Tell(c.out, "To take one up again, with the tasks that depend on it: %s [--reason \"...\"]\n", s.Command("run retry", "<task>"))
	}
	// say begins the account of the delivery, which stands below the list of tasks when there is one.
	say := func(well bool, format string, args ...any) {
		upper := strings.ToUpper(format[:1]) + format[1:]
		switch {
		case len(blocked) > 0:
			shell.Tell(c.out, upper, args...)
		case well:
			shell.Tell(c.out, "%s. "+upper, slices.Concat([]any{first}, args)...)
		default:
			shell.Tell(c.out, "%s, but "+format, slices.Concat([]any{first}, args)...)
		}
	}
	var l deliveryLines
	again := "Once that is put right"
	switch {
	case failed != nil && c.ctx.Err() != nil: // git's own message says that it was killed
		say(false, "the delivery of its work was stopped by you.\n")
		again = "To go on with it"
	case failed != nil:
		say(false, "the delivery of its work did not end: %s\n", sentence(failed.Error()))
	case d == nil:
		if len(blocked) == 0 {
			shell.Tell(c.out, "%s.\n", first)
		}
		return code
	case len(d.Repositories) == 0:
		say(true, "it changed nothing in your repositories.\n")
		return code
	default:
		l = linesOf(place, s.ID, d)
		switch {
		case len(l.pending) > 0:
			say(false, "%d of %d repositories did not get its work:\n", len(l.pending), len(d.Repositories)-len(l.kept))
		case l.arrived:
			say(true, "its work is on the branch %s in your repositories:\n", run.Branch(s.ID))
		default:
			say(true, "no branch and no file of yours changed:\n")
		}
		more := ""
		if len(l.plain) > maxPlain {
			more = fmt.Sprintf("  and %d more\n", len(l.plain)-maxPlain)
			l.plain = l.plain[:maxPlain]
		}
		listed := strings.Join(slices.Concat(l.pending, l.look, l.kept, l.before, l.plain), "")
		fmt.Fprint(c.out, listed+more)
		if len(l.pending) == 0 {
			if l.arrived {
				fmt.Fprintln(c.out, "No other branch and no file of yours changed.")
			}
			return code
		}
	}
	// The reason can lie in the copy, and a delivery that was interrupted does not say.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.ctx), copyWait)
	defer cancel()
	if place.InCopy() && delivery.CheckCopy(ctx, place) == nil {
		shell.Tell(c.out, "Nothing is lost: the work is in the run's copy, %s.\n", shown(place.Dir))
	}
	shell.Tell(c.out, "%s, run:\n%s\n", again, run.Command("", "run resume", s.ID))
	return ExitFailed
}

// deliveryLines is a line for each repository of a delivery: those that did not get the work, those that the person must look at
// first, those whose work stays in the copy, those that have it from an earlier delivery and whose branch is gone or was built on
// since, and the others. arrived says that the run's branch stands in one of them.
type deliveryLines struct {
	pending, look, kept, before, plain []string
	arrived                            bool
}

func linesOf(place runcopy.Place, id string, d *schema.Delivery) (l deliveryLines) {
	width := 0
	for _, r := range d.Repositories {
		width = max(width, utf8.RuneCountInString(repositoryName(r.Path)))
	}
	for _, r := range d.Repositories {
		at, there := fmt.Sprintf("at %.7s", r.Landed), r.State == "delivered" && delivery.OnBranch(r, id)
		l.arrived = l.arrived || there
		if r.Path == "." {
			at += " (documents and pins)"
		}
		if !there {
			at = "delivered before " + at + ", not touched now"
		}
		line := func(text string) string { return fmt.Sprintf("  %-*s    %s\n", width, repositoryName(r.Path), text) }
		switch {
		case r.State == "pending":
			l.pending = append(l.pending, line("NOT DELIVERED: "+sentence(cmp.Or(r.Reason, "the delivery was stopped"))))
		case r.State == "kept":
			l.kept = append(l.kept, line(fmt.Sprintf("stays in the run's copy, %s: it is not checked out in the project. This pushes it from there: %s",
				shown(filepath.Join(place.Dir, r.Path)), run.Command("", "run push", id))))
		case r.Reason != "":
			l.look = append(l.look, line(at+". Look first: "+sentence(r.Reason)))
		case !there:
			l.before = append(l.before, line(at))
		default:
			l.plain = append(l.plain, line(at))
		}
	}
	return l
}

// repositoryName is what a person reads for the path of a repository of a run.
func repositoryName(path string) string {
	if path == "." {
		return "the project"
	}
	return shown(path)
}

// sentence is text on one line, with a full stop.
func sentence(text string) string {
	return strings.TrimSuffix(metrics.Clean(text), ".") + "."
}

// owed is why the work of the done run s, whose records are in dir, is not all delivered, one line for each reason: nil when it is,
// and while a ygg holds the run's lock, since that one may be delivering it. What a person pastes gets no reason that names a folder.
func (c *command) owed(place runcopy.Place, s *run.State, dir string) []string {
	open, why := delivery.Undelivered(place, s, dir)
	if !open {
		return nil
	}
	if held, _ := runLocked(dir); held {
		return nil
	}
	if c.noFolders {
		return []string{fmt.Sprintf("%d reason(s), which name folders", len(why))}
	}
	for i, w := range why {
		if rest, ok := strings.CutPrefix(w, ".: "); ok {
			w = repositoryName(".") + ": " + rest
		}
		why[i] = metrics.Clean(w)
	}
	return why
}

// notDelivered is the state of a run that owes its delivery.
func notDelivered(id string) string {
	return fmt.Sprintf("%s, not delivered (%s)", run.StatusDone, run.Command("", "run resume", id))
}
