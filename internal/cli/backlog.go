package cli

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/backlog"
	"github.com/ouroboric-dev/odin/internal/shell"
)

func defineBacklog(fs *flag.FlagSet, f *flags) {
	fs.StringVar(&f.config, "config", "", "the factory config, the one `file` that is tried (default factory.yaml in the current folder, else the one in the work folder of ygg init)")
	fs.BoolVar(&f.json, "json", false, "print JSON")
}

// backlogConfig resolves the project's tracker setup; a refusal comes before any adapter runs.
func (c *command) backlogConfig(f *flags) (*backlog.Config, int) {
	var err error
	if f.config, err = foundConfig(f.set["config"], f.config); err != nil {
		return nil, c.backlogFail(err)
	}
	cfg, err := c.trackerConfig(f.project, f.project, f.config)
	if err != nil {
		return nil, c.backlogFail(err)
	}
	return cfg, ExitDone
}

// backlogFail prints err: a refusal of the setup exits 2, any other error 1.
func (c *command) backlogFail(err error) int {
	shell.Tell(c.err, "ygg backlog: %v\n", err)
	var r *backlog.Refusal
	if errors.As(err, &r) {
		return ExitRefused
	}
	return ExitFailed
}

// printNews prints what the answer says about the adapter's copy of the tracker, each line after prefix, on w.
func printNews(w io.Writer, prefix string, ans gungnir.TrackerAnswer) {
	for _, line := range backlog.News(ans, time.Now()) {
		shell.Tell(w, "%s\n", backlog.Tame(prefix+line))
	}
}

// ask is cfg.Do for a command of ygg backlog: it prints the news of the answer, beside an error too.
func (c *command) ask(cfg *backlog.Config, req gungnir.TrackerRequest) (gungnir.TrackerAnswer, error) {
	ans, err := cfg.Do(c.ctx, req)
	printNews(c.err, "ygg backlog: ", ans)
	return ans, err
}

// backlogList runs ygg backlog list: the tracker's items in the stages asked for.
func (c *command) backlogList(args []string) int {
	f, _, ok := c.parse("backlog list", args, 0, func(fs *flag.FlagSet, f *flags) {
		defineBacklog(fs, f)
		fs.Func("stage", "show this `stage`; repeat it for more (default triage, ready, active and review)", func(v string) error {
			f.stages = append(f.stages, v)
			return nil
		})
	})
	if !ok {
		return ExitRefused
	}
	all := gungnir.AllTrackerStages()
	shown := map[gungnir.TrackerStage]bool{}
	for _, s := range f.stages {
		st := gungnir.TrackerStage(s)
		if !slices.Contains(all, st) {
			names := make([]string, len(all))
			for i, a := range all {
				names[i] = string(a)
			}
			shell.Tell(c.err, "ygg backlog list: --stage %s is not a stage; the stages are %s\n", s, strings.Join(names, ", "))
			return ExitRefused
		}
		shown[st] = true
	}
	if len(shown) == 0 {
		for _, st := range all[:4] {
			shown[st] = true
		}
	}
	cfg, code := c.backlogConfig(f)
	if cfg == nil {
		return code
	}
	if _, err := cfg.Describe(c.ctx); err != nil {
		return c.backlogFail(err)
	}
	var states []string
	for _, st := range all {
		if shown[st] {
			states = append(states, cfg.Tracker.Stages[st]...)
		}
	}
	ans, err := c.ask(cfg, gungnir.TrackerRequest{Op: gungnir.TrackerOpList, States: states})
	if err != nil {
		return c.backlogFail(err)
	}
	items := []gungnir.TrackerItem{}
	left := 0
	for _, w := range ans.Items {
		it, err := cfg.Tracker.Stages.Apply(w)
		if err != nil {
			left++
			continue
		}
		if shown[it.Stage] {
			items = append(items, it)
		}
	}
	if f.json {
		c.printJSON(items)
	} else {
		for _, it := range items {
			shell.Tell(c.out, "%s\t%s\t%s\t%s\n", backlog.Tame(it.Key), it.Stage, backlog.Tame(it.State), backlog.Tame(it.Title))
		}
	}
	if left > 0 {
		shell.Tell(c.err, "left out %d items whose state the stage map does not name\n", left)
	}
	if ans.LeftOut > 0 {
		shell.Tell(c.err, "the adapter left out %d items\n", ans.LeftOut)
	}
	return ExitDone
}

