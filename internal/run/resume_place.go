package run

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
)

// goingOn is what a run that goes on has of its places: the ones that run.json recorded hold, whatever the serve of the
// config says by now, and only --serve replaces them.
type goingOn struct {
	id     string
	now    []Step                    // the steps as they go on
	steps  map[string]StepRecord     // nil in a run of an older ygg, which takes its places from the config
	serve  *ServeRecord              // what chose the places
	ends   map[string]EndpointRecord // nil in a run of a ygg that kept none
	left   map[string]bool           // the steps that --serve places anew
	over   bool                      // the run is done, so ygg run resume refuses it
	named  string                    // what --project names in a printed command
	config []string                  // the --config of a printed command, when the run goes on with another one than it recorded
}

func goesOnFrom(s *State, g *schema.Graph, named string) *goingOn {
	return &goingOn{id: s.ID, steps: s.Steps, serve: s.Serve, ends: s.Endpoints, left: stepsLeft(g, s, nil), over: s.Status == StatusDone, named: named}
}

// stepsLeft are the steps of the nodes from the position of st on. An expanded foreach node stands for its body once for
// each task, as in NodesFor, which needs the realms too: a step with a task left is left. The nodes that skipped names,
// when it is given, are left out.
func stepsLeft(g *schema.Graph, st *State, skipped func(schema.Node) bool) map[string]bool {
	left, i := map[string]bool{}, 0
	count := func(nodes ...schema.Node) {
		if i++; i <= st.Position {
			return
		}
		if skipped != nil {
			nodes = slices.DeleteFunc(nodes, skipped)
		}
		for _, step := range stepsOf(&schema.Graph{Nodes: nodes}) {
			left[step.Name] = true
		}
	}
	for _, n := range g.Nodes {
		if n.Kind != schema.KindForeach || !st.Expanded[n.ID] {
			count(n)
			continue
		}
		for range st.Features {
			for _, b := range n.Body {
				count(b)
			}
		}
	}
	return left
}

// doneSteps are the steps of g with no work from the position of st on. again says that a task is taken up again
// (OpenForRetry), which one is not known yet: then the nodes of the tasks and all after them have work.
func doneSteps(g *schema.Graph, st *State, again bool) map[string]bool {
	if i := slices.IndexFunc(g.Nodes, func(n schema.Node) bool { return st.Expanded[n.ID] }); again && i >= 0 && i < st.Position {
		back := *st
		back.Position = i // each node before the first with tasks stands for itself
		st = &back
	}
	left, done := stepsLeft(g, st, nil), map[string]bool{}
	for _, step := range stepsOf(g) {
		if !left[step.Name] {
			done[step.Name] = true
		}
	}
	return done
}

// settle picks the endpoint of a step of a run that goes on, or says why it has none and what to do. given is --serve. A
// step that is done keeps its place while that serves it, since a rejection can send the work back to it.
func (g *goingOn) settle(f *schema.Factory, cfgPath, graph string, given *schema.Serve, st Step) (at, why string) {
	servers, was := Servers(f, st.Choice), g.steps[st.Name].Endpoint
	kept := slices.Contains(servers, was)
	if given != nil && (g.left[st.Name] || !kept) {
		return settle(f, cfgPath, graph, given, st)
	}
	if kept {
		return was, ""
	}
	switch _, has := f.Endpoints[was]; {
	case was != "" && !has:
		why = fmt.Sprintf("The run has it at %s, and %s has no such endpoint any more: put endpoints.%s back", was, cfgPath, was)
	case was != "" && len(servers) > 0:
		why = fmt.Sprintf("The run has it at %s, which does not serve that. %s", was, plural(servers, "does", "do"))
	case len(servers) == 0:
		return "", servedNowhere(f, cfgPath, st.Choice, st.change("model", cfgPath, graph))
	default: // its agent asked no model before
		var serve *schema.Serve
		by := "nothing said which one does when the run started"
		if g.serve != nil {
			serve = &schema.Serve{Default: g.serve.Default, Steps: g.serve.Steps}
			by = fmt.Sprintf("the choice that the run started with, %s, does not name %s", g.serve.text(), oneOf(servers))
		}
		if at, no := settle(f, cfgPath, graph, serve, st); no == "" {
			return at, ""
		}
		why = fmt.Sprintf("%s it, and %s", plural(servers, "serves", "serve"), by)
	}
	if serve := g.again(f); serve != nil && !g.over {
		arg, holds := strings.Join(serve.Default, ","), ""
		if arg == "" {
			var entries []string
			for _, step := range slices.Sorted(maps.Keys(serve.Steps)) {
				entries = append(entries, step+": "+serve.Steps[step])
			}
			arg, holds = "FILE.yaml", ", where FILE.yaml holds: steps: {"+strings.Join(entries, ", ")+"}"
		}
		why += ". This gives every step that is left its place again: " + Command(g.named, "run resume", g.id, append([]string{"--serve", arg}, g.config...)...) + holds
	}
	return "", why + ". Or " + st.change("model", cfgPath, graph)
}

