package cli

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// runPush runs ygg run push: it pushes the branches of a run with the operator's own git settings (change
// run-copy-and-single-repository, R17 to R19). It reads no config, and nothing but a person starts it.
func (c *command) runPush(args []string) int {
	f, pos, ok := c.parse("run push", args, 1, nil)
	if !ok {
		return ExitRefused
	}
	id := pos[0]
	if !run.ValidID(id) {
		return c.refuse(fmt.Errorf("%q is not a run id", id))
	}
	if err := c.findRun(f, id); err != nil {
		return c.refuse(err)
	}
	dir := run.Dir(f.project, id)
	s, err := run.LoadStateToRead(dir)
	if err != nil {
		return c.refuse(err)
	}
	if f.place.InCopy() { // a run in place is refused, and gets no lock file
		unlock, err := run.Lock(dir)
		if err != nil {
			return c.refuse(err)
		}
		defer unlock()
		if s, err = run.LoadStateToRead(dir); err != nil { // as it is with the lock held
			return c.refuse(err)
		}
	}
	stopped := func() int {
		shell.Tell(c.err, "ygg: the push was stopped by you. To go on with it: %s\n", run.Command("", "run push", id))
		return ExitFailed
	}
	p, err := delivery.OpenPush(c.ctx, f.place, s, dir)
	if c.ctx.Err() != nil {
		return stopped()
	} else if err != nil {
		return c.refuse(err)
	}
	width := 0
	paths := p.Paths()
	for _, path := range paths {
		width = max(width, utf8.RuneCountInString(repositoryName(path)))
	}
	if len(paths) == 0 {
		shell.Tell(c.out, "Run %s changed nothing in your repositories, so there is nothing to push.\n", id)
	}
	branch := run.Branch(id)
	all, err := p.Do(c.ctx, func(l delivery.PushLine) {
		name, at := repositoryName(l.Path), fmt.Sprintf("%s at %.7s", branch, l.Commit)
		line := func(text string) { shell.Tell(c.out, "%-*s    %s\n", width, name, text) }
		switch l.State {
		case delivery.Pushing:
			shell.Tell(c.err, "%s: pushing %s to %s\n", name, at, metrics.Clean(l.To))
		case delivery.Pushed:
			line(fmt.Sprintf("pushed %s to %s", at, metrics.Clean(l.To)))
		case delivery.WasPushed:
			line("already pushed: " + at)
		case delivery.NotPushed:
			line("NOT PUSHED: " + shown(l.Why))
		}
	}, func(path, line string) {
		shell.Tell(c.err, "%s: git says: %s\n", repositoryName(path), metrics.Clean(line)) // so none of it passes for a line of ygg
	})
	switch {
	case c.ctx.Err() != nil:
		return stopped()
	case err != nil:
		shell.Tell(c.err, "ygg: %s\n", shown(err.Error()))
		return ExitFailed
	}
	if more := p.Behind(); more {
		shell.Tell(c.out, "The run landed more since its work was put into your repositories. This puts the rest there, and then a push takes it: %s\n", run.Command("", "run resume", id))
		all = false
	}
	if s.Status != run.StatusDone {
		shell.Tell(c.out, "Run %s is not done: what it lands from here on needs another push. This says where it stands: %s\n", id, run.Command("", "view status", id))
	}
	if parts, err := delivery.Parts(dir, s); err == nil { // the status says why it can't be told
		for _, part := range parts {
			if len(part.MergeFirst) > 0 {
				on := strings.Join(part.MergeFirst, " and ")
				shell.Tell(c.out, "%s was built on %s, so merge %s first, if it is not merged yet.\n", part.Repository, on, on)
			}
		}
	}
	c.bewareSpec(f.place, id, paths)
	if !all {
		return ExitFailed
	}
	return ExitDone
}
