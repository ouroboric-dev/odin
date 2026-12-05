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
)

// review serves the review page of the UI gate a run waits at (spec §7.1), on 127.0.0.1 only, until it is
// interrupted; or, with --export, writes it as one file for an owner on another device. The page's choices are saved
// in the run's gate folder, where ygg approve and ygg reject read them. It approves nothing itself.
func (c *command) review(args []string) int {
	var port int
	var export string
	f, pos, ok := c.parse("review", args, 2, func(fs *flag.FlagSet, _ *flags) {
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
	rv, err := engine.OpenUIReview(f.project, pos[0], pos[1])
	if err != nil {
		return c.refuse(err)
	}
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
			"for another device, stop this and run ygg review %s %s --export <file>.\n"+
			"Saving approves nothing. Once the choices are saved, stop this with Ctrl-C and run ygg approve %s %s or ygg reject %s %s.\n",
			rv.Run, rv.Gate, address, rv.Run, rv.Gate, rv.Run, rv.Gate, rv.Run, rv.Gate)
	})
	if err != nil {
		fmt.Fprintf(c.err, "ygg: %v\n", err)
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
		fmt.Fprintf(c.err, "ygg: %v\n", err)
		return ExitFailed
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	fmt.Fprintf(c.out, "Wrote %s. The owner opens it in a browser, decides, and downloads her decisions file; "+
		"then run ygg approve %s %s --decisions <that file>, or ygg reject.\n", path, rv.Run, rv.Gate)
	return ExitDone
}

// savedChoices is what a decision at the UI gate reads when the operator gave none: the choices saved on the review
// page. A decision the operator gave wins, and ygg says the saved choices were left.
func (c *command) savedChoices(r *run.Run, name, gate string, given bool) (d schema.Decisions, used bool, err error) {
	d, path, ok, err := engine.SavedDecisions(r, gate)
	switch {
	case given:
		if ok || err != nil {
			fmt.Fprintf(c.err, "ygg: the choices saved in %s were not used: what you gave stands.\n", path)
		}
		return schema.Decisions{}, false, nil
	case err != nil:
		return d, false, fmt.Errorf("the choices saved on the review page: %w", err)
	case !ok:
		return d, false, nil
	case name == "approve" && d.Reason != "":
		return d, false, fmt.Errorf("the choices saved in %s send the design back: run ygg reject %s %s", path, r.State.ID, gate)
	case name == "reject" && d.Reason == "":
		return d, false, fmt.Errorf("the choices saved in %s approve the design: run ygg approve %s %s", path, r.State.ID, gate)
	}
	fmt.Fprintf(c.out, "Using the choices saved in %s.\n", path)
	return d, true, nil
}
