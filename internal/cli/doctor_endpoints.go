package cli

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/endpoint"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// checkEndpoints checks each endpoint of f against its own list of models, which costs nothing and is asked for with no
// credential, and says what it could not check. No line holds an address: a password may stand in one.
func (c *command) checkEndpoints(configPath string, f *schema.Factory, report func(level, what, msg string)) {
	for _, name := range slices.Sorted(maps.Keys(f.Endpoints)) {
		e, what := f.Endpoints[name], "endpoints."+name
		prints := shell.Line("ygg", "endpoint", "models", name, "--config", configPath) + " prints"
		for _, model := range slices.Sorted(maps.Keys(e.Models)) { // also where another endpoint serves the model
			if err := run.CheckSentName(agent.KindOf(name), e.Models[model].As); err != nil {
				report("WARN", what+".models."+model+".as", err.Error()+". A run that takes the model there is refused")
			}
			if _, known := schema.KnownEndpoint(name); !known && isFilePath(e.Models[model].As) {
				report("WARN", what+".models."+model+".as", "it is the path of a file, which the ledger and the views of a run then show: "+
					"give the model a name of its own at the server (--alias of llama-server, --served-model-name of vLLM), and write that")
			}
		}
		answer, err := askList(c.ctx, name, e)
		if answer.Here {
			report("WARN", what, "a run refuses its url, which "+leadsHere(name))
		} else if _, known := schema.KnownEndpoint(name); !known && !e.OnThisMachine() {
			if !e.Paid && e.Credential != nil {
				report("WARN", what, "it has a credential for another machine, and says paid: false, so its sessions count towards no cap in dollars: if you are billed for them, write paid: true and the price of each model")
			}
			if strings.HasPrefix(e.URL, "http://") {
				report("WARN", what, "its url is http, and it is on another machine: whoever is on the network between can read the prompts and the answers")
			}
		}
		switch {
		case errors.Is(err, endpoint.ErrNoList):
			if name != schema.EndpointClaude && e.Credential == nil {
				report("WARN", what, "its models are not checked: "+err.Error()+". Its entry names no credential, so it would most likely refuse the sessions of a run too")
				continue
			}
			report("SKIP", what, "its models are not checked: "+err.Error())
			continue
		case err != nil:
			report("WARN", what, "its models are not checked: "+err.Error())
			continue
		}
		list := answer.Models
		if len(e.Models) == 0 {
			report("OK", what, "it answers, and its entry has no models: "+prints+" them")
			continue
		}
		has := 0
		for _, model := range slices.Sorted(maps.Keys(e.Models)) {
			m, what := e.Models[model], what+".models."+model
			i := slices.IndexFunc(list, func(l endpoint.Model) bool { return l.Name == m.As })
			if i < 0 { // the name is not shown: the operator wrote it, and may have pasted something else there
				report("WARN", what, "the list of the endpoint does not have it, so nothing of it is checked: its as must be the name in the list, which "+prints)
				continue
			}
			has++
			checkModel(name, m, list[i], func(level, msg string) { report(level, what, msg) })
		}
		switch has {
		case 0: // each has its line
		case len(e.Models):
			report("OK", what, fmt.Sprintf("its list has the models of its entry (%d)", has))
		default:
			report("OK", what, fmt.Sprintf("its list has %d of the %d models of its entry", has, len(e.Models)))
		}
	}
}

