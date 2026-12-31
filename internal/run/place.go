package run

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gleipnir/adapters"
	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/agents"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// ServeFile says whether the argument of --serve names a run file: it holds a slash, or ends in .yaml or .yml. Any other
// is the names of endpoints, with commas between.
func ServeFile(arg string) bool {
	return strings.Contains(arg, "/") || strings.HasSuffix(arg, ".yaml") || strings.HasSuffix(arg, ".yml")
}

// ReadServe reads the argument of --serve, for the endpoints of f.
func ReadServe(arg string, f *schema.Factory) (*schema.Serve, error) {
	if ServeFile(arg) {
		data, err := os.ReadFile(arg)
		if err != nil {
			return nil, fmt.Errorf("--serve: %w", err)
		}
		return schema.ParseRunFile(arg, data, f.Endpoints)
	}
	s := &schema.Serve{Default: strings.Split(arg, ",")}
	if err := s.Check(f.Endpoints); err != nil {
		return nil, fmt.Errorf("--serve: %w", err)
	}
	return s, nil
}

// Servers are the endpoints of f that serve the model of a choice in the protocol of its agent, sorted; none for an
// agent that asks no model. claude serves the models that its gateway lists, and any other endpoint those of its entry.
func Servers(f *schema.Factory, c schema.Choice) []string {
	spec, _ := adapters.All.Find(c.Agent)
	var out []string
	for _, name := range slices.Sorted(maps.Keys(f.Endpoints)) {
		e := f.Endpoints[name]
		if !spec.NeedsPlace() || e.API != spec.API {
			continue
		}
		_, has := e.Models[c.Model]
		if name == schema.EndpointClaude {
			_, err := gleipnir.Models(c.Model)
			has = err == nil
		}
		if has {
			out = append(out, name)
		}
	}
	return out
}

// CheckServed says why no run of graph could use the choice of st: no endpoint of f serves it, each that does refuses it
// (placeAt), or this ygg can reach none of them. graph is "" for an entry of roles, which is for every graph.
func CheckServed(f *schema.Factory, cfgPath, graph string, st Step) error {
	c := schema.Choice{Agent: st.Choice.Agent, Model: st.Choice.Model}
	if spec, _ := adapters.All.Find(c.Agent); !spec.NeedsPlace() {
		return nil
	}
	at := Servers(f, c)
	if len(at) == 0 {
		return fmt.Errorf("%s. %s", choiceText(c), servedNowhere(f, cfgPath, c, st.change("model", cfgPath, graph)))
	}
	var refused error
	usable := slices.DeleteFunc(slices.Clone(at), func(name string) bool {
		_, err := placeAt(f, name, st.Choice, st.change("reasoning", cfgPath, graph))
		if refused == nil {
			refused = err
		}
		return err != nil
	})
	if len(usable) == 0 {
		return fmt.Errorf("%s: %w", choiceText(st.Choice), refused)
	}
	if !slices.ContainsFunc(usable, func(name string) bool { return gateway.Podman{}.Serves(agent.KindOf(name)) }) {
		return notReached(c.Agent, usable[0])
	}
	return nil
}

// servedNowhere says why no endpoint of f serves a choice, and what to add. change says where the choice stands.
func servedNowhere(f *schema.Factory, cfgPath string, c schema.Choice, change string) string {
	if spec, _ := adapters.All.Find(c.Agent); spec.API != schema.APIAnthropic {
		return fmt.Sprintf("No endpoint of %s serves it: add %s, with its context and its output, and its price where the endpoint is paid, under endpoints.<name>.models, or %s", cfgPath, c.Model, change)
	}
	if _, ok := f.Endpoints[schema.EndpointClaude]; !ok {
		return fmt.Sprintf("Only the endpoint claude serves %s, and %s does not have it: add claude: {} under endpoints", c.Agent, cfgPath)
	}
	_, err := gleipnir.Models(c.Model)
	return fmt.Sprintf("The endpoint claude does not serve it: %v; %s; a newer model needs a newer ygg", err, change)
}

// notReached is the refusal of an endpoint that no gateway of this ygg serves yet. It goes with model-endpoints-T031.
func notReached(agentName, endpoint string) error {
	return fmt.Errorf("this build of ygg cannot reach the endpoint %s for %s yet: use claude-code", endpoint, agentName)
}

// checkReached refuses a run with a step at an endpoint that engines have no gateway for.
func checkReached(engines gateway.Engines, steps []Step) error {
	if engines == nil {
		engines = gateway.Podman{}
	}
	for _, st := range steps {
		if st.Endpoint != "" && !engines.Serves(st.Place.Kind) {
			return fmt.Errorf("the step %s: %w", st.Name, notReached(st.Choice.Agent, st.Endpoint))
		}
	}
	return nil
}

