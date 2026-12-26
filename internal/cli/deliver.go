package cli

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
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
	if open, _ := delivery.Undelivered(place, s, dir); !open {
		return c.refuse(nothingToResume(id)), true
	}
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
	d, err := delivery.Deliver(c.ctx, place, s, dir)
	c.indexEnded(dir, s)
	return c.reportDone(s, place, d, err), true
}

func nothingToResume(id string) error {
	return fmt.Errorf("run %s is done; there is nothing to resume", id)
}

// maxPlain is the most repositories that need nothing of the person and are listed one by one.
const maxPlain = 10

// reportDone says that run s is done, with the tasks that it gave up first, and what became of its work, and returns the exit
// code. d and failed are what delivery.Deliver gave: both nil for a run in place.
func (c *command) reportDone(s *run.State, place runcopy.Place, d *schema.Delivery, failed error) int {
	code, first := ExitDone, fmt.Sprintf("Run %s is done", s.ID)
	blocked := blockedTasks(s)
	if len(blocked) > 0 {
		code = ExitBlocked
		fmt.Fprintf(c.out, "%s, with %d task(s) given up. They are listed first, because they need you:\n%s", first, len(blocked), strings.Join(blocked, ""))
		fmt.Fprintf(c.out, "To take one up again, with the tasks that depend on it: %s [--reason \"...\"]\n", s.Command("run retry", "<task>"))
	}
	// say begins the account of the delivery, which stands below the list of tasks when there is one.
	say := func(well bool, format string, args ...any) {
		text := fmt.Sprintf(format, args...)
		switch {
		case len(blocked) > 0:
			fmt.Fprint(c.out, strings.ToUpper(text[:1])+text[1:])
		case well:
			fmt.Fprintf(c.out, "%s. %s", first, strings.ToUpper(text[:1])+text[1:])
		default:
			fmt.Fprintf(c.out, "%s, but %s", first, text)
		}
	}
	var pending, look, kept, plain []string
	switch {
	case failed != nil:
		say(false, "the delivery of its work did not end: %s\n", sentence(failed.Error()))
	case d == nil:
		if len(blocked) == 0 {
			fmt.Fprintf(c.out, "%s.\n", first)
		}
		return code
	case len(d.Repositories) == 0:
		say(true, "it changed nothing in your repositories.\n")
		return code
	default:
		pending, look, kept, plain = deliveryLines(place, d)
		arrived := len(look) + len(plain)
		switch {
		case len(pending) > 0:
			say(false, "%d of %d repositories did not get its work:\n", len(pending), len(pending)+arrived)
		case arrived > 0:
			say(true, "its work is on the branch %s in your repositories:\n", run.Branch(s.ID))
		default:
			say(true, "no branch and no file of yours changed:\n")
		}
		more := ""
		if len(plain) > maxPlain {
			more = fmt.Sprintf("  and %d more\n", len(plain)-maxPlain)
			plain = plain[:maxPlain]
		}
		fmt.Fprint(c.out, strings.Join(slices.Concat(pending, look, kept, plain), "")+more)
		if len(pending) == 0 {
			if arrived > 0 {
				fmt.Fprintln(c.out, "No other branch and no file of yours changed.")
			}
			return code
		}
	}
	fmt.Fprintf(c.out, "Nothing is lost: the work is in the run's copy, %s.\nOnce that is put right, run:\n%s\n", shown(place.Dir), run.Command("", "run resume", s.ID))
	return ExitFailed
}

// deliveryLines is a line for each repository of d: those that did not get the work, those that the person must look at first,
// those whose work stays in the copy, and the others.
func deliveryLines(place runcopy.Place, d *schema.Delivery) (pending, look, kept, plain []string) {
	width := 0
	for _, r := range d.Repositories {
		width = max(width, utf8.RuneCountInString(repositoryName(r.Path)))
	}
	for _, r := range d.Repositories {
		at := fmt.Sprintf("at %.7s", r.Landed)
		if r.Path == "." {
			at += " (documents and pins)"
		}
		line := func(text string) string { return fmt.Sprintf("  %-*s    %s\n", width, repositoryName(r.Path), text) }
		switch {
		case r.State == "pending":
			pending = append(pending, line("NOT DELIVERED: "+sentence(cmp.Or(r.Reason, "the delivery was stopped"))))
		case r.State == "kept":
			kept = append(kept, line(fmt.Sprintf("stays in the run's copy, %s: it is not checked out in the project", shown(filepath.Join(place.Dir, r.Path)))))
		case r.Reason != "":
			look = append(look, line(at+". Look first: "+sentence(r.Reason)))
		default:
			plain = append(plain, line(at))
		}
	}
	return pending, look, kept, plain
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
