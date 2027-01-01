package cli

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runclean"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/runname"
	"github.com/ouroboric-dev/odin/internal/runview"
	"github.com/ouroboric-dev/odin/internal/shell"
)

const runsUsage = "ygg runs: want rename <run-id> [<name>] [--project <dir>]"

// runRmUsage is the ygg run rm line of usage.
const runRmUsage = "ygg run rm [<run-id>...] [--level forget|run|clone] [--older-than <duration>] [--state <state>] " +
	"[--workspace <name>] [--project <dir>] [--config <factory.yaml> | --no-containers] [--dry-run] [--apply] [--skip-refused] [--discard-unpushed]"

// listStates are the state words of the run list (gungnir's run-list.schema.json, runview's runState): what --state
// takes.
var listStates = []string{"running", "interrupted", "unknown", "stopped", "failed", "paused", "done"}

// runsNow is the clock --older-than measures by; tests stand a fixed time for it.
var runsNow = time.Now

// unassigned is the dashboard's name for the runs of no workspace, which --workspace takes for them.
const unassigned = "unassigned"

// runs runs ygg runs; its one verb is rename.
func (c *command) runs(args []string) int {
	if len(args) == 0 {
		return c.refuse(errors.New(runsUsage))
	}
	switch args[0] {
	case "rename":
		return c.runsRename(args[1:])
	}
	return c.refuse(fmt.Errorf("ygg runs: unknown subcommand %q; %s", args[0], runsUsage))
}

// runsRename runs ygg runs rename <run-id> [<name>]: it sets the run's name in run.json and in a new line of the
// index; no name, or an empty one, clears it. The run is the one that every command with a run id finds (findRun). One that is
// found in no place is looked up in the index, and --project picks the one in that project when the id is in more than one. A name
// runname.Valid refuses, and a run that holds its lock, change nothing.
func (c *command) runsRename(args []string) int {
	f, pos, ok := c.parse("runs rename", args, -1, nil)
	if !ok {
		return ExitRefused
	}
	if len(pos) < 1 || len(pos) > 2 || f.set["mode"] {
		return c.refuse(errors.New(runsUsage))
	}
	id, name := pos[0], ""
	if len(pos) == 2 {
		name = strings.TrimSpace(pos[1])
	}
	if name != "" && !runname.Valid(name, run.CurrentUser()) {
		return c.refuse(fmt.Errorf("the name %s is not a run name: it may not hold a path (a / or \\, a leading ~, a drive letter), "+
			"the name of the user running ygg, a control character, or more than 80 characters", shown(name)))
	}
	if !run.ValidID(id) {
		return c.refuse(fmt.Errorf("%s is not a run id", shown(id)))
	}
	idx, err := index()
	if err != nil {
		return c.refuse(err)
	}
	var dir string
	switch lost := c.findRun(f, id); {
	case lost == nil:
		dir = run.Dir(f.project, id)
	case !errors.Is(lost, runcopy.ErrNoRun):
		return c.refuse(lost)
	default:
		if dir, err = indexedRun(idx, f, id, lost); err != nil {
			return c.refuse(err)
		}
	}
	held, known := runLocked(dir)
	if !known {
		return c.refuse(fmt.Errorf("%s, so run %s is not renamed: try again later", run.CannotTell, shown(id)))
	}
	if held {
		return c.refuse(fmt.Errorf("run %s holds its lock: it is running, so it is not renamed", shown(id)))
	}
	s, err := run.LoadState(dir)
	if err != nil {
		return c.refuse(fmt.Errorf("run %s: %w", shown(id), err))
	}
	s.Name = name
	if err := s.Save(dir); err != nil {
		return c.refuse(fmt.Errorf("run %s: %w", shown(id), err))
	}
	lacks := ""
	if l, ok := idx.Last(dir); ok { // else no line with no more than a name
		if l.Event == "" {
			l.Event = runindex.EventEnd
		}
		l.Run, l.Dir, l.Time, l.Name = id, dir, time.Now().UTC(), name
		c.indexAppend(l)
	} else {
		root := f.place.Dir
		if f.place.InCopy() {
			root = filepath.Dir(filepath.Dir(filepath.Dir(root))) // the work folder, which a reindex reads deep enough
		}
		lacks = "The run index does not hold it: ygg dashboard workspace reindex adds the runs of " + shown(root) + ".\n"
		if shell.Copyable(root) {
			lacks = "The run index does not hold it: " + shell.Line("ygg", "dashboard", "workspace", "reindex", "<name>", "--root", root) + " adds it.\n"
		}
	}
	verb := "renamed"
	if name == "" {
		verb = "cleared"
	}
	shell.Tell(c.out, "%s %s\n%s", verb, shown(id), shell.Own(lacks))
	return ExitDone
}

