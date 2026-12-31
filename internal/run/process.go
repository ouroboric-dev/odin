package run

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/process"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/library"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/tree"
	"go.yaml.in/yaml/v3"
)

// A run of a library graph (spec §3.9) resolves the graph from its libraries into a process pack in <run>/process/,
// and runs that pack as it runs a graph pack: Prepare reads it as a plain folder (realm.LoadPlain), and a resume
// reads it again, never the libraries: those it only compares (newrun.go).

// processDir is the process pack's folder in a run's folder.
const processDir = "process"

// processFile is the process record (ygg.process/v1) in the process pack.
const processFile = "process.json"

// libraryRef is the shape of a library graph's reference: <library>/<graph> (spec §3.9).
var libraryRef = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*/[a-z][a-z0-9-]*$`)

// LibraryGraph reports whether --graph ref names a graph of a library: <library>/<graph>, where the library is one
// of cfg's libraries. Anything else is a graph pack, by name or by path, as before; ./ before a path forces a path.
func LibraryGraph(ref string, cfg *schema.Factory) bool {
	if !libraryRef.MatchString(ref) {
		return false
	}
	lib, _, _ := strings.Cut(ref, "/")
	_, ok := cfg.Libraries[lib]
	return ok
}

// libraryRun reports whether o runs a library graph: the graph is one by LibraryGraph against o.Config. It returns
// factory.yaml as it read and parsed it, for the resolver and for Prepare, so both use the same bytes. A config that
// cannot be read or parsed is refused here when --set or --library is given, with the config's own error; otherwise
// it is no library run here, and Prepare refuses it with the words it always used. A graph pack refuses --set and
// --library, which only a library graph reads.
func libraryRun(o Options) (*schema.Factory, []byte, bool, error) {
	cfg, data, err := readFactory(o.Config)
	switch {
	case err == nil && LibraryGraph(o.Graph, cfg):
		return cfg, data, true, nil
	case err != nil && (len(o.Set) > 0 || len(o.Libraries) > 0):
		return nil, nil, false, err
	case len(o.Set) > 0:
		return nil, nil, false, fmt.Errorf("--set applies to a library graph (<library>/<graph>, a library of factory.yaml), and --graph %s is not one", o.Graph)
	case len(o.Libraries) > 0:
		return nil, nil, false, fmt.Errorf("--library applies to a library graph (<library>/<graph>, a library of factory.yaml), and --graph %s is not one", o.Graph)
	}
	return nil, nil, false, nil
}

// readFactory reads and parses factory.yaml as Prepare does, with the same errors.
func readFactory(config string) (*schema.Factory, []byte, error) {
	p, err := filepath.Abs(config)
	if err != nil {
		return nil, nil, err
	}
	cfg, data, err := credentials.Load(p, adapters.All)
	if err != nil {
		return nil, nil, err
	}
	return cfg, data, nil
}

// parseSet reads the --set values: <name>=<value>, the name and the value trimmed, each name once. The value stays
// text: the resolver reads it by the parameter's kind and bounds (spec §3.5).
func parseSet(set []string) (map[string]string, error) {
	out := map[string]string{}
	for _, kv := range set {
		name, value, ok := strings.Cut(kv, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || name == "" {
			return nil, fmt.Errorf("--set %q is not <name>=<value>", kv)
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("--set %s is given twice; give each parameter one value", name)
		}
		out[name] = value
	}
	return out, nil
}

// readLibrary is a library as the run reads it: from its folder at a commit, or from the folder as it is (local).
type readLibrary struct {
	dir, commit   string
	pinned, local bool
	headErr       error // the library has no pin and its HEAD could not be read: an error once the resolution reaches it
}

// lazyFS opens a library's tree when the resolution first reads it, so a library the graph never reaches is never
// read, and a folder that cannot be read refuses only a run that reaches it.
type lazyFS struct {
	once sync.Once
	open func() (fs.FS, error)
	fsys fs.FS
	err  error
}

func (l *lazyFS) get() (fs.FS, error) {
	l.once.Do(func() { l.fsys, l.err = l.open() })
	return l.fsys, l.err
}

func (l *lazyFS) Open(name string) (fs.File, error) {
	f, err := l.get()
	if err != nil {
		return nil, err
	}
	return f.Open(name)
}

func (l *lazyFS) Lstat(name string) (fs.FileInfo, error) {
	f, err := l.get()
	if err != nil {
		return nil, err
	}
	return fs.Lstat(f, name)
}

func (l *lazyFS) ReadLink(name string) (string, error) {
	f, err := l.get()
	if err != nil {
		return "", err
	}
	return fs.ReadLink(f, name)
}

func (l *lazyFS) Stat(name string) (fs.FileInfo, error) {
	f, err := l.get()
	if err != nil {
		return nil, err
	}
	return fs.Stat(f, name)
}

func (l *lazyFS) ReadDir(name string) ([]fs.DirEntry, error) {
	f, err := l.get()
	if err != nil {
		return nil, err
	}
	return fs.ReadDir(f, name)
}

func (l *lazyFS) ReadFile(name string) ([]byte, error) {
	f, err := l.get()
	if err != nil {
		return nil, err
	}
	return fs.ReadFile(f, name)
}

// libraries builds the resolution's libraries: each of factory.yaml's, at the project's pin, else at its folder's
// HEAD, read through internal/library; and each --library from its folder as it is. A --library folder is opened as
// an os.Root, so no path or link leads out of it; the resolver bounds what it reads of it (process.MaxLibraryFiles,
// MaxLibraryBytes, MaxManifestBytes) and refuses a link or a file that is not regular in a part's folder. The
// returned function closes the local folders.
func libraries(cfg *schema.Factory, pins map[string]string, local map[string]string) (map[string]process.Library, map[string]readLibrary, func(), error) {
	libs, read := map[string]process.Library{}, map[string]readLibrary{}
	var roots []*os.Root
	closeAll := func() {
		for _, r := range roots {
			r.Close()
		}
	}
	for _, name := range slices.Sorted(maps.Keys(local)) {
		if _, ok := cfg.Libraries[name]; !ok {
			closeAll()
			return nil, nil, nil, fmt.Errorf("--library %s: factory.yaml has no library %s (its libraries: %s); --library reads one of them from another folder",
				name, name, strings.Join(slices.Sorted(maps.Keys(cfg.Libraries)), ", "))
		}
		dir, err := filepath.Abs(local[name])
		if err != nil {
			closeAll()
			return nil, nil, nil, err
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			closeAll()
			return nil, nil, nil, fmt.Errorf("--library %s=%s: %w", name, local[name], err)
		}
		roots = append(roots, root)
		libs[name] = process.Library{Name: name, FS: root.FS(), Local: true}
		read[name] = readLibrary{dir: dir, local: true}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Libraries)) {
		if _, ok := local[name]; ok {
			continue
		}
		dir := cfg.Libraries[name].Dir
		rl := readLibrary{dir: dir, commit: pins[name], pinned: pins[name] != ""}
		if !rl.pinned {
			rl.commit, rl.headErr = library.Head(dir)
		}
		commit, headErr := rl.commit, rl.headErr
		libs[name] = process.Library{Name: name, Commit: commit, FS: &lazyFS{open: func() (fs.FS, error) {
			if headErr != nil {
				return nil, headErr
			}
			return library.Open(dir, commit)
		}}}
		read[name] = rl
	}
	return libs, read, closeAll, nil
}

// resolved is a library graph resolved before Prepare: the resolution, the libraries it read that the run pins, and
// the notes the run gives on one line each.
type resolved struct {
	res   *process.Resolved
	pin   map[string]string // library: the commit the run pins it at, for each library read at HEAD
	notes []string
}

// resolveProcess resolves the library graph o.Graph for the project, whose umbrella is u (nil for none).
func resolveProcess(o Options, cfg *schema.Factory, u *schema.Umbrella) (*resolved, error) {
	set, err := parseSet(o.Set)
	if err != nil {
		return nil, err
	}
	var pins map[string]string
	if u != nil {
		pins = u.Libraries
	}
	libs, read, closeAll, err := libraries(cfg, pins, o.Libraries)
	if err != nil {
		return nil, err
	}
	defer closeAll()
	// The engine switches a loop may name are jormungandr's (spec §3.3).
	res, err := process.Resolve(process.Request{Graph: o.Graph, Libraries: libs, Run: set, Factory: cfg.Params[o.Graph], Switches: jormungandr.Switches()})
	if err != nil {
		return nil, err
	}
	out := &resolved{res: res, pin: map[string]string{}}
	reached := map[string]bool{}
	for _, p := range res.Record.Parts {
		lib, _, _ := strings.Cut(p.Ref, "/")
		reached[lib] = true
	}
	for _, name := range slices.Sorted(maps.Keys(reached)) {
		rl, ok := read[name]
		if !ok || rl.local || rl.pinned {
			continue
		}
		out.pin[name] = rl.commit
		changed, err := library.Changes(rl.dir)
		if err != nil {
			return nil, err
		}
		if len(changed) > 0 {
			out.notes = append(out.notes, fmt.Sprintf("The library %s (%s) has changes that are not committed (%s): the run reads its HEAD, %s, and pins it.",
				name, rl.dir, listSome(changed, 5), rl.commit[:12]))
		}
	}
	return out, nil
}

// listSome lists the first n names, and how many more there are.
func listSome(names []string, n int) string {
	if len(names) <= n {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:n], ", "), len(names)-n)
}

// packFile is the process pack's pack.yaml: a graph pack with no recipe.
type packFile struct {
	Name        string `yaml:"name"`
	Version     string `yaml:"version"`
	Graph       string `yaml:"graph"`
	DesignInput bool   `yaml:"design_input,omitempty"`
}

// writePack writes the process pack into dir, which must not exist yet: pack.yaml, graph.yaml and the prompts. The
// process record comes once Prepare has recorded the skills (writeProcessRecord).
func writePack(dir string, res *process.Resolved) error {
	pack, err := yaml.Marshal(packFile{Name: res.Name, Version: res.Version, Graph: "graph.yaml", DesignInput: res.DesignInput})
	if err != nil {
		return err
	}
	files := map[string][]byte{"pack.yaml": pack, "graph.yaml": res.FlatYAML}
	for p, b := range res.Files {
		if !filepath.IsLocal(filepath.FromSlash(p)) || files[p] != nil || p == processFile {
			return fmt.Errorf("the resolved graph names the prompt %q, which is not a path the process pack may hold", p)
		}
		files[p] = b
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		file := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(file, files[p], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// writeProcessRecord writes process.json into the process pack, with the hash of the run's skills and the process's
// fingerprint, and records both hashes in the setup for run.json. The pack's hash is taken again, with the record in
// it, so a resume compares the whole pack.
func (s *Setup) writeProcessRecord(rec schema.Process) error {
	rec.SkillsSHA256 = s.Skills.Hash
	rec.Fingerprint = schema.ProcessFingerprint(rec)
	if err := rec.Check(); err != nil {
		return fmt.Errorf("the process record of %s: %w", rec.Graph, err)
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.WriteFile(filepath.Join(s.GraphPack.Dir, processFile), data, 0o644); err != nil {
		return err
	}
	again, err := realm.LoadPlain(s.GraphPack.Dir)
	if err != nil {
		return err
	}
	s.GraphPack.Hash = again.Hash
	s.procSHA256, s.fingerprint = sum(data), rec.Fingerprint
	return nil
}

// CheckGraph refuses for a new run what its graph and its config alone tell: a graph that is not there or does not
// resolve, and a step with no agent and model or no place (planSteps). ygg run asks it before it copies the project; Prepare
// refuses the same later. u is the project file of the commit that the run starts from, which pins the libraries.
func CheckGraph(o Options, u *schema.Umbrella) error {
	c, err := readGraph(o, u)
	if err != nil {
		return err
	}
	return canRun(o.Hooks.Gateways, c.steps)
}

// canRun refuses steps that have their places, and that this ygg cannot run all the same yet.
func canRun(engines gateway.Engines, steps []Step) error {
	if err := checkReached(engines, steps); err != nil {
		return err
	}
	_, err := agentsOf(steps)
	return err
}

// checked is what a new run's config and graph alone tell: the name of the graph as it is run, and its steps with their
// places (planSteps).
type checked struct {
	cfg   *schema.Factory
	name  string
	steps []Step
	notes []string // of the libraries
}

func readGraph(o Options, u *schema.Umbrella) (*checked, error) {
	cfg, _, lib, err := libraryRun(o)
	if err != nil {
		return nil, err
	}
	var notes []string
	name, graph := o.Graph, (*schema.Graph)(nil)
	if lib {
		rv, err := resolveProcess(o, cfg, u)
		if err != nil {
			return nil, err
		}
		graph, notes = rv.res.Flat, rv.notes
	} else {
		if cfg, _, err = readFactory(o.Config); err != nil {
			return nil, err
		}
		var graphs *realm.Store
		if cfg.Graphs != nil {
			graphs = &realm.Store{Dir: cfg.Graphs.Dir, Kind: "graph"}
		}
		dir, _, err := realm.Resolve(o.Graph, graphs, "graph")
		if err != nil {
			return nil, err
		}
		pack, err := realm.Load(dir)
		if err != nil {
			return nil, err
		}
		if pack.Pack.Graph == "" {
			return nil, noGraph(pack)
		}
		name = pack.Name
		file := filepath.Join(pack.Dir, pack.Pack.Graph)
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if graph, err = schema.ParseGraph(file, data); err != nil {
			return nil, err
		}
	}
	steps, err := planSteps(cfg, o.Config, name, o.Serve, graph)
	if err != nil {
		return nil, err
	}
	return &checked{cfg, name, steps, notes}, nil
}

func noGraph(pack *realm.Realm) error {
	return fmt.Errorf("the pack %s holds no graph; --graph names a graph pack, such as software in Voluspa", pack.Name)
}

// startProcess starts a run of a library graph (spec §3.9): it resolves the graph, writes the process pack in the
// new run's folder, and prepares the run on that pack. A refusal removes the run's folder.
func startProcess(ctx context.Context, o Options, cfg *schema.Factory, cfgData []byte) (*Setup, string, error) {
	where := &Setup{Repos: map[string]tree.Node{}}
	if err := where.findProject(ctx, o.Project); err != nil {
		return nil, "", err
	}
	u := where.Project.Umbrella
	if err := refuseGraphPin(u, where.Project.Dir, o.Graph); err != nil {
		return nil, "", err
	}
	rv, err := resolveProcess(o, cfg, u)
	if err != nil {
		return nil, "", err
	}
	steps, err := planSteps(cfg, o.Config, o.Graph, o.Serve, rv.res.Flat) // Prepare asks it too, once the run has its folder
	if err != nil {
		return nil, "", err
	}
	if err := canRun(o.Hooks.Gateways, steps); err != nil {
		return nil, "", err
	}
	id, err := newDir(ctx, where.Project, o.ID)
	if err != nil {
		return nil, "", err
	}
	dir := Dir(where.Project.Dir, id)
	o.configData = cfgData
	setup, err := prepareProcess(ctx, o, dir, rv)
	if err != nil {
		os.RemoveAll(dir) // the run's own new folder: nothing ran
		return nil, "", err
	}
	return setup, id, nil
}

func prepareProcess(ctx context.Context, o Options, dir string, rv *resolved) (*Setup, error) {
	pack := filepath.Join(dir, processDir)
	if err := writePack(pack, rv.res); err != nil {
		return nil, err
	}
	po := o
	po.Graph, po.process, po.graphRef, po.localLibs = pack, true, rv.res.Record.Graph, rv.res.Record.Local
	setup, err := Prepare(ctx, po)
	if err != nil {
		return nil, err
	}
	if err := setup.writeProcessRecord(rv.res.Record); err != nil {
		return nil, err
	}
	setup.set, setup.localDirs = o.Set, map[string]string{}
	for name, dir := range o.Libraries {
		if setup.localDirs[name], err = filepath.Abs(dir); err != nil {
			return nil, err
		}
	}
	setup.pinLibs, setup.notes = rv.pin, slices.Concat(rv.notes, setup.notes)
	return setup, nil
}

// refuseGraphPin refuses a library run in a project that pins a graph pack (spec §3.9), naming the pin.
func refuseGraphPin(u *schema.Umbrella, project, graph string) error {
	if u == nil || u.Graph == "" {
		return nil
	}
	return fmt.Errorf("the project pins the graph %s %s (%s): it is built with that graph pack, so the library graph %s is refused; run %s",
		u.Graph, u.GraphVersion, filepath.Join(project, schema.UmbrellaFile), graph, shell.Line("--graph", u.Graph))
}

// pinList names library pins as a commit message and a refusal do: "NAME COMMIT12, …", sorted by name.
func pinList(pins map[string]string) string {
	var parts []string
	for _, name := range slices.Sorted(maps.Keys(pins)) {
		c := pins[name]
		if len(c) > 12 {
			c = c[:12]
		}
		parts = append(parts, name+" "+c)
	}
	return strings.Join(parts, ", ")
}

// pinLibraries pins each library the run read at its folder's HEAD, in the project's umbrella.yaml, in one commit
// ("Pin the libraries NAME COMMIT12, …"), as pinGraph pins a graph pack: from then on every run of the project reads
// them at those commits. The operator's own uncommitted edit of umbrella.yaml is not Odin's to commit.
func (r *Run) pinLibraries(ctx context.Context) error {
	pins := r.Setup.pinLibs
	if len(pins) == 0 {
		return nil
	}
	p := r.Setup.Project
	if p.Umbrella == nil {
		return fmt.Errorf("%s has no %s to pin the libraries %s in", p.Dir, schema.UmbrellaFile, pinList(pins))
	}
	what := "the libraries " + pinList(pins)
	return r.commitUmbrella(ctx, what, "Pin "+what, func(u *schema.Umbrella) {
		if u.Libraries == nil {
			u.Libraries = map[string]string{}
		}
		maps.Copy(u.Libraries, pins)
	})
}

// PinResult is what PinLibrary did: the commit the project pinned the library at before ("" for none) and the one it
// pins now. Moved is false when the pin was already there, and nothing was committed.
type PinResult struct {
	Old, New string
	Moved    bool
}

// PinLibrary is ygg library pin: it sets the pin of the library name in the umbrella.yaml of project to commit (empty: the
// library folder's HEAD), in a commit of umbrella.yaml alone ("Pin the library NAME at COMMIT12"). It refuses a library
// that factory.yaml (config) does not list, a commit the folder does not hold, and an umbrella.yaml with changes that
// are not committed. The folder is read through internal/library: no fetch, no transport. A run in flight does not
// read the pin again (it resumes on its process pack), so a move touches no run.
func PinLibrary(ctx context.Context, project, config, name, commit string) (*PinResult, error) {
	cfg, _, err := readFactory(config)
	if err != nil {
		return nil, err
	}
	lib, ok := cfg.Libraries[name]
	if !ok {
		return nil, fmt.Errorf("factory.yaml has no library %s (its libraries: %s); ygg library pin moves the pin of one of them",
			name, strings.Join(slices.Sorted(maps.Keys(cfg.Libraries)), ", "))
	}
	if commit == "" {
		if commit, err = library.Head(lib.Dir); err != nil {
			return nil, err
		}
	} else {
		held, err := library.Has(lib.Dir, commit)
		if err != nil {
			return nil, err
		}
		if !held {
			return nil, fmt.Errorf("the library %s (%s) holds no commit %s; ygg library pin moves a pin to a commit the folder has", name, lib.Dir, commit)
		}
	}
	root, rel, err := tree.FindRoot(ctx, project)
	if err != nil {
		return nil, err
	}
	nodes, err := tree.Resolve(ctx, root, rel)
	if err != nil {
		return nil, err
	}
	p := nodes[len(nodes)-1]
	if p.Kind != schema.ChildUmbrella || p.Umbrella == nil {
		return nil, fmt.Errorf("%s has no %s to pin the library %s in; --project names a project umbrella", project, schema.UmbrellaFile, name)
	}
	if u := p.Umbrella; u.Graph != "" {
		return nil, fmt.Errorf("the project pins the graph %s %s (%s): it is built with that graph pack, so it pins no library; run %s",
			u.Graph, u.GraphVersion, filepath.Join(p.Dir, schema.UmbrellaFile), shell.Line("--graph", u.Graph))
	}
	res := &PinResult{Old: p.Umbrella.Libraries[name], New: commit}
	if res.Old == commit {
		return res, nil
	}
	what := fmt.Sprintf("the library %s at %s", name, commit[:12])
	err = commitUmbrella(ctx, p, "ygg library pin", what, "Pin "+what, func(u *schema.Umbrella) {
		if u.Libraries == nil {
			u.Libraries = map[string]string{}
		}
		u.Libraries[name] = commit
	})
	res.Moved = err == nil
	return res, err
}

// checkProcessPack refuses to resume a library run whose process pack is gone, or whose process.json does not hash
// as run.json recorded: a resume reads the pack the run started with, never the libraries (spec §3.9). It returns the
// record that process.json holds.
func (s *State) checkProcessPack() (schema.Process, error) {
	var rec schema.Process
	if s.GraphDir == "" {
		return rec, errors.New("run.json records a process pack and no graph_dir to find it in; start a new run")
	}
	data, err := os.ReadFile(filepath.Join(s.GraphDir, processFile))
	if err != nil {
		return rec, fmt.Errorf("the run's process pack has no %s it can read (%v); a resume reads the pack the run started with, so start a new run", processFile, err)
	}
	if got := sum(data); got != s.ProcessSHA256 {
		return rec, fmt.Errorf("the process pack changed since the run started (%s: its sha256 is %s, and the run recorded %s); start a new run",
			filepath.Join(s.GraphDir, processFile), shortHash(got), shortHash(s.ProcessSHA256))
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return rec, fmt.Errorf("%s: %w", filepath.Join(s.GraphDir, processFile), err)
	}
	return rec, nil
}
