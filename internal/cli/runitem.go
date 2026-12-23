package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"unicode"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/backlog"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runname"
)

// readItem reads the ready tracker item that --item names, before the run's folder exists, so a refusal creates nothing.
func (c *command) readItem(f *flags) (*run.Item, int) {
	key := f.item
	refuse := func(format string, a ...any) (*run.Item, int) {
		fmt.Fprintf(c.err, "ygg run: "+format+"\n", a...)
		return nil, ExitRefused
	}
	environ := os.Environ
	if c.environ != nil {
		environ = c.environ
	}
	cfg, err := backlog.Resolve(c.ctx, f.project, f.config, environ(), loadFactory)
	if err != nil {
		return refuse("%v", err)
	}
	if _, err := cfg.Describe(c.ctx); err != nil {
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
		JSON: append(b, '\n')}, ExitDone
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
