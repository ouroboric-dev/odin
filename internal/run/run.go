package run

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gleipnir/skills"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/backlog"
	"github.com/ouroboric-dev/odin/internal/budget"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/leaf"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/plan"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/remote"
	"github.com/ouroboric-dev/odin/internal/resources"
	"github.com/ouroboric-dev/odin/internal/runname"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/tree"
	"github.com/ouroboric-dev/odin/internal/version"
	"github.com/ouroboric-dev/odin/internal/views"
)

// Options say what to run.
type Options struct {
	Project  string            // the project umbrella (L1), inside an instance tree
	Operator string            // the operator's project, absolute, when Project is a copy of it that the run works in; "" is Project
	Config   string            // factory.yaml
	Graph    string            // a library graph, <library>/<graph> (spec §3.9); else the graph pack: a graph leaf's name, found in factory.yaml's graphs.dir, or a path to the folder that holds pack.yaml
	Realms   map[string]string // a resume: the folder of each realm the run recorded, by name; they are loaded from there
	Leaves   []string          // a resume: the leaves the run added beyond the ones its graph names (AddLeaf)
	Brief    string            // optional
	Item     *Item             // a new run: the ready tracker item it starts from (--item)
	// ReadItem, for a new run, reads that item in Item's place: after the variables of the run's credentials have been
	// looked at, and before any credential's command runs. Its error is Start's, as it is.
	ReadItem       func(context.Context) (*Item, error)
	Design         string       // the design input's folder (spec §4.1); a resume reads the project's copy instead
	Resources      string       // the folder of the operator's resource files
	Resume         *State       // a resume: the run's state, which says whether an init node is still ahead
	Mode           gungnir.Mode // "" means the config's mode
	CommandProject string       // the new run's State.CommandProject
	ID             string       // a new run: its id, which names the folder of a copy that is there already; "" makes one
	Hooks          Hooks        // tests only

	serveArg  string            // a resume: the argument of --serve, which replaces the places of the steps that are left; "" keeps all
	Serve     *schema.Serve     // a new run: --serve, which endpoints serve its steps (ReadServe); nil takes the config's serve
	Set       []string          // a library graph: --set <name>=<value>, as given
	Libraries map[string]string // a library graph: --library <name>=<dir>, a library read from its folder as it is
	// Credentials gives the sessions their credentials, and is the caller's to close; nil is a holder of the run's
	// own, which reads no environment.
	Credentials *credentials.Holder
	again       bool   // a resume: a task is taken up again (OpenForRetry)
	noSessions  bool   // the run is opened to run no session, so no credential is asked for
	process     bool   // Graph is a run's process pack, read as a plain folder (realm.LoadPlain)
	graphRef    string // with process: the library graph that the pack was made from, <library>/<graph>
	localLibs   bool   // with process: a library was read from its folder as it is
	kept        string // a resume: the run's folder, whose copies are read in place of their sources (kept.go)
	configData  []byte // a new library run: factory.yaml's bytes, as the resolver read them; nil reads Config
}

// Hooks replace parts of a run in tests: the skill libraries, the sandbox driver, the clock that
// decides which day a session's spend belongs to, and the retry policy with its wait.
type Hooks struct {
	Libs       *skills.Libraries
	NewSandbox NewSandbox
	NewGrader  NewGrader
	Releaser   Releaser // builds the releases of the export; nil adds none
	Now        func() time.Time
	Backoff    *jormungandr.Backoff
	Sleep      func(ctx context.Context, d time.Duration) error
	Gateways   gateway.Engines // the engine of a run's gateway; nil is the one factory.yaml names
}

// Setup is everything a run needs, loaded and checked.
type Setup struct {
	Config       *schema.Factory
	ConfigPath   string // absolute
	ConfigSHA256 string
	GraphPack    *realm.Realm // the graph pack: --graph, loaded. It is also the realm of the leaves that pin none, when it holds a recipe
	Realms       *realm.Set   // the realms of the run: one for each realm a leaf of the project pins, each loaded once, and the graph pack when it holds a recipe
	Runtime      *realm.Realm // the project's runtime realm, which provides the needs of its leaves' realms (spec §9.4); nil when the project pins none
	Graph        *schema.Graph
	GraphSHA256  string
	Design       *design.Input    // the run's design input, or nil
	Resources    *resources.Input // the run's resource files, or nil
	Item         *Item            // the tracker item the run starts from, or nil
	Brief        string           // absolute, or ""
	BriefText    string
	BriefSHA256  string
	Mode         gungnir.Mode
	Steps        []Step                   // the steps of the graph, each with its agent, its model and its place (planSteps)
	Agents       map[string]gungnir.Agent // step: its adapter, which starts the step's sessions
	serve        *ServeRecord             // which endpoints may serve them; nil when nothing said it
	skills       []keptSkill              // each skill the graph names, as a session gets it
	Skills       skills.Record            // every skill the graph names, with the set's hash
	Sandbox      *SandboxSetup            // nil: no sandbox section, so leaf commands run on the host
	newSandbox   NewSandbox
	gateways     gateway.Engines
	needsGateway bool // a role of the graph needs a gateway, and the run goes on to start sessions
	newGrader    NewGrader
	releaser     Releaser
	Journal      *budget.Journal // where every session's usage is recorded, and the per-day cap is summed
	Backoff      jormungandr.Backoff
	Sleep        func(ctx context.Context, d time.Duration) error // nil: wait for real
	Clock        func() time.Time                                 // nil: the system's; the date input reads it
	ProjectCap   ProjectCap                                       // the cap of the input project's copy; zero is MaxProjectBytes and MaxProjectFiles, and a test lowers it
	PinGraph     bool                                             // the graph pack was named, and the project doesn't pin a graph yet: Start pins it
	store        *realm.Store                                     // where a realm is found by name; nil without factory.yaml's realms section
	recorded     map[string]string                                // a resume: the folder of each realm the run recorded
	kept         string                                           // a resume: the run's folder, for its copies of them
	process      bool                                             // the graph pack is a library run's process pack
	graphRef     string                                           // a library run: its graph, <library>/<graph>
	graphNamed   bool                                             // a new run: the graph pack was named, and found in the config's store
	set          []string                                         // a new library run: --set
	localDirs    map[string]string                                // a new library run: --library, the folder of each
	localLibs    bool                                             // a library run: one of its libraries was read from its folder as it is
	over         bool                                             // a run that is opened to run no stage: it is done, or it is only read
	older        bool                                             // the run is taken up again, and an older ygg may have started it (maybeOlder)
	procSHA256   string                                           // a new library run: the hash of its process.json
	fingerprint  string                                           // a new library run: the fingerprint of its process
	pinLibs      map[string]string                                // a new library run: the libraries Start pins, at their commits
	done         map[string]bool                                  // a resume: the steps with no work left
	unopened     map[string]error                                 // why a spare endpoint is not opened (toOpen)
	stepsChanged []string                                         // a resume: which steps go on with another agent, model or place, a line each
	notes        []string                                         // a new run: what Start says on one line each
	credentials  *credentials.Holder                              // what the agents read their credentials from
	ownsHolder   bool                                             // Prepare made the holder, so the run closes it

	Root        string               // the tree's root: the project, or an umbrella above it
	ProjectPath string               // the project's path from the root
	Project     tree.Node            // the project umbrella
	below       []umbrella           // the umbrellas below it, a parent before its own
	Repos       map[string]tree.Node // every repo the graph names, by path from the project; "." is the project
	Create      []string             // leaves the project lacks, which Start creates from the realm's templates
}

