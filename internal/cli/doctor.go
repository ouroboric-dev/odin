package cli

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gleipnir/adapters"
	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/agent"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/engineenv"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/ledger"
	projects "github.com/ouroboric-dev/odin/internal/project"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/tree"
	"go.yaml.in/yaml/v3"
)

// doctor checks the host and a project, and prints one line per finding. The sections are host, gpu and project; flags
// choose them, and with none given it runs them all, the project being the one the current folder is
// in. A section that cannot run is a SKIP line when its flag was not given, and an ERROR line and exit 2 when it was.
// It exits 1 when anything is an ERROR. Phase 3 adds leftover containers and processes.
func (c *command) doctor(args []string) int {
	f, _, ok := c.parse("doctor", args, 0, func(fs *flag.FlagSet, f *flags) {
		fs.StringVar(&f.config, "config", "factory.yaml", "the factory config")
		fs.StringVar(&f.root, "root", "", "a tree's root to check, without a project")
		fs.BoolVar(&f.host, "host", false, "check the host: engine, devcontainer CLI, git, subuid, cgroups")
		fs.BoolVar(&f.gpu, "gpu", false, "check the GPU: toolkit, CDI spec, CUDA container")
	})
	if !ok {
		return ExitRefused
	}
	bad, cannot := false, false
	say := func(level, what, msg string) { // msg may have line breaks of ygg's own
		if level == "fix" {
			shell.Tell(c.out, "fix: %s\n", msg)
			return
		}
		shell.Tell(c.out, "%-5s %s: %s\n", level, what, msg)
		if level == "ERROR" {
			bad = true
		}
	}
	// Both can hold a text of a repository, a run or the engine.
	report := func(level, what, msg string) { say(level, shown(what), shown(msg)) }
	read := readOnce()
	rootOnly := f.set["root"] && !f.set["project"] && !f.host && !f.gpu // an instance root alone: its tree, no runs
	if err := misplacedConfig(f, rootOnly, read); err != nil {
		report("ERROR", "config", err.Error())
		return ExitRefused
	}
	if rootOnly {
		c.checkProject(f, f.project, read, say, report, true)
		return exit(bad)
	}
	all := !f.host && !f.gpu && !f.set["project"] // no section flag: every section
	if all || f.host {
		c.checkHost(f.config, f.set["config"], read, report)
	}
	if all || f.gpu {
		cfg := ""
		if f.set["config"] {
			cfg = f.config
		}
		if why := c.checkGPU(cfg, f.gpu, read, report); why != "" {
			if all {
				report("SKIP", "gpu", "skipped: "+why)
			} else {
				report("ERROR", "gpu", "cannot run: "+why)
				cannot = true
			}
		}
	}
	if all || f.set["project"] {
		dir, err := projects.Find(f.project)
		switch {
		case err == nil:
			c.checkProject(f, dir, read, say, report, false)
		case all:
			report("SKIP", "project", "skipped: "+err.Error())
		default:
			report("ERROR", "project", "cannot run: "+err.Error())
			cannot = true
		}
	}
	if cannot {
		return ExitRefused
	}
	return exit(bad)
}

// configReader is credentials.Load of a config: the parsed config, the bytes read and the error.
type configReader func(path string) (*schema.Factory, []byte, error)

// readOnce is a configReader that reads each path once and answers from that reading after: doctor's sections share a
// config, and one on a pipe can be read only once.
func readOnce() configReader {
	type reading struct {
		f    *schema.Factory
		data []byte
		err  error
	}
	done := map[string]reading{}
	return func(path string) (*schema.Factory, []byte, error) {
		r, ok := done[path]
		if !ok {
			r.f, r.data, r.err = credentials.Load(path, adapters.All)
			done[path] = r
		}
		return r.f, r.data, r.err
	}
}