// backlogGet runs ygg backlog get: one item of the tracker.
func (c *command) backlogGet(args []string) int {
	f, pos, ok := c.parse("backlog get", args, 1, defineBacklog)
	if !ok {
		return ExitRefused
	}
	cfg, code := c.backlogConfig(f)
	if cfg == nil {
		return code
	}
	if _, err := cfg.Describe(c.ctx); err != nil {
		return c.backlogFail(err)
	}
	ans, err := c.ask(cfg, gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: pos[0]})
	if err != nil {
		return c.backlogFail(err)
	}
	if ans.Item == nil {
		return c.backlogFail(fmt.Errorf("the adapter's answer to get holds no item"))
	}
	it, err := cfg.Tracker.Stages.Apply(*ans.Item)
	if err != nil {
		shell.Tell(c.err, "ygg backlog: the item %s is in the state %s, which the stage map does not name\n", backlog.Tame(ans.Item.Key), backlog.Tame(ans.Item.State))
		return ExitFailed
	}
	if f.json {
		return c.printJSON(it)
	}
	shell.Tell(c.out, "key: %s\ntitle: %s\nstage: %s\nstate: %s\n", backlog.Tame(it.Key), backlog.Tame(it.Title), it.Stage, backlog.Tame(it.State))
	if it.URL != "" {
		shell.Tell(c.out, "url: %s\n", backlog.Tame(it.URL))
	}
	shell.Tell(c.out, "\n  %s\n", backlog.TameLines(it.Body))
	return ExitDone
}

// readBody returns the text of path; "-" reads standard input.
func (c *command) readBody(path string) (string, error) {
	var b []byte
	var err error
	if path == "-" {
		b, err = io.ReadAll(c.in)
	} else {
		b, err = os.ReadFile(path) //nolint:gosec // the operator names the body file
	}
	if err != nil {
		return "", &backlog.Refusal{Msg: fmt.Sprintf("--body-file %s: %v", path, err)}
	}
	return string(b), nil
}

// newID returns a request id: ygg- and 16 hex characters, new for each command.
func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand does not fail on a supported system
	}
	return "ygg-" + hex.EncodeToString(b[:])
}

// backlogAdd runs ygg backlog add: files one item in the tracker's triage state.
func (c *command) backlogAdd(args []string) int {
	f, _, ok := c.parse("backlog add", args, 0, func(fs *flag.FlagSet, f *flags) {
		defineBacklog(fs, f)
		fs.StringVar(&f.title, "title", "", "the item's `title`")
		fs.StringVar(&f.bodyFile, "body-file", "", "read the body from this `file` (- for standard input)")
	})
	if !ok {
		return ExitRefused
	}
	title := strings.TrimSpace(f.title)
	if title == "" {
		fmt.Fprintln(c.err, "ygg backlog add: --title is required and must not be empty")
		return ExitRefused
	}
	body := ""
	if f.bodyFile != "" {
		var err error
		if body, err = c.readBody(f.bodyFile); err != nil {
			return c.backlogFail(err)
		}
	}
	cfg, code := c.backlogConfig(f)
	if cfg == nil {
		return code
	}
	state, err := cfg.Tracker.Stages.State(gungnir.TrackerStage("triage"))
	if err != nil {
		return c.backlogFail(&backlog.Refusal{Msg: err.Error()})
	}
	desc, err := cfg.Describe(c.ctx)
	if err != nil {
		return c.backlogFail(err)
	}
	if err := backlog.Require(desc.Can, "add"); err != nil {
		return c.backlogFail(err)
	}
	ans, err := c.ask(cfg, gungnir.TrackerRequest{Op: gungnir.TrackerOpAdd, Title: title, Body: &body, State: state, ID: newID()})
	if err != nil {
		return c.backlogFail(err)
	}
	if ans.Item == nil {
		return c.backlogFail(fmt.Errorf("the adapter's answer to add holds no item"))
	}
	shell.Tell(c.out, "%s\n", backlog.Tame(ans.Item.Key))
	return ExitDone
}