// place says where each step is served: at its entry in the run file, else at the first endpoint of default that serves
// its model in its agent's protocol. serve is what ygg run --serve gave, and nil takes the config's standing choice.
// An endpoint that the choice does not name is never used. Without any choice, a model that one endpoint serves goes there. The endpoint is settled before anything else is looked
// at: one that then cannot give what the step asks for refuses the run, since the next one may be in the cloud. The
// steps without a place are all in one message.
// was is what a run that goes on has of its places, nil for a new one (goingOn).
func place(f *schema.Factory, cfgPath, graph string, serve *schema.Serve, was *goingOn, steps []Step) error {
	pick := func(st Step) (at, why string) { return settle(f, cfgPath, graph, serve, st) }
	if was != nil {
		was.now = steps
	}
	if was != nil && was.steps != nil {
		pick = func(st Step) (at, why string) { return was.settle(f, cfgPath, graph, serve, st) }
	} else if serve == nil {
		serve = f.Serve
	}
	if serve != nil {
		if err := checkEntries(serve, graph, steps); err != nil {
			return err
		}
	}
	var none []string
	for i := range steps {
		st := &steps[i]
		if spec, _ := adapters.All.Find(st.Choice.Agent); !spec.NeedsPlace() {
			continue
		}
		at, why := pick(*st)
		if why != "" {
			none = append(none, fmt.Sprintf("\n  %s: %s. %s", st.Name, choiceText(schema.Choice{Agent: st.Choice.Agent, Model: st.Choice.Model}), why))
			continue
		}
		st.Endpoint = at
	}
	if len(none) > 0 {
		return fmt.Errorf("these steps of the graph %s have no place:%s", graph, strings.Join(none, ""))
	}
	for i := range steps {
		if st := &steps[i]; st.Endpoint != "" {
			var err error
			if st.Place, err = placeAt(f, st.Endpoint, st.Choice, st.change("reasoning", cfgPath, graph)); err != nil {
				return fmt.Errorf("%s: the step %s (%s) is served at %s, and no other endpoint is tried: %w", cfgPath, st.Name, choiceText(st.Choice), st.Endpoint, err)
			}
		}
	}
	return nil
}

// checkEntries refuses an entry of the run file for a step that the graph lacks, or that needs no place.
func checkEntries(serve *schema.Serve, graph string, steps []Step) error {
	for _, name := range slices.Sorted(maps.Keys(serve.Steps)) {
		i := slices.IndexFunc(steps, func(st Step) bool { return st.Name == name })
		if i < 0 {
			var names []string
			for _, st := range steps {
				names = append(names, st.Name)
			}
			return fmt.Errorf("the run file has the step %q, which the graph %s lacks; its steps are %s", name, graph, strings.Join(names, ", "))
		}
		if spec, _ := adapters.All.Find(steps[i].Choice.Agent); !spec.NeedsPlace() {
			return fmt.Errorf("steps.%s of the run file: the agent of this step is %s, which asks no model, so no endpoint serves it: take the entry out", name, steps[i].Choice.Agent)
		}
	}
	return nil
}

// settle picks the endpoint of a step, or says why it has none and what to do.
func settle(f *schema.Factory, cfgPath, graph string, serve *schema.Serve, st Step) (at, why string) {
	servers := Servers(f, st.Choice)
	if len(servers) == 0 {
		return "", servedNowhere(f, cfgPath, st.Choice, st.change("model", cfgPath, graph))
	}
	if serve == nil {
		if len(servers) == 1 {
			return servers[0], ""
		}
		return "", fmt.Sprintf("%s serve it, and nothing says which one does: name one, with %s or with serve: {default: [%s]} in %s",
			listed(servers), shell.Line("--serve", servers[0]), servers[0], cfgPath)
	}
	if at, ok := serve.Steps[st.Name]; ok {
		if slices.Contains(servers, at) {
			return at, ""
		}
		return "", fmt.Sprintf("The run file has %s for this step, which does not serve it. %s", at, plural(servers, "does", "do"))
	}
	for _, at := range serve.Default {
		if slices.Contains(servers, at) {
			return at, ""
		}
	}
	serves := plural(servers, "serves", "serve")
	if len(serve.Default) == 0 {
		return "", fmt.Sprintf("%s it, and the run file has no entry for this step and no default: write %s: %s under steps, or default: [%s]", serves, st.Name, servers[0], servers[0])
	}
	return "", fmt.Sprintf("%s it, and the choice of this run, %s, does not name %s: add %s to default (or to the names of --serve)",
		serves, listed(serve.Default), oneOf(servers), servers[0])
}

func oneOf(names []string) string {
	if len(names) == 1 {
		return "it"
	}
	return "any of them"
}

// plural is the names and the verb that goes with their number.
func plural(names []string, one, more string) string {
	if len(names) == 1 {
		return names[0] + " " + one
	}
	return listed(names) + " " + more
}