// misplacedConfig is the refusal of a config doctor would read that names a credential's command from inside a
// repository, or from a place that cannot be checked, before any section runs: the one --config names, else the factory.yaml the project section loads
// and the work folder's, which the sections of the host read. A config with any other fault is left to its section.
func misplacedConfig(f *flags, rootOnly bool, read configReader) error {
	paths := []string{f.config}
	if !f.set["config"] {
		if rootOnly {
			return nil // an instance root alone reads no config
		}
		section := f.host || f.gpu
		if _, err := projects.Find(f.project); err != nil || section && !f.set["project"] {
			paths = nil // the project section does not run
		}
		if section || !f.set["project"] {
			if work, err := engineenv.WorkFolder(os.Getenv, os.UserHomeDir); err == nil {
				paths = append(paths, filepath.Join(work, "factory.yaml"))
			}
		}
	}
	for _, path := range paths {
		if _, _, err := read(path); errors.Is(err, credentials.ErrInRepository) || errors.Is(err, credentials.ErrPlaceUnknown) {
			return err
		}
	}
	return nil
}

// checkProject is the project section: the config, the tree, the roles, realms, graphs, budget, grader and sandbox,
// then the runs, those in copies too, the ledger and the unfinished bumps. With rootOnly it checks the tree at --root
// alone.
func (c *command) checkProject(f *flags, project string, read configReader, say, report func(level, what, msg string), rootOnly bool) {
	var factory *schema.Factory
	path := f.config
	if !rootOnly || f.set["config"] {
		if !f.set["config"] {
			if found, err := foundConfig(false, f.config); err == nil {
				path = found // the work folder's, as ygg run takes it; a refusal here leaves f.config, and checkConfig says why
			}
		}
		factory = checkConfig(path, read, say, report)
	}
	var choices []schema.Choice // of an agent and a model, that a run could use
	var pins *schema.Umbrella   // the project file
	if factory != nil {
		checkPlaces(path, factory, report)
		if rootOnly {
			project = f.root // no project was asked about
		}
		pins, _ = run.ProjectFile(c.ctx, project) // checkTree reports one that cannot be read
		graphs := c.libraryGraphs(path, factory, pins, project, report)
		for _, g := range graphs {
			checkGraphChoices(path, factory, g.name, g.graph, report)
		}
		choices = choicesOf(factory, graphs)
		c.checkCredentials(factory, choices, report)
		c.checkEndpoints(path, factory, report)
		for _, name := range endpointsOf(factory, choices) {
			if err := run.RefusedServer(factory.Endpoints[name]); err != nil {
				report("WARN", "endpoints."+name, "a run that takes a model there is refused: "+err.Error())
			}
		}
	}
	root := f.root
	if root == "" {
		var err error
		if root, _, err = tree.FindRoot(c.ctx, project); err != nil {
			report("ERROR", "tree", err.Error())
		}
	}
	if root != "" {
		c.checkTree(root, report)
	}
	if rootOnly {
		// An instance root alone has no runs of its own to read, but the engine's leftovers are named all the same.
		if factory != nil && factory.Sandbox != nil {
			c.checkSandbox(root, nil, f.config, factory, choices, report)
		}
		return
	}
	all, hidden, _ := runsOf(project) // an error is of the runs in place, which are read below
	settled := false                  // no containers of a bump hold a product: git in a product is safe only when this is true
	if factory != nil {
		checkRealms(factory, choices, report)
		checkGraphs(path, factory, pins, project, report)
		checkBudget(factory, report)
		checkGrader(factory, report)
		settled = c.checkSandbox(project, all, f.config, factory, choices, report)
	}
	named := "" // the project of a printed command (run.State.CommandProject), which evidence leaves out
	if f.set["project"] && !c.noFolders {
		named = project
	}
	runs := filepath.Join(project, ".factory", "runs")
	entries, err := os.ReadDir(runs)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		report("ERROR", "runs", err.Error())
	}
	for _, e := range entries {
		dir := filepath.Join(runs, e.Name())
		if !e.IsDir() || !run.ValidID(e.Name()) {
			report("WARN", "runs", e.Name()+" is not a run")
			continue
		}
		place, err := placeOf(dir) // project may be the folder of a copy
		if err != nil {
			place = runcopy.Place{Dir: project, Project: project}
		}
		c.checkRun(project, named, dir, place, report)
	}
	for _, h := range hidden {
		report("WARN", "copies", "a run may be missing here: "+h.Error())
	}
	for _, r := range all {
		if r.Dir != project {
			c.checkRun(project, "", r.Records(), r.Place, report)
		}
	}
	ids, msgs, err := c.unfinishedBumps(project, settled, "The sandbox containers of the bump are not known to be stopped, so git is not safe in the product yet. Once the engine answers, run: "+shell.Line("ygg", "doctor", "--project", project))
	if err != nil {
		report("ERROR", "bumps", err.Error())
	}
	for i := range ids {
		report("WARN", "bump "+ids[i], msgs[i])
	}
}