// indexedRun is the folder of run id that the index alone knows, in the project that --project names. lost says where
// the run was looked for before.
func indexedRun(idx *runindex.Index, f *flags, id string, lost error) (string, error) {
	project := ""
	if f.set["project"] {
		var err error
		if project, err = filepath.Abs(f.project); err != nil {
			return "", err
		}
	}
	all, err := idx.All()
	if err != nil {
		return "", fmt.Errorf("the run index: %w", err)
	}
	var dirs []string
	for _, r := range all {
		if r.Run == id && (project == "" || runindex.ProjectOf(r.Dir) == project) {
			dirs = append(dirs, r.Dir)
		}
	}
	switch len(dirs) {
	case 0:
		return "", fmt.Errorf("the run index holds no run %s: %w", shown(id), lost)
	case 1:
		return dirs[0], nil
	}
	return "", fmt.Errorf("run %s is in more than one project (%s): --project <dir> names the one to rename", shown(id), shown(strings.Join(dirs, ", ")))
}

// rmOptions are the flags of ygg run rm.
type rmOptions struct {
	level, olderThan, state, workspace                        string
	dryRun, apply, skipRefused, discardUnpushed, noContainers bool
}

// runsRm runs ygg run rm (spec run-cleaning §3.4): it cleans the runs named by id, or selected by --older-than,
// --state and --workspace (together, an intersection), at --level (default run). It prints the plan, one line a run,
// before it does anything; a plan that refuses a run removes nothing unless --skip-refused; --dry-run stops there, and
// so does a command with no --apply, which exits 3. Only --apply removes. No run's path comes from an argument: an id is
// looked up in the index, and --project only picks, of the folders the index holds, those of that project, in place and in
// copies. A run in a copy goes with its whole copy, unless the copy holds what is nowhere else (runclean).
func (c *command) runsRm(args []string) int {
	c.old = true
	var o rmOptions
	f, ids, ok := c.parse("run rm", args, -1, func(fs *flag.FlagSet, f *flags) {
		fs.StringVar(&o.level, "level", "run", "how much goes: forget (the run's lines of the index), run (and its folder and containers; a run in a copy goes with its whole copy) or clone (and its disposable clone)")
		fs.StringVar(&o.olderThan, "older-than", "", "select the runs whose last update is older than this `duration` (such as 36h or 7d)")
		fs.StringVar(&o.state, "state", "", "select the runs in this `state` of the run list: "+strings.Join(listStates, ", "))
		fs.StringVar(&o.workspace, "workspace", "", "select the runs of this `workspace`; unassigned for the runs of none")
		fs.StringVar(&f.config, "config", "factory.yaml", "the factory config whose sandbox engine holds the runs' containers, by default the one that the runs recorded, then factory.yaml here: the config each run recorded must name the same engine")
		fs.BoolVar(&o.dryRun, "dry-run", false, "print the plan and change nothing")
		fs.BoolVar(&o.apply, "apply", false, "clean: without it the command prints the plan and changes nothing")
		fs.BoolVar(&o.skipRefused, "skip-refused", false, "clean the runs that may go when others are refused")
		fs.BoolVar(&o.discardUnpushed, "discard-unpushed", false, "let a run go whose landed commits no pull request holds, or whose copy holds work that is nowhere else; files that git ignores and the run's own records do not count as work")
		fs.BoolVar(&o.noContainers, "no-containers", false, "remove the run folders with no sandbox config: their containers are left, and no doctor can tie them to a run after")
	})
	if !ok {
		return ExitRefused
	}
	if f.set["mode"] {
		return c.refuse(errors.New(runRmUsage))
	}
	if o.noContainers && f.set["config"] {
		return c.refuse(errors.New("give --config or --no-containers, not both: --no-containers says no config's engine stops the runs' containers"))
	}
	level, err := runclean.ParseLevel(o.level)
	if err != nil {
		return c.refuse(err)
	}
	selecting := f.set["older-than"] || f.set["state"] || f.set["workspace"]
	switch {
	case len(ids) == 0 && !selecting && !f.set["project"]:
		return c.refuse(errors.New("ygg run rm names no run: give run ids, or select runs with --older-than, --state, --workspace or --project"))
	case len(ids) > 0 && selecting:
		return c.refuse(errors.New("ygg run rm takes run ids or --older-than, --state and --workspace, not both"))
	}
	var age time.Duration
	if f.set["older-than"] {
		if age, err = parseAge(o.olderThan); err != nil {
			return c.refuse(err)
		}
	}
	if f.set["state"] && !slices.Contains(listStates, o.state) {
		return c.refuse(fmt.Errorf("--state %q is not a state of the run list: %s", o.state, strings.Join(listStates, ", ")))
	}
	if f.set["workspace"] && o.workspace == "" {
		return c.refuse(errors.New("--workspace names no workspace; unassigned selects the runs of none"))
	}
	project := ""
	if f.set["project"] {
		if project, err = filepath.Abs(f.project); err != nil {
			return c.refuse(err)
		}
	}
	idx, err := index()
	if err != nil {
		return c.refuse(err)
	}
	all, err := idx.All()
	if err != nil {
		return c.refuse(fmt.Errorf("the run index: %w", err))
	}

	var placed []runcopy.Run // the runs of --project, in place and in copies
	if project != "" {
		if placed, err = c.projectRuns(project); err != nil {
			return c.refuse(err)
		}
	}
	work, err := copiesFolder()
	if err != nil && project == "" { // else projectRuns said so
		shell.Tell(c.err, "ygg: warning: %s, so no run in a copy can go\n", shown(err.Error()))
	}
	req := runclean.Request{Level: level, DiscardUnpushed: o.discardUnpushed, SkipRefused: o.skipRefused, NoContainers: o.noContainers, Work: work}
	var ambiguous []string // the ids of runs in more than one project, which --project tells apart
	if len(ids) > 0 {
		for _, id := range ids {
			switch {
			case project != "" && run.ValidID(id):
				req.Dirs = append(req.Dirs, indexed(all, placed, project, id)) // a folder the index does not hold is refused as unknown
			default:
				req.IDs = append(req.IDs, id)
				if n := countRuns(all, id); n > 1 && !slices.Contains(ambiguous, id) {
					ambiguous = append(ambiguous, id)
				}
			}
		}
	} else {
		dirs, skipped := c.selectRuns(all, o, f.set, age, project, placed)
		for _, s := range skipped {
			shell.Tell(c.out, "%s\n", s)
		}
		if len(dirs) == 0 {
			return c.refuse(errors.New("the selection holds no run: nothing to clean"))
		}
		req.Dirs = dirs
	}

	var factory *schema.Factory
	if level != runclean.Forget {
		var note, why string
		config, done := f.config, func() {}
		if !f.set["config"] && !o.noContainers {
			if config, done, why, err = c.recordedConfig(all, req, f.config); err != nil {
				return c.refuse(err)
			}
		}
		factory, note, err = runsConfig(config, f.set["config"], o.noContainers)
		done()
		if err != nil {
			return c.refuse(fmt.Errorf("%w%s", err, why))
		}
		shell.Tell(c.out, "%s\n", note)
		if factory != nil {
			req.Config = config
			req.Engine = factory.Sandbox.Engine // each run's recorded config must name it (runclean)
			req.Left = func(project string, going func(id string) bool) ([]string, error) {
				unknown := func(id string) bool { return false }
				if level == runclean.Clone {
					unknown = func(id string) bool { return !hasFolder(all, req.Work, id) }
				}
				return c.containersOf(project, factory, going, unknown)
			}
		}
	}
	probe := runclean.NewProbe()
	plan, err := runclean.Make(all, req, probe)
	if err != nil {
		return c.refuse(err)
	}
	okRuns, refused := c.printPlan(plan)
	for _, id := range ambiguous {
		shell.Tell(c.out, "Run %s is in more than one project: --project <dir> names the one to clean.\n", shown(id))
	}
	switch {
	case okRuns == 0:
		return c.refuse(errors.New("nothing removed: every run is refused"))
	case plan.Blocked():
		return c.refuse(fmt.Errorf("nothing removed: %d run(s) refused; --skip-refused cleans the rest", refused))
	case o.dryRun:
		fmt.Fprintln(c.out, "This was a dry run: nothing changed.")
		return ExitDone
	case !o.apply:
		fmt.Fprintln(c.out, "Nothing changed. To clean these runs, run the same command with --apply.")
		return ExitStopped
	}
	var unfinished []unfinishedRun
	if level != runclean.Forget {
		unfinished = c.unfinishedItems(plan)
	}
	removed, err := runclean.Apply(plan, idx, probe, func(p string) error {
		return c.stopLeftovers(p, factory, func(id string) bool {
			// A clone goes whole, with every run that it holds.
			return slices.ContainsFunc(plan.Decisions, func(d runclean.Decision) bool {
				return !d.Refused && d.Project == p && (d.Run == id || d.Level == runclean.Clone)
			})
		})
	})
	for _, u := range unfinished {
		if slices.Contains(removed, u.dir) {
			c.givenUp(u)
		} else if u.unsent != nil {
			shell.Tell(c.err, "ygg: warning: item %s: %v\n", u.state.Item, u.unsent)
		}
	}
	verb := "removed run"
	if level == runclean.Forget {
		verb = "forgot run"
	}
	for _, dir := range removed {
		what := runindex.ProjectOf(dir)
		if i := slices.IndexFunc(plan.Decisions, func(d runclean.Decision) bool { return d.Dir == dir }); i >= 0 && plan.Decisions[i].Copy != "" {
			what = "with its copy " + plan.Decisions[i].Copy
		}
		shell.Tell(c.out, "%s %s (%s)\n", verb, shown(filepath.Base(dir)), shown(what))
	}
	if err != nil {
		shell.Tell(c.err, "ygg: %s\n", shown(err.Error()))
		return ExitFailed
	}
	if level == runclean.Clone {
		var clones []string
		for _, d := range plan.Decisions {
			if !d.Refused && d.Copy == "" && !slices.Contains(clones, d.Project) {
				clones = append(clones, d.Project)
				shell.Tell(c.out, "removed the clone %s\n", shown(d.Project))
			}
		}
	}
	return ExitDone
}

