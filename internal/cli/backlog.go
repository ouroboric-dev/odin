package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/backlog"
)

func defineBacklog(fs *flag.FlagSet, f *flags) {
	fs.StringVar(&f.config, "config", "factory.yaml", "the factory config")
	fs.BoolVar(&f.json, "json", false, "print JSON")
}

// backlogConfig resolves the project's tracker setup; a refusal comes before any adapter runs.
func (c *command) backlogConfig(f *flags) (*backlog.Config, int) {
	environ := os.Environ
	if c.environ != nil {
		environ = c.environ
	}
	cfg, err := backlog.Resolve(c.ctx, f.project, f.config, environ(), loadFactory)
	if err != nil {
		return nil, c.backlogFail(err)
	}
	return cfg, ExitDone
}

// backlogFail prints err: a refusal of the setup exits 2, any other error 1.
func (c *command) backlogFail(err error) int {
	fmt.Fprintf(c.err, "ygg backlog: %v\n", err)
	var r *backlog.Refusal
	if errors.As(err, &r) {
		return ExitRefused
	}
	return ExitFailed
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
			fmt.Fprintf(c.err, "ygg backlog list: --stage %s is not a stage; the stages are %s\n", s, strings.Join(names, ", "))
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
	ans, err := cfg.Do(c.ctx, gungnir.TrackerRequest{Op: gungnir.TrackerOpList, States: states})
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
			fmt.Fprintf(c.out, "%s\t%s\t%s\t%s\n", it.Key, it.Stage, it.State, it.Title)
		}
	}
	if left > 0 {
		fmt.Fprintf(c.err, "left out %d items whose state the stage map does not name\n", left)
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
	ans, err := cfg.Do(c.ctx, gungnir.TrackerRequest{Op: gungnir.TrackerOpGet, Key: pos[0]})
	if err != nil {
		return c.backlogFail(err)
	}
	if ans.Item == nil {
		return c.backlogFail(fmt.Errorf("the adapter's answer to get holds no item"))
	}
	it, err := cfg.Tracker.Stages.Apply(*ans.Item)
	if err != nil {
		fmt.Fprintf(c.err, "ygg backlog: the item %s is in the state %s, which the stage map does not name\n", ans.Item.Key, ans.Item.State)
		return ExitFailed
	}
	if f.json {
		return c.printJSON(it)
	}
	fmt.Fprintf(c.out, "key: %s\ntitle: %s\nstage: %s\nstate: %s\n", it.Key, it.Title, it.Stage, it.State)
	if it.URL != "" {
		fmt.Fprintf(c.out, "url: %s\n", it.URL)
	}
	fmt.Fprintf(c.out, "\n%s\n", it.Body)
	return ExitDone
}