// checkRun checks the records of the run in dir, in place in project or in a copy of it: the ledger, a process that it left,
// whether it can go on, and whether its work is delivered. place is where it works. named is the project that a printed command
// names (run.State.CommandProject).
func (c *command) checkRun(project, named, dir string, place runcopy.Place, report func(level, what, msg string)) {
	if exec, ok := run.BeforeGraphs(dir); ok {
		c.checkRunBeforeGraphs(project, dir, exec, report)
		return
	}
	s, err := run.LoadStateToRead(dir)
	if err != nil {
		report("ERROR", "run "+filepath.Base(dir), err.Error())
		return
	}
	if _, err := ledger.Verify(filepath.Join(dir, "ledger.jsonl"), s.Ledger); err != nil {
		report("ERROR", "run "+s.ID, "ledger: "+err.Error())
		return
	}
	if l, ok := findProcess(dir, s.Exec); ok {
		report("WARN", l.what(), l.advice(project, ""))
	}
	if err := s.Newer(dir); err != nil {
		report("WARN", "run "+s.ID, err.Error())
		return
	}
	if s.Outputs == nil {
		report("WARN", "run "+s.ID, "started before typed boundaries ("+string(s.Status)+"), so it can't be resumed; status, report and metrics still read it")
		return
	}
	if s.Status == run.StatusRunning {
		held, known := runLocked(dir)
		if !known {
			report("WARN", "run "+s.ID, run.CannotTell)
			return
		}
		if !held {
			report("WARN", "run "+s.ID, "interrupted at node position "+fmt.Sprint(s.Position)+"; "+run.Command(named, "run resume", s.ID))
			return
		}
	}
	if owed := c.owed(place, s, dir); len(owed) > 0 {
		report("WARN", "run "+s.ID, notDelivered(s.ID)+": "+strings.Join(owed, "; "))
		return
	}
	report("OK", "run "+s.ID, string(s.Status))
}

// checkRunBeforeGraphs reports a run that a realm led (ygg.run/v2) as a warning: it can't be resumed, so
// it is not an error, and its folder can go once no older ygg holds it (then doctor says the older ygg is still running it). A process group its exec node left is reported, from
// the two fields of run.json that name it, and not stopped; a leftover container is found by its label and reported by
// checkSandbox, whatever the run's state.
func (c *command) checkRunBeforeGraphs(project, dir string, exec *run.ExecProcess, report func(level, what, msg string)) {
	what := "run " + filepath.Base(dir)
	if exec != nil {
		if err := exec.Check(); err != nil {
			report("ERROR", what, err.Error())
			exec = nil
		}
	}
	if l, ok := findProcess(dir, exec); ok {
		report("WARN", what, l.advice(project, ""))
	}
	held, known := runLocked(dir)
	if !known {
		report("WARN", what, run.CannotTell+"; it is from before graphs (schema ygg.run/v2), so this ygg can't resume it")
		return
	}
	if held {
		report("WARN", what, "an older ygg is still running this run (schema ygg.run/v2); this ygg can't resume it")
		return
	}
	report("WARN", what, "this run is from before graphs (schema ygg.run/v2) and can't be resumed; remove its folder "+dir+" when you no longer need its ledger")
}

func exit(bad bool) int {
	if bad {
		return ExitFailed
	}
	return ExitDone
}

