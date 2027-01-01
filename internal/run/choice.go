package run

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
)

// Step is one step of a graph as it is run, and who does it: an agent or a loop node, or a reviewer of a loop. A step of
// a foreach or of a fanout runs many sessions, with one choice for all of them.
type Step struct {
	Name string // the node's id, or <node>-<reviewer> for a reviewer, as a run file names it
	Role string
	// Where its sessions run: in the sandbox of the leaf Repo ("" for the leaf of each task of a foreach), in that of
	// the loop's reviewer Reviewer on it, or in a scratch one.
	Repo     string
	Reviewer string
	Scratch  bool
	Screens  bool // its sessions declare the input screens, so they may get pictures
	AtOnce   int  // how many of its sessions may run side by side: more than one in a fanout alone
	Choice   schema.Choice
	Graph    string // the graph that chose, or that replace took the choice from; "" when roles of the config did
	// Replaced says that replace of the config chose. Was is then what it took the place of, nil for nothing.
	Replaced bool
	Was      *schema.Choice
	// Endpoint is the operator's name of the endpoint that serves the step, and Place what the adapter is told of it
	// (place). Both are empty for an agent that asks no model.
	Endpoint string
	Place    agent.Place
	adapter  gungnir.Agent // made for the choice and the place (planSteps)
}

// settings is what the adapter of the step's sessions gets from the config: the inactivity of the endpoint, else that of
// the entry for the role, whoever chose; and the options of the entry only when the entry chose, since they belong to the entry's agent.
func (st Step) settings(f *schema.Factory) agent.Settings {
	entry := f.Roles[st.Role]
	s := agent.Settings{Inactivity: cmp.Or(f.Endpoints[st.Endpoint].Inactivity, entry.Inactivity)}
	if st.byEntry() {
		s.Options = entry.Options
	}
	return s
}

// text is the step's choice and place as a person reads them.
func (st Step) text() string {
	if st.Endpoint == "" {
		return choiceText(st.Choice)
	}
	return choiceText(st.Choice) + " at " + st.Endpoint
}

// SentModel is the name by which the step's endpoint knows its model.
func (st Step) SentModel() string { return cmp.Or(st.Place.Model, st.Choice.Model) }

// change says what to change for another key of the step's choice, such as model: where what chose it stands.
func (st Step) change(key, cfgPath, graph string) string {
	switch {
	case st.Replaced:
		return fmt.Sprintf("change replace.%s.%s.%s in %s", graph, st.Role, key, cfgPath)
	case st.Graph != "":
		return fmt.Sprintf("the graph %s chose it: put another choice under replace.%s.%s in %s", st.Graph, graph, st.Role, cfgPath)
	}
	return fmt.Sprintf("change roles.%s.%s in %s", st.Role, key, cfgPath)
}

// Change is what a message says to change for another key of the choice of st, such as model.
func (s *Setup) Change(st Step, key string) string {
	return st.change(key, s.ConfigPath, s.graphName())
}

// byEntry says that the config's entry for the role chose.
func (st Step) byEntry() bool { return st.Graph == "" && !st.Replaced }

// stepsOf lists the steps of g in its order, each with the choice of a graph, if one made it.
func stepsOf(g *schema.Graph) []Step {
	var steps []Step
	add := func(n schema.Node, name, role, reviewer string, input []string, atOnce int, by *schema.Chosen) {
		st := Step{Name: name, Role: role, AtOnce: atOnce, Screens: slices.Contains(input, schema.SourceScreens),
			Repo: n.Repo, Reviewer: reviewer, Scratch: n.Scratch}
		if by != nil {
			st.Choice, st.Graph = by.Choice, by.Graph
		}
		steps = append(steps, st)
	}
	for _, n := range g.All() {
		if n.Kind != schema.KindAgent && n.Kind != schema.KindLoop {
			continue
		}
		add(n, n.ID, n.Role, "", n.Input, max(1, n.Parallel), n.Choice)
		for _, rv := range n.Reviewers {
			add(n, n.SessionKey(rv), rv.Role, rv.ID, rv.Input, 1, rv.Choice)
		}
	}
	return steps
}

