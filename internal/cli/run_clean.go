package cli

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runclean"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// locksList is the kernel's list of locks. A test points it at another file.
var locksList = "/proc/locks"

// cleanProject is a project that ygg run clean looks at, with the config its containers are found through.
type cleanProject struct {
	dir, config string
	factory     *schema.Factory
	skip        string        // why the project is left alone, "" when it is cleaned
	runs        []runcopy.Run // in place and in copies
	live        []string
	left        []string // why a run that the index names is left alone
}

// cleanItem is a leftover that the plan holds.
type cleanItem struct {
	leftover
	project string
}

// named is what the plan line names, as "the sandbox of <leaf>".
func (l leftover) named() string {
	switch l.kind {
	case leftProcess:
		return fmt.Sprintf("process group %s of node %s", l.thing, l.node)
	case leftSandbox, leftBump:
		return "the sandbox of " + l.thing
	case leftPod:
		return "the empty pod " + l.thing
	case leftGateway, leftNetwork, leftSocket:
		return "the " + l.kind + " " + l.thing
	}
	return fmt.Sprintf("the grader container %.12s", l.thing)
}

// owner is "run <id>" or "bump <id>".
func (l leftover) owner() string {
	if l.kind == leftBump {
		return "bump " + l.id
	}
	return "run " + l.id
}

// runClean runs ygg run clean: it plans what the ended runs of a project, or of a workspace's projects, left in the
// engine and among the processes, and with --apply stops and removes it. It never touches a run that is live, and
// never removes a run folder, a project or a line of the run index.
func (c *command) runClean(args []string) int {
	var apply bool
	f, _, ok := c.parse("run clean", args, 0, func(fs *flag.FlagSet, f *flags) {
		fs.StringVar(&f.config, "config", "", "the factory config whose sandbox engine holds the containers (default factory.yaml in the current folder, else the one in the work folder of ygg init)")
		fs.StringVar(&f.workspace, "workspace", "", "clean the projects of this `workspace`; unassigned for the runs of none")
		fs.BoolVar(&apply, "apply", false, "stop and remove what the plan lists: without it nothing changes")
	})
	if !ok {
		return ExitRefused
	}
	if f.set["mode"] {
		return c.refuse(errors.New("run clean takes no --mode"))
	}
	if f.set["project"] && f.set["workspace"] {
		return c.refuse(errors.New("run clean takes --project or --workspace, not both"))
	}
	if f.set["workspace"] && f.workspace == "" {
		return c.refuse(errors.New("--workspace names no workspace; unassigned selects the runs of none"))
	}
	projects, err := c.cleanProjects(f)
	if err != nil {
		return c.refuse(err)
	}
	// Liveness is read for every project before any engine call.
	for _, p := range projects {
		if p.skip != "" {
			continue
		}
		if err := c.readLiveness(p); err != nil {
			shell.Tell(c.err, "ygg run clean: cannot tell whether a run is live: %v\n", err)
			return ExitRefused
		}
	}
	var items []cleanItem
	failed := false
	for _, p := range projects {
		if p.skip != "" {
			shell.Tell(c.out, "skipped: %s: %s\n", shown(p.dir), p.skip)
			continue
		}
		for _, why := range p.left {
			shell.Tell(c.out, "skipped: %s: %s\n", shown(p.dir), why)
		}
		for _, id := range p.live {
			shell.Tell(c.out, "skipped: %s: run %s is live\n", shown(p.dir), shown(id))
		}
		left, bad := c.cleanFind(p)
		failed = failed || bad
		for _, l := range left {
			items = append(items, cleanItem{leftover: l, project: p.dir})
		}
	}
	var stop, remove int
	for _, it := range items {
		verb := it.verb
		if verb == "stop" {
			stop++
		} else {
			remove++
		}
		shell.Tell(c.out, "would %s %s of %s\n", verb, shown(it.named()), shown(it.owner()))
	}
	shell.Tell(c.out, "plan: %d to stop, %d to remove\n", stop, remove)
	if !apply {
		switch {
		case failed:
			return ExitFailed
		case len(items) > 0:
			fmt.Fprintln(c.out, "Nothing changed. To stop and remove these, run the same command with --apply.")
			return ExitStopped
		}
		return ExitDone
	}
	for _, it := range items {
		if err := it.apply(c.ctx); err != nil {
			shell.Tell(c.err, "failed: %s of %s: %s\n", shown(it.named()), shown(it.owner()), shown(err.Error()))
			failed = true
			continue
		}
		done := "removed"
		if it.verb == "stop" {
			done = "stopped"
		}
		shell.Tell(c.out, "%s %s of %s\n", done, shown(it.named()), shown(it.owner()))
	}
	if failed {
		return ExitFailed
	}
	return ExitDone
}