// isFilePath says whether name is the path of a file on the server, by which llama-server and vLLM call a model that got no
// name. acme/model is none: names have that form too.
func isFilePath(name string) bool {
	for _, start := range []string{"/", "./", "../", "~/"} {
		if strings.HasPrefix(name, start) {
			return true
		}
	}
	return strings.Contains(name, `\`) || strings.Contains(name, "/") && strings.HasSuffix(strings.ToLower(name), ".gguf")
}

// checkModel holds what the config says of a model at the endpoint name to what its list says.
func checkModel(name string, m schema.EndpointModel, list endpoint.Model, report func(level, msg string)) {
	switch {
	case list.Context > 0 && m.Context > list.Context:
		report("WARN", fmt.Sprintf("its context is %d, and the server runs with %d: write that, or start the server with more", m.Context, list.Context))
	case list.Context > 0:
	case list.Most > 0 && m.Context > list.Most:
		report("WARN", fmt.Sprintf("its context is %d, and the list has %d, for what the server runs with or for the most that the weights allow", m.Context, list.Most))
	default:
		report("SKIP", "its context is not checked: the list does not say what the server runs with")
	}
	if name != schema.EndpointOpenRouter {
		return // no other list says more
	}
	if list.Reasons && slices.Contains(m.Efforts, "off") {
		report("WARN", "its efforts have off, and the public list says that the model always reasons, so a request with off is refused: take it out")
	}
	if list.Price == nil {
		report("SKIP", "its price is not checked: the public list has none above 0")
		return
	}
	var differ []string
	for _, p := range []struct {
		key         string
		here, there float64
	}{
		{"input", m.Price.Input, list.Price.Input}, {"output", m.Price.Output, list.Price.Output},
		{"cache_read", m.Price.CacheRead, list.Price.CacheRead}, {"cache_write", m.Price.CacheWrite, list.Price.CacheWrite},
	} {
		if math.Abs(p.here-p.there) > 1e-6 { // the list is rounded to that
			differ = append(differ, fmt.Sprintf("%s is %s, and %s in the list", p.key, endpoint.Dollars(p.here), endpoint.Dollars(p.there)))
		}
	}
	if len(differ) > 0 {
		report("WARN", "its price differs from the public list, so its cost and the caps would be wrong (dollars for a million tokens): "+strings.Join(differ, "; "))
	}
}

// namedGraph is a graph that a run can take, and its name there.
type namedGraph struct {
	name  string
	graph *schema.Graph
}

// libraryGraphs are the graphs of libraries that f names, in default_graph, params or replace, as a run of project reads them. A
// library may hold many more, which say themselves who does their steps: doctor says that it does not look at those.
func (c *command) libraryGraphs(configPath string, f *schema.Factory, pins *schema.Umbrella, project string, report func(level, what, msg string)) []namedGraph {
	names := map[string]bool{f.DefaultGraph: true}
	for name := range f.Params {
		names[name] = true
	}
	for name := range f.Replace {
		names[name] = true
	}
	has := ""
	if len(f.Libraries) > 0 {
		has = ", only " + strings.Join(slices.Sorted(maps.Keys(f.Libraries)), ", ")
	}
	var graphs []namedGraph
	var looked []string
	which := "none, since the config names none"
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if !run.LibraryGraph(name, f) {
			// A pack of the store has no slash in its name, and a run takes the name of an unknown library for a folder.
			if lib, _, is := strings.Cut(name, "/"); is && f.Libraries[lib] == (schema.LibraryDir{}) {
				which = "none"
				report("WARN", "graphs", name+": not looked at: the config has no library "+lib+has)
			}
			continue
		}
		g, err := run.GraphOfLibrary(f, pins, project, name)
		if err != nil {
			which = "none"
			why := err.Error()
			if c.noFolders && len(f.Params[name]) > 0 { // the reason can quote a value of params, which is free text
				why = "it or its params are refused; ygg doctor says why"
			}
			report("WARN", "graphs", name+": not looked at: "+why)
			continue
		}
		graphs, looked = append(graphs, namedGraph{name, g}), append(looked, name)
	}
	if len(f.Libraries) == 0 {
		return nil
	}
	if len(looked) > 0 {
		which = strings.Join(looked, ", ") + ", which the config names"
	}
	report("SKIP", "graphs", "of the graphs of libraries, doctor looks at "+which+". To see who does the steps of another: "+
		shell.Line("ygg", "run", "--dry-run", "--graph", "<library>/<graph>", "--project", project, "--config", configPath))
	return graphs
}

// choicesOf are the choices of an agent and a model that a run with f could use, as far as doctor can see: those of
// roles, of replace, and of graphs. Only a graph of a library chooses, so the packs of the store have none.
func choicesOf(f *schema.Factory, graphs []namedGraph) []schema.Choice {
	var all []schema.Choice
	for _, name := range slices.Sorted(maps.Keys(f.Roles)) {
		all = append(all, choiceOf(f.Roles[name]))
	}
	for _, graph := range slices.Sorted(maps.Keys(f.Replace)) {
		for _, role := range slices.Sorted(maps.Keys(f.Replace[graph])) {
			all = append(all, f.Replace[graph][role])
		}
	}
	for _, g := range graphs {
		add := func(role string, by *schema.Chosen) {
			if _, replaced := f.Replace[g.name][role]; by != nil && !replaced {
				all = append(all, by.Choice)
			}
		}
		for _, n := range g.graph.All() {
			add(n.Role, n.Choice)
			for _, rv := range n.Reviewers {
				add(rv.Role, rv.Choice)
			}
		}
	}
	return all
}

// checkGraphChoices reports what a run would say of its steps before it starts, by the run's own table.
func checkGraphChoices(configPath string, f *schema.Factory, name string, g *schema.Graph, report func(level, what, msg string)) {
	t, err := run.LookAt(f, configPath, name, g)
	if err != nil {
		report("WARN", "graphs", name+": a run of it is refused as the config stands: "+err.Error())
		return
	}
	for _, r := range t.Steps {
		for _, remark := range r.Remarks {
			report("WARN", "graphs", name+": the step "+r.Step+": "+remark)
		}
	}
}