// choose says which agent and model each step of g has, and with which effort. replace of the config for the graph that
// is run goes first, in the steps of included graphs too; then what a graph chose for its steps; then roles of the
// config. A choice is taken whole: an effort that it leaves out is not taken from another one. cfgPath is for the
// messages, and graph is the name of g as it is run: <library>/<graph>, or that of a graph pack.
func choose(f *schema.Factory, cfgPath, graph string, g *schema.Graph) ([]Step, error) {
	steps := stepsOf(g)
	has := map[string]bool{}
	for _, st := range steps {
		has[st.Role] = true
	}
	for _, role := range slices.Sorted(maps.Keys(f.Replace[graph])) {
		if !has[role] {
			return nil, fmt.Errorf("%s: replace.%s.%s: the graph has no step with this role; its roles are %s",
				cfgPath, graph, role, strings.Join(slices.Sorted(maps.Keys(has)), ", "))
		}
	}
	var none []Step
	for i := range steps {
		st := &steps[i]
		st.decide(f, graph)
		if st.Choice.Agent == "" {
			none = append(none, *st)
			continue
		}
		if st.Graph != "" && !st.Replaced { // the config's own words were checked when it was read
			if err := checkAgent(st.Choice.Agent, f); err != nil {
				return nil, fmt.Errorf("the step %s of the graph %s: the graph %s chose its agent: %w", st.Name, graph, st.Graph, err)
			}
		}
	}
	if len(none) > 0 {
		return nil, noChoice(f, none, cfgPath, graph)
	}
	return steps, nil
}

// decide gives the step, which has the choice of a graph if one made it, the choice that counts in a run of graph; none
// when nobody made one.
func (st *Step) decide(f *schema.Factory, graph string) {
	if st.Graph == "" {
		entry := f.Roles[st.Role]
		st.Choice = schema.Choice{Agent: entry.Agent, Model: entry.Model, Reasoning: entry.Reasoning}
	}
	if by, ok := f.Replace[graph][st.Role]; ok {
		if was := st.Choice; was.Agent != "" {
			st.Was = &was
		}
		st.Choice, st.Replaced = by, true
	}
}

// StepChoices is who does each step of g, which is run as graph, and where, as far as the config f alone tells: a step that
// nobody gives an agent and a model is left out, and one for which only --serve can name a place has none.
func StepChoices(f *schema.Factory, graph string, g *schema.Graph) map[string]schema.StepChoice {
	out := map[string]schema.StepChoice{}
	for _, st := range stepsOf(g) {
		st.decide(f, graph)
		if st.Choice.Agent == "" {
			continue
		}
		if at, why := settle(f, "", graph, f.Serve, st); why == "" {
			if p, err := placeAt(f, at, st.Choice, ""); err == nil {
				st.Endpoint, st.Place = at, p
			}
		}
		out[st.Name] = st.view(f)
	}
	return out
}

// view is the step as a record and a view have it.
func (st Step) view(f *schema.Factory) schema.StepChoice {
	c := schema.StepChoice{Agent: st.Choice.Agent, Model: st.Choice.Model, Effort: st.Place.Effort}
	if st.Endpoint != "" {
		paid := f.Endpoints[st.Endpoint].Paid
		c.Endpoint, c.EndpointModel, c.Paid = st.Endpoint, st.SentModel(), &paid
	}
	return c
}

// checkAgent refuses an agent that this ygg does not have, or that needs a sandbox where the config has none.
func checkAgent(name string, f *schema.Factory) error {
	switch {
	case !adapters.All.Known(name):
		return fmt.Errorf("%q is not one of %s", name, strings.Join(adapters.All.Names(), ", "))
	case f.Sandbox == nil && adapters.All.SandboxOnly(name):
		return fmt.Errorf("%s runs only in a sandbox, and the config has no sandbox section", name)
	}
	return nil
}