// selectRuns is the folders of the index's runs that the flags select, each condition an intersection, and a line for
// each run --older-than or --state could not judge: one whose run.json the list cannot read, or that has no last
// update. Such a run is not selected.
func (c *command) selectRuns(all []runindex.Ref, o rmOptions, set map[string]bool, age time.Duration, project string, placed []runcopy.Run) (dirs, skipped []string) {
	ws := o.workspace
	if ws == unassigned {
		ws = ""
	}
	reader := runview.NewReader(1)
	now := runsNow()
	of := func(ref runindex.Ref) bool {
		return project == "" || runindex.ProjectOf(ref.Dir) == project ||
			slices.ContainsFunc(placed, func(r runcopy.Run) bool { return r.Records() == ref.Dir })
	}
	for _, ref := range all {
		if set["workspace"] && ref.Workspace != ws || !of(ref) {
			continue
		}
		if set["older-than"] || set["state"] {
			e := reader.ListRuns(runindex.ProjectOf(ref.Dir), []runview.RunRef{{Dir: ref.Dir}}).Runs
			switch {
			case len(e) != 1:
				skipped = append(skipped, fmt.Sprintf("run %s (%s): skipped: the run list cannot read it", shown(ref.Run), shown(ref.Dir)))
				continue
			case e[0].Error != "":
				skipped = append(skipped, fmt.Sprintf("run %s (%s): skipped: %s", shown(ref.Run), shown(ref.Dir), shown(e[0].Error)))
				continue
			}
			if set["older-than"] {
				if e[0].Updated == nil || e[0].Updated.IsZero() {
					skipped = append(skipped, fmt.Sprintf("run %s (%s): skipped: its run.json has no last update, so its age is not known", shown(ref.Run), shown(ref.Dir)))
					continue
				}
				if now.Sub(*e[0].Updated) <= age {
					continue
				}
			}
			if set["state"] && (e[0].State == nil || *e[0].State != o.state) {
				continue
			}
		}
		dirs = append(dirs, ref.Dir)
	}
	return dirs, skipped
}

