// Package cli is the ygg command line.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/layers"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/budget"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/delivery"
	"github.com/ouroboric-dev/odin/internal/engine"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
	"github.com/ouroboric-dev/odin/internal/waiter"
)

// Exit codes.
const (
	ExitDone    = 0 // the run finished, or the command succeeded
	ExitFailed  = 1 // a node failed, or a branch could not be delivered; fix the cause, then resume
	ExitRefused = 2 // bad usage or config: nothing ran
	ExitStopped = 3 // the run waits at an approval point
	ExitPaused  = 4 // the provider takes no more requests for now; resume once it does
	ExitBlocked = 5 // an unattended run finished, and gave up tasks whose loops gave up: they are listed first
)

const usage = `usage:
  ygg init       [--folder <dir>] [--engine <socket>] [--yes]
  ygg doctor     [--host] [--gpu] [--models] [--project <dir>] [--config <factory.yaml>] [--root <dir>]
  ygg project    init [--replace] [--dry-run] [--config <factory.yaml>] [<umbrella>]
  ygg project    sync [--project <dir>] [--depth <n>] [--dry-run]
  ygg project    deps bump <package> <version> --canary <leaf> [--rollout <leaf>]... [--host] [--project <dir>] [--config <factory.yaml>]
  ygg project    guardrails [--project <dir>]
  ygg library    pin <library> [<commit>] [--project <dir>] [--config <factory.yaml>]
  ygg layers     check [--children] [--parent <owner>/<repository>]
  ygg layers     show
  ygg endpoint   models <name> [--config <factory.yaml>]
  ygg run        [start] --graph <name|dir> [--project <dir>] [--config <factory.yaml>] [--serve <endpoint>[,<endpoint>]... | --serve <run file>] [--brief <file>] [--item <key>] [--design <dir>] [--resources <dir>] [--mode <mode>] [--workspace <name>] [--from <commit> | --disposable-clone] [--wait | --no-wait] [--dry-run [--json]]
  ygg run        resume  <run-id> [--project <dir>] [--config <factory.yaml>] [--serve <endpoint>[,<endpoint>]... | --serve <run file>] [--mode <mode>] [--wait | --no-wait]
  ygg run        approve <run-id> <gate> --seen <code> [--decisions <file> | --note <text>] [--live <repository>]... [--merged <repository>=<commit>]... [--part <repository>] [--project <dir>] [--config <factory.yaml>] [--mode <mode>] [--wait | --no-wait]
  ygg run        reject  <run-id> <gate> --seen <code> (--decisions <file> | --reason <text> [--overrule <finding>[,<finding>]]) [--project <dir>] [--config <factory.yaml>] [--mode <mode>] [--wait | --no-wait]
  ygg run        retry   <run-id> <task> [--reason <text>] [--project <dir>] [--config <factory.yaml>] [--mode <mode>] [--wait | --no-wait]
  ygg run        stop    <run-id> [--project <dir>]
  ygg run        review  <run-id> <gate> [--port <port> | --export <file>] [--project <dir>]
  ygg run        grade   <run-id> [--task <id>] [--project <dir>] [--config <factory.yaml>]
  ygg run        score   <run-id> --score <0-10> --well <text> --wrong <text> [--task <id>] [--project <dir>]
  ygg run        record  <run-id> [--project <dir>]
  ygg run        report  <run-id> [--commit] [--project <dir>]
  ygg run        report  [<run-id>] --redact [--config <factory.yaml>] [--output <file>] [--project <dir>]
  ygg run        push    <run-id> [--project <dir>]
  ygg run        rm [<run-id>...] [--level forget|run|clone] [--older-than <duration>] [--state <state>] [--workspace <name>] [--project <dir>] [--config <factory.yaml> | --no-containers] [--dry-run] [--apply] [--skip-refused] [--discard-unpushed]
  ygg run        clean [--project <dir> | --workspace <name>] [--config <factory.yaml>] [--apply]
  ygg view       status  <run-id> [--watch [--interval <duration>]] [--project <dir>]
  ygg view       metrics <run-id|first..last> [--json] [--repair-path] [--config <factory.yaml>] [--project <dir>]
  ygg view       metrics --ledger <file> [--config <factory.yaml>]
  ygg view       metrics --compare <run-id> <run-id> [--json] [--project <dir>]
  ygg view       board   [--project <dir>] | --all [--projects <file>]
  ygg backlog    list   [--stage <stage>]... [--json] [--project <dir>] [--config <factory.yaml>]
  ygg backlog    get    <key> [--json] [--project <dir>] [--config <factory.yaml>]
  ygg backlog    add    --title <title> [--body-file <file>] [--project <dir>] [--config <factory.yaml>]
  ygg backlog    update <key> [--title <title>] [--body-file <file>] [--state <state> | --stage <stage>] [--comment <text>] [--project <dir>] [--config <factory.yaml>]
  ygg backlog    delete <key> [--yes] [--project <dir>] [--config <factory.yaml>]
  ygg graph      [--config <factory.yaml>] [--port <port>] [--project <dir>] [--run <run-id>] [<name|dir>]
  ygg dashboard  serve [--port <port>] | url [--port <port>] | rotate-key [--port <port>]
  ygg dashboard  workspace add <name> <dir> | list | remove <name> | reindex <name> [--root <dir>]
  ygg models     [--models <file>] [--folder <dir>] setup [--weights <dir>] [--state <dir>] [--price <in:out[:cache_read]>] [--model <name>] [--yes]
  ygg models     [--models <file>] [--folder <dir>] start | stop | status | load <name> | template <name> | clean [--state] [--weights]
  ygg models     preset <models.yaml> | server <models.yaml> [--config <factory.yaml>] | sources <models.yaml> | image [--cuda-arch <list>] | build [--cuda-arch <list>] [--config <factory.yaml>]   (advanced)
  ygg sandbox    build (--realm <name|dir>)... | --all [--config <factory.yaml>]
exit codes: 0 done, 1 a node failed, or a branch could not be delivered or pushed, 2 refused, 3 stopped at an approval point, 4 paused: the provider takes no more requests for now,
  5 done, with tasks given up (unattended)
`

// Unsetenv, when it is set, takes a variable out of the program's own environment, so that no program ygg starts
// inherits a credential. Only cmd/ygg sets it, to os.Unsetenv; in-process tests leave it nil, and their environment
// alone.
var Unsetenv func(string) error

// Main runs one ygg command and returns its exit code.
func Main(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return MainWithInput(ctx, args, os.Stdin, stdout, stderr)
}

// MainWithInput is Main with the standard input given, for the one command that reads it: ygg bridge.
func MainWithInput(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return ExitRefused
	}
	var started *second
	if Detach && os.Getenv(secondMarker) != "" {
		var err error
		if started, err = becomeSecond(); err != nil { // before anything is read
			fmt.Fprintf(stderr, "ygg: %v\n", err)
			return ExitFailed
		}
		started.stdout, started.stderr = &switched{w: stdout}, &switched{w: stderr}
	}
	if started != nil {
		ctx = started.contexts(ctx)
	}
	c := newCommand(ctx, stdin, stdout, stderr)
	c.argv = args
	if started != nil {
		c.second, c.waits, c.asked = started, defaultWaits(), beforeAnswerActs
		c.out, c.err = shell.NewScreen(started.stdout), shell.NewScreen(started.stderr)
	}
	defer c.flush()
	defer c.closeCredentials() // a signal ends ctx and the command returns: no credential's command outlives ygg
	if Unsetenv != nil {
		if err := c.takeCredentials(Unsetenv); err != nil {
			return c.refuse(err)
		}
		credentials.UnsetOnLoad = Unsetenv
	}
	cmds := map[string]func([]string) int{
		"run": c.runGroup, "graph": c.graph,
		"doctor": c.doctor, "sandbox": c.sandbox, "models": c.models, "bridge": c.bridge, "dashboard": c.dashboardGroup, "library": c.libraryGroup, "layers": c.layersGroup, "endpoint": c.endpointGroup, "view": c.viewGroup, "backlog": c.backlogGroup, "runs": c.runs, "init": c.init, "project": c.project,
	}
	switch args[0] {
	case "--help", "-h", "help":
		fmt.Fprint(stdout, usage)
		return ExitDone
	}
	f, ok := cmds[args[0]]
	if !ok {
		shell.Tell(c.err, "ygg: unknown command %q\n%s", args[0], shell.Own(usage))
		return ExitRefused
	}
	code := f(args[1:])
	c.sendCode(code)
	return code
}

