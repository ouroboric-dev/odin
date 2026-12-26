package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/gate/uireview"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// review serves the review page of the UI gate a run waits at (spec §7.1), on 127.0.0.1 only, until it is
// interrupted; or, with --export, writes it as one file for an owner on another device. The page's choices are saved
// in the run's gate folder, where ygg run approve and ygg run reject read them. It approves nothing itself.
func (c *command) review(args []string) int {
	var port int
	var export string
	f, pos, ok := c.parse("run review", args, 2, func(fs *flag.FlagSet, _ *flags) {
		fs.IntVar(&port, "port", 0, "the port on 127.0.0.1 to serve the page on; 0 takes a free one")
		fs.StringVar(&export, "export", "", "write the page to this new `file` instead of serving it: the owner opens it on another device and downloads her decisions file")
	})
	if !ok {
		return ExitRefused
	}
	switch {
	case port < 0 || port > 65535:
		return c.refuse(fmt.Errorf("--port %d is no port", port))
	case f.set["port"] && f.set["export"]:
		return c.refuse(errors.New("give --port or --export, not both: an exported page needs no server"))
	}
	if err := c.findRun(f, pos[0]); err != nil {
		return c.refuse(err)
	}
	c.sendPending(f.project, pos[0])
	rv, err := engine.OpenUIReview(f.project, pos[0], pos[1])
	if err != nil {
		return c.refuse(err)
	}
	rv.Project = f.named()
	if f.set["export"] {
		return c.export(rv, export)
	}
	server, err := uireview.NewServer(rv.Review, rv)
	if err != nil {
		return c.refuse(err)
	}
	err = server.Serve(c.ctx, port, func(address string) {
		fmt.Fprintf(c.out, "The review of run %s at %s:\n\n  %s\n\n"+
			"The address holds the key that saves choices: give it to nobody but the owner. It works on this machine only; "+
			"for another device, stop this and run %s --export <file>.\n"+
			"Saving approves nothing. Once the choices are saved, stop this with Ctrl-C and run %s or %s.\n",
			rv.Run, rv.Gate, address, rv.Command("review"), rv.Command("approve"), rv.Command("reject"))
	})
	if err != nil {
		shell.Tell(c.err, "ygg: %v\n", err)
		return ExitFailed
	}
	return ExitDone
}

// export writes the review page to a new file at path.
func (c *command) export(rv *engine.UIReview, path string) int {
	page, err := uireview.Export(rv.Review)
	if err != nil {
		return c.refuse(err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return c.refuse(err)
	}
	_, err = f.Write(page)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		shell.Tell(c.err, "ygg: %v\n", err)
		return ExitFailed
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	fmt.Fprintf(c.out, "Wrote %s. The owner opens it in a browser, decides, and downloads her decisions file; "+
		"then run %s --decisions <that file>, or %s.\n", path, rv.Command("approve"), rv.Command("reject"))
	return ExitDone
}

// savedChoices is what a decision at the UI gate reads when the operator gave none: the choices saved on the review
// page. A decisions file the operator names wins, and ygg says the saved choices were left. A note or a reason (text)
// wins only over saved choices of the same verdict: one that says the opposite is refused, as is the opposite command.
func (c *command) savedChoices(r *run.Run, name, gate string, file, text bool) (d schema.Decisions, used bool, err error) {
	d, path, ok, err := engine.SavedDecisions(r, gate)
	left := func() (schema.Decisions, bool, error) {
		shell.Tell(c.err, "ygg: the choices saved in %s were not used: what you gave stands.\n", path)
		return schema.Decisions{}, false, nil
	}
	switch {
	case file && (ok || err != nil):
		return left()
	case file:
		return schema.Decisions{}, false, nil
	case err != nil:
		return d, false, fmt.Errorf("the choices saved on the review page: %w; give the decision as a file with --decisions", err)
	case !ok:
		return d, false, nil
	}
	saved, other := "approve", "reject"
	if d.Reason != "" {
		saved, other = other, saved
	}
	switch {
	case name != saved && text:
		return d, false, fmt.Errorf("the choices saved in %s say %s, not %s: run %s, or give the %s you mean as a decisions file with --decisions",
			path, saved, other, r.State.Command("run "+saved, gate), name)
	case name != saved:
		return d, false, fmt.Errorf("the choices saved in %s say %s, not %s: run %s", path, saved, other, r.State.Command("run "+saved, gate))
	case text:
		return left()
	}
	fmt.Fprintf(c.out, "Using the choices saved in %s.\n", path)
	return d, true, nil
}