// cleanProjects is the projects to clean: --project (default the folder) with --config, or the projects of the run
// index for --workspace, each with the config of its newest run.
func (c *command) cleanProjects(f *flags) ([]*cleanProject, error) {
	if !f.set["workspace"] {
		dir, err := filepath.Abs(f.project)
		if err != nil {
			return nil, err
		}
		if f.config, err = foundConfig(f.set["config"], f.config); err != nil {
			return nil, err
		}
		p := &cleanProject{dir: dir, config: f.config}
		if !f.set["config"] {
			if done, err := run.CommittedConfig(c.ctx, f.config); err != nil {
				p.skip = shown(err.Error()) + "; " + asItIs + ": " + p.named()
				return []*cleanProject{p}, nil
			} else {
				defer done()
			}
		}
		if err := p.load(); err != nil {
			return nil, err
		}
		if p.runs, err = c.projectRuns(dir); err != nil {
			return nil, err
		}
		return []*cleanProject{p}, nil
	}
	idx, err := index()
	if err != nil {
		return nil, err
	}
	name := f.workspace
	if name == unassigned {
		name = ""
	}
	refs, err := idx.Runs(name)
	if err != nil {
		return nil, fmt.Errorf("the run index: %w", err)
	}
	var out []*cleanProject
	newest, of := map[string]runindex.Ref{}, map[string][]runindex.Ref{}
	for _, r := range refs {
		dir, err := projectOfRef(r)
		if err != nil {
			out = append(out, &cleanProject{dir: runindex.ProjectOf(r.Dir), skip: "run " + shown(r.Run) + " is left alone: " + shown(err.Error())})
			continue
		}
		of[dir] = append(of[dir], r)
		if o, ok := newest[dir]; !ok || r.Run > o.Run {
			newest[dir] = r
		}
	}
	dirs := make([]string, 0, len(newest))
	for d := range newest {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)
	for _, d := range dirs {
		p := &cleanProject{dir: d}
		if p.runs, err = c.projectRuns(d); err != nil {
			return nil, err
		}
		for _, r := range of[d] {
			if r.Project == "" || missing(r.Dir) || slices.ContainsFunc(p.runs, func(o runcopy.Run) bool { return o.ID == r.Run && sameDir(o.Records(), r.Dir) }) {
				continue
			}
			p.left = append(p.left, fmt.Sprintf("run %s is left alone: its copy %s is not one of this project in the work folder", shown(r.Run), shown(runindex.ProjectOf(r.Dir))))
		}
		if s, err := run.LoadStateToRead(newest[d].Dir); err == nil && s.ConfigPath != "" {
			p.config = filepath.Clean(s.ConfigPath)
			done, err := run.EngineConfig(c.ctx, s)
			if err != nil { // the file names the engine to ask
				p.skip = shown(err.Error()) + "; put it back, or name it: " + p.named()
				if missing(p.config) {
					p.skip = shown(p.config) + " is gone; put it back, or name a config with the same sandbox engine: " +
						shell.Line("ygg", "run", "clean", "--project", p.dir, "--config", "<factory.yaml>")
				}
				out = append(out, p)
				continue
			}
			defer done()
		}
		if _, err := os.Stat(p.config); p.config == "" || err != nil {
			p.config = filepath.Join(d, "factory.yaml")
			if !missing(p.config) { // found, and not named: as ygg run takes it
				done, err := run.CommittedConfig(c.ctx, p.config)
				if err != nil {
					p.skip = shown(err.Error()) + "; " + asItIs + ": " + p.named()
					out = append(out, p)
					continue
				}
				defer done()
			}
		}
		switch _, err := os.Stat(p.config); {
		case errors.Is(err, fs.ErrNotExist):
			p.skip = "no config found"
		default:
			if err := p.load(); err != nil {
				p.skip = shown(err.Error())
			}
		}
		out = append(out, p)
	}
	return out, nil
}