// newCommand is a command that writes to stdout and stderr through a shell.Screen: a terminal acts on nothing that it prints.
func newCommand(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) *command {
	return &command{ctx: ctx, in: stdin, out: shell.NewScreen(stdout), err: shell.NewScreen(stderr), rawOut: stdout, rawErr: stderr}
}

// flush ends what the command wrote.
func (c *command) flush() {
	for _, w := range []io.Writer{c.out, c.err} {
		if s, ok := w.(*shell.Screen); ok {
			s.Flush()
		}
	}
}

type command struct {
	ctx      context.Context
	in       io.Reader
	out, err io.Writer
	// What out and err write to: for the protocol of ygg bridge, and for the programs of the operator that give a credential, which may
	// talk to the person. nil is out and err themselves.
	rawOut, rawErr io.Writer
	host           hostPaths                  // the host files ygg doctor --host reads; the zero value is the real ones
	environ        func() []string            // the environment of the backlog adapter, the credentials and the report; nil means os.Environ
	unset          func(string) error         // takes a variable out of the process's environment; nil leaves it
	holder         *credentials.Holder        // the credentials of this process, made at their first use
	learnt         map[string]*schema.Factory // the configs the holder has taken, by path
	old            bool                       // the command starts nothing from a config, so one from before endpoints loads too

	warned    map[string]bool // the warnings of projectRuns that were printed: one that every project shares is printed once
	noFolders bool            // ygg view status leaves the project and the folder out: a person pastes the text

	beforeLock, beforeDelivery func()    // tests only: called by resumeDelivery between its two looks, and with the lock held
	ownProject                 bool      // ygg bridge: runStart's project was made for the run, which works in it as in a disposable clone
	hooks                      run.Hooks // tests only: parts of a run that is started, resumed, approved or rejected

	layers layers.Options // tests only: the source and the day of ygg layers; the zero value is git and now

	waits    *waits                     // how this command stays at the stop that it leaves (stay); nil starts no waiting process
	left     *leftStop                  // the stop that the command left the run at
	tookOver bool                       // the command took the run from a waiting process, whose place it takes
	build    string                     // tests only: in place of thisBuild
	settled  map[string]*schema.Factory // the configs that a posted answer was asked about, by path
	asked    func(context.Context)      // tests only: called by the waiting process, with the answer's context, once it asked its holder about a config

	noWait        bool   // --no-wait: this command leaves no process
	wait          bool   // --wait
	readDecisions []byte // the text of the file of --decisions, once read

	argv   []string // the arguments of ygg, which a second process is started with
	second *second  // what this command has in the second process, nil in any other
}

// flags holds every flag; each command reads the ones it defines.
type flags struct {
	project, config, graph, serve, realm, brief, mode, note, reason, decisions, root, task, canary, design, resources string
	overrule                                                                                                          string            // reject: --overrule
	seen                                                                                                              string            // approve, reject: --seen, the code of the stop that the answer is to
	part                                                                                                              engine.PartAnswer // approve: --live and --merged
	ledger                                                                                                            string            // metrics: --ledger
	realms, rollout                                                                                                   []string          // sandbox build: every --realm given; deps bump: every --rollout given
	all, host, gpu, models, json                                                                                      bool              // sandbox build: --all; deps bump: --host; metrics: --json
	repairPath                                                                                                        bool              // metrics: --repair-path
	replace, dryRun                                                                                                   bool              // starter: --replace, --dry-run; run: --dry-run
	score                                                                                                             int               // score: --score
	well, wrong                                                                                                       string            // score: --well, --wrong
	set                                                                                                               map[string]bool   // the flags given
	wait, noWait                                                                                                      bool              // run: --wait and --no-wait

	stages                                 []string          // backlog list: every --stage given
	title, bodyFile, comment, state, stage string            // backlog add and update
	sets                                   []string          // run: every --set given, as written
	libraries                              map[string]string // run: every --library given, by name
	workspace                              string            // run: --workspace, the run dashboard's workspace of the run
	yes                                    bool              // backlog delete: --yes
	disposable                             bool              // run: --disposable-clone, the run's project is a clone made for the run, which works in it
	from                                   string            // run: --from, the commit that the run starts from
	item                                   string            // run: --item, the tracker item key
	place                                  runcopy.Place     // a command with a run id: where the run is (findRun)
	command                                []string          // the command with its positional arguments (commandLine)
}

// operatorOf is what a run at place was made from, the zero value for one in place.
func operatorOf(place runcopy.Place) run.Operator {
	if !place.InCopy() {
		return run.Operator{}
	}
	return run.Operator{Project: place.Project, Start: place.Copy.Start, Branch: place.Copy.Branch}
}

// parse parses flags that may come before, between or after the positional arguments, and
// checks that there are exactly want of those.
func (c *command) parse(name string, args []string, want int, define func(*flag.FlagSet, *flags)) (*flags, []string, bool) {
	fs := flag.NewFlagSet("ygg "+name, flag.ContinueOnError)
	fs.SetOutput(c.err)
	f := &flags{}
	fs.StringVar(&f.project, "project", ".", "the project directory")
	fs.StringVar(&f.mode, "mode", "", "step-by-step, key-points or unattended")
	fs.Usage = func() {
		if intro := subHelp[name]; intro != "" {
			shell.Tell(c.err, "usage of ygg %s: %s\n", name, intro)
		} else {
			shell.Tell(c.err, "Usage of %s:\n", fs.Name())
		}
		printFlags(fs)
	}
	if define != nil {
		define(fs, f)
	}
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, nil, false
		}
		args = fs.Args()
		if len(args) == 0 {
			break
		}
		pos, args = append(pos, args[0]), args[1:]
	}
	if want >= 0 && len(pos) != want { // a negative want leaves the count to the command
		shell.Tell(c.err, "ygg %s: want %d argument(s), got %d\n%s", name, want, len(pos), shell.Own(usage))
		return nil, nil, false
	}
	f.set = map[string]bool{}
	fs.Visit(func(fl *flag.Flag) { f.set[fl.Name] = true })
	if f.wait && f.noWait {
		shell.Tell(c.err, "ygg: give --wait or --no-wait, not both\n")
		return nil, nil, false
	}
	f.noWait = f.noWait || f.set["wait"] && !f.wait // --wait=false
	c.noWait, c.wait = f.noWait, f.wait
	f.command = commandLine(name, pos...)
	if c.second != nil {
		absolutePaths(f)
	}
	return f, pos, true
}

// printFlags is fs.PrintDefaults without the flags that have no usage text: those are for a command that ygg itself starts.
func printFlags(fs *flag.FlagSet) {
	shown := flag.NewFlagSet(fs.Name(), flag.ContinueOnError)
	shown.SetOutput(fs.Output())
	fs.VisitAll(func(fl *flag.Flag) {
		if fl.Usage != "" {
			shown.Var(fl.Value, fl.Name, fl.Usage)
			shown.Lookup(fl.Name).DefValue = fl.DefValue
		}
	})
	shown.PrintDefaults()
}

func (c *command) mode(f *flags) (gungnir.Mode, bool) {
	if f.mode == "" {
		return "", true
	}
	m, err := gungnir.ParseMode(f.mode)
	if err != nil {
		shell.Tell(c.err, "ygg: %v\n", err)
		return "", false
	}
	return m, true
}

func (c *command) refuse(err error) int {
	c.sayLost(err)
	shell.Tell(c.err, "ygg: %v\n", err)
	return ExitRefused
}

// serveOf reads --serve for the config of the run, nil when it is not given. A config that did not load when the
// credentials were taken is refused here, also when it was mended since: run.Start would then start without --serve.
func (c *command) serveOf(f *flags) (*schema.Serve, error) {
	if !f.set["serve"] {
		return nil, nil
	}
	if cfg := c.learnt[f.config]; cfg != nil {
		return run.ReadServe(f.serve, cfg)
	}
	if _, err := loadFactory(f.config); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%s loads only now, and did not a moment ago: give the command again", f.config)
}