// checkConfig reads the config. The reason why one is refused can be lines to copy, so say prints it with its own line breaks.
func checkConfig(path string, read configReader, say, report func(level, what, msg string)) *schema.Factory {
	f, data, err := read(path)
	if err != nil {
		var ce *schema.CapsError
		if errors.As(err, &ce) {
			report("ERROR", "caps", err.Error())
		} else {
			say("ERROR", "config", refusal(path, data, err))
		}
		return nil
	}
	report("OK", "config", path)
	return f
}

// refusal is the text of err, which refused the config data at path, as doctor prints it: with the line breaks of the
// refusal itself, and with none that a word of the config or the path brought. To tell them apart, the same config is read
// again with every word as shown prints it: no line break in what is said then is of a word. When that says anything else, all is on one line.
func refusal(path string, data []byte, err error) string {
	line := shown(err.Error())
	var doc any
	if yaml.Unmarshal(data, &doc) != nil || !showWords(&doc) {
		return line
	}
	again, bad := yaml.Marshal(doc)
	if bad != nil {
		return line
	}
	if _, same := schema.ParseFactory(shown(path), again, adapters.All); same != nil && shown(same.Error()) == line {
		return same.Error()
	}
	return line
}

// showWords makes each text in doc, a document of YAML, one that shown leaves as it is. It is false for a document with a key that is no text.
func showWords(doc *any) bool {
	switch v := (*doc).(type) {
	case string:
		*doc = shown(v)
	case []any:
		for i := range v {
			if !showWords(&v[i]) {
				return false
			}
		}
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, value := range v {
			if !showWords(&value) {
				return false
			}
			out[shown(key)] = value
		}
		*doc = out
	case map[any]any:
		return false
	}
	return true
}

// checkRealms says which realm leaves the store holds and at which versions, and that each loads: a realm
// a project pins must load at the pinned version, or its runs stop before they start (change
// realm-leaf-naming). One that a run with a gateway refuses is a warning, when a choice needs a gateway. A config with no
// realms section is fine: a project just can't pin a realm leaf.
func checkRealms(f *schema.Factory, choices []schema.Choice, report func(level, what, msg string)) {
	if f.Realms == nil {
		report("WARN", "realms", "no realms section: a project can't pin a realm leaf")
		return
	}
	entries, err := os.ReadDir(f.Realms.Dir)
	if err != nil {
		report("ERROR", "realms", err.Error())
		return
	}
	var found []string
	needed, refused := len(endpointsOf(f, choices)) > 0, false
	for _, e := range entries {
		dir := filepath.Join(f.Realms.Dir, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "pack.yaml")); err != nil {
			continue // not a realm leaf
		}
		r, err := realm.Load(dir)
		if err != nil {
			report("ERROR", "realms", e.Name()+": "+err.Error())
			continue
		}
		if r.Name != e.Name() {
			report("ERROR", "realms", fmt.Sprintf("%s holds the realm %s, so a project can't pin %s", dir, r.Name, e.Name()))
			continue
		}
		if err := run.RefusedRealm(f, r); needed && err != nil {
			report("WARN", "realms", "a run with a gateway refuses it: "+err.Error())
			refused = true
			continue
		}
		if err := run.RefusedService(f, r); needed && err != nil { // a sandbox has those of a runtime realm only when a leaf needs them
			report("WARN", "realms", "a run with a gateway refuses it when a sandbox has the service: "+err.Error())
			refused = true
			continue
		}
		found = append(found, r.Name+" "+r.Version)
	}
	if len(found) == 0 && refused {
		return
	}
	if len(found) == 0 {
		report("ERROR", "realms", f.Realms.Dir+" holds no realm leaf")
		return
	}
	report("OK", "realms", f.Realms.Dir+" ("+strings.Join(found, ", ")+")")
}