// indexed is the folder of run id of project that the index holds: the one in place, else the one in a copy, which is in
// placed; the one in place when it holds neither.
func indexed(all []runindex.Ref, placed []runcopy.Run, project, id string) string {
	own := run.Dir(project, id)
	dirs := []string{own}
	for _, r := range placed {
		if r.ID == id {
			dirs = append(dirs, r.Records())
		}
	}
	for _, dir := range dirs {
		if slices.ContainsFunc(all, func(ref runindex.Ref) bool { return ref.Dir == dir }) {
			return dir
		}
	}
	return own
}

// countRuns is how many run folders of the index hold a run of id.
func countRuns(all []runindex.Ref, id string) int {
	n := 0
	for _, r := range all {
		if r.Run == id {
			n++
		}
	}
	return n
}

// parseAge reads a duration as time.ParseDuration does, or a whole number of days, such as 7d. It must be above
// nothing.
func parseAge(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if days, ok := strings.CutSuffix(s, "d"); ok && err != nil {
		n, nerr := strconv.Atoi(days)
		if nerr == nil && n > 0 && n <= 100000 {
			d, err = time.Duration(n)*24*time.Hour, nil
		}
	}
	if err != nil {
		return 0, fmt.Errorf("--older-than %q is not a duration, such as 36h or 7d", s)
	}
	if d <= 0 {
		return 0, fmt.Errorf("--older-than %q is no time: give one above nothing, such as 36h or 7d", s)
	}
	return d, nil
}