// runStart runs ygg run start: it starts a run.
func (c *command) runStart(args []string) int {
	f, _, ok := c.parse("run", args, 0, func(fs *flag.FlagSet, f *flags) {
		project := fs.Lookup("project")
		project.Usage, project.DefValue = "the project's own `folder`, which holds umbrella.yaml (default the nearest one at or above the current folder)", ""
		fs.StringVar(&f.config, "config", "", "the factory config, the one `file` that is tried (default factory.yaml in the current folder, else the one in the work folder of ygg init)")
		fs.StringVar(&f.graph, "graph", "", "the graph: <library>/<graph> of a library in factory.yaml's libraries, else a graph pack: a name found in factory.yaml's graphs.dir, or the directory that holds pack.yaml (./ forces a path)")
		waitFlags(fs, f)
		fs.StringVar(&f.realm, "realm", "", "no longer a flag of a run: a leaf's realm is pinned in the project (use --graph)")
		fs.StringVar(&f.brief, "brief", "", "the brief")
		fs.StringVar(&f.item, "item", "", "start the run from this ready tracker item: its `key`; the run keeps a copy of the item as item.json")
		fs.StringVar(&f.design, "design", "", "the design input: the folder of the company's identity; a graph that declares it needs one is refused without it; in any other, each website is then checked against its own design/ at the commit that its branch starts from")
		fs.StringVar(&f.resources, "resources", "", "the operator's resource files: a folder whose resources.yaml lists each file with one line on what it is")
		fs.StringVar(&f.workspace, "workspace", "", "the run dashboard's `workspace` of the run, one of ygg dashboard workspace list; default the config's workspace:")
		fs.BoolVar(&f.disposable, "disposable-clone", false, "the project is a clone made for this run: work in it, in place, make no copy and deliver nothing; the dashboard's delete may remove it with the run")
		fs.StringVar(&f.from, "from", "", "the `commit` of the project that the run starts from: an id, a branch or a tag (default the head of the project's default branch)")
		fs.StringVar(&f.serve, "serve", "", "which endpoints of the config serve the run: their `names` with commas between, where a step goes to the first that serves its model, or a run file (an argument with a / or ending in .yaml or .yml), which can name the endpoint of a step; it takes the place of the config's serve (default that, else the one endpoint that serves a model)")
		fs.BoolVar(&f.dryRun, "dry-run", false, "print each step with its agent, its model and the endpoint that would serve it, and start nothing; the config, the graph and the places are all it looks at, so a run can still be refused, such as for its brief or a credential")
		fs.BoolVar(&f.json, "json", false, "with --dry-run: print the steps as JSON, with the other endpoints that could serve each and how many of its sessions may run side by side")
		fs.Func("set", "a library graph: `name=value`, a value of one of the graph's parameters; repeat it for more", func(v string) error {
			f.sets = append(f.sets, v)
			return nil
		})
		fs.Func("library", "a library graph: `name=dir`, a library of factory.yaml read from this folder as it is, which the run pins nothing for; repeat it for more", func(v string) error {
			name, dir, ok := strings.Cut(v, "=")
			name, dir = strings.TrimSpace(name), strings.TrimSpace(dir)
			if !ok || name == "" || dir == "" {
				return fmt.Errorf("%q is not <name>=<dir>", v)
			}
			if _, dup := f.libraries[name]; dup {
				return fmt.Errorf("the library %s is given twice", name)
			}
			if f.libraries == nil {
				f.libraries = map[string]string{}
			}
			f.libraries[name] = dir
			return nil
		})
	})
	if !ok {
		return ExitRefused
	}
	if f.set["realm"] {
		return c.refuse(errors.New("use --graph; a leaf's realm is pinned in the project"))
	}
	if f.graph == "" {
		return c.refuse(errors.New("run needs --graph"))
	}
	if f.json && !f.dryRun {
		return c.refuse(errors.New("--json goes with --dry-run alone: it prints the steps as data"))
	}
	if f.disposable && f.set["from"] {
		return c.refuse(errors.New("give --from or --disposable-clone, not both: a run in a disposable clone starts from what is checked out there"))
	}
	if f.set["from"] && f.from == "" {
		return c.refuse(errors.New("--from needs a commit: an id, a branch or a tag"))
	}
	mode, ok := c.mode(f)
	if !ok {
		return ExitRefused
	}
	var err error
	if f.project, err = runProject(f); err != nil {
		return c.refuse(err)
	}
	f.place = runcopy.Place{Dir: f.project, Project: f.project}
	if f.config, err = foundConfig(f.set["config"], f.config); err != nil {
		return c.refuse(err)
	}
	if !f.set["config"] {
		done, err := run.CommittedConfig(c.ctx, f.config)
		if err != nil {
			return c.refuse(fmt.Errorf("%w; %s", err, asItIs))
		}
		defer done()
	}
	if c.second != nil {
		absolutePaths(f) // the config and the project that were found
	}
	if !f.dryRun && c.waitsFor(f, "") {
		if code, done := c.toSecond(false); done {
			return code
		}
	}
	ws, err := c.runWorkspace(f) // before Start, which makes the run's folder
	if err != nil {
		return c.refuse(err)
	}
	holder, err := c.holderFor(f.config)
	if err != nil {
		return c.refuse(err)
	}
	inPlace := f.disposable || c.ownProject
	if inPlace {
		if err := noProjectBelow(f.project); err != nil {
			return c.refuse(err)
		}
	}
	if inPlace && !f.dryRun && c.learnt[f.config] != nil { // it loaded; run.Start refuses one that did not, in its own words
		shell.Tell(c.out, "project: %s\nconfig: %s\n", f.project, absolute(f.config))
	}
	o := run.Options{Project: f.project, Config: f.config, Graph: f.graph, Brief: f.brief, Design: f.design, Resources: f.resources, Mode: mode,
		CommandProject: f.named(), Set: f.sets, Libraries: f.libraries, Credentials: holder, Hooks: c.hooks}
	if o.Serve, err = c.serveOf(f); err != nil {
		return c.refuse(err)
	}
	if f.dryRun {
		return c.dryRun(f, o, inPlace)
	}
	var tracker *itemTracker
	refused := errors.New("the item is refused") // readItem has said why
	if f.set["item"] {
		if f.item == "" {
			return c.refuse(errors.New("--item needs a tracker item key"))
		}
		asked := *f // the tracker is that of the operator's project, and not of the copy
		o.ReadItem = func(context.Context) (*run.Item, error) {
			it, t, _ := c.readItem(&asked)
			if it == nil {
				return nil, refused
			}
			tracker = t
			return it, nil
		}
	}
	undo, root := func() {}, ""
	if !inPlace {
		b, err := c.beginCopy(o, f.from, nil)
		if err != nil {
			return c.refuse(err)
		}
		for _, w := range b.warnings {
			shell.Tell(c.err, "ygg: warning: %s\n", w)
		}
		o, undo, root = b.options, b.undo, filepath.Dir(b.place.Dir)
		f.place, f.project = b.place, b.place.Dir // from here on, what is read and said of the run is in its copy
	}
	r, err := run.Start(c.ctx, o)
	var failed *run.Failed
	if err != nil && r != nil { // its last write of run.json did not work; the first one did
		failed = &run.Failed{ID: r.State.ID, Err: err}
		r.Close()
		err = failed
	}
	if err != nil {
		undo()
	}
	if errors.Is(err, refused) {
		return ExitRefused
	}
	if errors.As(err, &failed) { // it started, so run.json records it: fix the cause, then resume
		c.sayLost(err)
		c.indexFailedStart(ws, f, failed.ID)
		if tracker != nil {
			if st, lerr := run.LoadState(run.Dir(f.project, failed.ID)); lerr == nil {
				tracker.takes(f.project, st)
				tracker.started(c.ctx, c.err)
				tracker.once(c.ctx, c.err, itemNeedsYou, nil, fmt.Sprintf("%s failed %d", itemNeedsYou, st.Position), nil, run.Dir(f.project, failed.ID))
			}
		}
		sandboxed := c.learnt[f.config] != nil && c.learnt[f.config].Sandbox != nil
		why := failed.Err
		if c.ctx.Err() != nil && f.place.InCopy() {
			why = errors.New("it was interrupted while it began")
		}
		shell.Tell(c.err, "Run %s failed: %v\n%s%s", failed.ID, why, shell.Own(inItsCopy(f.place)), shell.Own(resumeHint(run.Command(f.named(), "run resume", failed.ID), failed.ID, sandboxed)))
		return ExitFailed
	}
	if err != nil {
		return c.refuse(c.interrupted(root, err))
	}
	defer r.Close()
	r.Say = c.sayOfGateway
	if tracker != nil {
		tracker.takes(r.Project, r.State)
		tracker.started(c.ctx, c.err)
	}
	c.indexStart(ws, r.Dir, r.State.Graph, f.brief, r.State.Leaves, f.disposable)
	shell.Tell(c.out, "Run %s started in %s mode.\n", r.State.ID, r.State.Mode)
	if f.place.InCopy() {
		shell.Tell(c.out, "It works in a copy of the project: %s\n", f.place.Dir)
	}
	for _, n := range slices.Concat(r.Setup.Table().Lines(), r.Notes, engine.NoTaskBelow(r)) {
		shell.Tell(c.out, "%s\n", n)
	}
	return c.advance(r)
}