// checkGraphs says which graph packs the store holds and at which versions, and that each loads and holds a
// graph: --graph NAME finds a pack there, and a run takes its graph from it. A pack with no graph in the
// store is an error, since a run named for it would refuse. A config with no graphs section is fine: --graph
// takes a path, and a project can't pin a graph. When graphs.dir is realms.dir (ruling R16), a pack with no
// graph is a realm, not a broken graph pack: it is left out, and the store is an error only when it holds
// no graph pack at all.
func checkGraphs(configPath string, f *schema.Factory, pins *schema.Umbrella, project string, report func(level, what, msg string)) {
	if f.Graphs == nil {
		report("WARN", "graphs", "no graphs section: --graph takes a path, and a project can't pin a graph")
		return
	}
	entries, err := os.ReadDir(f.Graphs.Dir)
	if err != nil {
		report("ERROR", "graphs", err.Error())
		return
	}
	shared := f.Realms != nil && sameFolder(f.Realms.Dir, f.Graphs.Dir)
	var found []string
	for _, e := range entries {
		dir := filepath.Join(f.Graphs.Dir, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "pack.yaml")); err != nil {
			continue // not a pack
		}
		r, err := realm.Load(dir)
		switch {
		case err == nil && r.Name == e.Name() && r.Pack.Graph == "" && shared:
			// a realm: checkRealms reports on it
		case err != nil:
			report("ERROR", "graphs", e.Name()+": "+err.Error())
		case r.Name != e.Name():
			report("ERROR", "graphs", fmt.Sprintf("%s holds the graph %s, so --graph %s can't find it", dir, r.Name, e.Name()))
		case r.Pack.Graph == "":
			report("ERROR", "graphs", e.Name()+": the pack holds no graph, so --graph "+e.Name()+" would be refused")
		default:
			found = append(found, r.Name+" "+r.Version)
			checkGraph(configPath, f, pins, project, r, report)
		}
	}
	if len(found) == 0 {
		report("ERROR", "graphs", f.Graphs.Dir+" holds no graph pack")
		return
	}
	report("OK", "graphs", f.Graphs.Dir+" ("+strings.Join(found, ", ")+")")
}

// sameFolder says whether a and b are one folder, by their paths or by what they resolve to.
func sameFolder(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	sa, errA := os.Stat(a)
	sb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb)
}

// checkBudget says what the caps are and how much of today's is used, and checks that the spend
// journal can be read and written: a spend that can't be recorded can't be capped (spec §7.4).
func checkBudget(f *schema.Factory, report func(level, what, msg string)) {
	j, err := run.BudgetJournal(f, nil)
	if err != nil {
		report("ERROR", "budget", err.Error())
		return
	}
	if err := os.MkdirAll(j.Dir, 0o700); err != nil {
		report("ERROR", "budget", "the spend journal can't be made: "+err.Error())
		return
	}
	probe, err := os.CreateTemp(j.Dir, ".doctor-*")
	if err != nil {
		report("ERROR", "budget", "the spend journal folder isn't writable: "+err.Error())
		return
	}
	probe.Close()
	os.Remove(probe.Name())
	if err := j.Appendable(); err != nil {
		report("ERROR", "budget", "today's spend journal file can't be opened for appending: "+err.Error())
		return
	}
	day, err := j.Today()
	if err != nil {
		report("ERROR", "budget", err.Error())
		return
	}
	report("OK", "budget", describeCaps(f, gungnir.Usage{}, day)+" (journal "+j.Dir+")")
}

// checkCredentials names the source of the credential of each endpoint that serves one of choices, and of each tracker,
// and warns of one that is to come from a variable that is not set. It runs no credential's command.
func (c *command) checkCredentials(f *schema.Factory, choices []schema.Choice, report func(level, what, msg string)) {
	if c.holder == nil {
		c.holder = c.newHolder(f)
	}
	for _, s := range c.holder.Sources(f, endpointsOf(f, choices)) {
		what := s.Key
		if s.Program != "" {
			report("OK", what, "from the command "+s.Program)
			continue
		}
		report("OK", what, "from the environment ("+s.EnvVar+"), the weakest source")
		if !s.Set {
			report("WARN", what, s.EnvVar+" is not set")
		}
	}
}