// recordedConfig is the config that a run of req recorded, the first that loads with a sandbox engine, as ygg run approve
// and resume find it: any other run must have run on the same engine (runclean). When there is none it is here, the file of
// the current folder, and why says what is wrong with the first that was recorded. Nobody named the file, so one inside a
// project, here too, is taken only with bytes that a run recorded (run.KeptConfig); done ends that check, once the
// config is loaded.
func (c *command) recordedConfig(all []runindex.Ref, req runclean.Request, here string) (config string, done func(), why string, err error) {
	var states []*run.State
	for _, ref := range all {
		if !slices.Contains(req.IDs, ref.Run) && !slices.Contains(req.Dirs, ref.Dir) {
			continue
		}
		s, err := run.LoadStateToRead(ref.Dir)
		if err != nil || s.ConfigPath == "" {
			continue
		}
		states = append(states, s)
		path := filepath.Clean(s.ConfigPath)
		done, err := run.KeptConfig(s)
		if err == nil {
			f, lerr := loadOldFactory(path)
			if lerr == nil && f.Sandbox != nil {
				return path, done, "", nil
			}
			done()
			if err = lerr; err == nil {
				err = errors.New("it has no sandbox section")
			}
		}
		if why == "" {
			why = fmt.Sprintf("; the config that run %s recorded, %s, cannot be used: %s", ref.Run, shown(path), shown(err.Error()))
		}
	}
	at, err := filepath.Abs(here)
	if err != nil {
		return "", nil, "", err
	}
	if missing(at) || !run.ConfigInProject(at) {
		return here, func() {}, why, nil
	}
	for _, s := range states {
		if done, err := run.KeptUsed(run.UsedConfig{Path: at, SHA256: s.ConfigSHA256}); err == nil {
			return at, done, why, nil
		}
	}
	return "", nil, "", fmt.Errorf("%s lies in a project, and it is not known to be as a run recorded it: --config <factory.yaml> names the config to use, "+
		"or --no-containers removes the folders and leaves the containers%s", shown(at), why)
}

