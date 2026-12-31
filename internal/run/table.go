package run

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/agents"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// Table says who does each step of a run and where, before it starts: what every run prints, and ygg run --dry-run too,
// also as data.
type Table struct {
	Graph string `json:"graph"`
	Steps []Row  `json:"steps"`
	// Notes are what replace of the config changed, which words of roles are not used, and which library is read with
	// changes that are not committed.
	Notes []string `json:"notes,omitempty"`

	unbilled, private []string // the endpoints of the steps that the operator's config calls so, sorted
}

// Row is one step. Its endpoint is empty for an agent that asks no model, and context and output are 0 where only the
// agent's program knows them, as at claude.
type Row struct {
	Step      string `json:"step"`
	Role      string `json:"role"`
	Agent     string `json:"agent"`
	Model     string `json:"model"`
	Endpoint  string `json:"endpoint,omitempty"`
	SentModel string `json:"sent_model,omitempty"` // the endpoint's own name of the model
	Context   int    `json:"context,omitempty"`
	Output    int    `json:"output,omitempty"`
	Effort    string `json:"effort,omitempty"` // as it is sent; "" when none is
	Billed    bool   `json:"billed_by_use"`
	Private   bool   `json:"private"`
	// AlsoServedBy are the other endpoints of the config that serve the model in the agent's protocol, and
	// SessionsAtOnce is how many sessions of the step may run side by side.
	AlsoServedBy   []string `json:"also_served_by,omitempty"`
	SessionsAtOnce int      `json:"sessions_at_once"`
	Remarks        []string `json:"remarks,omitempty"` // what a person should know of the step at this place
}

// newTable is the table of steps, which have their places.
func newTable(f *schema.Factory, graph string, steps []Step) *Table {
	t := &Table{Graph: graph}
	for _, st := range steps {
		e := f.Endpoints[st.Endpoint]
		r := Row{Step: st.Name, Role: st.Role, Agent: st.Choice.Agent, Model: st.Choice.Model, Endpoint: st.Endpoint, SentModel: st.Place.Model,
			Context: st.Place.Context, Output: st.Place.Output, Effort: st.Place.Effort, Billed: e.Paid, Private: e.Private,
			SessionsAtOnce: max(1, st.AtOnce), Remarks: st.remarks()}
		for _, name := range Servers(f, st.Choice) {
			if name != st.Endpoint {
				r.AlsoServedBy = append(r.AlsoServedBy, name)
			}
		}
		t.Steps = append(t.Steps, r)
		// Of claude and openrouter ygg knows this itself: the config cannot say it.
		if _, known := schema.KnownEndpoint(st.Endpoint); known || st.Endpoint == "" {
			continue
		}
		if !e.Paid && !slices.Contains(t.unbilled, st.Endpoint) {
			t.unbilled = append(t.unbilled, st.Endpoint)
		}
		if e.Private && !slices.Contains(t.private, st.Endpoint) {
			t.private = append(t.private, st.Endpoint)
		}
	}
	slices.Sort(t.unbilled)
	slices.Sort(t.private)
	return t
}

// remarks are what a person should know of the step at its place.
func (st Step) remarks() []string {
	var out []string
	spec, _ := adapters.All.Find(st.Choice.Agent)
	if st.Screens && !agents.ReadsImages(st.Choice.Agent, st.Place) {
		where := "its agent reads none"
		if st.Endpoint != "" {
			where = "its model reads none at " + st.Endpoint
		}
		out = append(out, "it may get pictures, and "+where+". If the spec names a user interface, the run stops after the spec.")
	}
	if st.Endpoint != "" && st.Choice.Reasoning != "" && st.Place.Effort == "" {
		out = append(out, fmt.Sprintf("it asks for the effort %s, and none is sent: no efforts are listed for %s at %s, so the server decides.",
			st.Choice.Reasoning, st.Choice.Model, st.Endpoint))
	}
	if st.Endpoint != "" && spec.Remarks != nil {
		for _, r := range spec.Remarks(st.Place) {
			out = append(out, st.byKey(r)+".")
		}
	}
	return out
}

