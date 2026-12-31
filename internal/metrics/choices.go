package metrics

import (
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
)

// Choices is who did each step of a run and where, in the order of its sessions: the ledger says what each session used
// (change model-endpoints, R30). said is what run.json says of each step, which can be what it uses from now on, so it
// stands for a step with no session yet, and for what a line does not say. A run of an older ygg said nothing, and gets
// nil.
func Choices(events []gungnir.Event, tasks []schema.FeatureRecord, said map[string]schema.StepChoice) map[string][]schema.StepChoice {
	if said == nil {
		return nil
	}
	out := map[string][]schema.StepChoice{}
	slugs := taskSlugs(tasks)
	for _, e := range events {
		if e.Adapter == "" {
			continue
		}
		name := stepOf(e.Node, slugs, said)
		if name == "" {
			continue
		}
		c := schema.StepChoice{Agent: e.Adapter, Model: e.Model, Endpoint: e.Endpoint, EndpointModel: e.EndpointModel, Paid: e.Paid}
		if s := said[name]; c.Agent == s.Agent && c.Model == s.Model {
			c.Effort = s.Effort // which no line has
			if c.Endpoint == "" {
				c = s
			}
		}
		if all := out[name]; len(all) == 0 || choiceText(all[len(all)-1]) != choiceText(c) {
			out[name] = append(all, c)
		}
	}
	for name, c := range said {
		if out[name] == nil {
			out[name] = []schema.StepChoice{c}
		}
	}
	return out
}

// Last is the last choice of each step.
func Last(all map[string][]schema.StepChoice) map[string]schema.StepChoice {
	if all == nil {
		return nil
	}
	out := map[string]schema.StepChoice{}
	for name, some := range all {
		out[name] = some[len(some)-1]
	}
	return out
}

// stepOf is the step that the session of node belongs to, "" for none: a task's copy of a node has the task before the
// step, and a session of a screen has the screen after it.
func stepOf(node string, slugs []string, steps map[string]schema.StepChoice) string {
	if task := taskOf(node, slugs); task != "" {
		node = strings.TrimPrefix(node, task+"-")
	}
	best := ""
	for name := range steps {
		if (node == name || strings.HasPrefix(node, name+"-")) && len(name) > len(best) {
			best = name
		}
	}
	return best
}

// placeText is where a step is served, for a person; "none" for a step with no place.
func placeText(c schema.StepChoice) string {
	if c.Endpoint == "" {
		return "none"
	}
	paid := ", not paid"
	if c.Paid != nil && *c.Paid {
		paid = ", paid"
	}
	return c.Endpoint + " (" + c.EndpointModel + ")" + paid
}

func choiceText(c schema.StepChoice) string {
	if c.Endpoint == "" {
		return stepText(c, "")
	}
	return stepText(c, " at "+placeText(c))
}

// texts is what text says of all, one after the other, each once in a row.
func texts(all []schema.StepChoice, text func(schema.StepChoice) string) string {
	var out []string
	for _, c := range all {
		out = append(out, text(c))
	}
	return strings.Join(slices.Compact(out), ", then ")
}

// sessionKey is the key of a session among those of its role: "role agent model", and " at endpoint" where its line has one.
func sessionKey(e gungnir.Event) string {
	key := e.Role + " " + e.Adapter + " " + e.Model
	if e.Endpoint != "" {
		key += " at " + e.Endpoint
	}
	return key
}