// again is a --serve that gives each step that has a good place that place again, and one that has none an endpoint that
// serves it: names in an order that does so, or entries for the steps when no order does. A step without a place goes
// where its sessions are billed by use only when nothing else serves it, and never to an endpoint that the run would refuse
// for it, as in a strict run or for its effort. The order counts those too, since --serve is read by all that serve a step.
// It is nil when the run would take no endpoint for one of the steps.
func (g *goingOn) again(f *schema.Factory) *schema.Serve {
	serves, takes, at := map[string][]string{}, map[string][]string{}, map[string]string{}
	var lost []string
	for _, st := range g.now {
		if spec, _ := adapters.All.Find(st.Choice.Agent); !spec.NeedsPlace() {
			continue
		}
		all, was := Servers(f, st.Choice), g.steps[st.Name].Endpoint
		servers := slices.DeleteFunc(slices.Clone(all), func(name string) bool { _, err := placeAt(f, name, st.Choice, ""); return err != nil })
		switch kept := slices.Contains(servers, was); {
		case len(servers) == 0, !kept && !g.left[st.Name] && slices.Contains(all, was): // --serve moves no step that is done
			return nil
		case kept && g.left[st.Name]:
			at[st.Name] = was
		case !kept:
			lost = append(lost, st.Name)
		}
		serves[st.Name], takes[st.Name] = all, servers
	}
	for _, step := range lost {
		servers := slices.DeleteFunc(slices.Clone(takes[step]), func(name string) bool { return f.Endpoints[name].Paid })
		if len(servers) == 0 {
			servers = takes[step]
		}
		for _, name := range append(slices.Clone(servers), servers[0]) { // the first one when none lets the others stay by an order
			if at[step] = name; inOrder(serves, at) != nil {
				break
			}
		}
	}
	if names := inOrder(serves, at); names != nil {
		return &schema.Serve{Default: names}
	}
	return &schema.Serve{Steps: at}
}

// inOrder puts the endpoints of at, by step, in an order in which each step's comes before any other that serves the step,
// or returns nil when there is none.
func inOrder(serves map[string][]string, at map[string]string) []string {
	rest := slices.Compact(slices.Sorted(maps.Values(at)))
	var out []string
	for len(rest) > 0 {
		i := slices.IndexFunc(rest, func(name string) bool { // no step of an endpoint that is still to come would go to name
			for step, is := range at {
				if is != name && slices.Contains(rest, is) && slices.Contains(serves[step], name) {
					return false
				}
			}
			return true
		})
		if i < 0 {
			return nil
		}
		out, rest = append(out, rest[i]), slices.Delete(rest, i, i+1)
	}
	return out
}

// text says who chose, and what: --serve, or the serve of a config.
func (r *ServeRecord) text() string {
	names := slices.Clone(r.Default)
	for _, at := range r.Steps {
		if !slices.Contains(names, at) {
			names = append(names, at)
		}
	}
	slices.Sort(names[len(r.Default):])
	by := r.By
	if by != "--serve" {
		by = "serve in " + by
	}
	return listed(names) + " (" + by + ")"
}

// changes are the lines that say which steps go on with another agent, model or place than run.json has, what changed
// behind the name of a place, and which steps --serve (given) would have moved were they not done. For a run of an older
// ygg, which recorded no places, they say where these come from.
func (g *goingOn) changes(f *schema.Factory, cfgPath, graph string, given *schema.Serve, records map[string]StepRecord, ends map[string]EndpointRecord) []string {
	var lines []string
	if g.steps == nil {
		for _, st := range g.now {
			if st.Endpoint != "" {
				lines = append(lines, st.Name+" at "+st.Endpoint)
			}
		}
		if lines == nil {
			return nil
		}
		from := cfgPath
		if given != nil {
			from = "--serve"
		}
		return []string{fmt.Sprintf("An older ygg started run %s and recorded no places. They come from %s: %s.", g.id, from, strings.Join(lines, ", "))}
	}
	for _, st := range g.now {
		was, is := g.steps[st.Name], records[st.Name]
		if was.text() != is.text() {
			lines = append(lines, fmt.Sprintf("The step %s is %s from now on. It was %s.", st.Name, is.text(), was.text()))
		}
		if st.Endpoint == "" || st.Endpoint != was.Endpoint {
			continue
		}
		if line := behind(cfgPath, st.Name, !g.left[st.Name], was, is, g.ends[st.Endpoint], ends[st.Endpoint]); line != "" {
			lines = append(lines, line)
		}
		if !g.left[st.Name] && given != nil {
			if at, _ := settle(f, cfgPath, graph, given, st); at != "" && at != st.Endpoint {
				lines = append(lines, fmt.Sprintf("The step %s is done and stays at %s, also when a rejection sends the work back to it.", st.Name, st.Endpoint))
			}
		}
	}
	return lines
}

// text is the agent, the model and the place of a step.
func (r StepRecord) text() string {
	text := choiceText(schema.Choice{Agent: r.Agent, Model: r.Model, Reasoning: r.Effort})
	if r.Endpoint != "" {
		text += " at " + r.Endpoint
	}
	if r.EndpointModel != "" && r.EndpointModel != r.Model {
		text += " (there: " + r.EndpointModel + ")"
	}
	return text
}
