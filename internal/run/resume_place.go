package run

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
)

// goingOn is what a run that goes on has of its places: the ones that run.json recorded hold, whatever the serve of the
// config says by now, and only --serve replaces them.
type goingOn struct {
	id     string
	steps  map[string]StepRecord // nil in a run of an older ygg, which takes its places from the config
	serve  *ServeRecord          // what chose the places
	left   map[string]bool       // the steps that --serve places anew
	over   bool                  // the run is done, so ygg run resume refuses it
	named  string                // what --project names in a printed command
	config []string              // the --config of a printed command, when the run goes on with another one than it recorded
}

func goesOnFrom(s *State, g *schema.Graph, named string) *goingOn {
	return &goingOn{id: s.ID, steps: s.Steps, serve: s.Serve, left: stepsLeft(g, s), over: s.Status == StatusDone, named: named}
}

// stepsLeft are the steps of the nodes from the position of st on. An expanded foreach node stands for its body once for
// each task, as in NodesFor, which needs the realms too: a step with a task left is left.
func stepsLeft(g *schema.Graph, st *State) map[string]bool {
	left, i := map[string]bool{}, 0
	count := func(nodes ...schema.Node) {
		if i++; i <= st.Position {
			return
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
	if len(servers) > 0 && !g.over {
		why += ". This gives every step that is left its place again: " + Command(g.named, "run resume", g.id, append([]string{"--serve", strings.Join(g.names(f, st.Name, servers[0]), ",")}, g.config...)...)
	}
	return "", why + ". Or " + st.change("model", cfgPath, graph)
}

// names are the endpoints for a --serve that keeps the other steps where they are and serves the step at at.
func (g *goingOn) names(f *schema.Factory, step, at string) []string {
	var out []string
	for name, rec := range g.steps {
		if _, has := f.Endpoints[rec.Endpoint]; has && name != step && rec.Endpoint != at && !slices.Contains(out, rec.Endpoint) {
			out = append(out, rec.Endpoint)
		}
	}
	slices.Sort(out)
	return append(out, at)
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

// changes are the lines that say which steps go on with another agent, model or place than run.json has, and for a run of
// an older ygg, which recorded no places, where they come from.
func (g *goingOn) changes(cfgPath string, given bool, now []Step, records map[string]StepRecord) []string {
	var lines []string
	if g.steps == nil {
		for _, st := range now {
			if st.Endpoint != "" {
				lines = append(lines, st.Name+" at "+st.Endpoint)
			}
		}
		if lines == nil {
			return nil
		}
		from := cfgPath
		if given {
			from = "--serve"
		}
		return []string{fmt.Sprintf("An older ygg started run %s and recorded no places. They come from %s: %s.", g.id, from, strings.Join(lines, ", "))}
	}
	for _, st := range now {
		was, is := g.steps[st.Name].text(), records[st.Name].text()
		if was != is {
			lines = append(lines, fmt.Sprintf("The step %s is %s from now on. It was %s.", st.Name, is, was))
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