// noChoice is the refusal of the steps that nobody gave an agent and a model, all in one message, with what to add.
func noChoice(f *schema.Factory, steps []Step, cfgPath, graph string) error {
	var names, lines, there []string
	for _, st := range steps {
		names = append(names, fmt.Sprintf("%s (role %s)", st.Name, st.Role))
		if _, ok := f.Roles[st.Role]; ok { // to add its line would write the key twice
			if said := "roles." + st.Role + " is there with limits alone: give it an agent and a model."; !slices.Contains(there, said) {
				there = append(there, said)
			}
		} else if line := "\n  " + st.Role + ": {agent: <agent>, model: <model>}"; !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	todo := strings.Join(there, " ")
	if len(lines) > 0 {
		todo = strings.TrimSpace(todo + " Add to it:\nroles:" + strings.Join(lines, ""))
	}
	return fmt.Errorf("these steps of the graph %s have no agent and no model: %s. The graph does not choose them, and neither does %s. %s",
		graph, strings.Join(names, ", "), cfgPath, todo)
}

// choiceNotes are the lines in which a run says what replace changed, and which words of roles and entries of replace it
// does not use.
func choiceNotes(f *schema.Factory, cfgPath, graph string, steps []Step) []string {
	var notes []string
	byRole := map[string][]Step{}
	for _, st := range steps {
		if !st.byEntry() {
			byRole[st.Role] = append(byRole[st.Role], st)
		}
	}
	for _, role := range slices.Sorted(maps.Keys(byRole)) {
		all := byRole[role]
		replaced := all[0].Replaced // an entry of replace reaches every step of the role
		if replaced {
			was := groups(all, "%[1]s %[2]s", func(st Step) string {
				switch {
				case st.Was == nil:
					return "chosen by nobody"
				case st.Graph == "":
					return choiceText(*st.Was) + " (roles." + role + ")"
				}
				return choiceText(*st.Was) + " (the graph " + st.Graph + ")"
			})
			notes = append(notes, fmt.Sprintf("The role %s is %s, by replace.%s in %s. It was %s.", role, choiceText(all[0].Choice), graph, cfgPath, was))
		}
		entry := f.Roles[role]
		if entry.Agent == "" {
			continue // limits alone, or no entry
		}
		unused := []string{"agent", "model"}
		if entry.Reasoning != "" {
			unused = append(unused, "reasoning")
		}
		if len(entry.Options) > 0 {
			unused = append(unused, "options")
		}
		last := len(unused) - 1
		note := fmt.Sprintf("roles.%s in %s: its %s and %s are not used", role, cfgPath, strings.Join(unused[:last], ", "), unused[last])
		if replaced {
			note += " " + stepNames(all) + ", where replace." + graph + " chose."
		} else {
			note += " " + groups(all, "%[2]s, %[1]s", func(st Step) string { return "where the graph " + st.Graph + " chose " + choiceText(st.Choice) }) + "."
		}
		if entry.Inactivity != "" {
			note += " Its inactivity counts."
		}
		notes = append(notes, note)
	}
	var unused []string // a config may serve several graphs, so this refuses nothing
	for _, other := range slices.Sorted(maps.Keys(f.Replace)) {
		for _, role := range slices.Sorted(maps.Keys(f.Replace[other])) {
			if other != graph {
				unused = append(unused, "replace."+other+"."+role)
			}
		}
	}
	if len(unused) > 0 {
		notes = append(notes, fmt.Sprintf("Not used in this run, which is of the graph %s: %s in %s.", graph, strings.Join(unused, ", "), cfgPath))
	}
	return notes
}

// choiceText is a choice as a person reads it.
func choiceText(c schema.Choice) string {
	text := c.Agent + " with " + c.Model
	if c.Reasoning != "" {
		text += ", effort " + c.Reasoning
	}
	return text
}

// stepNames is "in the step a", or "in the steps a, b".
func stepNames(steps []Step) string {
	var names []string
	for _, st := range steps {
		names = append(names, st.Name)
	}
	if len(names) == 1 {
		return "in the step " + names[0]
	}
	return "in the steps " + strings.Join(names, ", ")
}

// groups writes the steps of a role in groups, one for each text that says something of a step: format has the text as
// its first word and the group's steps as its second.
func groups(steps []Step, format string, text func(Step) string) string {
	var texts []string
	of := map[string][]Step{}
	for _, st := range steps {
		t := text(st)
		if of[t] == nil {
			texts = append(texts, t)
		}
		of[t] = append(of[t], st)
	}
	var out []string
	for _, t := range texts {
		out = append(out, fmt.Sprintf(format, t, stepNames(of[t])))
	}
	return strings.Join(out, "; ")
}