// Prepare loads and checks the config, the realm, the brief and the project's place in the
// instance tree, and builds the agents. It writes nothing, and checks out only the submodules on
// the paths to the project and its repos. Incomplete caps give a *schema.CapsError (change
// require-budget-caps).
func Prepare(ctx context.Context, o Options) (_ *Setup, err error) {
	s := &Setup{Agents: map[string]gungnir.Agent{}, Repos: map[string]tree.Node{}, graphRef: o.graphRef, localLibs: o.localLibs, kept: o.kept,
		over:  o.Resume != nil && o.noSessions,
		older: o.Resume != nil && maybeOlder(o.Resume.Factory, version.Factory())}
	if s.ConfigPath, err = filepath.Abs(o.Config); err != nil {
		return nil, err
	}
	cfgData := o.configData
	if cfgData == nil {
		s.Config, cfgData, err = credentials.Load(s.ConfigPath, adapters.All)
	} else { // readFactory's bytes, which Load judged when it read them
		s.Config, err = schema.ParseFactory(s.ConfigPath, cfgData, adapters.All)
	}
	if err != nil {
		return nil, err
	}
	s.ConfigSHA256 = sum(cfgData)
	if s.credentials = o.Credentials; s.credentials == nil {
		s.credentials, s.ownsHolder = credentials.New(s.Config, nil, io.Discard, false), true
		defer func() {
			if err != nil {
				s.credentials.Close()
			}
		}()
	}
	// ParseFactory checked the gate overrides against the file's own mode. A --mode switch needs no
	// second check: design: auto, the one loosening, applies only in unattended mode (gate.Decide).
	s.Mode = s.Config.Mode
	if o.Mode != "" {
		s.Mode = o.Mode
	}
	var store, graphs *realm.Store
	if s.Config.Realms != nil {
		store = &realm.Store{Dir: s.Config.Realms.Dir, Kind: "realm"}
	}
	if s.Config.Graphs != nil {
		graphs = &realm.Store{Dir: s.Config.Graphs.Dir, Kind: "graph"}
	}
	var byName bool
	keptPack, err := keptPath(o.kept, keptGraph)
	if err != nil {
		return nil, err
	}
	if keptPack != "" {
		if s.GraphPack, err = realm.LoadPlain(keptPack); err != nil {
			return nil, err
		}
	} else if o.process {
		// A library run's process pack is inside the project's .factory/, which git ignores: it is read as it is.
		if s.GraphPack, err = realm.LoadPlain(o.Graph); err != nil {
			return nil, err
		}
		s.process = true
	} else {
		var graphDir string
		if graphDir, byName, err = realm.Resolve(o.Graph, graphs, "graph"); err != nil {
			return nil, err
		}
		if s.GraphPack, err = realm.Load(graphDir); err != nil {
			return nil, err
		}
		s.graphNamed = byName
	}
	if s.GraphPack.Pack.Graph == "" {
		return nil, noGraph(s.GraphPack)
	}
	graphPath := filepath.Join(s.GraphPack.Dir, s.GraphPack.Pack.Graph)
	graphData, err := os.ReadFile(graphPath)
	if err != nil {
		return nil, err
	}
	parse := schema.ParseGraph
	if s.process { // the resolver wrote it, with a choice at each step, which no person may write
		parse = schema.ParseRunGraph
	}
	if s.Graph, err = parse(graphPath, graphData); err != nil {
		return nil, err
	}
	s.GraphSHA256 = sum(graphData)
	if s.Steps, err = choose(s.Config, s.ConfigPath, s.graphName(), s.Graph); err != nil {
		return nil, err
	}
	var was *goingOn
	if o.Resume != nil {
		was = goesOnFrom(o.Resume, s.Graph, o.CommandProject)
		if s.ConfigPath != o.Resume.ConfigPath || s.ConfigSHA256 != o.Resume.ConfigSHA256 {
			was.config = []string{"--config", s.ConfigPath}
		}
	}
	if o.serveArg != "" {
		if o.Serve, err = ReadServe(o.serveArg, s.Config); err != nil {
			return nil, refusalBeforeSessions{err}
		}
	}
	// A run that is opened to run no session needs no place, such as a done one whose endpoint has gone since.
	if err := placeSteps(s.Config, s.ConfigPath, s.graphName(), o.Serve, was, s.Steps); err != nil && !o.noSessions {
		return nil, refusalBeforeSessions{err}
	}
	for _, st := range s.Steps {
		s.Agents[st.Name] = st.adapter
	}
	s.serve = was.chose(s.Config, s.ConfigPath, o.Serve)
	if was != nil {
		s.done = doneSteps(s.Graph, o.Resume, o.again)
		if !o.noSessions {
			ends, _ := s.endpointRecords(false, was.ends)
			s.stepsChanged = was.changes(s.Config, s.ConfigPath, s.graphName(), o.Serve, s.stepRecords(), ends)
		}
	}
	if err := s.findProject(ctx, o.Project); err != nil {
		return nil, err
	}
	if err := s.loadDesign(o); err != nil {
		return nil, err
	}
	if err := s.loadResources(o); err != nil {
		return nil, err
	}
	s.store, s.recorded = store, o.Realms
	if err := s.checkGraphPin(byName); err != nil {
		return nil, err
	}
	if s.Realms, s.Runtime, err = s.collectRealms(nil); err != nil {
		return nil, err
	}
	for _, p := range o.Leaves {
		if err := s.addLeaf(ctx, p); err != nil {
			return nil, err
		}
	}
	for _, n := range s.Graph.Nodes {
		if err := s.checkNode(ctx, graphPath, n); err != nil {
			return nil, err
		}
	}
	if !o.noSessions { // what only reads a run creates nothing
		if err := s.checkCreates(); err != nil {
			return nil, err
		}
	}
	if err := checkEarlierUI(graphPath, s.Graph.All()); err != nil {
		return nil, err
	}
	if err := checkPublish(graphPath, s.Graph.Nodes, map[string]schema.Node{}); err != nil {
		return nil, err
	}
	if err := checkPartsGate(graphPath, s.Graph.Nodes); err != nil {
		return nil, err
	}
	// The merge of a part is found with git merge-tree, long after the first sessions, so an old git is refused here.
	if i := slices.IndexFunc(s.Graph.Nodes, func(n schema.Node) bool { return n.Parts }); i >= 0 {
		if err := git.CheckMergeTree(ctx); err != nil {
			return nil, fmt.Errorf("%s: node %s asks for the parts of a plan: %w", graphPath, s.Graph.Nodes[i].ID, err)
		}
	}
	if err := checkScenarios(graphPath, s.Graph.All()); err != nil {
		return nil, err
	}
	if err := s.checkScenariosRealm(graphPath); err != nil {
		return nil, err
	}
	// A session sees only the inputs its node declares, so a prompt may name only those (ruling R66). The prompts
	// of the graph pack, then the implementer prompts the loaded realms give to loops that have none.
	if err := s.Graph.CheckPrompts(s.GraphPack.Dir); err != nil {
		return nil, err
	}
	loaded := make([]*realm.Realm, 0, len(s.Realms.Realms))
	for _, r := range s.Realms.Realms {
		loaded = append(loaded, r)
	}
	if err := CheckRealmPrompts(s.Graph, loaded); err != nil {
		return nil, err
	}
	for _, p := range s.projectLeaves() { // every leaf the project has, whether or not the graph names it
		if _, err := s.RealmOf(p); err != nil {
			return nil, err
		}
	}
	if o.Resume == nil {
		s.notes = slices.Concat(choiceNotes(s.Config, s.ConfigPath, s.graphName(), s.Steps), s.designNotes(ctx))
	}
	// Acceptance and the needs are decided here only when no init node is still ahead: otherwise init counts
	// the leaves it is about to create, and the runtime realm it is about to pin, and refuses before it makes
	// any leaf (change voluspa, gallery-runtime).
	if !s.initAhead(o.Resume) {
		if err := s.CheckAcceptance(nil); err != nil {
			return nil, err
		}
		if err := s.CheckNeeds(nil); err != nil {
			return nil, err
		}
	}
	if err := s.prepareBudget(o.Hooks); err != nil {
		return nil, err
	}
	s.newSandbox, s.newGrader, s.releaser = o.Hooks.NewSandbox, o.Hooks.NewGrader, o.Hooks.Releaser
	if s.gateways = o.Hooks.Gateways; s.gateways == nil {
		s.gateways = gateway.Podman{}
	}
	if err := s.prepareSandbox(s.initAhead(o.Resume)); err != nil {
		return nil, err
	}
	if err := s.prepareSkills(o.Hooks.Libs, o.Resume, o.kept); err != nil {
		return nil, err
	}
	if o.Brief != "" {
		if s.Brief, err = filepath.Abs(o.Brief); err != nil {
			return nil, err
		}
		b, err := os.ReadFile(s.Brief)
		if err != nil {
			return nil, err
		}
		s.BriefText, s.BriefSHA256 = string(b), sum(b)
	}
	// Last, so that nobody is asked to unlock a secret tool for a run that is refused, and before any session and
	// anything a command records: Start writes the run, and Open its changes, only after this.
	if !o.noSessions {
		if err := s.checkGateway(ctx, o.Resume != nil); err != nil {
			return nil, refusalBeforeSessions{err}
		}
		if err := s.needCredentials(ctx, o); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// needCredentials asks for the credentials of the endpoints that serve the run and, for a run of a tracker item, for the
// token of the project's tracker: of the first entry that matches the project, as backlog.Resolve takes it. It looks
// at every variable first; a new run of an item then has the item read, into s.Item; the commands run last. A refusal
// of its own is a refusalBeforeSessions, and one of the item's reading is returned as it is.
func (s *Setup) needCredentials(ctx context.Context, o Options) error {
	var trackers []schema.FactoryTracker
	if o.Item != nil || o.ReadItem != nil || o.Resume != nil && o.Resume.Item != "" {
		project, err := filepath.Abs(cmp.Or(o.Operator, o.Project)) // as backlog.Resolve matches it
		if err != nil {
			return err
		}
		trackers = TrackerOf(s.Config, backlog.MatchKey(ctx, project))
	}
	needed, _ := s.toOpen()
	if err := s.credentials.NeedVariables(ctx, needed, trackers...); err != nil {
		return refusalBeforeSessions{err}
	}
	if o.ReadItem != nil {
		var err error
		if s.Item, err = o.ReadItem(ctx); err != nil {
			return err
		}
	}
	if err := s.credentials.NeedCommands(ctx, needed, trackers...); err != nil {
		return refusalBeforeSessions{err}
	}
	_, spare := s.toOpen()
	for _, name := range spare {
		if !s.credentials.AsMade(s.Config, name) { // a process that waited asked with the config of before
			s.without(name, errors.New("its address, its protocol or its credential's source is not what it was when this ygg started"))
			continue
		}
		if err := s.credentials.Need(ctx, []string{name}); err != nil {
			if ctx.Err() != nil {
				return refusalBeforeSessions{err}
			}
			s.without(name, err)
		}
	}
	return nil
}

// toOpen are the endpoints that this ygg opens, sorted. Those that a step with work left uses are needed: the run is
// refused, or fails, when one cannot be opened. Those that only done steps use are spare: they are opened, as long as the
// choice of the run names them, for a rejection that sends the work back, and the run goes on without one that cannot be.
func (s *Setup) toOpen() (needed, spare []string) {
	for _, name := range s.Endpoints() {
		switch uses := func(st Step) bool { return st.Endpoint == name && !s.done[st.Name] }; {
		case slices.ContainsFunc(s.Steps, uses):
			needed = append(needed, name)
		case s.serve.names(name) && s.unopened[name] == nil:
			spare = append(spare, name)
		}
	}
	return needed, spare
}

// without keeps why the spare endpoint name is not opened.
func (s *Setup) without(name string, why error) {
	if s.unopened == nil {
		s.unopened = map[string]error{}
	}
	s.unopened[name] = why
}

// Paid says whether the sessions of st cost money by use, so that the dollar caps count them.
func (s *Setup) Paid(st Step) bool { return s.Config.Endpoints[st.Endpoint].Paid }

// Endpoints are the endpoints that serve the run, sorted.
func (s *Setup) Endpoints() []string {
	used := map[string]bool{}
	for _, st := range s.Steps {
		if st.Endpoint != "" {
			used[st.Endpoint] = true
		}
	}
	return slices.Sorted(maps.Keys(used))
}

// EndpointsWith are the endpoints that ygg must open when the run goes on from st with the config f, sorted: of those that
// it recorded, the ones that a step with work left uses. It goes on without any other.
func (s *Setup) EndpointsWith(f *schema.Factory, cfgPath string, st *State) ([]string, error) {
	steps, err := choose(f, cfgPath, s.graphName(), s.Graph)
	if err != nil {
		return nil, err
	}
	was := goesOnFrom(st, s.Graph, st.CommandProject)
	if err := placeSteps(f, cfgPath, s.graphName(), nil, was, steps); err != nil {
		return nil, err
	}
	needed, _ := (&Setup{Steps: steps, done: doneSteps(s.Graph, st, false)}).toOpen()
	return needed, nil
}

// TrackerOf is the tracker entry of f whose token a run of the project with key needs: the first that matches, as
// backlog.Resolve takes it.
func TrackerOf(f *schema.Factory, key string) []schema.FactoryTracker {
	if i := slices.IndexFunc(f.Trackers, func(t schema.FactoryTracker) bool { return t.Project == key }); i >= 0 {
		return f.Trackers[i : i+1]
	}
	return nil
}

// ReadyCredentials asks for the credentials of run id as Open would, or as OpenForRetry when goesOn, and writes
// nothing: for a command that takes a run over from the process that waits for it, which it ends only once it has them.
// Every refusal is returned. The setup is nil for a run that Open refuses as it stands. h replaces parts, for tests.
func ReadyCredentials(ctx context.Context, project, id string, goesOn bool, h Hooks, opts ...OpenOption) (*Setup, error) {
	var opened openOptions
	for _, opt := range opts {
		opt(&opened)
	}
	project, err := filepath.Abs(project)
	if err != nil {
		return nil, err
	}
	s, err := LoadState(Dir(project, id))
	if err != nil {
		return nil, err
	}
	if s.Outputs == nil || s.Status == StatusDone && !goesOn {
		return nil, nil // Open refuses it, and it asks for nothing
	}
	setup, err := prepareResumed(ctx, project, Dir(project, id), s, s.Mode, h, opened, false, goesOn)
	if err != nil {
		return nil, err
	}
	if setup.ownsHolder {
		setup.credentials.Close()
	}
	return setup, nil
}

// refusalBeforeSessions is the refusal of Prepare's checks of the places, the gateway and the credentials, which
// CheckCredentials tells from every other: a command makes them before it does anything for the run.
type refusalBeforeSessions struct{ error }

func (r refusalBeforeSessions) Unwrap() error { return r.error }

// prepareBudget says where the spend journal is, and the retry policy. The journal's folder is made
// at the first session, not here: Prepare writes nothing.
func (s *Setup) prepareBudget(h Hooks) error {
	var err error
	if s.Journal, err = BudgetJournal(s.Config, h.Now); err != nil {
		return fmt.Errorf("%s: %w", s.ConfigPath, err)
	}
	s.Backoff, s.Sleep = jormungandr.DefaultBackoff, h.Sleep
	if h.Backoff != nil {
		s.Backoff = *h.Backoff
	}
	return nil
}

// BudgetJournal returns the spend journal of a config: the folder it names, or the operator's state
// folder. now is the clock of a test; nil is the real one.
func BudgetJournal(cfg *schema.Factory, now func() time.Time) (*budget.Journal, error) {
	dir := cfg.Budget.Journal
	if dir == "" {
		var err error
		if dir, err = budget.DefaultDir(os.Getenv, os.UserHomeDir); err != nil {
			return nil, err
		}
	}
	return &budget.Journal{Dir: dir, Now: now}, nil
}

// findProject places the project in the instance tree: Odin runs on nothing outside it, because a
// resume resets leaves (spec §4.3).
func (s *Setup) findProject(ctx context.Context, project string) error {
	var err error
	if s.Root, s.ProjectPath, err = tree.FindRoot(ctx, project); err != nil {
		return err
	}
	nodes, err := tree.Resolve(ctx, s.Root, s.ProjectPath)
	if err != nil {
		return err
	}
	s.Project = nodes[len(nodes)-1]
	if s.Project.Kind != schema.ChildUmbrella {
		return fmt.Errorf("%s is a leaf; --project names a project umbrella", project)
	}
	s.Repos["."] = s.Project
	return s.findBelow(ctx)
}

// olderRun is what a person does with a run that an older ygg started.
const olderRun = "finish it with the ygg program from before your last build, or start a new run. " +
	"Do not run ygg library pin for it: that does not change this run."

// maybeOlder reports whether a ygg older than own may have started the run that recorded names (version.Factory). The
// order of two builds is not known, so each other build counts, and so does one with no commit or with changes.
func maybeOlder(recorded, own string) bool {
	return recorded != own || strings.Contains(own, "unknown") || strings.Contains(own, "+dirty")
}

// checkCreates refuses a graph that creates repositories with no spec stage before that, since a run creates only what its
// spec names. It also refuses one that creates none in a project that has none: the run would come to init only after its
// spec was written, and end there. This ygg starts no such run, so one of another build is an older ygg's.
func (s *Setup) checkCreates() error {
	inits, creates := false, false
	for i, n := range s.Graph.Nodes {
		if n.Kind != schema.KindInit {
			continue
		}
		inits, creates = true, creates || n.Creates
		if n.Creates && !slices.ContainsFunc(s.Graph.Nodes[:i], func(m schema.Node) bool { return schema.Contract(m.Output) == schema.ContractSpec }) {
			return errors.New("the graph " + s.graphName() + " creates repositories, and no stage before that writes a spec that names them: add one, or run a graph such as voluspa/software")
		}
	}
	if !inits || creates || len(s.projectLeaves()) > 0 || len(s.Create) > 0 {
		return nil
	}
	if s.older {
		return errors.New("this run started with an older ygg. Nothing is lost: " + olderRun)
	}
	return errors.New(s.NoNewRepository("the project " + s.Project.Dir + " has none"))
}

// MaybeOlder reports whether an older ygg may have started the run, which is taken up again.
func (s *Setup) MaybeOlder() bool { return s.older }

// graphName is the run's graph as a person names it: <library>/<graph>, or the graph pack's name.
func (s *Setup) graphName() string { return cmp.Or(s.graphRef, s.GraphPack.Name) }

// NoNewRepository tells a person that the run's graph creates no repository though why, a clause, asks for one, and what
// to do. An older ygg may have started a run that is taken up, and its graph could not say that it creates them.
func (s *Setup) NoNewRepository(why string) string {
	text := "the graph " + s.graphName() + " changes existing software, so it creates no repository, and " + why +
		". To build new software, run a graph such as voluspa/software."
	if lib, _, ok := strings.Cut(s.graphRef, "/"); ok && !s.localLibs {
		text += " If this is one already, its library is older than this ygg: run " + shell.Line("ygg", "library", "pin", lib) + "."
	}
	if s.older {
		text = "If this run started with an older ygg, nothing is lost: " + olderRun + " If not, " + text
	}
	return text
}

// checkNode checks that node n can run in this project: its repo, its prompt, its checks.
func (s *Setup) checkNode(ctx context.Context, graphPath string, n schema.Node) error {
	if !worksInRepo(n) {
		switch n.Kind {
		case schema.KindGrade:
			return checkGrade(graphPath, n, s.Config, s.ConfigPath)
		case schema.KindForeach, schema.KindFanout:
			return s.checkBody(graphPath, n)
		case schema.KindAgent: // a scratch agent
			return checkPrompt(graphPath, n.ID, s.GraphPack, n.Prompt)
		}
		return nil
	}
	if err := checkRepoNamed(graphPath, n); err != nil {
		return err
	}
	if _, ok := s.Repos[n.Repo]; !ok && !slices.Contains(s.Create, n.Repo) {
		nodes, err := tree.Resolve(ctx, s.Root, filepath.Join(s.ProjectPath, n.Repo))
		switch _, creatable := s.GraphPack.Pack.Leaves[n.Repo]; {
		case err == nil:
			s.Repos[n.Repo] = nodes[len(nodes)-1]
		case creatable:
			s.Create = append(s.Create, n.Repo)
		default:
			return fmt.Errorf("%s: node %s works in %s, which the project lacks and the realm doesn't create: %w", graphPath, n.ID, n.Repo, err)
		}
	}
	if n.Kind != schema.KindExec && !s.isLeaf(n.Repo) {
		return fmt.Errorf("%s: node %s works in %s, which is an umbrella; agents, merges and pointer moves work in a leaf (spec §3.3)", graphPath, n.ID, n.Repo)
	}
	if len(n.Checks) > 0 {
		rl, err := s.NodeRealm(n)
		if err != nil {
			return fmt.Errorf("%s: node %s: %w", graphPath, n.ID, err)
		}
		creates := slices.Contains(s.Create, n.Repo)
		for _, c := range n.Checks {
			_, ok := rl.Pack.Checks[c]
			if !ok && creates && rl.Pack.Leaf != nil && rl.Pack.Leaf.Standalone != nil {
				_, ok = rl.Pack.Standalone().Checks[c] // the run creates the leaf: its consumes is not known yet
			}
			if !ok {
				return fmt.Errorf("%s: node %s runs check %s, which the realm %s doesn't define", graphPath, n.ID, c, rl.Name)
			}
		}
	}
	if n.Kind != schema.KindAgent && n.Kind != schema.KindLoop {
		return nil
	}
	if err := checkPrompt(graphPath, n.ID, s.GraphPack, n.Prompt); err != nil {
		return err
	}
	for _, rv := range n.Reviewers {
		if err := checkPrompt(graphPath, n.SessionKey(rv), s.GraphPack, rv.Prompt); err != nil {
			return err
		}
	}
	return nil
}

// UIDesignFolders are the folders of the project that the publish nodes of a UI design publish into, their to,
// sorted: each holds its designs under 2-engineering/ui. nodes is every node of a graph.
func UIDesignFolders(nodes []schema.Node) []string {
	var out []string
	for _, n := range nodes {
		if n.Kind == schema.KindPublish && slices.ContainsFunc(nodes, func(m schema.Node) bool { return m.ID == n.From && schema.Contract(m.Output) == schema.ContractUI }) {
			out = append(out, path.Clean(n.To))
		}
	}
	return sortedUnique(out)
}

// checkEarlierUI refuses a graph that declares earlier_ui and publishes no UI design: the folder of that publication
// is where the record of the earlier designs is (change screen-model, spec §4.2), so there would be none to read.
func checkEarlierUI(graphPath string, nodes []schema.Node) error {
	i := slices.IndexFunc(nodes, func(n schema.Node) bool { return slices.Contains(n.Input, schema.SourceEarlierUI) })
	if i < 0 || len(UIDesignFolders(nodes)) > 0 {
		return nil
	}
	return fmt.Errorf("%s: node %s declares earlier_ui, and no publish node of the graph publishes a UI design (ygg.ui/v1), whose folder says where the earlier designs are", graphPath, nodes[i].ID)
}

// ownView reports whether a contract's documents are their own view, which Odin publishes as their bytes: the binding
// contract's OpenAPI document and the scenarios' feature files.
func ownView(c schema.Contract) bool { return c == schema.ContractAPI || c == schema.ContractScenarios }

// checkPublish refuses a publish node that could only fail, before anything runs: one whose source declares no
// output, or one with no view (Odin publishes an output's JSON and the view it renders from it, change
// typed-boundaries); and one whose source takes no rejection, which it is given when a person approves its run again
// after the secret scan stops the publish, or after the source's output is blocked (ruling R43). It refuses a tasks
// node whose plan node takes no rejection too: a blocked plan is sent back to it with a person's note (R44); an
// agent whose output is a spec that does not take the decisions and a refusal: Odin checks that the spec cites every
// owner decision, and sends it back with the ids it misses (typed-T19); and a loop, or a reviewer of one, that takes no
// rejection: a person's rejection of the loop's escalation goes to its implementer, or to the reviewer whose block it
// answers (R52). before holds the nodes before nodes, by id.
func checkPublish(graphPath string, nodes []schema.Node, before map[string]schema.Node) error {
	for _, n := range nodes {
		if n.Kind == schema.KindPublish {
			from, ok := before[n.From]
			switch {
			case !ok || from.Output == "":
				return fmt.Errorf("%s: node %s: publish names %s, which declares no output", graphPath, n.ID, n.From)
			case !views.Has(schema.Contract(from.Output)) && !ownView(schema.Contract(from.Output)):
				return fmt.Errorf("%s: node %s: publish has no view for %s", graphPath, n.ID, from.Output)
			case !takesRejection(from):
				return fmt.Errorf("%s: node %s: when the secret scan stops it, publish runs %s again with the finding as its rejection, so %s must declare the input rejection",
					graphPath, n.ID, n.From, n.From)
			}
		}
		if n.Kind == schema.KindTasks {
			// An unknown from is the graph check's to refuse (gungnir CheckTypes).
			if from, ok := before[n.From]; ok && !slices.Contains(from.Input, schema.SourceRejection) {
				return fmt.Errorf("%s: node %s: tasks reads %s, which must declare rejection: a blocked plan is sent back to it with a person's note",
					graphPath, n.ID, n.From)
			}
		}
		if n.Kind == schema.KindAgent && schema.Contract(n.Output) == schema.ContractSpec &&
			(!slices.Contains(n.Input, schema.SourceDecisions) || !slices.Contains(n.Input, schema.SourceRefusal)) {
			return fmt.Errorf("%s: node %s: Odin checks that the spec cites every owner decision, and sends it back with the ids it misses, "+
				"so %s must declare the inputs decisions and refusal", graphPath, n.ID, n.ID)
		}
		if slices.Contains(n.Input, schema.SourceDesignInput) && (n.Kind != schema.KindAgent || !n.Scratch) ||
			slices.ContainsFunc(n.Reviewers, func(rv schema.Reviewer) bool { return slices.Contains(rv.Input, schema.SourceDesignInput) }) {
			return fmt.Errorf("%s: node %s: design_input is a scratch agent's input; a session in a UI leaf reads the leaf's own copy at design/", graphPath, n.ID)
		}
		if slices.Contains(n.Input, schema.SourceEarlierUI) && (n.Kind != schema.KindAgent || !n.Scratch) ||
			slices.ContainsFunc(n.Reviewers, func(rv schema.Reviewer) bool { return slices.Contains(rv.Input, schema.SourceEarlierUI) }) {
			return fmt.Errorf("%s: node %s: earlier_ui is a scratch agent's input", graphPath, n.ID)
		}
		if schema.Contract(n.Output) == schema.ContractUI && !readsDesignInput(n) {
			return fmt.Errorf("%s: node %s: Odin checks a UI design against the run's design input, so %s must be a scratch agent that declares the input design_input",
				graphPath, n.ID, n.ID)
		}
		if n.Kind == schema.KindLoop {
			if !slices.Contains(n.Input, schema.SourceRejection) {
				return fmt.Errorf("%s: node %s: a loop must declare rejection: a person's rejection of its escalation is sent to its implementer", graphPath, n.ID)
			}
			for _, rv := range n.Reviewers {
				if !slices.Contains(rv.Input, schema.SourceRejection) {
					return fmt.Errorf("%s: node %s: reviewer %s must declare rejection: a person's answer to its block is sent to it", graphPath, n.ID, rv.ID)
				}
			}
		}
		if err := checkPublish(graphPath, n.Body, maps.Clone(before)); err != nil {
			return err
		}
		before[n.ID] = n
	}
	return nil
}

// takesRejection reports whether node n takes a rejection: it declares the input, or it is a fanout whose body, the
// session that is asked again, does (change ui-design-per-screen).
func takesRejection(n schema.Node) bool {
	if n.Kind == schema.KindFanout {
		return len(n.Body) == 1 && slices.Contains(n.Body[0].Input, schema.SourceRejection)
	}
	return slices.Contains(n.Input, schema.SourceRejection)
}

// readsDesignInput reports whether node n, which gives a UI design, reads the design input that Odin checks it against:
// a scratch agent that declares it, or a fanout (change ui-design-per-screen) whose body, the session that designs one
// screen, is such an agent.
func readsDesignInput(n schema.Node) bool {
	if n.Kind == schema.KindFanout {
		return len(n.Body) == 1 && readsDesignInput(schema.Node{Kind: n.Body[0].Kind, Scratch: n.Body[0].Scratch, Input: n.Body[0].Input})
	}
	return n.Kind == schema.KindAgent && n.Scratch && slices.Contains(n.Input, schema.SourceDesignInput)
}

// checkBody checks the prompts of a foreach node's body, which run in leaves the project decides later: a reviewer's
// prompt must be in the graph pack, and the prompt and checks of a leaf's loop come from the realm of the leaf, where
// Expand finds them.
func (s *Setup) checkBody(graphPath string, fe schema.Node) error {
	for _, n := range fe.Body {
		if n.Kind == schema.KindAgent {
			if err := checkPrompt(graphPath, n.ID, s.GraphPack, n.Prompt); err != nil {
				return err
			}
		}
		for _, rv := range n.Reviewers {
			if err := checkPrompt(graphPath, bodySessionKey(fe, n, rv), s.GraphPack, rv.Prompt); err != nil {
				return err
			}
		}
	}
	return nil
}

// Step is the step of the run's graph with that name.
func (s *Setup) Step(name string) (Step, bool) {
	i := slices.IndexFunc(s.Steps, func(st Step) bool { return st.Name == name })
	if i < 0 {
		return Step{}, false
	}
	return s.Steps[i], true
}

// checkGraphPin checks the graph the run was given against the project's graph pin, by name or by path,
// name and version, before any realm is collected or anything is created. A project that pins no graph
// is pinned by its first run when the graph was named in the store (byName); a graph given as a path is a
// checkout being worked on, and pins nothing.
func (s *Setup) checkGraphPin(byName bool) error {
	u := s.Project.Umbrella
	if u == nil {
		return nil
	}
	if s.process {
		return refuseGraphPin(u, s.Project.Dir, s.GraphPack.Name)
	}
	if err := refusePack(u, s.Project.Dir, s.GraphPack); err != nil {
		return err
	}
	s.PinGraph = u.Graph == "" && byName
	return nil
}

// refusePack refuses a graph pack in a project that pins libraries, or another graph pack.
func refusePack(u *schema.Umbrella, project string, pack *realm.Realm) error {
	if u == nil {
		return nil
	}
	if len(u.Libraries) > 0 {
		return fmt.Errorf("the project pins the libraries %s (%s): it is built with libraries, so the graph pack %s is refused; run --graph <library>/<graph>",
			pinList(u.Libraries), filepath.Join(project, schema.UmbrellaFile), pack.Name)
	}
	if u.Graph != "" && (u.Graph != pack.Name || u.GraphVersion != pack.Version) {
		return fmt.Errorf("the project is built with the graph %s %s, not %s %s: a run uses the graph its project pins (%s)",
			u.Graph, u.GraphVersion, pack.Name, pack.Version, filepath.Join(project, schema.UmbrellaFile))
	}
	return nil
}

// loadRealm finds a realm by name: one the run has already loaded, the folder a resumed run recorded,
// or the realm store.
func (s *Setup) loadRealm(name string) (*realm.Realm, error) {
	if s.Realms != nil {
		if r := s.Realms.Realms[name]; r != nil {
			return r, nil
		}
	}
	if dir, ok := s.recorded[name]; ok {
		return s.loadRecorded(name, dir)
	}
	if s.store == nil {
		return nil, errors.New("factory.yaml has no realms section to find it in")
	}
	dir, err := s.store.Find(name)
	if err != nil {
		return nil, err
	}
	return realm.Load(dir)
}

// loadRecorded loads a realm that the run recorded: its own copy, or the folder dir when it has none yet.
func (s *Setup) loadRecorded(name, dir string) (*realm.Realm, error) {
	if path, err := keptPath(s.kept, filepath.Join(keptRealms, name)); err != nil {
		return nil, err
	} else if path != "" {
		return realm.LoadPlain(path)
	}
	return realm.Load(dir)
}

// collectRealms loads the realms of the run: one for each realm the project's pins and extra name, and
// the graph pack when it holds a recipe. The pins must agree with each other and with what the realm store holds (change
// realm-leaf-naming), so a mismatch stops the run before anything is created or started. It also returns the
// runtime realm, the one a pin with Where schema.RuntimeWhere names (extra's before the project's), or nil;
// a runtime pin that names a build realm is refused.
func (s *Setup) collectRealms(extra []schema.Pin) (*realm.Set, *realm.Realm, error) {
	var have []*realm.Realm
	if s.GraphPack.Pack.HoldsRecipe() {
		have = append(have, s.GraphPack)
	}
	pins, err := s.keptPins()
	if err != nil {
		return nil, nil, err
	}
	pins = append(pins, extra...)
	set, err := realm.Collect(have, pins, s.loadRealm)
	if err != nil {
		return nil, nil, err
	}
	// A resumed run keeps every realm it recorded, whether or not the project pins it yet: init loads a
	// realm, and may stop before it has created the leaf that pins it.
	for name, dir := range s.recorded {
		if set.Realms[name] == nil {
			x, err := s.loadRecorded(name, dir)
			if err != nil {
				return nil, nil, err
			}
			set.Realms[name] = x
		}
	}
	var runtime *realm.Realm
	for _, p := range slices.Backward(pins) {
		if p.Where == schema.RuntimeWhere {
			runtime = set.Realms[p.Realm]
			break
		}
	}
	for _, u := range s.below {
		if p, ok := u.node.Umbrella.RuntimePin(); ok && set.Realms[p.Realm].Pack.Leaf != nil {
			return nil, nil, fmt.Errorf("the runtime realm of %s would be %s %s, which is a build realm (its pack.yaml names leaf): pin a realm whose pack names provides under runtime in %s",
				u.at, p.Realm, p.Version, filepath.Join(u.node.Dir, schema.UmbrellaFile))
		}
	}
	if runtime != nil && runtime.Pack.Leaf != nil {
		return nil, nil, fmt.Errorf("the project's runtime realm would be %s %s, which is a build realm (its pack.yaml names leaf): a runtime realm provides services and no leaf; pin a realm whose pack names provides",
			runtime.Name, runtime.Version)
	}
	return set, runtime, nil
}

// keptPins are the pins of the project, for a run that keeps its realms. It refuses a run whose project pins another version of a realm by
// now, and says how it goes on. A run that runs no stage any more keeps its own.
func (s *Setup) keptPins() ([]schema.Pin, error) {
	pins := s.projectPins()
	for i, p := range s.treePins() { // in the same order
		dir, ok := s.recorded[p.Realm]
		if !ok {
			continue
		}
		path, err := keptPath(s.kept, filepath.Join(keptRealms, p.Realm))
		if err != nil {
			return nil, err
		}
		if path == "" {
			continue // the run reads dir, and Collect compares that
		}
		x, err := schema.LoadPack(path)
		if err != nil {
			return nil, err
		}
		if s.over {
			pins[i].Version = x.Version
		} else if x.Version != p.Version {
			return nil, fmt.Errorf("this run keeps %s %s, which it took from %s, and the project now pins %s for %s (%s). %s", p.Realm, x.Version, dir, p.Version, p.Where,
				filepath.Join(s.Project.Dir, p.file), newRun{}.wayOut("Pin "+x.Version+" there again", ""))
		}
	}
	return pins, nil
}

// PlanRealms loads and checks the realms that extra pins would add to the run, as AddRealms does, and
// changes nothing: a caller can look at the realms before it commits the run to them. It also returns the
// runtime realm the run would have: the one a runtime pin of extra names, else the project's, or nil.
func (r *Run) PlanRealms(extra []schema.Pin) (*realm.Set, *realm.Realm, error) {
	return r.Setup.collectRealms(extra)
}

// AddRealms loads the realms that extra pins name and the run doesn't have yet, after checking that
// every pin of the project, the old and the new, agrees. The spec stage names the product's leaves and
// their realms, and the project's runtime realm, and init is where they join the run. Each new realm is
// recorded in run.json and the ledger.
func (r *Run) AddRealms(extra []schema.Pin) error {
	set, runtime, err := r.Setup.collectRealms(extra)
	if err != nil {
		return err
	}
	for _, name := range set.Names() {
		if _, had := r.Setup.Realms.Realms[name]; had {
			continue
		}
		x := set.Realms[name]
		if r.State.Realms == nil {
			r.State.Realms = map[string]RealmRecord{}
		}
		r.State.Realms[name] = RealmRecord{Version: x.Version, Dir: x.Dir, SHA256: x.Hash}
		if err := r.Log(gungnir.Event{Name: gungnir.EventRealmLoaded, Realm: x.Name, RealmVersion: x.Version, Note: "sha256:" + x.Hash}); err != nil {
			return err
		}
	}
	r.Setup.Realms, r.Setup.Runtime = set, runtime
	if err := r.Save(); err != nil {
		return err
	}
	if err := r.keep(); err != nil {
		return err
	}
	return r.Save()
}

// RealmOf returns the realm that provides the leaf at repo: the one the leaf pins, or the graph pack when
// the leaf pins none and the pack holds a recipe. Any other leaf with no pin is an error: every leaf of a
// project pins its realm.
func (s *Setup) RealmOf(repo string) (*realm.Realm, error) {
	_, _, c, listed := s.UmbrellaOf(repo)
	if c.Realm != "" {
		if r := s.Realms.Realms[c.Realm]; r != nil {
			return r.ForLeaf(c.Consumes), nil
		}
		return nil, fmt.Errorf("the realm %s, which the leaf %s pins, is not loaded", c.Realm, repo)
	}
	if s.GraphPack.Pack.HoldsRecipe() {
		if listed {
			return s.GraphPack.ForLeaf(c.Consumes), nil
		}
		return s.GraphPack, nil
	}
	return nil, fmt.Errorf("the leaf %s pins no realm; every leaf of a project pins its realm (realm and realm_version in %s)", repo, schema.UmbrellaFile)
}

// NodeRealm returns the realm of node n: the one it names (a task's loop names the realm of its leaf),
// else the realm of its repo.
func (s *Setup) NodeRealm(n schema.Node) (*realm.Realm, error) {
	if n.Realm == "" {
		return s.RealmOf(n.Repo)
	}
	if r := s.Realms.Realms[n.Realm]; r != nil {
		if _, _, c, ok := s.UmbrellaOf(n.Repo); ok {
			return r.ForLeaf(c.Consumes), nil
		}
		return r, nil
	}
	return nil, fmt.Errorf("node %s names the realm %s, which is not loaded", n.ID, n.Realm)
}

// promptFile is the path of a prompt file: in the realm called realmName, or in the graph pack for "". The
// prompts of agent nodes and reviewers are the graph pack's; a task's implementer prompt is its leaf's
// realm's. A realm that is not loaded is an error. It is unexported so a session's prompt is read only through
// Run.ReadPrompt, which checks it against the hash the run kept (ruling R56).
func (s *Setup) promptFile(realmName, file string) (string, error) {
	if realmName == "" {
		return filepath.Join(s.GraphPack.Dir, file), nil
	}
	if r := s.Realms.Realms[realmName]; r != nil {
		return filepath.Join(r.Dir, file), nil
	}
	return "", fmt.Errorf("the realm %s is not loaded", realmName)
}

// isLeaf reports whether repo is a leaf: one the tree records as a leaf, or one Start creates.
func (s *Setup) isLeaf(repo string) bool {
	if n, ok := s.Repos[repo]; ok {
		return n.Kind == schema.ChildLeaf
	}
	return slices.Contains(s.Create, repo)
}

// addLeaf resolves the leaf at repo, a path from the project, and makes it one of the run's repos.
func (s *Setup) addLeaf(ctx context.Context, repo string) error {
	if !filepath.IsLocal(repo) || repo == "." {
		return fmt.Errorf("%q is not a path inside the project", repo)
	}
	if _, ok := s.Repos[repo]; ok {
		return nil
	}
	if !s.lists(repo) {
		return fmt.Errorf("%s is not a leaf of the project", repo)
	}
	nodes, err := tree.Resolve(ctx, s.Root, filepath.Join(s.ProjectPath, repo))
	if err != nil {
		return err
	}
	s.Repos[repo] = nodes[len(nodes)-1]
	if s.Sandbox != nil {
		if _, _, _, err := s.SandboxFor(repo); err != nil {
			delete(s.Repos, repo)
			return err
		}
	}
	return nil
}

// AddLeaf makes the leaf at repo part of the run once the run knows it needs it: a task works in it,
// or init made it. The leaf gets the run's branch and a record in run.json, as a leaf its graph names
// does at the start; a leaf the run already has is left alone.
func (r *Run) AddLeaf(ctx context.Context, repo string) error {
	if err := r.Setup.addLeaf(ctx, repo); err != nil {
		return err
	}
	if _, ok := r.State.Leaves[repo]; ok {
		return nil
	}
	l, err := r.Leaf(repo)
	if err != nil {
		return err
	}
	rec, err := r.startLeaf(ctx, l, repo)
	if err != nil {
		return err
	}
	r.State.Leaves[repo] = rec
	return r.Save()
}

// startLeaf starts the run's branch in the leaf l at repo, from the commit of its main, and returns its record. The record
// is made first: when that fails, the leaf has no branch that would stop the next try.
func (r *Run) startLeaf(ctx context.Context, l *leaf.Leaf, repo string) (LeafRecord, error) {
	base, err := l.Rev(ctx, "main")
	if err != nil {
		return LeafRecord{}, err
	}
	rec, err := r.LeafRecordAt(ctx, repo, base)
	if err != nil {
		return LeafRecord{}, err
	}
	if at, err := l.Rev(ctx, "refs/heads/"+rec.Branch); err == nil && at == base {
		return rec, takeBranch(ctx, l, rec.Branch)
	}
	if _, err := l.StartBranch(ctx, rec.Branch, base); err != nil {
		return LeafRecord{}, err
	}
	return rec, nil
}

// takeBranch checks out the run's own branch, which stands where it started and has no record: a kill came between the
// two. A leaf with uncommitted changes is refused, as when a branch starts.
func takeBranch(ctx context.Context, l *leaf.Leaf, branch string) error {
	if err := l.Guard(); err != nil {
		return err
	}
	if st, err := l.Git(ctx, "status", "--porcelain"); err != nil {
		return err
	} else if st != "" {
		return fmt.Errorf("the leaf %s has uncommitted changes; commit or remove them first:\n%s", l.Dir(), st)
	}
	_, err := l.Git(ctx, "switch", "-q", branch)
	return err
}

// LeafRecordAt is the record of a leaf that joins the run at head: its branch, the realm that provides it and, in a run
// with no design input, the hash of its own design.
func (r *Run) LeafRecordAt(ctx context.Context, repo, head string) (LeafRecord, error) {
	rl, err := r.Setup.RealmOf(repo)
	if err != nil {
		return LeafRecord{}, err
	}
	rec := LeafRecord{Branch: Branch(r.State.ID), Base: head, Checkpoint: head, Realm: rl.Name, RealmVersion: rl.Version}
	if r.State.DesignSHA256 == "" && isWebsite(rl) {
		if rec.DesignSHA256, _, err = ownDesign(ctx, r.Setup.Repos[repo], head); err != nil {
			return LeafRecord{}, fmt.Errorf("%s: its design/ at %s cannot be read: %w", repo, head, err)
		}
	}
	return rec, nil
}

// Leaves returns the paths of the leaves the graph works in, sorted.
func (s *Setup) Leaves() []string {
	var ls []string
	for p, n := range s.Repos {
		if n.Kind == schema.ChildLeaf {
			ls = append(ls, p)
		}
	}
	slices.Sort(ls)
	return ls
}

// Run is an open run: its directory, state, setup, ledger and locks.
type Run struct {
	Project  string
	Operator string // the operator's project, when Project is a copy of it that the run works in; "" is Project
	Dir      string
	State    *State
	Setup    *Setup
	Ledger   *ledger.Ledger
	unlock   func()
	changes  []gungnir.Event // a mode or config switch Open found, not yet in the ledger
	Saved    []string        // one note per leaf whose discarded changes Open saved to a ref, or discarded unsaved, before resetting it
	SetAside []string        // the notes of Saved from the set-aside of a session whose spend the journal couldn't take, for its gate (review I4)
	Gateway  Gateway         // nil for a run with none, and until its first sandbox that can hold a session
	Say      func(string)    // shows one line on the terminal while the run goes on; nil shows none
	sayOnce  sync.Once
	Warn     []string        // what this process could not do and the operator can, each with its next step; the engine's Advance hands them on
	Sandbox  gungnir.Sandbox // runs the leaves' commands; nil when the config has no sandbox section
	Grader   Grader          // runs the hidden suite; nil unless the config has a grader and a sandbox section
	Releaser Releaser        // builds the releases of the export; nil adds none
	nodes    []schema.Node   // the nodes of the run, with foreach nodes expanded; see Nodes
	Starts   []string        // what this process says of each part that it started, which Advance hands on
	Moved    []string        // what Open says of each realm, skill and graph that the run goes on with although its source is another now
	Notes    []string        // what Start says on one line each: a library read at HEAD with changes in its folder, what the run cannot do with a website's design

	gateways   *gateways // those that this process opened, which Close ends
	gatewayErr error     // why they could not be opened
	before     struct {  // BeforeSessions
		sync.Mutex
		done bool
		err  error
	}
}

// Nodes returns the nodes the run walks, in order: the graph's, with each foreach node that has been
// expanded replaced by the nodes of its tasks. Position indexes this list.
func (r *Run) Nodes() []schema.Node {
	if r.nodes == nil {
		r.nodes = r.Setup.Graph.Nodes
	}
	return r.nodes
}

// Expand replaces foreach node id by its task shape for each task of the plan, in the leaf and the realm
// each task names, and every leaf the tasks work in becomes part of the run. Position is not changed: it
// then points at the first node of the first task's shape. The expansion is recorded in run.json, so a
// resume makes the same nodes.
func (r *Run) Expand(ctx context.Context, id string) error {
	s := r.State
	for _, f := range s.Features {
		if err := r.AddLeaf(ctx, f.Layer); err != nil {
			return fmt.Errorf("task %s works in %s: %w", f.ID, f.Layer, err)
		}
	}
	s.Expanded[id] = true
	nodes, err := r.Setup.NodesFor(s)
	if err != nil {
		delete(s.Expanded, id)
		return err
	}
	r.nodes = nodes
	return r.Save()
}

// Unexpand undoes the expansion of every foreach node that comes after the tasks node id in the graph,
// for a walk that goes back to or before that node: it reads the plan again, and the foreach nodes must
// expand against the plan it then reads, not the old one. The nodes up to the first such foreach node
// stay where they are, so a Position at or before id indexes the same node. The caller saves run.json.
func (r *Run) Unexpand(id string) error {
	s := r.State
	after, changed := false, false
	for _, n := range r.Setup.Graph.Nodes {
		if n.ID == id {
			after = true
		} else if after && n.Kind == schema.KindForeach && s.Expanded[n.ID] {
			delete(s.Expanded, n.ID)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	nodes, err := r.Setup.NodesFor(s)
	if err != nil {
		return err
	}
	r.nodes = nodes
	return nil
}

// NodesFor returns the nodes of the run in the state st: the graph's, with each foreach node that st has
// expanded replaced by its task shape once for each task, in the order the tasks are built.
func (s *Setup) NodesFor(st *State) ([]schema.Node, error) {
	var out []schema.Node
	for _, n := range s.Graph.Nodes {
		if n.Kind != schema.KindForeach || !st.Expanded[n.ID] {
			out = append(out, n)
			continue
		}
		fs := make([]schema.Feature, len(st.Features))
		for i, f := range st.Features {
			fs[i] = f.Feature
		}
		ex, err := plan.Expand(n, fs, s.Graph, s.recipeOf)
		if err != nil {
			return nil, err
		}
		out = append(out, ex...)
	}
	return out, nil
}

// initAhead says whether an init node has still to run: any init node of a new run, and, for a resume at
// st, one at or after its position. A resume whose nodes don't expand has none ahead, so the check is
// strict and the later check of run.json reports the cause.
func (s *Setup) initAhead(st *State) bool {
	nodes := s.Graph.Nodes
	pos := 0
	if st != nil {
		var err error
		if nodes, err = s.NodesFor(st); err != nil {
			return false
		}
		pos = max(st.Position, 0)
	}
	for i := pos; i < len(nodes); i++ {
		if nodes[i].Kind == schema.KindInit {
			return true
		}
	}
	return false
}

// recipeOf says what the realm of the leaf at layer offers its tasks.
func (s *Setup) recipeOf(layer string) (plan.Recipe, error) {
	if !s.lists(layer) {
		return plan.Recipe{}, fmt.Errorf("the project has no leaf %s", layer)
	}
	r, err := s.RealmOf(layer)
	if err != nil {
		return plan.Recipe{}, err
	}
	return realmRecipe(r), nil
}

// realmRecipe is what the realm r offers the tasks of its leaves: its name, and its pack's leaf recipe when it
// has one.
func realmRecipe(r *realm.Realm) plan.Recipe {
	rec := plan.Recipe{Realm: r.Name}
	if r.Pack.Leaf != nil {
		rec.Implementer, rec.Checks = r.Pack.Leaf.Implementer, r.Pack.Leaf.Checks
	}
	return rec
}

// Meter returns the budget of this run: its caps against its own usage and the day's journal.
func (r *Run) Meter() *budget.Meter {
	return &budget.Meter{Run: &r.State.Usage, Caps: r.Setup.Config.Budget, USD: r.Setup.Config.PaysPerToken(), Journal: r.Setup.Journal}
}

// Spend counts what a session used, whether or not it succeeded: in the day's journal first, so a
// crash between the two leaves the spend counted twice at worst, and then in the run's usage. The
// caller saves run.json. The spends the journal missed before are written first, in order. A journal
// that can't take the line is a per-day cap that is reached (gungnir.CapJournal), joined with a failed
// save, and the run's usage counts the spend all the same; the entry is kept in run.json as pending,
// saved here, since the caller stops on the cap, and the next Spend or Open writes it (review I4). A
// usage of nothing is not recorded.
func (r *Run) Spend(node string, u gungnir.Usage) error {
	jerr, serr := r.appendPending(r.Save)
	if u != (gungnir.Usage{}) {
		counted := u
		counted.CostFromGateway, counted.BilledEstimated = false, false // an older ygg refuses a journal with a field that it does not know
		e := r.Setup.Journal.Stamp(budget.Entry{Run: r.State.ID, Project: cmp.Or(r.Operator, r.Project), Node: node, Usage: counted})
		// Behind the pending ones, if any are left, so the journal keeps the order.
		waits := len(r.State.PendingSpend) > 0
		if !waits {
			jerr = r.Setup.Journal.Append(e)
		}
		r.State.Usage = r.State.Usage.Add(u)
		if waits || jerr != nil {
			r.State.PendingSpend = append(r.State.PendingSpend, e)
			serr = errors.Join(serr, r.Save())
		}
	}
	return errors.Join(r.journalError(jerr), serr)
}

// appendPending writes the spends the journal missed, oldest first, and drops each from run.json
// once it is written, saving run.json with save. It stops at the first the journal can't take, which
// stays pending: jerr is the journal's error, serr a failed save.
func (r *Run) appendPending(save func() error) (jerr, serr error) {
	for len(r.State.PendingSpend) > 0 {
		e := r.State.PendingSpend[0]
		// The journal may hold it already: the process can stop between the append and the save.
		has, err := r.Setup.Journal.Has(e)
		if err == nil && !has {
			err = r.Setup.Journal.Append(e)
		}
		if err != nil {
			return err, nil
		}
		r.State.PendingSpend = r.State.PendingSpend[1:]
		if err := save(); err != nil {
			return nil, err
		}
	}
	r.State.PendingSpend = nil
	return nil, nil
}

// journalError is a journal that couldn't take a spend: a cap, since the per-day cap can't be kept
// without the day's spend; nil stays nil.
func (r *Run) journalError(err error) error {
	if err == nil {
		return nil
	}
	return &gungnir.CapError{Scope: gungnir.CapDay, Dimension: gungnir.CapJournal, Note: err.Error()}
}

// Branch is the branch a run works on in every leaf.
func Branch(id string) string { return "ygg/" + id }

// RepoDir is the working copy of a repo the graph names.
func (r *Run) RepoDir(repo string) string { return r.Setup.Repos[repo].Dir }

// Leaf returns a leaf the graph works in.
func (r *Run) Leaf(repo string) (*leaf.Leaf, error) { return leaf.Open(r.Setup.Repos[repo]) }

// Home is the HOME of exec nodes: the run's own directory, never a repo, so caches don't end up
// in a commit.
func (r *Run) Home() string { return filepath.Join(r.Dir, "home") }

// LockFile returns the lock file of a repo of the project, in <project>/.factory/locks/.
func (r *Run) LockFile(repo string) string { return LockFile(r.Project, repo) }

// LockFile returns the lock file of a repo of project: the merge gate's for a leaf, the pointer
// move's for an umbrella ("." is the project umbrella).
func LockFile(project, repo string) string {
	name := "project"
	if repo != "." {
		name = "repo-" + filepath.ToSlash(repo)
	}
	return filepath.Join(project, ".factory", "locks", filepath.FromSlash(name)+".lock")
}

// RunsLock returns the lock that one advancing run of project holds. It is not the project
// umbrella's own lock, which a pointer move into the umbrella takes while the run holds this one.
func RunsLock(project string) string { return filepath.Join(project, ".factory", "locks", "runs.lock") }

// ErrProjectBusy means another ygg process is advancing a run of the same project. One run at a
// time walks a project's leaves, which share their working copies.
var ErrProjectBusy = errors.New("another ygg process is advancing a run of this project")

// Log appends e to the ledger, with the run's id. A switch Open found is logged first.
func (r *Run) Log(e gungnir.Event) error {
	if err := r.logChanges(); err != nil {
		return err
	}
	e.Run = r.State.ID
	return r.Ledger.Append(e)
}

// logChanges logs the switches Open found. They wait until the command writes something, so a
// command that is refused leaves run.json and the ledger as they were (exit 2: nothing ran).
func (r *Run) logChanges() error {
	for len(r.changes) > 0 {
		e := r.changes[0]
		e.Run = r.State.ID
		if err := r.Ledger.Append(e); err != nil {
			return err
		}
		r.changes = r.changes[1:]
	}
	return nil
}

// Save records the ledger's head in run.json and writes it, after logging any switch Open found.
func (r *Run) Save() error {
	if err := r.logChanges(); err != nil {
		return err
	}
	r.State.Ledger = r.Ledger.Head()
	r.State.Updated = time.Now().UTC()
	return r.State.Save(r.Dir)
}

// Close ends the run's gateways, closes the ledger and releases the locks. The caller closes it once its sandboxes
// are stopped, since one of them holds the gateways' network, and also when it is interrupted or a panic ends it.
func (r *Run) Close() error {
	var errg error
	if r.gateways != nil {
		if errg = r.gateways.close(); errg != nil {
			r.say("ygg: ending the gateways: " + errg.Error())
		}
		r.gateways, r.Gateway = nil, nil
	}
	if r.Setup != nil && r.Setup.ownsHolder {
		r.Setup.credentials.Close()
	}
	err := errors.Join(errg, r.Ledger.Close())
	r.unlock()
	return err
}

// takeLocks takes the run's lock, then the project's, and returns the function that releases
// both. Neither waits, so the order can't deadlock; run first names the precise conflict.
func takeLocks(project, dir string) (func(), error) {
	releaseRun, err := Lock(dir)
	if err != nil {
		return nil, err
	}
	releaseProject, err := lock.Take(RunsLock(project))
	if err != nil {
		releaseRun()
		if errors.Is(err, lock.ErrHeld) {
			return nil, ErrProjectBusy
		}
		return nil, err
	}
	return func() { releaseProject(); releaseRun() }, nil
}

// Failed is a run that started and then failed before its first node; run.json records why.
type Failed struct {
	ID  string
	Err error
}

func (f *Failed) Error() string { return fmt.Sprintf("run %s failed: %v", f.ID, f.Err) }
func (f *Failed) Unwrap() error { return f.Err }

// Item is the ready tracker item a run starts from. JSON is what ygg backlog get --json prints for it, kept in the
// run's folder as item.json. Title is backlog.Title of the item's title: plain text on one line, "" when nothing in it is
// seen, and cut when the item's is over 500 characters; JSON holds the full one.
type Item struct {
	Key, Title, State, Revision string
	Body                        string
	JSON                        []byte
}

// Warned is a Start or an Open that was refused after it did something that the operator has to hear of, such as
// stopping a sandbox that left a volume: the run that would hand Warn on is not there. It reads as the refusal.
type Warned struct {
	Warn []string
	err  error
}

func (e *Warned) Error() string { return e.err.Error() }
func (e *Warned) Unwrap() error { return e.err }

// warned is err with what r has to say, if it has something and there is an err.
func (r *Run) warned(err error) error {
	if err == nil || len(r.Warn) == 0 {
		return err
	}
	return &Warned{r.Warn, err}
}

// Start prepares a new run, then creates its directory, run.json and first ledger line, creates
// the leaves the project lacks, and starts the run's branch in every leaf. If Prepare refuses, the
// model server can't ready the run's local model, or the run can't be recorded, nothing is left behind.
// A failure after that is a *Failed.
//
// A library graph (spec §3.9) is resolved first, and its process pack written in the new run's folder before Prepare
// reads it; a refusal up to the pins removes that folder too.
func Start(ctx context.Context, o Options) (*Run, error) {
	if o.ID != "" && !ValidID(o.ID) {
		return nil, fmt.Errorf("%q is no run id", o.ID)
	}
	cfg, cfgData, lib, err := libraryRun(o)
	if err != nil {
		return nil, err
	}
	var setup *Setup
	var id string
	if lib {
		if setup, id, err = startProcess(ctx, o, cfg, cfgData); err != nil {
			return nil, err
		}
	} else if setup, err = Prepare(ctx, o); err != nil {
		return nil, err
	}
	project := setup.Project.Dir
	if !lib {
		if id, err = newDir(ctx, setup.Project, o.ID); err != nil {
			return nil, err
		}
	}
	dir := Dir(project, id)
	if err := os.MkdirAll(filepath.Join(dir, "home"), 0o755); err != nil {
		return nil, err
	}
	if setup.Item == nil { // ReadItem gave none
		setup.Item = o.Item
	}
	if it := setup.Item; it != nil {
		if err := os.WriteFile(filepath.Join(dir, "item.json"), it.JSON, 0o644); err != nil { //nolint:gosec // the run's folder is as readable as run.json
			os.RemoveAll(dir)
			return nil, err
		}
		text := itemBrief(it, setup.BriefText, o.Brief != "")
		file := filepath.Join(dir, "brief.md")
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil { //nolint:gosec // the run's folder is as readable as run.json
			os.RemoveAll(dir)
			return nil, err
		}
		setup.Brief, setup.BriefText, setup.BriefSHA256 = file, text, sum([]byte(text))
	}
	r, err := record(project, dir, id, setup)
	if err != nil {
		os.RemoveAll(dir) // the run's own new directory: nothing ran
		return nil, err
	}
	r.State.CommandProject = o.CommandProject
	r.Operator = o.Operator
	r.Notes = setup.notes
	if err := errors.Join(r.keep(), r.Save()); err != nil {
		r.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	if err := r.pinGraph(ctx); err != nil {
		r.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	if err := r.pinLibraries(ctx); err != nil {
		r.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	if err := r.openSandbox(setup.newSandbox); err != nil {
		r.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	r.Releaser = setup.releaser
	if err := r.openGrader(setup.newGrader); err != nil {
		r.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	// The project's copy of the design input, before anything that can leave a run to resume: a resume reads it.
	if setup.Design != nil {
		if err := setup.Design.Write(project, designDir); err != nil {
			r.Close()
			os.RemoveAll(dir)
			return nil, err
		}
	}
	if setup.Resources != nil {
		if err := setup.Resources.Write(project, resourcesDir); err != nil {
			r.Close()
			os.RemoveAll(dir)
			return nil, err
		}
		if err := r.scanResources(ctx); err != nil {
			r.Close()
			os.RemoveAll(dir)
			os.RemoveAll(ResourcesDir(project))
			return nil, r.warned(err)
		}
	}
	if err := r.begin(ctx); err != nil {
		r.State.Status, r.State.Error = StatusFailed, err.Error()
		r.Log(gungnir.Event{Name: gungnir.EventRunFailed, Result: r.State.Error})
		r.Save()
		r.Close()
		return nil, r.warned(&Failed{ID: id, Err: err})
	}
	return r, r.warned(r.Save())
}

// newDir makes the folder of a new run of project, and returns the run's id: id, or a new one for "". A folder that is there is
// another run's, and is refused.
func newDir(ctx context.Context, project tree.Node, id string) (string, error) {
	if err := checkRecordsHere(ctx, project); err != nil {
		return "", err
	}
	if id == "" {
		var err error
		if id, err = NewIDNow(); err != nil {
			return "", err
		}
	}
	dir := Dir(project.Dir, id)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	if err := os.Mkdir(dir, 0o755); errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("the folder of the run %s, %s, is there already", id, dir)
	} else if err != nil {
		return "", err
	}
	return id, nil
}

// pinGraph records the graph pack and its version in the project's umbrella.yaml, in a commit of its own,
// when the project pins none: from then on every run of the project must agree with it. The operator's
// own uncommitted edit of umbrella.yaml is not Odin's to commit.
func (r *Run) pinGraph(ctx context.Context) error {
	s := r.Setup
	if !s.PinGraph {
		return nil
	}
	name, version := s.GraphPack.Name, s.GraphPack.Version
	what := fmt.Sprintf("the graph %s %s", name, version)
	return r.commitUmbrella(ctx, what, "Pin "+what, func(u *schema.Umbrella) { u.Graph, u.GraphVersion = name, version })
}

// commitUmbrella changes the project's umbrella.yaml with change and commits it alone with the message msg, for a pin
// of what: the graph pack (pinGraph) or the libraries (pinLibraries). An umbrella.yaml with changes that are not
// committed is refused before anything is written: the operator's own edit is not Odin's to commit.
func (r *Run) commitUmbrella(ctx context.Context, what, msg string, change func(u *schema.Umbrella)) error {
	return commitUmbrella(ctx, r.Setup.Project, "the run", what, msg, change)
}

// commitUmbrella is the commit of a pin, for the project p: who (the run, ygg library pin) can't pin what while umbrella.yaml
// has changes that are not committed.
func commitUmbrella(ctx context.Context, p tree.Node, who, what, msg string, change func(u *schema.Umbrella)) error {
	if st, err := git.Run(ctx, p.Dir, "status", "--porcelain", "--", schema.UmbrellaFile); err != nil || st != "" {
		msg := fmt.Sprintf("%s has changes that are not committed, so %s can't pin %s in it: commit or discard them first",
			filepath.Join(p.Dir, schema.UmbrellaFile), who, what)
		if err != nil {
			msg += fmt.Sprintf(" (%v)", err)
		}
		return errors.New(msg)
	}
	change(p.Umbrella)
	if err := p.Umbrella.Save(p.Dir); err != nil {
		return err
	}
	if _, err := git.Run(ctx, p.Dir, "add", "--", schema.UmbrellaFile); err != nil {
		return err
	}
	_, err := git.Run(ctx, p.Dir, "commit", "-q", "-m", msg, "--", schema.UmbrellaFile)
	return err
}

// realmNote lists the realms of the run for the ledger's first line: each with its version and the hash
// a resume compares.
func realmNote(set *realm.Set) string {
	var parts []string
	for _, name := range set.Names() {
		r := set.Realms[name]
		parts = append(parts, fmt.Sprintf("%s %s sha256:%s", r.Name, r.Version, r.Hash))
	}
	return "realms: " + strings.Join(parts, "; ")
}

// graphNote is the graph pack's part of the ledger's first line: its name, version and the hash a resume compares.
func graphNote(g *realm.Realm) string {
	return fmt.Sprintf("graph: %s %s sha256:%s", g.Name, g.Version, g.Hash)
}

// record locks the new run and writes its run.json and first ledger line.
func record(project, dir, id string, setup *Setup) (*Run, error) {
	unlock, err := takeLocks(project, dir)
	if err != nil {
		return nil, err
	}
	l, err := ledger.Open(filepath.Join(dir, "ledger.jsonl"), ledger.Anchor{})
	if err != nil {
		unlock()
		return nil, err
	}
	prompts, skillHashes, err := fingerprints(setup)
	if err != nil {
		l.Close()
		unlock()
		return nil, err
	}
	ends, trouble := setup.endpointRecords(true, nil)
	if trouble != "" {
		setup.notes = append(setup.notes, trouble)
	}
	now := time.Now().UTC()
	r := &Run{Project: project, Dir: dir, Setup: setup, Ledger: l, unlock: unlock, State: &State{
		ID: id, Status: StatusRunning, Mode: setup.Mode,
		Graph: setup.GraphPack.Name, GraphVersion: setup.GraphPack.Version, GraphDir: setup.GraphPack.Dir, GraphPackSHA256: setup.GraphPack.Hash,
		Realms: realmRecords(setup), GraphNamed: &setup.graphNamed, LocalLibraries: setup.localDirs, Set: setup.set, GraphSHA256: setup.GraphSHA256, ProcessSHA256: setup.procSHA256, Fingerprint: setup.fingerprint,
		Factory:    version.Factory(),
		ConfigPath: setup.ConfigPath, ConfigSHA256: setup.ConfigSHA256,
		Brief: setup.Brief, BriefSHA256: setup.BriefSHA256, Roles: rolesOf(setup.Steps), Steps: setup.stepRecords(), Serve: setup.serve, Endpoints: ends, SinceEndpoints: true, Skills: setup.Skills, PromptSHA256: prompts, SkillSHA256: skillHashes,
		Root: setup.Root, ProjectPath: setup.ProjectPath, Leaves: map[string]LeafRecord{},
		Attempts: map[string]int{}, Reasons: map[string]string{}, Rulings: map[string]string{}, ReasonsGiven: map[string]int{}, RulingsGiven: map[string]int{}, Summaries: map[string]string{},
		Waived: map[string]bool{}, GuardWaived: map[string]bool{}, GuardShown: map[string]string{}, Judged: map[string]string{}, Warned: map[string]bool{}, Loops: map[string]*LoopRecord{}, Expanded: map[string]bool{}, NewLeaves: map[string]bool{}, Returns: map[string]int{}, Refusals: map[string]string{}, Outputs: map[string]OutputRef{}, Created: now, Updated: now,
	}}
	if setup.Item == nil {
		r.State.Reference = startReference(setup)
	}
	started := gungnir.Event{Name: gungnir.EventRunStarted, Mode: setup.Mode, ConfigHash: setup.ConfigSHA256, FactoryVersion: r.State.Factory,
		Note: graphNote(setup.GraphPack) + "; " + realmNote(setup.Realms)}
	if setup.Design != nil {
		r.State.DesignSHA256 = setup.Design.SHA256
		started.Note += "; design: sha256:" + setup.Design.SHA256
	}
	if setup.Resources != nil {
		r.State.ResourcesSHA256 = setup.Resources.SHA256
	}
	if it := setup.Item; it != nil {
		r.State.Reference, r.State.Title = it.Key, it.Title
		r.State.Item, r.State.ItemSHA256, r.State.ItemRevision, r.State.ItemState = it.Key, sum(it.JSON), it.Revision, it.State
		started.Note += "; item: " + it.Key + " sha256:" + r.State.ItemSHA256
	}
	if err := r.Log(started); err != nil {
		r.Close()
		return nil, err
	}
	if err := r.Save(); err != nil {
		r.Close()
		return nil, err
	}
	return r, nil
}

// realmRecords is what run.json keeps of each realm of the run, so a resume loads the same folders and
// can tell none of them changed.
func realmRecords(setup *Setup) map[string]RealmRecord {
	out := map[string]RealmRecord{}
	for _, name := range setup.Realms.Names() {
		r := setup.Realms.Realms[name]
		out[name] = RealmRecord{Version: r.Version, Dir: r.Dir, SHA256: r.Hash}
	}
	return out
}

// stepRecords is what run.json keeps of each step.
func (s *Setup) stepRecords() map[string]StepRecord {
	out := map[string]StepRecord{}
	for _, st := range s.Steps {
		out[st.Name] = StepRecord{Role: st.Role, StepChoice: st.view(s.Config), Context: st.Place.Context, Output: st.Place.Output,
			Private: s.Config.Endpoints[st.Endpoint].Private, Remarks: st.remarks()}
	}
	return out
}

// chose is what chose the places of the run: --serve (given), else what did when the run started, else the config's serve.
func (g *goingOn) chose(f *schema.Factory, cfgPath string, given *schema.Serve) *ServeRecord {
	if g != nil && given == nil && g.steps != nil {
		return g.serve
	}
	return serveRecord(f, cfgPath, given)
}

// names says whether the choice names the endpoint. One that nobody made leaves each step to the one that serves it.
func (r *ServeRecord) names(endpoint string) bool {
	return r == nil || slices.Contains(r.Default, endpoint) || slices.Contains(slices.Collect(maps.Values(r.Steps)), endpoint)
}

// serveRecord is what run.json keeps of given, which is --serve, or else of the serve of the config.
func serveRecord(f *schema.Factory, cfgPath string, given *schema.Serve) *ServeRecord {
	switch {
	case given != nil:
		return &ServeRecord{By: "--serve", Default: given.Default, Steps: given.Steps}
	case f.Serve != nil:
		return &ServeRecord{By: cfgPath, Default: f.Serve.Default, Steps: f.Serve.Steps}
	}
	return nil
}

// rolesOf is the agent and the model of each role. A role whose steps have not the same ones is left out: State.Steps has
// them.
func rolesOf(steps []Step) map[string]RoleRecord {
	roles, differ := map[string]RoleRecord{}, map[string]bool{}
	for _, st := range steps {
		rec := RoleRecord{Agent: st.Choice.Agent, Model: st.Choice.Model}
		if was, ok := roles[st.Role]; ok && was != rec {
			differ[st.Role] = true
		}
		roles[st.Role] = rec
	}
	maps.DeleteFunc(roles, func(role string, _ RoleRecord) bool { return differ[role] })
	return roles
}

// begin creates the leaves the project lacks and starts the run's branch in every leaf that has no
// record yet. Start runs it, and Open again, so a run whose start failed resumes once the cause is
// fixed.
func (r *Run) begin(ctx context.Context) error {
	s := r.Setup
	for _, p := range s.Create {
		if err := r.createLeaf(ctx, p); err != nil {
			return err
		}
	}
	for _, p := range s.Leaves() {
		if _, ok := r.State.Leaves[p]; ok {
			continue // started already: a resume of a run whose start failed after this leaf
		}
		l, err := r.Leaf(p)
		if err != nil {
			return err
		}
		rec, err := r.startLeaf(ctx, l, p)
		if err != nil {
			return err
		}
		r.State.Leaves[p] = rec
		if err := r.Save(); err != nil { // a stop at the next leaf must not lose that this one has its branch
			return err
		}
	}
	return nil
}

// createLeaf creates leaf p in the project through the remote, from the template of the graph pack's recipe (spec
// §4.1; change remote-creates-repos).
func (r *Run) createLeaf(ctx context.Context, p string) error {
	s := r.Setup
	pl := s.GraphPack.Pack.Leaves[p]
	files := map[string][]byte{}
	for _, f := range pl.FirstCommit {
		b, err := os.ReadFile(filepath.Join(s.GraphPack.Dir, pl.Template, f))
		if err != nil {
			return err
		}
		files[f] = b
	}
	repo := gungnir.Repo{Owner: s.Project.Owner, Name: filepath.Base(p), Visibility: s.Project.Visibility,
		Description: pl.Description, Path: p, Files: files}
	rem := remote.NewLocal(s.Project)
	if err := rem.Create(ctx, repo); err != nil {
		return err
	}
	nodes, err := tree.Resolve(ctx, s.Root, filepath.Join(s.ProjectPath, p))
	if err != nil {
		return err
	}
	s.Repos[p] = nodes[len(nodes)-1]
	s.Create = slices.DeleteFunc(s.Create, func(c string) bool { return c == p })
	return r.Log(gungnir.Event{Name: gungnir.EventRepoCreated, Note: fmt.Sprintf("%s (%s remote)", p, rem.Name())})
}

// Open locks and loads run id for resume, approve or reject, and checks that it may continue: the
// caps are still complete, the graph and brief are unchanged, the ledger reaches the anchor in
// run.json, and every leaf is at its checkpoint. A run that was interrupted or failed has its
// leaves reset to their checkpoints, since its node restarts from scratch (spec §4.3). mode
// switches the run's mode at this pause ("" keeps it); a switch is logged.
func Open(ctx context.Context, project, id string, mode gungnir.Mode, opts ...OpenOption) (*Run, error) {
	return OpenWith(ctx, project, id, mode, Hooks{}, opts...)
}

// OpenOption changes how a run is taken up again.
type OpenOption func(*openOptions)

type openOptions struct {
	credentials *credentials.Holder
	config      string
	serve       string
	project     string
	operator    Operator
}

// WithCommandProject has every command that is printed for the run name the folder project (State.CommandProject).
func WithCommandProject(project string) OpenOption {
	return func(o *openOptions) { o.project = project }
}

// Operator is what a run that works in a copy was made from: copy.json has it. Its zero value is a run in place.
type Operator struct {
	Project string // the operator's project, an absolute folder
	Start   string // the commit of it that the run began from
	Branch  string // that Start was the head of, "" when a commit was named (--from)
}

// WithOperator says that the run works in a copy, and of what.
func WithOperator(from Operator) OpenOption { return func(o *openOptions) { o.operator = from } }

// WithConfig has the run go on with the config at path, which it records in place of its own; "" is its own.
func WithConfig(path string) OpenOption { return func(o *openOptions) { o.config = path } }

// WithServe gives the steps that are left their places again, by the argument of --serve (ReadServe); "" keeps them.
func WithServe(arg string) OpenOption { return func(o *openOptions) { o.serve = arg } }

// WithCredentials takes the run's credentials from h, which is the caller's to close. Without it the run has a
// holder of its own, which reads no environment (Options.Credentials).
func WithCredentials(h *credentials.Holder) OpenOption {
	return func(o *openOptions) { o.credentials = h }
}

// OpenWith is Open with parts replaced, for tests.
func OpenWith(ctx context.Context, project, id string, mode gungnir.Mode, h Hooks, opts ...OpenOption) (*Run, error) {
	return openRun(ctx, project, id, mode, h, true, false, opts...)
}

// OpenForRetry is Open for ygg run retry (spec §7.3), which may take up a task of a run that ended: a run that is done
// is opened as one that goes on. Its leaves must be at their checkpoints, as those of a
// run that waited, and a leaf with no record yet gets its branch. Every other run is opened as Open opens it, and
// every refusal of Open holds: a realm that changed under the run is refused as on a resume.
func OpenForRetry(ctx context.Context, project, id string, mode gungnir.Mode, opts ...OpenOption) (*Run, error) {
	return OpenForRetryWith(ctx, project, id, mode, Hooks{}, opts...)
}

// OpenForRetryWith is OpenForRetry with parts replaced, for tests.
func OpenForRetryWith(ctx context.Context, project, id string, mode gungnir.Mode, h Hooks, opts ...OpenOption) (*Run, error) {
	return openRun(ctx, project, id, mode, h, true, true, opts...)
}

// OpenForExport is Open for a caller that runs no session, such as the bridge's export: it does not ready the
// run's local model, so a model server that is down does not stop it. h replaces parts, for tests.
func OpenForExport(ctx context.Context, project, id string, h Hooks) (*Run, error) {
	return openRun(ctx, project, id, "", h, false, false)
}

func openRun(ctx context.Context, project, id string, mode gungnir.Mode, h Hooks, ready, goesOn bool, opts ...OpenOption) (*Run, error) {
	var opened openOptions
	for _, opt := range opts {
		opt(&opened)
	}
	if !ValidID(id) {
		return nil, fmt.Errorf("%q is not a run id", id)
	}
	project, err := filepath.Abs(project)
	if err != nil {
		return nil, err
	}
	dir := Dir(project, id)
	if _, err := os.Stat(filepath.Join(dir, "run.json")); err != nil {
		return nil, fmt.Errorf("no run %s in %s", id, project)
	}
	unlock, err := takeLocks(project, dir)
	if err != nil {
		return nil, err
	}
	r, err := open(ctx, project, dir, mode, h, opened, ready, goesOn)
	if err != nil {
		unlock()
		return nil, err
	}
	r.unlock = unlock
	return r, nil
}

// CheckCredentials makes the checks of the places, the gateway and the credentials of Open, or of OpenForRetry when goesOn, and
// writes nothing: for a command that does something for the run before it opens it. It returns their refusal alone; whatever
// else refuses the run, Open says.
// h replaces parts, for tests.
func CheckCredentials(ctx context.Context, project, id string, goesOn bool, h Hooks, opts ...OpenOption) error {
	var opened openOptions
	for _, opt := range opts {
		opt(&opened)
	}
	project, err := filepath.Abs(project)
	if err != nil || !ValidID(id) {
		return nil //nolint:nilerr // Open refuses it
	}
	s, err := LoadState(Dir(project, id))
	if err != nil || s.Outputs == nil || s.Status == StatusDone && !goesOn {
		return nil //nolint:nilerr // Open refuses a run that cannot be read, and a done one asks for nothing
	}
	setup, err := prepareResumed(ctx, project, Dir(project, id), s, s.Mode, h, opened, false, goesOn)
	var refusal refusalBeforeSessions
	switch {
	case errors.As(err, &refusal):
		return err
	case err == nil && setup.ownsHolder:
		setup.credentials.Close()
	}
	return nil
}

// prepareResumed is the Prepare of the run whose state is s, one that takes up a task again when goesOn. It writes nothing.
func prepareResumed(ctx context.Context, project, dir string, s *State, mode gungnir.Mode, h Hooks, opened openOptions, noSessions, goesOn bool) (*Setup, error) {
	if err := s.checkKept(dir); err != nil {
		return nil, err
	}
	dirs := map[string]string{}
	for name, r := range s.Realms {
		dirs[name] = r.Dir
	}
	// A library run resumes from its process pack, as it started: the libraries are not read again (spec §3.9).
	process := s.ProcessSHA256 != ""
	var record schema.Process
	if process {
		var err error
		if record, err = s.checkProcessPack(); err != nil {
			return nil, err
		}
	}
	return Prepare(ctx, Options{Project: project, Operator: opened.operator.Project, Config: cmp.Or(opened.config, s.ConfigPath), Graph: s.GraphDir, Realms: dirs, Leaves: slices.Sorted(maps.Keys(s.Leaves)),
		Brief: s.Brief, Mode: mode, Resume: s, again: goesOn, Hooks: h, process: process, graphRef: record.Graph, localLibs: record.Local, kept: dir,
		Credentials: opened.credentials, noSessions: noSessions, CommandProject: opened.project, serveArg: opened.serve})
}

// open loads and checks the run in dir. goesOn opens a run that is done as one that goes on (OpenForRetry).
func open(ctx context.Context, project, dir string, mode gungnir.Mode, h Hooks, opened openOptions, ready, goesOn bool) (_ *Run, err error) {
	s, err := LoadState(dir)
	if err != nil {
		return nil, err
	}
	ended := s.Status == StatusDone && !goesOn // it starts no session and changes no leaf
	if s.Outputs == nil {
		// Its sessions answered in prose, which nothing reads any more, and its graph declares no node's input
		// and output: none of it can go on (change typed-boundaries).
		return nil, fmt.Errorf("run %s was started before typed boundaries; start a new run", s.ID)
	}
	if mode == "" {
		mode = s.Mode
	}
	setup, err := prepareResumed(ctx, project, dir, s, mode, h, opened, ended || !ready, goesOn)
	if err != nil {
		return nil, err
	}
	back := newRun{over: ended || !ready}
	if g := setup.GraphPack; g.Version != s.GraphVersion || g.Hash != s.GraphPackSHA256 {
		return nil, fmt.Errorf("the graph %s changed since the run started (%s), and the run has no copy of it, so its prompts and positions are not the ones the run began with. %s", s.Graph, s.GraphDir,
			back.wayOut("Put it back as it was", ""))
	}
	if setup.GraphSHA256 != s.GraphSHA256 {
		return nil, errors.New("the graph changed since the run started, so its positions no longer hold; start a new run")
	}
	if setup.BriefSHA256 != s.BriefSHA256 {
		return nil, errors.New("the brief changed since the run started; a brief is frozen, so start a new run")
	}
	if d := setup.Design; d != nil && d.SHA256 != s.DesignSHA256 {
		return nil, fmt.Errorf("the design input changed since the run started (%s); start a new run", filepath.Join(setup.Project.Dir, designDir))
	}
	if r := setup.Resources; r != nil && r.SHA256 != s.ResourcesSHA256 {
		return nil, fmt.Errorf("the resource files changed since the run started (%s); start a new run", filepath.Join(setup.Project.Dir, resourcesDir))
	}
	if setup.Skills.Hash != s.Skills.Hash {
		return nil, fmt.Errorf("the skills the graph names changed since the run started, and the run has no copy of them, so results would not compare: %s. %s", setup.changedSkills(s),
			back.wayOut("Put them back as they were", ""))
	}
	if err := s.checkRealms(setup, back); err != nil {
		return nil, err
	}
	was, err := moved(ctx, dir, s, newRun{cfg: setup.Config, config: setup.ConfigPath, operator: opened.operator, over: ended || !ready, retried: ready && goesOn && s.Status == StatusDone,
		libs: func() (skills.Libraries, error) { return setup.libraries(h.Libs) }})
	if err != nil {
		return nil, err
	}
	if setup.Root != s.Root || setup.ProjectPath != s.ProjectPath {
		return nil, fmt.Errorf("the run belongs to %s in %s, not this project", s.ProjectPath, s.Root)
	}
	if err := s.check(setup); err != nil {
		return nil, fmt.Errorf("%s/run.json: %w", dir, err)
	}
	l, err := ledger.Open(filepath.Join(dir, "ledger.jsonl"), s.Ledger)
	if err != nil {
		return nil, err
	}
	if s.Exec != nil {
		if err := stopLeftover(s.Exec); err != nil {
			l.Close()
			return nil, err
		}
		s.Exec = nil
	}
	s.CommandProject = opened.project
	r := &Run{Project: setup.Project.Dir, Operator: opened.operator.Project, Dir: dir, State: s, Setup: setup, Ledger: l, unlock: func() {}, Moved: was}
	defer func() { err = r.warned(err) }()
	if r.nodes, err = setup.NodesFor(s); err != nil { // State.check made it once, so this holds
		l.Close()
		return nil, err
	}
	// The spends the journal missed are written before the run goes on, so the day's cap counts them,
	// and before anything else changes, so a refusal while the journal is still broken leaves the
	// sandboxes and the leaves as they are. run.json is written as it was loaded, less what was
	// written: no switch is applied yet.
	if jerr, serr := r.appendPending(func() error { return s.Save(dir) }); jerr != nil || serr != nil {
		l.Close()
		return nil, errors.Join(r.journalError(jerr), serr)
	}
	if err := r.openSandbox(setup.newSandbox); err != nil {
		l.Close()
		return nil, err
	}
	r.Releaser = setup.releaser
	if err := r.openGrader(setup.newGrader); err != nil {
		l.Close()
		return nil, err
	}
	// A ygg that was killed leaves its sandboxes up: stop them before the run goes on.
	if err := r.DownSandboxes(ctx); err != nil {
		l.Close()
		return nil, fmt.Errorf("stopping the sandboxes an earlier ygg left; ygg doctor can stop them: %w", err)
	}
	if !ended {
		if err := r.restoreLeaves(ctx); err != nil {
			l.Close()
			return nil, err
		}
	}
	if ready && !ended { // the first time that a run of an older ygg goes on: everything matched, so it keeps its copies from now on
		if err := r.keep(); err != nil {
			l.Close()
			return nil, err
		}
		if err := s.Save(dir); err != nil {
			l.Close()
			return nil, err
		}
	}
	// The switches apply in memory now, and reach the ledger and run.json with the command's first
	// write (Log or Save). A refused command writes nothing, so it switches nothing.
	// A run that has ended keeps its own config on record, and the one of now beside it: a report hides the values of each.
	is, now := UsedConfig{Path: s.ConfigPath, SHA256: s.ConfigSHA256}, UsedConfig{Path: setup.ConfigPath, SHA256: setup.ConfigSHA256}
	if now != is && !(ended && slices.Contains(s.EarlierConfigs, now)) {
		other := is
		if ended {
			other = now
		} else {
			s.ConfigPath, s.ConfigSHA256 = now.Path, now.SHA256
		}
		if !slices.Contains(s.EarlierConfigs, other) {
			s.EarlierConfigs = append(s.EarlierConfigs, other)
		}
		r.changes = append(r.changes, gungnir.Event{Name: gungnir.EventConfigChanged, ConfigHash: setup.ConfigSHA256})
	}
	// What a step uses from now on; the ledger has what each session used. The steps of a run that has ended, or that is only
	// exported, stay as they were: none runs.
	if ready && !ended {
		ends, trouble := setup.endpointRecords(true, s.Endpoints)
		s.Roles, s.Steps, s.Serve, s.Endpoints = rolesOf(setup.Steps), setup.stepRecords(), setup.serve, ends
		r.Moved = append(r.Moved, setup.stepsChanged...)
		if note := strings.Join(setup.stepsChanged, " "); note != "" {
			if len(r.changes) == 0 { // --serve alone changed them
				r.changes = append(r.changes, gungnir.Event{Name: gungnir.EventConfigChanged, ConfigHash: setup.ConfigSHA256})
			}
			r.changes[0].Note = note
		}
		if trouble != "" { // for the person alone: the ledger has what changed
			r.Moved = append(r.Moved, trouble)
		}
	}
	if mode != s.Mode {
		r.changes = append(r.changes, gungnir.Event{Name: gungnir.EventModeChanged, Mode: mode, Looser: mode.Looser(s.Mode)})
		s.Mode = mode
	}
	if !ended {
		if err := r.begin(ctx); err != nil {
			l.Close()
			return nil, err
		}
	}
	return r, nil
}

// Quarantines reports whether a run stopped at gate keeps its leaves as they are for investigation:
// a sandbox rule broken, or a secret in what the node wrote (spec §12). Only approving the stop
// puts the leaf back, and what it held is not saved: a secret must not land in a ref.
func Quarantines(g gungnir.Gate) bool {
	return g == gungnir.GatePolicyViolation || g == gungnir.GateRealSecrets
}

// startStopped reports whether the start of the part of leaf p was stopped before its branch moved: the record is ahead of a leaf in
// which no session has worked, so a reset discards nothing.
func (r *Run) startStopped(ctx context.Context, l *leaf.Leaf, p string, rec LeafRecord) (bool, error) {
	if !slices.ContainsFunc(r.State.Parts, func(part PartRecord) bool { return part.Repository == p && part.Start == "" }) {
		return false, nil
	}
	if changed, err := l.Git(ctx, "status", "--porcelain"); err != nil || changed != "" {
		return false, err
	}
	since, err := l.Git(ctx, "rev-list", "--max-count=1", "HEAD", "^"+rec.Checkpoint)
	return err == nil && since == "", err
}

// DiscardWork puts leaf p back to its run's last checkpoint, as a resume does for a node that restarts
// (spec §4.3): what the work since then changed is saved to refs/ygg/<run>/discarded/<n> first, so
// Odin never discards work it didn't make. In a run with a sandbox that work was never scanned for
// secrets, so it is discarded and not saved (decision 12), and only commits already in git are kept.
// What happened is added to r.Saved.
func (r *Run) DiscardWork(ctx context.Context, p string) error {
	s := r.State
	rec := s.Leaves[p]
	l, err := r.Leaf(p)
	if err != nil {
		return err
	}
	if starting, err := r.startStopped(ctx, l, p, rec); err != nil {
		return err
	} else if starting {
		if err := l.Reset(ctx, rec.Branch, rec.Checkpoint); err != nil {
			return fmt.Errorf("resetting %s to its checkpoint: %w", p, err)
		}
		return nil
	}
	saved, _ := l.Git(ctx, "for-each-ref", "--format=%(refname)", "refs/ygg/"+s.ID+"/discarded/")
	ref := fmt.Sprintf("refs/ygg/%s/discarded/%d", s.ID, strings.Count(saved, "\n")+min(len(saved), 1)+1)
	msg := "ygg: run " + s.ID + ", what resetting " + p + " to its checkpoint discarded"
	if r.Sandbox != nil {
		return r.discardUnscanned(ctx, l, p, ref, rec, msg)
	}
	if ok, err := l.Save(ctx, ref, rec.Checkpoint, msg); err != nil {
		return fmt.Errorf("saving %s before resetting it to its checkpoint: %w", p, err)
	} else if ok {
		r.Saved = append(r.Saved, fmt.Sprintf("%s: the changes since its checkpoint are saved as %s (%s)", p, ref, shell.Line("git", "-C", r.RepoDir(p), "show", "--stat", ref)))
	}
	if err := l.Reset(ctx, rec.Branch, rec.Checkpoint); err != nil {
		return fmt.Errorf("resetting %s to its checkpoint: %w", p, err)
	}
	return nil
}

// restoreLeaves puts every leaf back to its checkpoint when the run's node restarts (interrupted
// or failed), and otherwise refuses a leaf that changed while the run waited: Odin never discards
// work it didn't make. In a run with a sandbox, the working tree a node left is discarded unsaved,
// since no scan has seen it (decision 12). A run stopped at policy-violation is quarantined: its
// leaves stay as they are for investigation, and only approving the stop resets them (spec §12). A run that is done
// and goes on (OpenForRetry) is a run that waited: a leaf that changed since it ended is refused.
func (r *Run) restoreLeaves(ctx context.Context) error {
	s := r.State
	if Quarantines(s.PendingGate) {
		return nil
	}
	restart := s.Status == StatusRunning || s.Status == StatusFailed || s.Status == StatusPaused
	for _, p := range slices.Sorted(maps.Keys(s.Leaves)) {
		rec := s.Leaves[p]
		l, err := r.Leaf(p)
		if err != nil {
			return err
		}
		if restart {
			if err := r.DiscardWork(ctx, p); err != nil {
				return err
			}
			continue
		}
		head, err := l.Head(ctx)
		if err != nil {
			return err
		}
		st, err := l.Git(ctx, "status", "--porcelain")
		if err != nil {
			return err
		}
		if head != rec.Checkpoint || st != "" {
			return fmt.Errorf("the leaf %s changed while the run waited: it is at %s, with %d uncommitted changes, and the run's checkpoint is %s; put it back, or start a new run",
				p, head, strings.Count(st, "\n")+min(len(st), 1), rec.Checkpoint)
		}
	}
	return nil
}

// discardUnscanned resets a leaf with a sandbox to its checkpoint without saving its working tree,
// which no scan has seen: only commits on the run's branch past the checkpoint, already in git, are
// kept at ref. The run notes what it discarded.
func (r *Run) discardUnscanned(ctx context.Context, l *leaf.Leaf, p, ref string, rec LeafRecord, msg string) error {
	st, err := l.Git(ctx, "status", "--porcelain")
	if err != nil {
		return err
	}
	kept, err := l.KeepCommits(ctx, ref, rec.Checkpoint, msg)
	if err != nil {
		return fmt.Errorf("keeping the commits of %s before resetting it to its checkpoint: %w", p, err)
	}
	if err := l.Reset(ctx, rec.Branch, rec.Checkpoint); err != nil {
		return fmt.Errorf("resetting %s to its checkpoint: %w", p, err)
	}
	var notes []string
	if st != "" {
		notes = append(notes, "the uncommitted changes since its checkpoint are discarded and not saved: they ran in the sandbox and were never scanned for secrets")
	}
	if kept {
		notes = append(notes, fmt.Sprintf("the commits on its branch past the checkpoint are kept as %s (%s)", ref, shell.Line("git", "-C", r.RepoDir(p), "log", ref)))
	}
	if len(notes) > 0 {
		r.Saved = append(r.Saved, p+": "+strings.Join(notes, "; "))
	}
	return nil
}

// LeftoverProcess reports whether the exec node run.json recorded still has processes running.
func LeftoverProcess(p *ExecProcess) bool { return groupAlive(p.PGID) }

// StopLeftoverProcess stops the process group of an exec node that outlived its ygg, as a resume
// does, and says why when it can't.
func StopLeftoverProcess(p *ExecProcess) error { return stopLeftover(p) }

// stopLeftover stops the process group of an exec node that outlived its ygg process (killed, or
// its terminal closed), so the node never runs again beside its old copy. It kills the group only
// when the group's leader is the process run.json recorded. A group it can't tell is the run's is
// left alone, and the run waits for the operator.
func stopLeftover(p *ExecProcess) error {
	if err := p.Check(); err != nil {
		return err
	}
	switch {
	case p.Start != 0 && ProcStart(p.PGID) == p.Start:
		if err := syscall.Kill(-p.PGID, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("stopping node %s's leftover processes (group %d): %w", p.Node, p.PGID, err)
		}
	case groupAlive(p.PGID):
		return fmt.Errorf("node %s's process group %d may still be running from an earlier ygg; "+
			"check it with 'ps -g %d', stop it, then try again", p.Node, p.PGID, p.PGID)
	default:
		return nil // the group is gone, or only zombies are left
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if !groupAlive(p.PGID) {
			return nil
		}
	}
	return fmt.Errorf("node %s's leftover process group %d didn't stop within 5s", p.Node, p.PGID)
}

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// Resumed logs run_resumed with the build of ygg that resumes the run, which may not be the build that started it.
func (r *Run) Resumed(note string) error {
	return r.Log(gungnir.Event{Name: gungnir.EventRunResumed, Mode: r.State.Mode, Note: note, FactoryVersion: version.Factory()})
}

// startReference is the brief's reference under the config's run_name pattern, or "" when there is none or it is not valid.
func startReference(setup *Setup) string {
	if setup.Config == nil || setup.Config.RunName == nil {
		return ""
	}
	ref := runname.Reference(setup.Config.RunName.Reference.Pattern, runname.Heading(setup.BriefText))
	if !runname.Valid(ref, CurrentUser()) {
		return ""
	}
	return ref
}

// CurrentUser is the name of the user running ygg, or "" when it cannot be told.
func CurrentUser() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return u.Username
}