// containersOf names the containers on the engine of f of the runs of project that going names, and those of its bumps:
// every one, whoever holds the run and whether a sweep would take it. It names those of the runs that unknown names too, with
// the run, and says of a gateway that ygg run clean leaves how it goes. Any fault of the engine is an error.
func (c *command) containersOf(project string, f *schema.Factory, going, unknown func(id string) bool) ([]string, error) {
	fault := errors.New("the engine cannot be asked")
	d, done, ok := c.engine(f, func(level, _, msg string) {
		if level == "ERROR" {
			fault = errors.New(msg)
		}
	})
	if !ok {
		return nil, fault
	}
	defer done()
	sandboxes, err := d.Leftovers(c.ctx)
	if err != nil {
		return nil, err
	}
	graders, err := d.GraderLeftovers(c.ctx)
	if err != nil {
		return nil, err
	}
	gateways, err := gateway.Containers(c.ctx, gateway.EngineOf(d, ""))
	if err != nil {
		return nil, err
	}
	var out []string
	add := func(id, name, what string) {
		switch {
		case going(id) || isBump(project, id):
			out = append(out, fmt.Sprintf("%s (%s)", name, what))
		case unknown(id):
			out = append(out, fmt.Sprintf("%s (%s of run %s, whose folder ygg does not know: look what it is, and remove it with podman)", name, what, id))
		}
	}
	for _, l := range sandboxes {
		add(l.Run, fmt.Sprintf("%.12s", l.Container), "the sandbox of "+l.Leaf)
	}
	for _, l := range graders {
		add(l.Run, fmt.Sprintf("%.12s", l.Container), "a grader")
	}
	for _, l := range gateways {
		what := "a gateway"
		if !l.Named() && !unknown(l.Run) {
			what += " with a name that ygg does not give, so ygg run clean leaves it: look what it is, and remove it with podman"
		}
		add(l.Run, l.Name, what)
	}
	return out, nil
}

// hasFolder reports whether run id has a folder in a place that ygg knows: one of all, or its copy in work.
func hasFolder(all []runindex.Ref, work, id string) bool {
	if slices.ContainsFunc(all, func(r runindex.Ref) bool { return r.Run == id && !missing(r.Dir) }) {
		return true
	}
	if !run.ValidID(id) {
		return false
	}
	_, found, err := runcopy.CopyOf(work, id)
	return found || err != nil
}

// runsConfig loads the config whose sandbox engine holds the runs' containers, and returns the line that says what is
// done with them. A run's folder is the one thing that ties its containers to it: once the folder is gone, no doctor
// can find them. So at levels run and clone a config that does not load, or that has no sandbox section, is refused,
// unless noContainers says the operator accepts that the containers are not cleaned.
func runsConfig(path string, given, noContainers bool) (*schema.Factory, string, error) {
	if noContainers {
		return nil, "containers: not cleaned: --no-containers says the runs' containers are left as they are", nil
	}
	ways := "the runs' containers are found through their folders, so ygg run rm removes no folder before it can stop them: " +
		"--config <factory.yaml> names a factory config with a sandbox engine, --no-containers removes the folders and leaves the containers, " +
		"and --level forget removes only the index's lines"
	f, err := loadOldFactory(path)
	switch {
	case errors.Is(err, fs.ErrNotExist) && !given:
		return nil, "", fmt.Errorf("there is no %s here: %s", shown(path), ways)
	case err != nil:
		return nil, "", fmt.Errorf("--config %s: %s; %s", shown(path), shown(err.Error()), ways)
	case f.Sandbox == nil:
		return nil, "", fmt.Errorf("%s has no sandbox section: %s", shown(path), ways)
	}
	return f, fmt.Sprintf("containers: the leftovers of each project's runs are stopped first, as ygg doctor stops them, on the engine %s of %s", shown(f.Sandbox.Engine), shown(path)), nil
}

// shown is s as the command prints it (shell.Shown), so that a folder or an id with a newline or an ESC in it can never forge a
// line, and a command in s stays as it is.
func shown(s string) string { return shell.Shown(s) }

// planName is the shown name of a decision's run, with a space before it, or "" when its run.json cannot be read.
func planName(d runclean.Decision) string {
	if d.Dir == "" {
		return ""
	}
	s, err := run.LoadStateToRead(d.Dir)
	if err != nil {
		return ""
	}
	if n := shownName(s); n != "" {
		return " " + n
	}
	return ""
}