// resumeHint tells the operator how to go on after a failure, and what a resume does to the leaves. In a run with a sandbox no scan
// has seen the files of a session that was cut off, so they are not saved (run.DiscardWork).
func resumeHint(resume, id string, sandboxed bool) string {
	what := "changes made since are saved under refs/ygg/%s/discarded/"
	if sandboxed {
		what = "commits made since are kept under refs/ygg/%s/discarded/, and files that are not committed are discarded and not saved, since no scan has seen them"
	}
	return fmt.Sprintf("Fix the cause, then run: %s\n"+
		"A resume puts each leaf back to its last checkpoint; "+what+".\n", resume, id)
}

// inItsCopy says where the work of a run that is not done is, "" for a run in place.
func inItsCopy(place runcopy.Place) string {
	if !place.InCopy() {
		return ""
	}
	return fmt.Sprintf("The run's work is in its copy, %s. It comes to your repositories when the run is done.\n", shown(place.Dir))
}

// placeOfRun is the place of a run that this command works on. When the note of its copy cannot be read any more, its folders are
// known all the same, and err says why.
func placeOfRun(r *run.Run) (place runcopy.Place, err error) {
	if r.Operator == "" {
		return runcopy.Place{Dir: r.Project, Project: r.Project}, nil
	}
	if place, err = placeOf(r.Dir); err == nil && !place.InCopy() {
		err = fmt.Errorf("%s is no longer the copy that ygg made", r.Project)
	}
	if err != nil {
		place = runcopy.Place{Dir: r.Project, Project: r.Operator}
	}
	return place, err
}

// waitFlags adds the --wait and --no-wait of a command that can leave a run at a stop.
func waitFlags(fs *flag.FlagSet, f *flags) {
	fs.BoolVar(&f.wait, "wait", false, "leave a process that waits at the run's stops and holds its credentials, as a command with a terminal does")
	fs.BoolVar(&f.noWait, "no-wait", false, "leave no process, also with a terminal; a process that waits ends after this answer")
}

// continuedConfigFlag adds the --config of a command that goes on with a run.
func continuedConfigFlag(fs *flag.FlagSet, f *flags) {
	fs.StringVar(&f.config, "config", "", "the factory config `file` that the run goes on with and records (default the one it recorded, which must be unchanged when it lies in a project)")
}

// open opens a run for resume, approve, reject and grade with f.config (continued), and says where Open saved what it discarded.
func (c *command) open(f *flags, id string) (*run.Run, int) {
	mode, ok := c.mode(f)
	if !ok {
		return nil, ExitRefused
	}
	holder, err := c.holderFor(f.config)
	if err != nil {
		return nil, c.refuse(err)
	}
	r, err := run.OpenWith(c.ctx, f.project, id, mode, c.hooks, run.WithOperator(operatorOf(f.place)), run.WithCredentials(holder), run.WithConfig(f.config), run.WithServe(f.serve), run.WithCommandProject(f.named()))
	if err != nil {
		return nil, c.refuse(err)
	}
	for _, s := range r.Saved {
		shell.Tell(c.err, "ygg: %s\n", s)
	}
	c.tellWarnings(r)
	for _, line := range r.Moved {
		shell.Tell(c.out, "%s\n", oneLine(line))
	}
	r.Say = c.sayOfGateway
	return r, ExitDone
}

// sayOfGateway shows one line that the run has to say while it goes on, such as that of a restart of its gateway.
func (c *command) sayOfGateway(line string) { shell.Tell(c.err, "%s\n", line) }

func (c *command) resume(args []string) int {
	f, pos, ok := c.parse("run resume", args, 1, func(fs *flag.FlagSet, f *flags) {
		continuedConfigFlag(fs, f)
		fs.StringVar(&f.serve, "serve", "", "which endpoints of the config serve the steps that are left, as for ygg run start: `names` with commas between, or a run file (default the places that the run recorded)")
		waitFlags(fs, f)
	})
	if !ok {
		return ExitRefused
	}
	if f.set["serve"] && f.serve == "" {
		return c.refuse(errors.New("--serve needs the names of endpoints, or a run file"))
	}
	if err := c.findRun(f, pos[0]); err != nil {
		return c.refuse(err)
	}
	gateway := killedWithGateway(run.Dir(f.project, pos[0]))
	defer func() { c.sayLeft(f.place, pos[0], gateway) }() // once the run is closed
	if code, ok := c.resumeDelivery(f.place, pos[0]); ok {
		return code
	}
	if code, done := c.handOn(f, pos[0]); done {
		return code
	}
	if err := c.takeOver(f, pos[0], false, c.standsStill(f, pos[0])); err != nil {
		return c.refuse(err)
	}
	done, err := c.checkThenSendPending(f, pos[0], false)
	if err != nil {
		return c.refuse(err)
	}
	defer done()
	r, code := c.open(f, pos[0])
	if r == nil {
		return code
	}
	defer r.Close()
	defer func() { gateway = gateway && r.Gateway == nil }() // opening them removes what an earlier ygg left of them
	switch r.State.Status {
	case run.StatusDone:
		return c.refuse(nothingToResume(r.State.ID))
	case run.StatusStopped:
		// advance reports the gate it waits at, and saves the run with a --mode or --config switch made at this pause. A
		// stop that it refuses writes nothing, so it switches nothing.
		return c.advance(r)
	}
	if err := r.Resumed(strings.Join(r.Saved, "; ")); err != nil {
		return c.refuse(err)
	}
	return c.advance(r)
}