// sameDir reports whether a and b are one folder, whatever links lead there.
func sameDir(a, b string) bool {
	one, errA := os.Stat(a)
	other, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(one, other)
}

// projectOfRef is the operator's project that the run of r is of, or why it cannot be told.
func projectOfRef(r runindex.Ref) (string, error) {
	if r.Project != "" {
		return r.Project, nil
	}
	place, err := placeOf(r.Dir)
	if err != nil || place.InCopy() {
		return place.Project, err
	}
	note := filepath.Join(runcopy.Beside(place.Dir), runcopy.File)
	if _, err := os.Lstat(note); !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s is beside it, so it may be the copy of a project, and it is not in the work folder", note)
	}
	return place.Project, nil
}

// named is the command that cleans the project with its config as it is: --workspace takes no --config.
func (p *cleanProject) named() string {
	return shell.Line("ygg", "run", "clean", "--project", p.dir, "--config", p.config)
}

// load reads the config of the project.
func (p *cleanProject) load() error {
	f, err := loadOldFactory(p.config)
	if err != nil {
		return fmt.Errorf("--config %s: %w", shown(p.config), err)
	}
	p.factory = f
	return nil
}

// readLiveness reads, without taking any lock, which runs of the project are live. A project whose runs lock is held
// is skipped whole.
func (c *command) readLiveness(p *cleanProject) error {
	probe := runclean.NewProbe()
	for _, r := range p.runs {
		held, known := runLocked(r.Records())
		if known && !held && r.Dir != p.dir { // a ygg that works in the copy holds the copy's own runs lock
			held, known = probe.Busy(r.Dir)
		}
		if known && !held { // its containers are those of the id, wherever a run has it
			var why error
			if held, known, why = lockedElsewhere(r.ID, []string{r.Records()}); why != nil {
				return fmt.Errorf("run %s of %s: %s", r.ID, shown(p.dir), shown(why.Error()))
			}
		}
		if !known {
			return cannotTellLive("run " + r.ID + " of " + shown(p.dir))
		}
		if held && !slices.Contains(p.live, r.ID) {
			p.live = append(p.live, r.ID)
		}
	}
	busy, known := probe.Busy(p.dir)
	if !known {
		return cannotTellLive("the runs lock of " + shown(p.dir))
	}
	if busy {
		p.skip = "a run or bump is live (the runs lock is held)"
	}
	return nil
}

// cannotTellLive names the run or the project's runs lock that could not be told, and the kernel's list of locks when
// that is what cannot be read.
func cannotTellLive(what string) error {
	if _, err := os.ReadFile(locksList); err != nil {
		return fmt.Errorf("%s: %s cannot be read", what, locksList)
	}
	return errors.New(what)
}

// cleanFind lists the leftovers of the project's ended runs; failed is true when the engine could not be asked.
func (c *command) cleanFind(p *cleanProject) (left []leftover, failed bool) {
	for _, r := range p.runs {
		if slices.Contains(p.live, r.ID) {
			continue
		}
		dir := r.Records()
		exec, ok := run.BeforeGraphs(dir)
		if !ok {
			s, err := run.LoadStateToRead(dir)
			if err != nil {
				continue
			}
			exec = s.Exec
		}
		if l, ok := findProcess(dir, exec); ok {
			left = append(left, l)
		}
	}
	if p.factory == nil || p.factory.Sandbox == nil {
		return left, false
	}
	report := func(level, what, msg string) {
		switch {
		case level == "ERROR":
			shell.Tell(c.err, "ygg run clean: %s: %s: %s\n", shown(p.dir), what, shown(msg))
			failed = true
		case level == "WARN" && what == "gateways": // why a gateway is left is said: the next run of it meets it
			shell.Tell(c.out, "skipped: %s: %s\n", shown(p.dir), shown(msg))
		}
	}
	d, done, ok := c.engine(p.factory, report)
	if !ok {
		return left, true
	}
	defer done()
	found, _, _ := c.findLeftovers(d, p.dir, p.runs, p.factory, report)
	found = slices.DeleteFunc(found, func(l leftover) bool { return l.kind != leftBump && slices.Contains(p.live, l.id) })
	return append(left, found...), failed
}