// checkPlaces reports each choice of roles and of replace that no endpoint of the config serves: no run could use it.
func checkPlaces(configPath string, f *schema.Factory, report func(level, what, msg string)) {
	for _, name := range slices.Sorted(maps.Keys(f.Roles)) {
		if err := run.CheckServed(f, configPath, "", run.Step{Role: name, Choice: choiceOf(f.Roles[name])}); err != nil {
			report("ERROR", "role "+name, err.Error())
		}
	}
	for _, graph := range slices.Sorted(maps.Keys(f.Replace)) {
		for _, name := range slices.Sorted(maps.Keys(f.Replace[graph])) {
			if err := run.CheckServed(f, configPath, graph, run.Step{Role: name, Choice: f.Replace[graph][name], Replaced: true}); err != nil {
				report("ERROR", "replace."+graph+"."+name, err.Error())
			}
		}
	}
}

// choiceOf is the choice of an entry of roles, which is empty for one that holds only limits.
func choiceOf(r schema.Role) schema.Choice {
	return schema.Choice{Agent: r.Agent, Model: r.Model, Reasoning: r.Reasoning}
}

// endpointsOf is the endpoints of f that could serve one of choices, sorted. Which one does is each run's to say.
func endpointsOf(f *schema.Factory, choices []schema.Choice) []string {
	used := map[string]bool{}
	for _, choice := range choices {
		for _, name := range run.Servers(f, choice) {
			used[name] = true
		}
	}
	return slices.Sorted(maps.Keys(used))
}

// checkGatewayImage says whether the engine has the gateway's image, when a choice needs a gateway.
func (c *command) checkGatewayImage(d *sandbox.Driver, configPath string, f *schema.Factory, choices []schema.Choice, report func(level, what, msg string)) {
	if len(endpointsOf(f, choices)) == 0 {
		return
	}
	image := gleipnir.Image()
	switch has, err := gateway.HasImage(c.ctx, gateway.EngineOf(d, "")); {
	case err != nil:
		report("ERROR", "gateway", "cannot tell whether the image "+image+" is there: "+err.Error())
	case !has:
		build := []string{"ygg", "sandbox", "build", "--all"}
		if f.Realms == nil {
			build = []string{"ygg", "sandbox", "build", "--realm", "<realm>"}
		}
		report("ERROR", "gateway", fmt.Sprintf("the image %s is missing; build it: %s", image, shell.Line(append(build, "--config", configPath)...)))
	default:
		report("OK", "gateway", "the image "+image+" is there")
	}
}

// checkAdapters reports what the adapter of each choice warns of on this machine (agent.Spec.Doctor), each text once: each
// is "<what>: <message>". An adapter reads a variable from the environment that ygg was started with, but no credential's.
func (c *command) checkAdapters(reg agent.Registry, f *schema.Factory, choices []schema.Choice, configPath string, report func(level, what, msg string)) {
	if c.holder == nil {
		c.holder = c.newHolder(f)
	}
	environ := c.env()
	env := agent.Env{Privacy: f.Privacy, ConfigDir: filepath.Dir(configPath), Getenv: func(name string) string {
		if c.holder.IsSecret(name) {
			return ""
		}
		var value string // the last one wins, as in a process environment
		for _, kv := range environ {
			if k, v, _ := strings.Cut(kv, "="); k == name {
				value = v
			}
		}
		return value
	}}
	var seen []string
	for _, choice := range choices {
		spec, ok := reg.Find(choice.Agent)
		if !ok || spec.Doctor == nil {
			continue
		}
		for _, w := range spec.Doctor(env) {
			if slices.Contains(seen, w) {
				continue
			}
			seen = append(seen, w)
			what, msg, found := strings.Cut(w, ": ")
			if !found {
				what, msg = "adapter", w
			}
			report("WARN", what, msg)
		}
	}
}