// decide approves or rejects a run's pending stop with what the person gives: a decisions file (ygg.decisions/v1:
// decisions under ids of their own, answers to the design's open questions, and for a rejection the reason), or its
// shorthand, --note (a file with one decision, under the next free id note-<gate>, note-<gate>-2, …) or --reason (a file with only the reason). The file is
// read and checked before the run is opened, so a refused one changes nothing.
func (c *command) decide(name string, args []string) int {
	f, pos, ok := c.parse("run "+name, args, 2, func(fs *flag.FlagSet, f *flags) {
		continuedConfigFlag(fs, f)
		waitFlags(fs, f)
		fs.StringVar(&f.seen, "seen", "", "the `code` of the stop that this answers, as the command that ygg printed for the stop has it; needed")
		if name == "approve" {
			fs.StringVar(&f.decisions, "decisions", "", "a ygg.decisions/v1 `file`: decisions under ids of your own, and answers to the design's open questions by their ids; not with --note")
			fs.StringVar(&f.note, "note", "", "shorthand for a decisions file with one decision, whose `text` is this one line, under the next free id: note-<gate>, then note-<gate>-2, …")
			fs.Func("live", "only at part-done: what the plan asks of this `repository` is live, for the part that waits; repeat it for more", func(v string) error {
				f.part.Live = append(f.part.Live, v)
				return nil
			})
			fs.StringVar(&f.part.Part, "part", "", "only at part-done: the `repository` of the part that waits, for which the answer is; it is refused at the stop of another part")
			fs.Func("merged", "only at part-done: `repository=commit`, the last commit of the part as it was merged, when ygg can't tell; it says too that the plan still holds; repeat it for more", func(v string) error {
				i := strings.LastIndex(v, "=")
				if i < 1 || i == len(v)-1 {
					return errors.New("want <repository>=<commit>")
				}
				if _, twice := f.part.Merged[v[:i]]; twice {
					return fmt.Errorf("%q is named twice", v[:i])
				}
				if f.part.Merged == nil {
					f.part.Merged = map[string]string{}
				}
				f.part.Merged[v[:i]] = v[i+1:]
				return nil
			})
		} else {
			fs.StringVar(&f.decisions, "decisions", "", "a ygg.decisions/v1 `file`: the reason, which a rejection needs, and decisions and answers as for approve; not with --reason")
			fs.StringVar(&f.reason, "reason", "", "shorthand for a decisions file with only the reason, this one line of `text`: why the work goes back")
			fs.StringVar(&f.overrule, "overrule", "", "the `ids` of the reviewers' open findings that the reason overrules, with commas between them, in the loop "+
				"the work goes back to; only with --reason, which is the proof of each; never a check's finding")
		}
	})
	if !ok {
		return ExitRefused
	}
	if err := atItsGate(f, pos[1]); err != nil {
		return c.refuse(err)
	}
	if err := c.findRun(f, pos[0]); err != nil {
		return c.refuse(err)
	}
	// Before a source is asked or anything is sent: an answer to another stop changes nothing (change a-run-that-waits).
	if err := c.checkSeen(f, pos[0], pos[1]); err != nil {
		return c.refuse(err)
	}
	text := c.decisions() // of the file of --decisions, which is read once: a shell may have made it of a command
	q, err := checkedAnswer(f, name, pos[1], func() (d schema.Decisions, err error) {
		if text != nil {
			return engine.ParseDecisions(f.decisions, text)
		}
		text, d, err = engine.ReadDecisionsText(f.decisions)
		c.readDecisions = text
		return d, err
	})
	if err != nil {
		return c.refuse(err)
	}
	if c.second != nil && c.second.takeOver {
		if err := c.takeOver(f, pos[0], false, func() error { return c.checkSeen(f, pos[0], q.gate) }); err != nil {
			return c.refuse(err)
		}
	} else {
		if code, sent := c.toWaiting(f, pos[0], q, text); sent {
			return code
		}
		if c.waitsFor(f, pos[0]) {
			if code, done := c.toSecond(false); done {
				return code
			}
		}
	}
	return c.act(f, pos[0], q)
}

// answering is an answer as it was given, read and checked before the run is opened.
type answering struct {
	name, gate string
	overrule   []string
	d          schema.Decisions
}

// atItsGate refuses the flags of part-done at another approval point.
func atItsGate(f *flags, gate string) error {
	if (f.set["live"] || f.set["merged"] || f.set["part"]) && gate != string(gungnir.GatePartDone) {
		return fmt.Errorf("--live, --merged and --part answer the approval point %s, and no other", gungnir.GatePartDone)
	}
	return nil
}

// checkedAnswer is the answer that the flags f of ygg run approve or reject give at gate, checked. file reads the decisions
// file of --decisions.
func checkedAnswer(f *flags, name, gate string, file func() (schema.Decisions, error)) (answering, error) {
	q := answering{name: name, gate: gate}
	shorthand := map[string]string{"approve": "note", "reject": "reason"}[name]
	// A person overrules a finding with a reason of their own (spec §4.6): checked before the run is opened.
	if f.set["overrule"] {
		switch {
		case name != "reject":
			return q, errors.New("--overrule goes with a rejection, not with an approval")
		case f.set["decisions"]:
			return q, errors.New("--overrule goes with --reason, not with --decisions: the one line of --reason is the proof of each finding it overrules")
		case !f.set["reason"] || strings.TrimSpace(f.reason) == "":
			return q, errors.New("--overrule needs --reason: the reason is the proof of each finding it overrules")
		}
		for _, id := range strings.Split(f.overrule, ",") {
			if id = strings.TrimSpace(id); id == "" {
				return q, errors.New("--overrule takes finding ids with commas between them, and one of these is empty")
			}
			q.overrule = append(q.overrule, id)
		}
	}
	var err error
	switch line := f.note + f.reason; {
	case f.set["decisions"] && f.set[shorthand]:
		err = fmt.Errorf("give --decisions or --%s, not both: --%s is shorthand for a decisions file", shorthand, shorthand)
	case f.set["decisions"]:
		q.d, err = file()
	case !singleLine(line):
		err = fmt.Errorf("--%s is one line of text, and this one has a control character or a line or paragraph separator; "+
			"a decisions file (--decisions) holds text of more lines", shorthand)
	case name == "reject":
		q.d = engine.Reason(f.reason)
	}
	return q, err
}

// act gives the answer q to run id and goes on with the run.
func (c *command) act(f *flags, id string, q answering) int {
	name, overrule, d := q.name, q.overrule, q.d
	shorthand := map[string]string{"approve": "note", "reject": "reason"}[name]
	partFlags := f.set["live"] || f.set["merged"] || f.set["part"]
	pos := []string{id, q.gate}
	done, err := c.checkThenSendPending(f, id, false)
	if err != nil {
		return c.refuse(err)
	}
	defer done()
	r, code := c.open(f, pos[0])
	if r == nil {
		return code
	}
	defer r.Close()
	if err := engine.CheckSeen(c.ctx, r.Project, r.Dir, r.State, pos[1], f.seen); err != nil { // again, with the lock held
		return c.refuse(err)
	}
	atPart := r.State.PendingGate == gungnir.GatePartDone && pos[1] == string(gungnir.GatePartDone) // a graph may have a node of that name
	if partFlags && !atPart && r.State.Pending == pos[1] {
		return c.refuse(fmt.Errorf("--live, --merged and --part answer a stop between two parts of a plan, and run %s waits at the node %s of its graph", r.State.ID, pos[1]))
	}
	saved, used, err := c.savedChoices(r, name, pos[1], f.set["decisions"], f.set[shorthand])
	if err != nil {
		return c.refuse(err)
	}
	switch {
	case used:
		d = saved
	case name == "approve" && !f.set["decisions"]:
		d = engine.Note(r, pos[1], f.note) // its id is the next one free in the run (ruling R47)
	}
	var taken, warnings []string
	switch {
	case name == "approve" && atPart:
		f.part.Login = run.CurrentUser()
		taken, warnings, err = engine.ApprovePart(c.ctx, r, d, f.part)
	case name == "approve":
		err = engine.Approve(c.ctx, r, pos[1], d)
	default:
		err = engine.RejectOverruling(c.ctx, r, pos[1], d, overrule)
	}
	if err != nil {
		return c.refuse(err)
	}
	for _, w := range taken { // before the run goes on, which can take hours
		shell.Tell(c.out, "%s\n", w)
	}
	for _, w := range warnings {
		shell.Tell(c.out, "Warning: %s.\n", w)
	}
	if name == "approve" && atPart && r.State.PendingGate == gungnir.GatePartDone && len(d.Decisions) > 0 {
		fmt.Fprintln(c.out, "Your note was kept with this approval. The run still waits.")
	}
	return c.advance(r)
}

// checkSeen is engine.CheckSeen of the run id as its files are now, with no lock.
func (c *command) checkSeen(f *flags, id, gate string) error {
	dir := run.Dir(f.project, id)
	s, err := run.LoadStateToRead(dir)
	if err != nil {
		return err
	}
	s.CommandProject = f.named()
	return engine.CheckSeen(c.ctx, f.project, dir, s, gate, f.seen)
}

// singleLine reports whether a shorthand is one line: no newline, carriage return, tab or other control character, and
// no line or paragraph separator (U+2028, U+2029). It is the rule that ygg-proof-run.sh applies to --note and
// --reason; a text of more lines goes in a decisions file.
func singleLine(text string) bool {
	return strings.IndexFunc(text, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) }) < 0
}