// backlogUpdate runs ygg backlog update: changes what the flags name of one item.
func (c *command) backlogUpdate(args []string) int {
	f, pos, ok := c.parse("backlog update", args, 1, func(fs *flag.FlagSet, f *flags) {
		defineBacklog(fs, f)
		fs.StringVar(&f.title, "title", "", "the new `title`")
		fs.StringVar(&f.bodyFile, "body-file", "", "read the new body from this `file` (- for standard input)")
		fs.StringVar(&f.state, "state", "", "move the item to this `state`, as the tracker names it")
		fs.StringVar(&f.stage, "stage", "", "move the item to the first state of this `stage`")
		fs.StringVar(&f.comment, "comment", "", "add this `text` as a comment")
	})
	if !ok {
		return ExitRefused
	}
	refuse := func(msg string) int {
		shell.Tell(c.err, "ygg backlog update: %s\n", msg)
		return ExitRefused
	}
	if f.set["state"] && f.set["stage"] {
		return refuse("--state and --stage exclude each other; give one")
	}
	if !f.set["title"] && !f.set["body-file"] && !f.set["state"] && !f.set["stage"] && !f.set["comment"] {
		return refuse("nothing to update: give --title, --body-file, --state, --stage or --comment")
	}
	for _, v := range []struct{ name, val string }{{"title", f.title}, {"comment", f.comment}, {"state", f.state}} {
		if f.set[v.name] && strings.TrimSpace(v.val) == "" {
			return refuse(fmt.Sprintf("--%s must not be empty", v.name))
		}
	}
	req := gungnir.TrackerRequest{Op: gungnir.TrackerOpUpdate, Key: pos[0]}
	if f.set["title"] {
		req.Title = f.title
	}
	if f.set["body-file"] {
		body, err := c.readBody(f.bodyFile)
		if err != nil {
			return c.backlogFail(err)
		}
		req.Body = &body
	}
	cfg, code := c.backlogConfig(f)
	if cfg == nil {
		return code
	}
	if f.set["state"] {
		req.State = f.state
	}
	if f.set["stage"] {
		st := gungnir.TrackerStage(f.stage)
		if !slices.Contains(gungnir.AllTrackerStages(), st) {
			return refuse(fmt.Sprintf("--stage %s is not a stage", f.stage))
		}
		state, err := cfg.Tracker.Stages.State(st)
		if err != nil {
			return c.backlogFail(&backlog.Refusal{Msg: err.Error()})
		}
		req.State = state
	}
	if f.set["comment"] {
		req.Comment = f.comment
		req.ID = newID()
	}
	desc, err := cfg.Describe(c.ctx)
	if err != nil {
		return c.backlogFail(err)
	}
	for _, need := range []struct {
		ability string
		asked   bool
	}{
		{"comment", f.set["comment"]},
		{"edit", f.set["title"] || f.set["body-file"]},
		{"state", f.set["state"] || f.set["stage"]},
	} {
		if !need.asked {
			continue
		}
		if err := backlog.Require(desc.Can, need.ability); err != nil {
			return c.backlogFail(err)
		}
	}
	if _, err := c.ask(cfg, req); err != nil {
		return c.backlogFail(err)
	}
	shell.Tell(c.out, "updated %s\n", pos[0])
	return ExitDone
}

// backlogDelete runs ygg backlog delete: removes one item, after the person says yes.
func (c *command) backlogDelete(args []string) int {
	f, pos, ok := c.parse("backlog delete", args, 1, func(fs *flag.FlagSet, f *flags) {
		fs.StringVar(&f.config, "config", "", "the factory config, the one `file` that is tried (default factory.yaml in the current folder, else the one in the work folder of ygg init)")
		fs.BoolVar(&f.yes, "yes", false, "delete without asking")
	})
	if !ok {
		return ExitRefused
	}
	key := pos[0]
	if !f.yes {
		if !isTerminal(c.in) {
			shell.Tell(c.err, "ygg backlog: delete %s: standard input is not a terminal; give --yes to delete without a question\n", key)
			return ExitRefused
		}
		shell.Tell(c.out, "delete %s from the tracker? type yes to confirm: ", key)
		line, _ := bufio.NewReader(c.in).ReadString('\n')
		if strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r") != "yes" {
			fmt.Fprintln(c.out, "not deleted")
			return ExitRefused
		}
	}
	cfg, code := c.backlogConfig(f)
	if cfg == nil {
		return code
	}
	desc, err := cfg.Describe(c.ctx)
	if err != nil {
		return c.backlogFail(err)
	}
	if err := backlog.Require(desc.Can, "delete"); err != nil {
		return c.backlogFail(err)
	}
	if _, err := c.ask(cfg, gungnir.TrackerRequest{Op: gungnir.TrackerOpDelete, Key: key}); err != nil {
		return c.backlogFail(err)
	}
	shell.Tell(c.out, "deleted %s\n", key)
	return ExitDone
}