// checkSandbox checks the engine and the sandboxes of the project's runs (spec §6.2, §12): the
// engine answers and is rootless, the devcontainer CLI is the version the factory was tested with,
// and no container a killed ygg left is still running. It names what it finds and changes nothing: ygg run clean
// stops it.
func (c *command) checkSandbox(project string, runs []runcopy.Run, configPath string, f *schema.Factory, choices []schema.Choice, report func(level, what, msg string)) (settled bool) {
	c.checkAdapters(adapters.All, f, choices, configPath, report)
	if f.Sandbox == nil {
		report("WARN", "sandbox", "no sandbox section: leaf commands run on the host, and checkpoints aren't scanned for secrets (only scripted roles can run)")
		return true // no container of a bump can hold a product
	}
	d, done, ok := c.engine(f, report)
	if !ok {
		return false
	}
	defer done()
	if v, err := d.DevcontainerCLI(c.ctx); err != nil {
		report("ERROR", "devcontainer", err.Error())
	} else if v != sandbox.DevcontainerVersion {
		report("WARN", "devcontainer", fmt.Sprintf("CLI %s; the factory was tested with %s", v, sandbox.DevcontainerVersion))
	} else {
		report("OK", "devcontainer", "CLI "+v)
	}
	c.checkGatewayImage(d, configPath, f, choices, report)
	// What the engine's labels say is in these lines, so no control character of it is printed.
	left, _, settled := c.findLeftovers(d, project, runs, f, func(level, what, msg string) { report(level, what, shown(msg)) })
	for _, l := range left {
		report("WARN", l.what(), l.advice(project, configPath))
	}
	return settled
}