func (c *command) approve(args []string) int { return c.decide("approve", args) }
func (c *command) reject(args []string) int  { return c.decide("reject", args) }

// retry runs ygg run retry (spec §7.3): it takes up again a task that a run gave up, with the tasks blocked only because
// of it, and goes on with the run. The task is named by its id, as ygg view status prints it. It refuses, and changes
// nothing, when the run is running, when the task is not blocked, when it is blocked only because a task it depends
// on is blocked (the message names the task to take up), and when the run cannot be resumed. The first three are
// asked of the run's files before the run is opened, since opening a run that failed puts its leaves back.
func (c *command) retry(args []string) int {
	f, pos, ok := c.parse("run retry", args, 2, func(fs *flag.FlagSet, f *flags) {
		continuedConfigFlag(fs, f)
		waitFlags(fs, f)
		fs.StringVar(&f.reason, "reason", "", "one line of `text` for the task's implementer and reviewers: why the task is taken up again, and what to do this time")
	})
	if !ok {
		return ExitRefused
	}
	id, task := pos[0], pos[1]
	if !run.ValidID(id) {
		return c.refuse(fmt.Errorf("%q is not a run id", id))
	}
	if !singleLine(f.reason) {
		return c.refuse(errors.New("--reason is one line of text, and this one has a control character or a line or paragraph separator"))
	}
	if err := c.findRun(f, id); err != nil {
		return c.refuse(err)
	}
	project := f.project
	dir := run.Dir(project, id)
	s, err := run.LoadState(dir)
	if err != nil {
		return c.refuse(err)
	}
	held, known := runLocked(dir)
	if !known && s.Status != run.StatusDone { // a run that is done goes on: OpenForRetry takes its lock before it changes a thing
		return c.refuse(fmt.Errorf("%s (%s), and ygg run retry takes up a task of a run that nothing works on. %s takes the run's lock itself: it continues the run when the lock is free, which can start paid sessions", run.CannotTell, id, run.Command(f.named(), "run resume", id)))
	}
	if held {
		return c.refuse(fmt.Errorf("run %s is running: ygg run retry takes up a task of a run that is not running. Wait for it to end, or stop it, and then retry", id))
	}
	if held, _ := waiter.Held(dir); held {
		s.CommandProject = f.named()
		if _, err := engine.Retriable(s, task); err != nil { // before the process that waits is asked for anything
			return c.refuse(err)
		}
	}
	if code, done := c.handOn(f, id); done {
		return code
	}
	if err := c.takeOver(f, id, true, c.standsStill(f, id)); err != nil {
		return c.refuse(err)
	}
	var done func()
	if known { // the send writes run.json; when it cannot tell, the kept update waits for a later command
		done, err = c.checkThenSendPending(f, id, true)
	} else {
		done, err = c.continued(f, id)
	}
	if err != nil {
		return c.refuse(err)
	}
	defer done()
	if s, err = run.LoadState(dir); err != nil {
		return c.refuse(err)
	}
	s.CommandProject = f.named()
	if _, err := engine.Retriable(s, task); err != nil {
		return c.refuse(err)
	}
	mode, ok := c.mode(f)
	if !ok {
		return ExitRefused
	}
	holder, err := c.holderFor(f.config)
	if err != nil {
		return c.refuse(err)
	}
	r, err := run.OpenForRetry(c.ctx, project, id, mode, run.WithOperator(operatorOf(f.place)), run.WithCredentials(holder), run.WithConfig(f.config), run.WithCommandProject(f.named()))
	if err != nil {
		return c.refuse(fmt.Errorf("run %s can't be resumed, so no task of it can be taken up again: %w", id, err))
	}
	defer r.Close()
	r.Say = c.sayOfGateway
	for _, saved := range r.Saved {
		shell.Tell(c.err, "ygg: %s\n", saved)
	}
	c.tellWarnings(r)
	for _, line := range r.Moved {
		shell.Tell(c.out, "%s\n", oneLine(line))
	}
	todo, kept, err := engine.Retry(c.ctx, r, task, f.reason)
	if err != nil {
		return c.refuse(err)
	}
	shell.Tell(c.out, "Task %s is to do again", oneLine(task))
	if len(todo) > 1 {
		shell.Tell(c.out, ", and with it %d task(s) that were blocked only because of it: %s", len(todo)-1, oneLine(strings.Join(todo[1:], ", ")))
	}
	fmt.Fprintln(c.out, ".")
	if kept != "" {
		shell.Tell(c.out, "The nodes after the tasks run again once the tasks are built. What they wrote before is kept in %s.\n", kept)
	}
	return c.advance(r)
}

// tellWarnings prints what the run could not do since the last time, such as a volume of a sandbox that stays. The engine's
// Advance hands on what comes while it runs.
func (c *command) tellWarnings(r *run.Run) {
	c.sayWarnings(r.Warn)
	r.Warn = nil
}

// sayLost says, before err itself, the warnings of a run that err left nobody to hand on.
func (c *command) sayLost(err error) {
	var w *run.Warned
	if errors.As(err, &w) {
		c.sayWarnings(w.Warn)
	}
}

func (c *command) sayWarnings(warnings []string) {
	for _, w := range warnings { // each warning ends with its own next step
		shell.Tell(c.err, "ygg: warning: %s.\n", w)
	}
}

// advance walks the run and reports where it stopped. A run that is done, failed or paused gets its end line in the
// run index; one that stops at a gate does not.
func (c *command) advance(r *run.Run) int {
	// The run is open, so its sources were asked: a second process leaves the terminal before the work.
	if err := c.leaveTerminal(r.Dir); err != nil {
		return c.refuse(err)
	}
	out, err := engine.Advance(c.ctx, r)
	if err != nil {
		c.sayWarnings(out.Warn)
		var refused *engine.Refusal
		if errors.As(err, &refused) {
			return c.refuse(refused)
		}
		place, _ := placeOfRun(r)
		shell.Tell(c.err, "ygg: run %s: %v\n%s", r.State.ID, err, shell.Own(inItsCopy(place)))
		return ExitFailed
	}
	code := c.reportAdvance(r, out)
	c.itemMoment(r, code)
	return code
}

// reportAdvance prints where the run stopped and returns the exit code for it.
func (c *command) reportAdvance(r *run.Run, out engine.Outcome) int {
	id := r.State.ID
	c.sayWarnings(out.Warn)
	for _, s := range out.Starts {
		shell.Tell(c.out, "In run %s %s.\n", id, s)
	}
	if out.Status != run.StatusStopped {
		c.indexEnd(r)
	}
	place, err := placeOfRun(r)
	switch out.Status {
	case run.StatusDone:
		var d *schema.Delivery
		if err == nil {
			d, err = delivery.Deliver(c.ctx, place, r.State, r.Dir)
		}
		return c.reportDone(r.State, place, d, err)
	case run.StatusStopped:
		c.leave(r)
		if r.State.PendingGate == gungnir.GatePartDone {
			c.reportWait(r, out)
			return ExitStopped
		}
		approve, reject := engine.Approvable(r), engine.Rejectable(r)
		gates := filepath.Join(r.Dir, "gates")
		if r.State.PendingGate == gungnir.GateUI {
			shell.Tell(c.out, "Review the screens first: %s. approve and reject then read the choices saved there.\n", r.State.Command("run review", out.Gate))
		}
		approval, rejection := r.State.Answer("run approve", out.Gate), r.State.Answer("run reject", out.Gate)
		switch {
		case reject && approve:
			shell.Tell(c.out, "Run %s stopped at approval point %s. Read %s, then run one of:\n"+
				"  %s [--note \"...\" | --decisions <file>]\n  %s --reason \"...\" | --decisions <file>\n",
				id, out.Gate, gates, approval, rejection)
		case reject:
			shell.Tell(c.out, "Run %s stopped at approval point %s, which takes no approval. Read %s, then run:\n"+
				"  %s --reason \"...\" | --decisions <file>\n", id, out.Gate, gates, rejection)
		default:
			shell.Tell(c.out, "Run %s stopped at the hard approval point %s. Read %s, then run:\n"+
				"  %s [--note \"...\" | --decisions <file>]\nA hard stop takes no rejection: to drop the work, start a new run.\n",
				id, r.State.PendingGate, gates, approval)
		}
		fmt.Fprint(c.out, inItsCopy(place))
		return ExitStopped
	case run.StatusPaused:
		shell.Tell(c.err, "Run %s paused: %v\nNothing is lost. Once the provider takes requests again, run: %s\n"+
			"A resume starts the node again from its last checkpoint.\n%s", id, metrics.Clean(fmt.Sprint(out.Err)), r.State.Command("run resume"), shell.Own(inItsCopy(place)))
		return ExitPaused
	default:
		hint := resumeHint(r.State.Command("run resume"), id, r.Sandbox != nil)
		if engine.NoResumeHint(out.Err) { // the message says itself what to do
			hint = ""
		}
		shell.Tell(c.err, "Run %s failed: %s\n%s%s", id, metrics.Clean(fmt.Sprint(out.Err)), shell.Own(inItsCopy(place)), shell.Own(hint))
		return ExitFailed
	}
}