// printPlan prints one line a decision of the plan, then a count; it returns how many runs may go and how many are
// refused.
func (c *command) printPlan(p *runclean.Plan) (ok, refused int) {
	var bytes int64
	for _, d := range p.Decisions {
		if d.Refused {
			refused++
			shell.Tell(c.out, "run %s, level %s: refused: %s\n", shown(d.Run), d.Level, shown(d.Reason))
			continue
		}
		ok++
		bytes += d.Bytes
		what := ""
		if d.Copy != "" {
			what = fmt.Sprintf(": removes %s with everything in it", shown(d.Copy))
		}
		shell.Tell(c.out, "run %s%s (%s), level %s: ok, %s%s\n", shown(d.Run), planName(d), shown(d.Project), d.Level, size(d.Bytes), what)
		for _, n := range d.Notes {
			shell.Tell(c.out, "  %s\n", shown(n))
		}
	}
	shell.Tell(c.out, "%d run(s) may go, %s in all; %d refused.\n", ok, size(bytes), refused)
	return ok, refused
}

// size is n bytes in words: B, KiB, MiB or GiB.
func size(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v, units := float64(n)/unit, []string{"KiB", "MiB", "GiB", "TiB"}
	i := 0
	for v >= unit && i < len(units)-1 {
		v /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

// unfinishedRun is a run started with --item that ygg run rm is about to remove before it was done.
type unfinishedRun struct {
	dir     string
	state   *run.State
	tracker *itemTracker // built before the removal: at level clone the project is gone after it
	err     error        // why tracker could not be built
	unsent  error        // why an update that the run kept could not be sent before the removal, which takes it away
}

// unfinishedItems is the runs of plan that may go, were started with --item and are not done, and sends the update each
// kept in tracker-pending.json before the removal. A run whose run.json cannot be read is left out.
func (c *command) unfinishedItems(plan *runclean.Plan) []unfinishedRun {
	var out []unfinishedRun
	// The runs may have configs of their own: the holder takes them all before the first asks for its token.
	for _, d := range plan.Decisions {
		if d.Refused {
			continue
		}
		if s, err := run.LoadState(d.Dir); err == nil && s.Item != "" && s.Status != run.StatusDone {
			done, err := run.KeptConfig(s)
			if err != nil {
				continue // trackerOf refuses it, and says so
			}
			defer done()
			// Every config is taken before any command starts, so none comes too late.
			if _, err := c.holderFor(s.ConfigPath); err != nil {
				shell.Tell(c.err, "ygg: %v\n", err)
			}
		}
	}
	for _, d := range plan.Decisions {
		if d.Refused {
			continue
		}
		s, err := run.LoadState(d.Dir)
		if err != nil || s.Item == "" || s.Status == run.StatusDone {
			continue
		}
		project := runindex.ProjectOf(d.Dir)
		_, unsent := c.sendKept(project, filepath.Base(d.Dir))
		if s, err = run.LoadState(d.Dir); err != nil { // sendPending may have saved the item's new state
			continue
		}
		u := unfinishedRun{dir: d.Dir, state: s, unsent: unsent}
		var place runcopy.Place
		if place, u.err = placeOf(d.Dir); u.err == nil {
			u.tracker, u.err = c.trackerOf(&run.Run{Project: project, Operator: place.Project, State: s})
		}
		out = append(out, u)
	}
	return out
}

// givenUp tells the tracker that the removed run u is given up and its item goes back to ready. The run's folder is gone,
// so a failed update is not kept: the warning names the move to make by hand. It never changes the exit code.
func (c *command) givenUp(u unfinishedRun) {
	err := u.err
	if err == nil {
		u.tracker.gone = true
		// The adapter runs in the project's folder, which at level clone is gone: it runs in the nearest folder that is left.
		cfg := *u.tracker.cfg
		for cfg.Project != filepath.Dir(cfg.Project) {
			if _, serr := os.Stat(cfg.Project); serr == nil {
				break
			}
			cfg.Project = filepath.Dir(cfg.Project)
		}
		u.tracker.cfg = &cfg
		err = u.tracker.send(c.ctx, c.err, "ended: given up", gungnir.TrackerStageReady, nil)
	}
	var kept *keptError
	switch {
	case err != nil:
		by := ""
		if shell.Copyable(u.state.Item) {
			by = " with " + shell.Line("ygg", "backlog", "update", u.state.Item, "--stage", "ready")
		}
		shell.Tell(c.err, "ygg: warning: item %s: %s; move it%s\n", shown(u.state.Item), errKind(err), by)
	case errors.As(u.unsent, &kept):
		shell.Tell(c.err, "ygg: warning: item %s: %s; an earlier update of the run was not sent, and is gone with its folder\n", shown(u.state.Item), kept.kind)
	}
}