// stopLeftovers stops the containers, and removes the empty pods and the grader containers, that the project's runs
// left, as ygg doctor does, through the same code: ygg run rm calls it before a run's folder goes, since the folder is
// how a container is tied to its run. Each WARN line, a thing it stopped, is printed as doctor prints it; its ERROR
// lines are the error. A gateway that stands for one of the runs going stops it before anything is stopped or
// removed: going says which runs those are. A config with no sandbox section has no container to stop. It checks nothing else, so a run
// whose ledger or config doctor would fault can still be cleaned.
func (c *command) stopLeftovers(project string, f *schema.Factory, going func(id string) bool) error {
	if f == nil || f.Sandbox == nil {
		return nil
	}
	var errs []string
	report := func(level, what, msg string) {
		switch level {
		case "ERROR":
			errs = append(errs, what+": "+msg)
		case "WARN":
			shell.Tell(c.out, "%-5s %s: %s\n", level, what, shown(msg))
		}
	}
	if d, done, ok := c.engine(f, report); ok {
		left, standing, _ := c.findLeftovers(d, project, nil, f, report)
		var stays []string
		for _, l := range standing {
			if going(l.id) {
				stays = append(stays, l.stands())
			}
		}
		if len(stays) > 0 {
			done()
			return errors.New(strings.Join(append(errs, stays...), "; "))
		}
		c.applyLeftovers(project, left, report)
		done()
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// engine is the driver of f's sandbox engine once it answers and is rootless, and the function that drops its
// scratch folder; ok is false, with an ERROR reported, when it is not.
func (c *command) engine(f *schema.Factory, report func(level, what, msg string)) (d *sandbox.Driver, done func(), ok bool) {
	work, err := os.MkdirTemp("", "ygg-doctor-")
	if err != nil {
		report("ERROR", "sandbox", err.Error())
		return nil, nil, false
	}
	done = func() { _ = os.RemoveAll(work) }
	d, err = engineenv.NewDriver(f.Sandbox.Engine, sandbox.Config{}, work, engineenv.OperatorWork())
	if err != nil {
		done()
		report("ERROR", "sandbox", err.Error())
		return nil, nil, false
	}
	info, err := d.Info(c.ctx)
	switch {
	case err != nil:
		done()
		report("ERROR", "engine", fmt.Sprintf("%s doesn't answer: %v", f.Sandbox.Engine, err))
		return nil, nil, false
	case !info.Rootless:
		done()
		report("ERROR", "engine", fmt.Sprintf("%s is a rootful engine: a container escape would land as root there (sandbox spike)", f.Sandbox.Engine))
		return nil, nil, false
	}
	report("OK", "engine", fmt.Sprintf("podman %s, rootless, at %s", info.Podman, f.Sandbox.Engine))
	return d, done, true
}

// dirNames lists the folders in dir, or none when it can't be read.
func dirNames(dir string) (names []string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

// checkGrader says how many tasks the grader's folder holds, and that its two folders are there.
func checkGrader(f *schema.Factory, report func(level, what, msg string)) {
	g := f.Grader
	if g == nil {
		return
	}
	tasks, err := os.ReadDir(g.TasksDir)
	if err != nil {
		report("ERROR", "grader", "tasks_dir: "+err.Error())
		return
	}
	n := 0
	for _, e := range tasks {
		if _, err := os.Stat(filepath.Join(g.TasksDir, e.Name(), "task.toml")); err == nil {
			n++
		}
	}
	if st, err := os.Stat(g.SuiteDir); err != nil || !st.IsDir() {
		report("ERROR", "grader", "suite_dir "+g.SuiteDir+" is not a folder")
		return
	}
	report("OK", "grader", fmt.Sprintf("%d task(s) in %s, suites in %s", n, g.TasksDir, g.SuiteDir))
	if m, c := g.Limits(); m == "" || c == 0 {
		report("WARN", "grader", "the grader's container runs with no memory or CPU limit (grader.memory: none or cpus: 0); a suite that hangs or leaks is held by the timeout only")
	}
}

// checkTree walks the instance tree from root, checking out nothing, and warns when a public
// umbrella lists a private child: its name shows in .gitmodules (spec §3.1).
func (c *command) checkTree(root string, report func(level, what, msg string)) {
	nodes, present := 0, 0
	err := tree.Walk(c.ctx, root, func(n tree.Node) error {
		where := n.Path
		if where == "" {
			where = "."
		}
		nodes++
		if n.Present {
			present++
		}
		if n.Umbrella != nil {
			for _, p := range n.Umbrella.Leaks() {
				report("WARN", "tree", fmt.Sprintf("the public umbrella %s lists the private child %s; its name shows in .gitmodules", where, p))
			}
		}
		return nil
	})
	if err != nil {
		report("ERROR", "tree", err.Error())
		return
	}
	report("OK", "tree", fmt.Sprintf("%s: %d nodes, %d checked out", root, nodes, present))
}

// checkGraph reports what checkGraphChoices does of the graph pack, or that a pin of the project refuses it, and each prompt of the graph pack that names, in backticks, an input its session does not
// declare (ruling R66): the prompts of the pack, and the implementer prompts of the realms of the store, which
// the pack's loops with no prompt of their own take. A run would refuse the same graph at its start.
func checkGraph(configPath string, f *schema.Factory, pins *schema.Umbrella, project string, pack *realm.Realm, report func(level, what, msg string)) {
	g, err := schema.LoadGraph(filepath.Join(pack.Dir, pack.Pack.Graph))
	if err != nil {
		report("ERROR", "graphs", pack.Name+": "+err.Error())
		return
	}
	if err := run.CheckPackPin(pins, project, pack); err == nil {
		checkGraphChoices(configPath, f, pack.Name, g, report)
	} else if pins.Graph != "" && pins.Graph != pack.Name {
		report("SKIP", "graphs", pack.Name+": a run of it is refused: "+err.Error()) // as for the other packs of any store
	} else {
		report("WARN", "graphs", pack.Name+": a run of it is refused: "+err.Error())
	}
	if err := g.CheckPrompts(pack.Dir); err != nil {
		report("ERROR", "graphs", pack.Name+": "+err.Error())
	}
	// A store that cannot be read, a realm that does not load, and a config with no realms section are reported by
	// checkRealms, so this walk leaves them out rather than report them twice.
	var realms []*realm.Realm
	if f.Realms != nil {
		entries, _ := os.ReadDir(f.Realms.Dir)
		for _, e := range entries {
			dir := filepath.Join(f.Realms.Dir, e.Name())
			if _, err := os.Stat(filepath.Join(dir, "pack.yaml")); err != nil {
				continue // not a realm leaf
			}
			if r, err := realm.Load(dir); err == nil {
				realms = append(realms, r)
			}
		}
	}
	if err := run.CheckRealmPrompts(g, realms); err != nil {
		report("ERROR", "graphs", pack.Name+": "+err.Error())
	}
}