// reportWait prints what a person does before the next part, one line for each part that it waits for.
func (c *command) reportWait(r *run.Run, out engine.Outcome) {
	shell.Tell(c.out, "Run %s waits before the part %q, at the approval point %s. Nothing runs meanwhile. What to do:\n", r.State.ID, out.Part, out.Gate)
	for _, w := range out.Waits {
		shell.Tell(c.out, "- %s\n", r.State.WithCode(w.Line()))
	}
	if len(out.Waits) == 0 {
		shell.Tell(c.out, "- run: %s\n", r.State.Answer("run approve", out.Gate))
	}
}

func (c *command) status(args []string) int {
	var watch bool
	var every time.Duration
	f, pos, ok := c.parse("view status", args, 1, func(fs *flag.FlagSet, f *flags) {
		fs.BoolVar(&watch, "watch", false, "print the status again until the run stops running")
		fs.DurationVar(&every, "interval", 2*time.Second, "with --watch, how often to print again")
	})
	if !ok {
		return ExitRefused
	}
	if !run.ValidID(pos[0]) {
		return c.refuse(fmt.Errorf("%q is not a run id", pos[0]))
	}
	if f.set["interval"] && !watch {
		return c.refuse(fmt.Errorf("--interval is for --watch"))
	}
	if watch && (every < 50*time.Millisecond || every > time.Hour) {
		return c.refuse(fmt.Errorf("--interval %s is not between 50ms and 1h", every))
	}
	if err := c.findRun(f, pos[0]); err != nil {
		return c.refuse(err)
	}
	if !watch {
		_, code := c.printStatus(f.place, f.named(), pos[0])
		return code
	}
	for {
		s, code := c.printStatus(f.place, f.named(), pos[0])
		if s == nil || code != ExitDone || s.Status != run.StatusRunning || !runMayBeLive(run.Dir(f.project, pos[0])) {
			return code
		}
		fmt.Fprintln(c.out)
		select {
		case <-c.ctx.Done():
			return ExitDone
		case <-time.After(every):
		}
	}
}

// printCode prints the code of the stop that s waits at on a line of its own, which a script reads. A stop of an older
// ygg has none: it takes no answer until a resume recorded it, and there is no such line.
func (c *command) printCode(named string, s *run.State) {
	switch {
	case s.Status != run.StatusStopped || s.Pending == "":
	case s.Stop == nil:
		shell.Tell(c.out, "answer:   this stop takes no answer yet: an older ygg made it, and kept no record of what it showed. This records it: %s\n",
			run.Command(named, "run resume", s.ID))
	default:
		shell.Tell(c.out, "seen:     %s\n", s.Stop.Code)
	}
}

// printStatus prints the status of one run, whose commands name the project named, and returns its state so a watch can tell whether it still runs.
func (c *command) printStatus(place runcopy.Place, named, id string) (*run.State, int) {
	project, dir := place.Dir, run.Dir(place.Dir, id)
	s, err := run.LoadStateToRead(dir)
	if err != nil {
		return nil, c.refuse(err)
	}
	if c.noFolders {
		named = ""
	}
	status := string(s.Status)
	if s.Status == run.StatusRunning {
		if held, known := runLocked(dir); !known {
			status += " (" + run.CannotTell + ")"
		} else if !held {
			status += " (no ygg process holds it: interrupted; " + run.Command(named, "run resume", s.ID) + ")"
		}
	}
	owed := c.owed(place, s, dir)
	if len(owed) > 0 {
		status = notDelivered(s.ID)
	}
	shell.Tell(c.out, "run:      %s\nname:     %s\nstatus:   %s\nmode:     %s\ngraph:    %s %s\nposition: %d\n",
		s.ID, shownName(s), status, s.Mode, s.Graph, s.GraphVersion, s.Position)
	if held, known := waiter.Held(dir); held && known && s.Status == run.StatusStopped {
		until := "; until when is not known"
		if at, ok := waiter.Until(dir); ok {
			until = " until " + at.Local().Format(time.RFC3339)
		}
		shell.Tell(c.out, "waits:    ygg waits for the answer%s. To end the wait: %s\n", until, run.Command(named, "run stop", s.ID))
	}
	if !c.noFolders {
		shell.Tell(c.out, "project:  %s\nfolder:   %s\n", shown(place.Project), shown(dir))
	}
	if now, err := metrics.Current(dir); err == nil && now.Node != "" && s.Status == run.StatusRunning {
		if now.Between {
			shell.Tell(c.out, "now:      between nodes, after %s (attempt %d)\n", now.Node, now.Attempt)
		} else {
			shell.Tell(c.out, "now:      %s, attempt %d, for %s\n", shown(now.Node), now.Attempt, time.Since(now.Since).Round(time.Second))
		}
	}
	if s.Pending != "" {
		if at := s.WaitsAt(); at != s.Pending { // no node of the graph has that name
			shell.Tell(c.out, "waiting:  %s (before %s)\n", shown(at), shown(s.Pending))
		} else {
			shell.Tell(c.out, "waiting:  %s (%s)\n", shown(at), shown(string(s.PendingGate)))
		}
	}
	c.printCode(named, s)
	c.printMoved(place, dir, s) // before the parts, whose lines name the command that it can say is refused
	c.printParts(dir, s)
	for _, why := range owed {
		shell.Tell(c.out, "delivery: %s\n", why)
	}
	c.printPrivate(s)
	for _, line := range blockedTasks(s) {
		shell.Tell(c.out, "blocked:  %s\n", line)
	}
	for _, p := range slices.Sorted(maps.Keys(s.Leaves)) {
		l := s.Leaves[p]
		from := ""
		if l.Realm != "" {
			from = fmt.Sprintf(" (%s %s)", l.Realm, l.RealmVersion)
		}
		shell.Tell(c.out, "leaf:     %s on %s at %.12s%s\n", shown(p), shown(l.Branch), shown(l.Checkpoint), shown(from))
	}
	if len(s.Features) > 0 {
		counts := map[schema.TaskStatus]int{}
		for _, f := range s.Features {
			counts[f.Status]++
		}
		shell.Tell(c.out, "tasks:    %d (%d done, %d doing, %d to do, %d blocked)\n", len(s.Features),
			counts[schema.TaskDone], counts[schema.TaskDoing], counts[schema.TaskTodo], counts[schema.TaskBlocked])
	}
	for _, id := range slices.Sorted(maps.Keys(s.Loops)) {
		l := s.Loops[id]
		line := fmt.Sprintf("attempt %d of %d, %s, %d finding(s) open", min(l.State.Attempt, l.State.Limit), l.State.Limit, l.State.Phase, len(l.State.Book.Open()))
		if l.State.Passed {
			line = fmt.Sprintf("passed in attempt %d, %d finding(s) open", l.State.Attempt, len(l.State.Book.Open()))
		}
		if l.Escalation != nil {
			line = fmt.Sprintf("gave up in attempt %d (%s), %d finding(s) open", min(l.State.Attempt, l.State.Limit), l.Escalation.Reason, len(l.State.Book.Open()))
		}
		shell.Tell(c.out, "loop:     %s: %s\n", id, line)
		for _, o := range engine.Overruled(&l.State) {
			// A person audits these: the reviewer's claim, then the implementer's evidence and the check run.
			shell.Tell(c.out, "overruled: %s: %s (%s, from %s) at %s\n  reviewer's claim: %s\n  %s\n", id, shown(o.ID), shown(string(o.Severity)), shown(o.Source), shown(o.Location),
				shown(strings.TrimSpace(o.Claim)), shown(strings.TrimSpace(o.Proof)))
		}
		for _, o := range engine.ByPerson(&l.State) {
			// Apart from those: no check backs these, only the reason a person gave at a rejection (spec §4.6).
			shell.Tell(c.out, "overruled by a person: %s: %s (%s, from %s) at %s\n  reviewer's claim: %s\n  %s\n", id, shown(o.ID), shown(string(o.Severity)), shown(o.Source), shown(o.Location),
				shown(strings.TrimSpace(o.Claim)), shown(strings.TrimSpace(o.Proof)))
		}
	}
	if s.Paused != nil {
		shell.Tell(c.out, "paused:   at %s since %s: %s\n", shown(s.Paused.Node), s.Paused.Since.Format(time.RFC3339), oneLine(s.Paused.Reason))
	}
	if s.Error != "" {
		shell.Tell(c.out, "error:    %s\n", oneLine(s.Error))
	}
	u := s.Usage
	shell.Tell(c.out, "usage:    %d tokens in, %d out, %d from cache; %d turns; $%.4f%s\n",
		u.InTok, u.OutTok, u.CacheTok, u.Turns, u.CostUSD, estimated(u.CostEstimated))
	if line := capsLine(s); line != "" {
		shell.Tell(c.out, "caps:     %s\n", line)
	}
	if done, err := run.EngineConfig(c.ctx, s); err == nil { // it asks the engine that the config names
		c.bumpLines(project, s.ConfigPath)
		done()
	} else {
		c.bumpLines(project, "")
	}
	return s, ExitDone
}