// Lines are the table for a person: a line for each step under its heads, then the remarks and what only the
// operator's word says of an endpoint.
func (t *Table) Lines() []string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "  STEP\tAGENT\tMODEL\tSERVED AT\tCONTEXT\tLONGEST ANSWER\tEFFORT\tBILLED BY USE")
	size := func(n int) string {
		if n == 0 {
			return "-"
		}
		return strconv.Itoa(n)
	}
	for _, r := range t.Steps {
		model, at, effort, billed := r.Model, r.Endpoint, r.Effort, "no"
		if r.SentModel != "" && r.SentModel != r.Model {
			model += " (there: " + r.SentModel + ")"
		}
		if at == "" {
			at, effort = "-", "-"
		} else if effort == "" {
			effort = "none sent"
		}
		if r.Billed {
			billed = "yes"
		}
		fmt.Fprintf(w, "  %s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Step, r.Agent, model, at, size(r.Context), size(r.Output), effort, billed)
	}
	w.Flush() //nolint:errcheck // a strings.Builder takes every write
	lines := append([]string{"The steps of " + t.Graph + " (sizes in tokens, - where ygg knows none):"}, strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")...)
	for _, r := range t.Steps {
		for _, remark := range r.Remarks {
			lines = append(lines, r.Step+": "+remark)
		}
	}
	if len(t.unbilled) > 0 {
		lines = append(lines, "Your config says that sessions at "+strings.Join(t.unbilled, ", ")+" are not billed by use: they do not count towards a cap in dollars.")
	}
	if len(t.private) > 0 {
		verb := " is"
		if len(t.private) > 1 {
			verb = " are"
		}
		lines = append(lines, "Your config says that "+strings.Join(t.private, ", ")+verb+" private: ygg cannot check that nothing sent there is kept.")
	}
	return lines
}

// Table is the table of the run's steps.
func (s *Setup) Table() *Table { return newTable(s.Config, s.graphName(), s.Steps) }

// Look says who would do each step of a new run and where. It refuses what CheckGraph refuses, and what the gateways of the
// run would refuse of the realms that u and the graph's pack name, and of the servers of this machine. It starts nothing and writes nothing, and no credential is asked for. u is as for CheckGraph.
func Look(o Options, u *schema.Umbrella) (*Table, error) {
	c, err := readGraph(o, u)
	if err != nil {
		return nil, err
	}
	if err := c.refusedByGateways(u); err != nil {
		return nil, err
	}
	t := newTable(c.cfg, c.name, c.steps)
	t.Notes = slices.Concat(c.notes, choiceNotes(c.cfg, o.Config, c.name, c.steps))
	return t, nil
}

// refusedByGateways makes the refusals of checkGateway that need no run. A realm that cannot be loaded is left to the run, and so
// are the umbrellas below u, which are not read here, and the services of a runtime realm and of the graph's own pack: which of
// them a sandbox gets is the run's to say.
func (c *checked) refusedByGateways(u *schema.Umbrella) error {
	at := (&Setup{Steps: c.steps}).Endpoints()
	if len(at) == 0 {
		return nil
	}
	var realms []*realm.Realm
	var svcs []gungnir.Service // that a leaf's sandbox has in any case
	if c.pack != nil && c.pack.Pack.HoldsRecipe() {
		realms = append(realms, c.pack)
	}
	if u != nil && c.cfg.Realms != nil {
		store := &realm.Store{Dir: c.cfg.Realms.Dir, Kind: "realm"}
		pins := u.Pins()
		if p, ok := u.RuntimePin(); ok {
			pins = append(pins, p)
		}
		for _, p := range pins {
			if dir, err := store.Find(p.Realm); err == nil {
				if r, err := realm.Load(dir); err == nil {
					realms = append(realms, r)
					if p.Where != schema.RuntimeWhere {
						svcs = append(svcs, r.Pack.ServiceList()...)
					}
				}
			}
		}
	}
	for _, r := range realms {
		if err := RefusedRealm(c.cfg, r); err != nil {
			return err
		}
	}
	if err := noTakenName(c.cfg.Endpoints, svcs); err != nil {
		return err
	}
	for _, name := range at {
		if err := RefusedServer(c.cfg.Endpoints[name]); err != nil {
			return fmt.Errorf("endpoints.%s: %w", name, err)
		}
	}
	return nil
}

// GraphOfLibrary is the library graph name as a new run of project would run it: with the parameters of the config f
// alone, and the libraries as the project file u pins them. A pin of u that refuses the run comes first, as in readGraph.
func GraphOfLibrary(f *schema.Factory, u *schema.Umbrella, project, name string) (*schema.Graph, error) {
	if err := refuseGraphPin(u, project, name); err != nil {
		return nil, err
	}
	rv, err := resolveProcess(Options{Graph: name}, f, u)
	if err != nil {
		return nil, err
	}
	return rv.res.Flat, nil
}

// CheckPackPin refuses the graph pack of a store by the pins of the project file u, as a run of project does.
func CheckPackPin(u *schema.Umbrella, project string, pack *realm.Realm) error {
	return refusePack(u, project, pack)
}

// LookAt is Look for the graph g, which is run as graph, with no --serve and without the notes: what the config f, which was read at cfgPath, tells of any run of it.
func LookAt(f *schema.Factory, cfgPath, graph string, g *schema.Graph) (*Table, error) {
	steps, err := planSteps(f, cfgPath, graph, nil, g)
	if err != nil {
		return nil, err
	}
	return newTable(f, graph, steps), nil
}

// ProjectFile is the project file of the project in dir, for Look at a run that works in the project itself.
func ProjectFile(ctx context.Context, dir string) (*schema.Umbrella, error) {
	s := &Setup{Repos: map[string]tree.Node{}}
	if err := s.findProject(ctx, dir); err != nil {
		return nil, err
	}
	return s.Project.Umbrella, nil
}