// listed is "a", "a and b", or "a, b and c".
func listed(names []string) string {
	last := len(names) - 1
	if last <= 0 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

// placeAt is the place that the endpoint at gives a choice, with the facts of the model there, or the refusal of one
// that cannot be used: a strict run without the operator's word, a name of a model that no gateway lets through, or an
// effort that the model does not take. change says where the effort stands.
func placeAt(f *schema.Factory, at string, c schema.Choice, change string) (agent.Place, error) {
	if err := checkPrivacy(f, at); err != nil {
		return agent.Place{}, err
	}
	p := agent.Place{Kind: agent.KindOf(at), Model: c.Model}
	if at == schema.EndpointClaude {
		return p, nil // its program knows its models, and claude lists no efforts, so none is sent
	}
	m := f.Endpoints[at].Models[c.Model]
	if err := CheckSentName(p.Kind, m.As); err != nil {
		return agent.Place{}, fmt.Errorf("endpoints.%s.models.%s.as: %w", at, c.Model, err)
	}
	effort, err := m.Effort(c.Reasoning)
	if err != nil {
		return agent.Place{}, fmt.Errorf("%w; %s", err, change)
	}
	p.Model, p.Context, p.Output, p.Images, p.Efforts, p.Effort = m.As, m.Context, m.Output, m.Images, m.Efforts, effort
	return p, nil
}

// CheckSentName refuses a name of a model that is too long for the gateway, or that it refuses in a request (choosesModel there), so that no run
// fails at its first one. The reason leaves the name out: it is the operator's, and a report to paste may hold the text. A leading ~ is dropped first, as there: it marks a name that moves within one maker's models.
func CheckSentName(kind, as string) error {
	name := strings.TrimLeft(strings.ToLower(as), "~")
	switch {
	case len(as) > gateway.MaxName:
		return fmt.Errorf("the name has %d bytes, and a gateway takes at most %d: give the model a shorter name at the server", len(as), gateway.MaxName)
	case name == "auto", name == "openrouter/auto", kind == schema.EndpointOpenRouter && strings.HasPrefix(name, "openrouter/"):
		return errors.New("lets the endpoint pick the model, so the run would not know which one answers: name the model itself")
	case strings.Contains(name+":", ":online:"):
		return errors.New("has :online, which has the endpoint search the web with what is in the prompt: leave it out")
	case strings.Contains(name, "@preset/"):
		return errors.New("names a @preset/, whose settings are kept at the endpoint and could change what the run asks for: name the model itself")
	}
	return nil
}

// planSteps says who does each step of g and where, and that its adapter can be made there: all that a config, a graph and
// --serve alone tell of a run. graph is the name of g as it is run.
func planSteps(f *schema.Factory, cfgPath, graph string, serve *schema.Serve, g *schema.Graph) ([]Step, error) {
	steps, err := choose(f, cfgPath, graph, g)
	if err != nil {
		return nil, err
	}
	return steps, placeSteps(f, cfgPath, graph, serve, nil, steps)
}

// placeSteps is place, and makes the adapter of each step for its place.
func placeSteps(f *schema.Factory, cfgPath, graph string, serve *schema.Serve, was *goingOn, steps []Step) error {
	if err := place(f, cfgPath, graph, serve, was, steps); err != nil {
		return err
	}
	for i := range steps {
		st := &steps[i]
		var err error
		st.adapter, err = agents.New(st.Choice.Agent, st.settings(f), st.Place, agents.Options{Privacy: f.Privacy, ConfigDir: filepath.Dir(cfgPath)})
		if err != nil {
			where := ""
			if st.Endpoint != "" {
				where = " at " + st.Endpoint
			}
			return fmt.Errorf("the step %s (role %s)%s: %s", st.Name, st.Role, where, st.byKey(err.Error()))
		}
	}
	return nil
}

// byKey is a text of the step's adapter with the key of the model's entry in place of the endpoint's own name for it. That
// name is the operator's, and a report to paste may hold the text.
func (st Step) byKey(text string) string {
	if st.Place.Model == "" || st.Place.Model == st.Choice.Model {
		return text
	}
	return strings.ReplaceAll(text, " "+st.Place.Model+" ", fmt.Sprintf(" endpoints.%s.models.%s.as ", st.Endpoint, st.Choice.Model))
}

// checkServed refuses a graph with a step that no endpoint of f serves, whatever --serve says: what the graph editor can
// tell of a graph before a run.
func checkServed(f *schema.Factory, cfgPath, graph string, steps []Step) error {
	var faults []error
	for _, st := range steps {
		if spec, _ := adapters.All.Find(st.Choice.Agent); spec.NeedsPlace() && len(Servers(f, st.Choice)) == 0 {
			faults = append(faults, fmt.Errorf("the step %s: %s. %s", st.Name, choiceText(st.Choice), servedNowhere(f, cfgPath, st.Choice, st.change("model", cfgPath, graph))))
		}
	}
	return errors.Join(faults...)
}