// printMoved prints, for a run that waits, what it goes on with although a new run would take another, or why it can't go on, and for one
// that is done why no task of it can be taken up again. The lines
// can name a private skill and a folder, so the text that a person pastes elsewhere has none.
func (c *command) printMoved(place runcopy.Place, dir string, s *run.State) {
	if c.noFolders { // the reasons name folders
		_, err := run.MovedToRead(c.ctx, dir, operatorOf(place), s)
		if s.Status != run.StatusStopped {
			err = run.RetryRefused(c.ctx, dir, operatorOf(place), s)
		}
		if err != nil {
			fmt.Fprintln(c.out, "stuck:    what guards the run changed, or can't be read (ygg view status says what)")
		}
		return
	}
	if err := run.RetryRefused(c.ctx, dir, operatorOf(place), s); err != nil {
		shell.Tell(c.out, "stuck:    ygg run retry is refused: %s\n", oneLine(err.Error()))
	}
	if s.Status != run.StatusStopped {
		return
	}
	lines, err := run.MovedToRead(c.ctx, dir, operatorOf(place), s)
	if err != nil {
		shell.Tell(c.out, "stuck:    %s\n", oneLine(err.Error()))
	}
	for _, line := range lines {
		shell.Tell(c.out, "keeps:    %s\n", oneLine(line))
	}
}

// printParts prints how far each part of the run in dir is, and what a person does before the next one: first the shortest form, for one who
// does not know the plan, and then the lines of the gate, whole. Those name folders.
func (c *command) printParts(dir string, s *run.State) {
	parts, err := delivery.Parts(dir, s)
	if err != nil && c.noFolders {
		fmt.Fprintln(c.out, "parts:    can't be told")
		return
	}
	if err != nil {
		shell.Tell(c.out, "parts:    can't be told: %s\n", oneLine(err.Error()))
		return
	}
	for i, p := range parts {
		shell.Tell(c.out, "part:     %s: %s", p.Repository, p.State)
		if len(p.MergeFirst) > 0 {
			shell.Tell(c.out, ". It was built on %s, so merge that first, if it is not merged yet.", strings.Join(p.MergeFirst, " and "))
		}
		if p.State != schema.PartWaiting || c.noFolders {
			fmt.Fprintln(c.out)
			continue
		}
		fmt.Fprintln(c.out, ". As last looked at:")
		waits := delivery.WaitsOf(dir, s, i)
		var short []string
		for _, w := range waits {
			inShort := func(o run.PartWait) bool { return o.Repository == w.Repository && o.Short != "" }
			if w.Short != "" || !slices.ContainsFunc(waits, inShort) {
				short = append(short, s.WithCode(w.ShortLine()))
			}
		}
		for _, line := range short {
			shell.Tell(c.out, "to do:    %s\n", line)
		}
		if !slices.Equal(short, p.Lines) {
			fmt.Fprintln(c.out, "in full:")
			for _, line := range p.Lines {
				shell.Tell(c.out, "  - %s\n", line)
			}
		}
	}
}

// oneLine makes agent text safe to print: its first line only, with no control character (as tracker's oneLine).
func oneLine(s string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return metrics.Clean(first)
}

// blockedTasks lists the tasks the run gave up, one line each, with why.
func blockedTasks(s *run.State) []string {
	var out []string
	for _, f := range s.Features {
		if f.Status == schema.TaskBlocked {
			out = append(out, fmt.Sprintf("%s: %s\n", oneLine(f.ID), oneLine(f.Why)))
		}
	}
	return out
}

// capsLine says how much of the caps the run and the day have used, from the run's config as it is now.
// It is empty when the config can't be read: status then says nothing about caps, rather than guess.
func capsLine(s *run.State) string {
	cfg, err := loadOldFactory(s.ConfigPath)
	if err != nil {
		return ""
	}
	j, err := run.BudgetJournal(cfg, nil)
	if err != nil {
		return ""
	}
	m := &budget.Meter{Run: &s.Usage, Caps: cfg.Budget, USD: cfg.PaysPerToken(), Journal: j}
	day, err := m.Today()
	if err != nil {
		return "the day's spend can't be read: " + err.Error()
	}
	return describeCaps(cfg, s.Usage, day)
}

// estimated marks a sum of which a part, or all, is an estimate.
func estimated(is bool) string {
	if is {
		return " (estimated)"
	}
	return ""
}

// describeCaps is the run's and the day's use of each cap, in words.
func describeCaps(cfg *schema.Factory, runUse, dayUse gungnir.Usage) string {
	one := func(c schema.Cap, u gungnir.Usage) string {
		out := fmt.Sprintf("%d of %d tokens, %d of %d turns", u.CapTokens(), c.Tokens, u.Turns, c.Turns)
		// A config from before endpoints does not say here who was paid, but its dollar cap does.
		if cfg.PaysPerToken() || len(cfg.Endpoints) == 0 && c.USD > 0 {
			out += fmt.Sprintf(", $%.4f%s billed of $%.4f", u.BilledUSD, estimated(u.BilledEstimated), c.USD)
		}
		return out
	}
	return "this run " + one(cfg.Budget.PerRun, runUse) + "; today " + one(cfg.Budget.PerDay, dayUse)
}

// bumpLines says what a killed bump left in the project: an unfinished ledger, and its containers.
func (c *command) bumpLines(project, configPath string) {
	ids, msgs, err := c.unfinishedBumps(project, false, "A container of its sandbox may still hold the product, so git is not safe there yet. Run: "+shell.Line("ygg", "doctor", "--project", project))
	for i := range ids {
		shell.Tell(c.out, "bump:     %s: %s\n", shown(ids[i]), shown(msgs[i]))
	}
	if err != nil {
		shell.Tell(c.out, "bump:     %s\n", shown(err.Error()))
	}
	cfg, _ := loadOldFactory(configPath)
	for _, l := range c.bumpContainers(project, cfg) {
		shell.Tell(c.out, "bump:     %s: a container of the sandbox of %s is left (%s). Run: %s\n", shown(l.Run), shown(l.Leaf), shown(l.State), shell.Line("ygg", "doctor", "--project", project))
	}
}
