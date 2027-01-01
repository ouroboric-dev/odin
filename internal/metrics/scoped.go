package metrics

import (
	"strings"

	"github.com/ouroboric-dev/gungnir"
)

// scopedRefused counts the attempts whose check passed in form scoped and was refused by a later check_result of
// form full in the same leaf: a failure or a timeout, not a skipped rung. Each (node, attempt) counts once. The count
// is printed and kept in no record: ygg.run-record/v1 has no field for it.
func (r *Run) scopedRefused(state *record, events []gungnir.Event) {
	type key struct {
		node    string
		attempt int
	}
	slugs := taskSlugs(state.Features)
	layer := map[string]string{}
	for _, f := range state.Features {
		layer[f.Slug()] = f.Layer
	}
	open := map[string]map[key]bool{} // leaf: the scoped passes no full run has refused yet
	for _, e := range events {
		if e.Name != gungnir.EventCheckResult {
			continue
		}
		leaf := layer[taskOf(e.Node, slugs)]
		passed := strings.HasSuffix(e.Result, ": exit 0")
		switch {
		case passed && strings.Contains(e.Note, "form: scoped"):
			if open[leaf] == nil {
				open[leaf] = map[key]bool{}
			}
			open[leaf][key{e.Node, e.Attempt}] = true
		case !passed && strings.Contains(e.Note, "form: full") && !strings.Contains(e.Result, "skipped"):
			r.ScopedRefused += len(open[leaf])
			delete(open, leaf)
		}
	}
}
