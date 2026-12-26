// Package runclean cleans old runs at three levels (spec run-cleaning §3): forget a run's lines of the index, remove
// its folder and its containers (for a run in a copy, the whole copy), or remove the disposable clone that holds it. Make decides, for each run of a
// request, whether it may go and what would go; Apply removes it, looking at every run again first. No path comes from
// a request: a run is named by its id, or by the folder the index holds for it, and every folder Apply removes is one
// of the index's run folders or, at level clone, the project above it, or the copy that is certainly the run's (copyOf).
package runclean

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// Level is how much of a run goes; each level is the one before and more.
type Level int

// The levels (spec §3.2). The zero Level is none.
const (
	Forget Level = iota + 1 // the run's lines of the index
	Run                     // and the run's folder, and the containers of its sandbox
	Clone                   // and the whole disposable clone, and the work folder around it when nothing else is in it
)

var levelNames = map[Level]string{Forget: "forget", Run: "run", Clone: "clone"}

func (l Level) String() string {
	if n, ok := levelNames[l]; ok {
		return n
	}
	return fmt.Sprintf("Level(%d)", int(l))
}

// ParseLevel reads forget, run or clone.
func ParseLevel(s string) (Level, error) {
	for l, n := range levelNames {
		if n == s {
			return l, nil
		}
	}
	return 0, fmt.Errorf("%q is not a level: forget, run or clone", s)
}

// Request names the runs to clean. IDs are run ids, each looked up in the index; an id that names runs of more than
// one folder is refused as ambiguous. Dirs are run folders, each one the index holds, for a caller that already
// picked a run of the index (the dashboard's row). Each run is decided once, however often it is named.
type Request struct {
	IDs             []string
	Dirs            []string
	Level           Level
	DiscardUnpushed bool // let a run go whose landed commits no pull request holds
	SkipRefused     bool // apply the rest when some runs are refused
	// NoContainers says that no doctor sweeps the runs' containers (ygg run rm --no-containers): the checks that keep
	// the sweep from reaching another run's containers do not apply. The dashboard never sets it.
	NoContainers bool
	// Engine is the sandbox engine of the config whose doctor stops the runs' containers. At levels run and clone,
	// unless NoContainers, the config each run recorded must name the same engine; the paths may differ.
	Engine string
	// Config is the file that names Engine, or "".
	Config string
	// Work is the operator's work folder, whose runs/ holds the copies that runs work in, or "" when it is not known. A
	// run in a copy goes at levels run and clone with its whole copy, and only one of this work folder does.
	Work string
	// Left lists the containers of the runs of project that going names; an error when that cannot be told. A refusal gives a
	// person the command that removes a folder only when it lists none. nil when nobody looks.
	Left func(project string, going func(id string) bool) ([]string, error)
}

func (r Request) advice() advice { return advice{left: r.Left, work: r.Work, config: r.Config} }

// Decision is what the plan says of one run.
type Decision struct {
	Run, Dir, Project string // Dir and Project are "" for a run the index does not hold
	Level             Level
	Refused           bool
	Reason            string // set when Refused; names the way out
	// ByEngine is set when the refusal is the engine's check, made after every other: the config the run recorded
	// does not name Request.Engine, or cannot be read. A caller that checks the run's config itself, as the dashboard
	// does, may give its own reason then.
	ByEngine bool
	// Bytes is what would go: the regular files of the run's folder, or at level clone of the project and of the work
	// folder when it goes. Two runs of one clone count the clone once, on the first of them.
	Bytes int64
	// Copy is the folder <work>/runs/<run id> that goes whole, "" for a run in place and at level forget.
	Copy string
	// Notes is what goes with the copy although nothing of its changes is lost: commits that were squash-merged.
	Notes []string
}

// Plan is the decisions of a request, in the order it named the runs.
type Plan struct {
	Decisions []Decision
	// made is set by Make alone: Apply refuses a plan a caller built, which would skip the rules. discard,
	// noContainers and engine are the request's DiscardUnpushed, NoContainers and Engine, which Apply's second look
	// keeps to.
	made, skipRefused, discard, noContainers bool
	engine                                   string
	work                                     string // the request's Work
	config                                   string // the file that names engine, or ""
	left                                     containersLeft
}

func (p *Plan) advice() advice { return advice{left: p.left, work: p.work, config: p.config} }

// Blocked reports whether a decision is refused and the request did not say to skip the refused.
func (p *Plan) Blocked() bool {
	if p.skipRefused {
		return false
	}
	return slices.ContainsFunc(p.Decisions, func(d Decision) bool { return d.Refused })
}

// Landed is a commit a run landed on a leaf's main: run.json's landed commit of the leaf, when it is not the base.
// GitDir and Dir are the leaf's git dir and working copy as the tree gives them; "" when the tree cannot tell.
type Landed struct {
	Leaf, Commit string
	GitDir, Dir  string
}

// Probe is what Make and Apply ask of the world besides the index and the folders: NewProbe's, or a test's.
type Probe interface {
	// Running reports whether a process runs the run of runDir. known is false when its lock cannot be read; running
	// is then what the run's run.json says, and true when that cannot be read.
	Running(runDir string) (running bool, known bool)
	// Busy reports whether a ygg process advances a run of project (it holds the project's runs lock). known is false
	// when the lock cannot be read.
	Busy(project string) (busy bool, known bool)
	// Landed is the leaves where the run landed a commit beyond the leaf's base, with that commit.
	Landed(runDir string) ([]Landed, error)
	// Held reports whether a pull request holds l: prs.txt of workFolder names it, or it is on the leaf's
	// origin/main. workFolder is "" for a project that is not a disposable clone: no prs.txt is read then.
	Held(workFolder string, l Landed) (bool, error)
	// Engine is the config the run of runDir ran with (run.json's config_path) and the sandbox engine it names. err is
	// set when run.json cannot be read or records no config (config is "" then), or when the config does not load or
	// has no sandbox section.
	// named is the file that the operator names for it, or "": one with the bytes that the run recorded stands for it.
	Engine(runDir, named string) (config, engine string, err error)
	// Only is what the copy at p holds of run id that is nowhere else, or that cannot be told, one line for each; and notes, a line
	// for each repository with commits that are nowhere else and whose changes were squash-merged. look is one for all the runs of a plan.
	Only(p runcopy.Place, id string, look *Look) (found, notes []string)
	// Mounts is the mount points that this process sees, as absolute paths with no link in them.
	Mounts() ([]string, error)
}

// Make decides each run of req. all is the index's runs. It fails only on a request that names no run or no level; a
// run it cannot take is a refused decision. It changes nothing.
func Make(all []runindex.Ref, req Request, probe Probe) (*Plan, error) {
	if _, ok := levelNames[req.Level]; !ok {
		return nil, errors.New("no level: forget, run or clone")
	}
	if len(req.IDs)+len(req.Dirs) == 0 {
		return nil, errors.New("no run to clean")
	}
	p := &Plan{made: true, skipRefused: req.SkipRefused, discard: req.DiscardUnpushed, noContainers: req.NoContainers, engine: req.Engine, config: req.Config, work: req.Work, left: req.Left}
	var refs []*runindex.Ref // the ref of each decision, nil for one the index does not hold
	seen := map[string]bool{}
	add := func(key string, ref *runindex.Ref, d Decision) {
		if seen[key] {
			return
		}
		seen[key] = true
		d.Level = req.Level
		p.Decisions = append(p.Decisions, d)
		refs = append(refs, ref)
	}
	for _, id := range req.IDs {
		ref, d := byID(all, req.Work, id)
		key := "id " + id
		if ref != nil {
			key = ref.Dir
		}
		add(key, ref, d)
	}
	for _, dir := range req.Dirs {
		ref, d := byDir(all, req.Work, dir)
		key := "dir " + dir
		if ref != nil {
			key = ref.Dir
		}
		add(key, ref, d)
	}
	requested := map[string]bool{}
	for i, ref := range refs {
		if ref != nil && !p.Decisions[i].Refused {
			requested[ref.Dir] = true
		}
	}
	look := newLook(len(refs))
	counted := map[string]bool{} // the clones whose bytes a decision carries
	for i, ref := range refs {
		d := &p.Decisions[i]
		if ref == nil || d.Refused {
			continue
		}
		if reason := decide(d, *ref, all, req, probe, look, requested, counted); reason != "" {
			d.Refused, d.Reason, d.Bytes = true, reason, 0
		}
	}
	if req.Level == Clone {
		refuseSiblings(p.Decisions)
	}
	return p, nil
}

// byID is the ref of id, or a refused decision when the index holds no run of it, or runs of it in more than one
// folder.
func byID(all []runindex.Ref, work, id string) (*runindex.Ref, Decision) {
	if !run.ValidID(id) {
		return nil, Decision{Run: id, Refused: true, Reason: fmt.Sprintf("%q is not a run id", id)}
	}
	var found []runindex.Ref
	for _, r := range all {
		if r.Run == id {
			found = append(found, r)
		}
	}
	switch len(found) {
	case 0:
		return nil, Decision{Run: id, Refused: true, Reason: unknown(work, id, id)}
	case 1:
		return &found[0], Decision{Run: id}
	}
	projects := make([]string, 0, len(found))
	for _, r := range found {
		projects = append(projects, runindex.ProjectOf(r.Dir))
	}
	return nil, Decision{Run: id, Refused: true, Reason: fmt.Sprintf("run %s is in more than one project (%s): name the run by its folder, as the dashboard does",
		id, strings.Join(projects, ", "))}
}

// byDir is the ref whose folder is dir, or a refused decision when the index holds none.
func byDir(all []runindex.Ref, work, dir string) (*runindex.Ref, Decision) {
	for i := range all {
		if filepath.IsAbs(dir) && all[i].Dir == filepath.Clean(dir) {
			return &all[i], Decision{Run: all[i].Run}
		}
	}
	return nil, Decision{Run: filepath.Base(dir), Refused: true, Reason: unknown(work, filepath.Base(dir), dir)}
}

// unknown is why the run id, which was named as what, is not in the index.
func unknown(work, id, what string) string {
	if never := runcopy.NoRun(work, id); never != "" {
		return never
	}
	return fmt.Sprintf("%s is not in the index: ygg dashboard workspace reindex adds the runs of a folder", what)
}

// shaped reports whether ref's folder is <project>/.factory/runs/<its id>, absolute and clean.
func shaped(ref runindex.Ref) bool {
	return run.ValidID(ref.Run) && filepath.IsAbs(ref.Dir) && filepath.Clean(ref.Dir) == ref.Dir &&
		run.Dir(runindex.ProjectOf(ref.Dir), ref.Run) == ref.Dir
}

// decide fills d from ref and returns why the run cannot go at req's level, or "". all is the index's runs; requested
// the run folders of the request; counted the clones whose bytes an earlier decision carries.
func decide(d *Decision, ref runindex.Ref, all []runindex.Ref, req Request, probe Probe, look *Look, requested, counted map[string]bool) string {
	d.Run, d.Dir = ref.Run, ref.Dir
	if !shaped(ref) {
		return fmt.Sprintf("the index names the folder %s for run %s, which is not <project>/.factory/runs/%s: it is refused as unknown",
			ref.Dir, ref.Run, ref.Run)
	}
	d.Project = runindex.ProjectOf(ref.Dir)
	if reason := running(ref.Run, ref.Dir, req.Level, probe); reason != "" {
		return reason
	}
	if req.Level == Forget {
		return ""
	}
	root, reason := copyOf(req.Work, ref)
	if reason != "" {
		return reason
	}
	if reason := runFolder(d.Project, ref.Dir); reason != "" {
		if root != "" && strings.HasSuffix(reason, forgetLines) {
			reason += leftCopy
		}
		return reason
	}
	if reason := mounted(ref.Dir, probe); reason != "" {
		return reason
	}
	if reason := linkedRecord(ref.Dir); reason != "" {
		return reason
	}
	// The containers that Left lists are the run's only on the run's own engine.
	advise := func() advice {
		a := req.advice()
		if !req.NoContainers && sameEngine(ref.Dir, req.Engine, req.Config, probe) != "" {
			a.left, a.config = nil, ""
		}
		return a
	}
	var err error
	if d.Bytes, err = bytesIn(ref.Dir); err != nil {
		return fmt.Sprintf("cannot read %s: %v", ref.Dir, err)
	}
	level := req.Level
	if root != "" {
		if reason := copyHolds(d.Project, ref.Run, probe, true); reason != "" {
			return reason
		}
		if !req.DiscardUnpushed {
			reason, notes := onlyCopy(req.Work, ref, probe, look)
			if reason != "" {
				if way := advise().stuck(Decision{Run: ref.Run, Dir: ref.Dir, Project: d.Project, Level: Run, Copy: root}); way != "" {
					reason = quote(reason) + ". Also, " + way
				}
				return reason
			}
			d.Notes = notes
		}
		if d.Bytes, err = bytesIn(root); err != nil {
			return fmt.Sprintf("cannot read %s: %v", root, err)
		}
		// The levels run and clone are one for a copy.
		d.Copy, d.Level, level = root, Run, Run
	}
	if !req.DiscardUnpushed && root == "" {
		if reason := unpushed(ref, probe); reason != "" {
			return reason
		}
	}
	if !req.NoContainers {
		if reason := twin(d.Project, ref.Run, all); reason != "" {
			return reason
		}
	}
	// The engine's check comes after every other check that refuses, so a refusal of it says the rest is fine.
	engine := func() string {
		if req.NoContainers {
			return ""
		}
		reason := sameEngine(ref.Dir, req.Engine, req.Config, probe)
		d.ByEngine = reason != ""
		return reason
	}
	if level != Clone {
		return cmp.Or(advise().stuck(*d), engine())
	}
	if !ref.Disposable {
		return fmt.Sprintf("the project %s is not a disposable clone: the index has no marker for run %s; --level run removes the run alone",
			d.Project, ref.Run)
	}
	if reason := cloneHolds(d.Project, func(dir string) bool { return requested[dir] }, probe, true); reason != "" {
		return reason
	}
	if !req.DiscardUnpushed {
		if reason := cmp.Or(umbrellaWaits(d.Project), givenUp(d.Project, ref.Run)); reason != "" {
			return reason
		}
	}
	if reason := cmp.Or(advise().stuck(*d), engine()); reason != "" {
		return reason
	}
	cloneBytes, err := bytesIn(d.Project)
	if err != nil {
		return fmt.Sprintf("cannot read %s: %v", d.Project, err)
	}
	if counted[d.Project] {
		d.Bytes = 0
		return ""
	}
	counted[d.Project] = true
	d.Bytes = cloneBytes
	if extra, goes := workGoes(filepath.Dir(d.Project)); goes {
		d.Bytes += extra
	}
	return ""
}

// running is why a running run cannot go at level, or "". At levels run and clone a run whose lock cannot be read is
// refused even when its run.json says it stopped: the doctor's sweep, which tells a live run of the project from a
// stopped one by its lock, cannot tell either.
func running(id, dir string, level Level, probe Probe) string {
	on, known := probe.Running(dir)
	if !on {
		if !known && level != Forget {
			return fmt.Sprintf("the lock of run %s cannot be read, so the container sweep cannot tell a live run of %s from a stopped one: "+
				"--level forget removes its lines alone", id, runindex.ProjectOf(dir))
		}
		return ""
	}
	status := shows(id, runindex.ProjectOf(dir))
	if !known {
		return fmt.Sprintf("the lock of run %s cannot be read and its run.json says running: %s%s", id, status, stopIt)
	}
	return fmt.Sprintf("run %s is running: %sit can go once it has stopped: %s", id, status, stopIt)
}

// shows is the command that shows run id of project, as the start of a sentence, or "" for a path that no command can hold.
func shows(id, project string) string {
	if !shell.Copyable(project) {
		return ""
	}
	return run.Command(project, "view status", id) + " shows it; "
}

// stopIt is the way out of a run that runs: ygg has no command that stops one.
const stopIt = "wait for it to end or stop its process"

// twin is why the doctor's sweep of project could stop the containers of a run of another folder, or "". The sweep
// finds a run's containers by the run's id alone (the sandbox's labels name no project) and stops those of every run
// of the project that no ygg holds, so a run of the project whose id another run folder of the index holds too (an
// experiment's cell keeps the frozen run's id) is refused. id is the run the request names.
func twin(project, id string, all []runindex.Ref) string {
	runs := filepath.Join(project, ".factory", "runs")
	entries, err := os.ReadDir(runs)
	if err != nil {
		return fmt.Sprintf("cannot read %s: %s", quote(runs), quote(err.Error()))
	}
	for _, e := range entries {
		own := filepath.Join(runs, e.Name())
		for _, r := range all {
			if r.Run != e.Name() || r.Dir == own {
				continue
			}
			whose := ""
			if r.Run != id {
				whose = fmt.Sprintf("the project %s holds the run %s, which the sweep reaches too, and ", quote(project), quote(r.Run))
			}
			// Stopping the other run lifts nothing: its folder still holds the id. Forgetting it does.
			forget := ""
			if other := runindex.ProjectOf(r.Dir); shell.Copyable(other) && run.ValidID(r.Run) {
				forget = " (" + shell.Line("ygg", "run", "rm", r.Run, "--project", other, "--level", "forget") + ")"
			}
			return fmt.Sprintf("%sanother run folder holds the same run id (an experiment cell?), %s: the container sweep cannot tell them apart; "+
				"use --no-containers, or forget the other folder first%s", whose, quote(r.Dir), forget)
		}
	}
	return ""
}

// quote is s as it is when each character of it shows, else quoted with the others escaped: the dashboard sends a reason
// as it is, and the command prints it as it is only when all of it shows.
func quote(s string) string {
	if shell.Copyable(s) {
		return s
	}
	return strconv.Quote(s)
}

// sameEngine is why the doctor that stops the containers of the run of dir, on engine, may not be the one the run's
// containers are on, or "": the config the run recorded must name the same sandbox engine. It compares the engines,
// not the paths, so a copy of the config elsewhere will do.
func sameEngine(dir, engine, named string, probe Probe) string {
	config, recorded, err := probe.Engine(dir, named)
	way := "--config <the run's factory.yaml> names it, or --no-containers removes the folder and leaves its containers"
	shown := quote(config)
	flag := "--config with its path"
	if shell.Copyable(config) {
		flag = shell.Line("--config", config)
	}
	if config != "" {
		way = flag + " names it, or --no-containers removes the folder and leaves its containers"
	}
	switch {
	case err != nil && config == "":
		return fmt.Sprintf("the config the run ran with is not known (%s), so the engine that holds its containers is not known: %s", quote(err.Error()), way)
	case errors.Is(err, run.ErrConfigChanged):
		return fmt.Sprintf("the engine that holds the run's containers is not known (%s): put it back or commit it, and %s names it; "+
			"or --config names an unchanged copy of the file; or --no-containers removes the folder and leaves its containers", quote(err.Error()), flag)
	case err != nil:
		return fmt.Sprintf("the config the run ran with, %s, does not load with a sandbox engine (%s): once it does, %s", shown, quote(err.Error()), way)
	case recorded != engine:
		return fmt.Sprintf("the config the run ran with, %s, names the sandbox engine %s, not %s, the engine of --config: %s",
			shown, quote(recorded), quote(engine), way)
	}
	return ""
}

// The ways on from a run folder that is gone, and from what is left of a copy.
const (
	forgetLines = ": --level forget removes its lines"
	leftCopy    = ", and ygg doctor --host names a folder that is left"
)

// runFolder is why the folders from project down to the run folder dir are not each a real folder, or "". A project that
// is there with no such folder may be what a killed removal left.
func runFolder(project, dir string) string {
	factory := filepath.Join(project, ".factory")
	for _, p := range []string{project, factory, filepath.Join(factory, "runs"), dir} {
		if reason := realDir(p); reason != "" {
			if p != project && strings.HasSuffix(reason, "is gone") {
				return reason + forgetLines
			}
			return reason
		}
	}
	return ""
}

// realDir is why p is not a folder that is not a symlink, or "".
func realDir(p string) string {
	st, err := os.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return p + " is gone"
	case err != nil:
		return fmt.Sprintf("cannot read %s: %v", p, err)
	case st.Mode()&fs.ModeSymlink != 0:
		return symlink(p, p)
	case !st.IsDir():
		return p + " is not a folder"
	}
	return ""
}

func symlink(dir, link string) string {
	if dir == link {
		return fmt.Sprintf("%s is a symlink, which ygg never follows or removes through: remove it by hand", quote(link))
	}
	return fmt.Sprintf("%s holds a symlink, %s, which ygg never follows or removes through: remove it by hand, or use --level forget", quote(dir), quote(link))
}

// linkedRecord is why the run folder dir cannot go for a link among the names in it, or "". ygg makes each of them, a file
// or a folder, and writes some of them while it cleans the run (run.json, the ledger): through a link it would write
// elsewhere. A link further down is one of a session or a tool, such as those of node_modules/.bin in a snapshot: it goes
// as a link, and what it leads to stays.
func linkedRecord(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Sprintf("cannot read %s: %v", dir, err)
	}
	for _, e := range entries {
		if e.Type()&fs.ModeSymlink != 0 {
			return symlink(dir, filepath.Join(dir, e.Name()))
		}
	}
	return ""
}

// bytesIn is the bytes of the regular files under dir, but for those that this user may not see: stuck names their folder.
// It follows no link.
func bytesIn(dir string) (bytes int64, err error) {
	err = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrPermission) {
			return nil
		}
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		switch {
		case errors.Is(err, fs.ErrPermission):
			return nil
		case err != nil:
			return err
		}
		bytes += info.Size()
		return nil
	})
	return bytes, err
}

// unpushed is why the commits ref's run landed are not all held by a pull request, or "". prs.txt is read only in
// the work folder of a disposable clone: above a project the operator made, a prs.txt is none of the run's.
func unpushed(ref runindex.Ref, probe Probe) string {
	work := ""
	if ref.Disposable {
		work = filepath.Dir(runindex.ProjectOf(ref.Dir))
	}
	ls, err := probe.Landed(ref.Dir)
	if err != nil {
		return fmt.Sprintf("cannot read what run %s landed: %v; --discard-unpushed lets it go", ref.Run, err)
	}
	for _, l := range ls {
		held, err := probe.Held(work, l)
		if err != nil {
			return fmt.Sprintf("cannot tell whether a pull request holds %s, which run %s landed in %s: %v; --discard-unpushed lets it go",
				l.Commit, ref.Run, l.Leaf, err)
		}
		if !held {
			return fmt.Sprintf("run %s landed %s in %s, which no pull request holds (prs.txt does not name it and it is not on origin/main): "+
				"open its pull request, or pass --discard-unpushed", ref.Run, l.Commit, l.Leaf)
		}
	}
	return ""
}

// umbrellaWaits is why the clone project holds what the umbrella's pull request still needs, or "": phase 1 of
// ygg-run-prs.sh pushed the run's leaves (prs.txt of the work folder is not empty), and phase 2, which takes the run's
// documents from the clone's docs/ and opens the umbrella's pull request, has not run (umbrella-pr.txt is missing or
// empty). A prs.txt or umbrella-pr.txt that is not a regular file cannot tell, and refuses too.
func umbrellaWaits(project string) string {
	work := filepath.Dir(project)
	way := "the clone holds the run's documents for the umbrella's pull request: run scripts/ygg-run-prs.sh --after-merge first, or --discard-unpushed"
	prs, err := os.Lstat(filepath.Join(work, "prs.txt"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return ""
	case err != nil:
		return fmt.Sprintf("cannot read %s: %s; %s", quote(filepath.Join(work, "prs.txt")), quote(err.Error()), way)
	case prs.Mode().IsRegular() && prs.Size() == 0:
		return ""
	}
	umbrella, err := os.Lstat(filepath.Join(work, "umbrella-pr.txt"))
	if err == nil && umbrella.Mode().IsRegular() && umbrella.Size() > 0 {
		return ""
	}
	return way
}

// allowed reports whether name is a file ygg-backlog-run.sh and ygg-run-prs.sh leave beside a clone: brief.md,
// run.txt, prs.txt, pr-*.md and umbrella-pr.txt.
func allowed(name string) bool {
	switch name {
	case "brief.md", "run.txt", "prs.txt", "umbrella-pr.txt":
		return true
	}
	ok, _ := filepath.Match("pr-*.md", name)
	return ok
}

// cloneShape is why project is not the clone <work>/project of a work folder, or "".
func cloneShape(project string) string {
	work := filepath.Dir(project)
	if filepath.Base(project) != "project" || work == filepath.Dir(work) {
		return fmt.Sprintf("the project %s is not <work>/project, the clone ygg-backlog-run.sh makes: --level run removes the run alone", project)
	}
	return realDir(work)
}

// cloneHolds is why the clone project cannot go with the runs that going says go, or "": it is not of the shape
// <work>/project, something is mounted in it, it holds a run that is not going or that is running, a bump, or, when busy is set, a ygg advances
// a run of it or its runs lock cannot be read. Apply, which holds that lock itself, does not ask.
func cloneHolds(project string, going func(dir string) bool, probe Probe, busy bool) string {
	if reason := cloneShape(project); reason != "" {
		return reason
	}
	if reason := mounted(project, probe); reason != "" {
		return reason
	}
	runs := filepath.Join(project, ".factory", "runs")
	entries, err := os.ReadDir(runs)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Sprintf("cannot read %s: %v", runs, err)
	}
	for _, e := range entries {
		dir := filepath.Join(runs, e.Name())
		if !going(dir) {
			return fmt.Sprintf("the clone %s holds the run %s, which is not in the request: name it too, or use --level run", project, e.Name())
		}
		if on, _ := probe.Running(dir); on {
			return fmt.Sprintf("the clone %s holds the run %s, which is running: %s%s",
				quote(project), quote(e.Name()), shows(e.Name(), project), stopIt)
		}
	}
	deps := filepath.Join(project, ".factory", "deps")
	if entries, err := os.ReadDir(deps); err == nil && len(entries) > 0 {
		return fmt.Sprintf("the clone %s holds a bump in %s: --level run removes the run alone", project, deps)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Sprintf("cannot read %s: %v", deps, err)
	}
	if !busy {
		return ""
	}
	switch held, known := probe.Busy(project); {
	case !known:
		return fmt.Sprintf("the runs lock of the clone %s cannot be read, so a run of it may be advancing: use --level run", project)
	case held:
		return fmt.Sprintf("a ygg process is advancing a run of the clone %s: wait for it, or use --level run", project)
	}
	return ""
}

// workGoes reports whether the work folder holds nothing but the clone and the files allowed beside it, and the
// bytes of those files.
func workGoes(work string) (int64, bool) {
	entries, err := os.ReadDir(work)
	if err != nil {
		return 0, false
	}
	var bytes int64
	for _, e := range entries {
		if e.Name() == "project" && e.Type().IsDir() {
			continue
		}
		if !allowed(e.Name()) || !e.Type().IsRegular() {
			return 0, false
		}
		info, err := e.Info()
		if err != nil {
			return 0, false
		}
		bytes += info.Size()
	}
	return bytes, true
}

// refuseSiblings refuses, at level clone, every run of a clone of which one run is refused: the clone goes with all
// its runs or not at all.
func refuseSiblings(ds []Decision) {
	bad := map[string]string{} // project: a refused run of it
	for _, d := range ds {
		if d.Refused && d.Project != "" {
			if _, ok := bad[d.Project]; !ok {
				bad[d.Project] = d.Run
			}
		}
	}
	for i := range ds {
		d := &ds[i]
		if other, ok := bad[d.Project]; ok && !d.Refused {
			d.Refused, d.Bytes = true, 0
			d.Reason = fmt.Sprintf("the run %s of the same clone %s is refused: the clone goes only with all its runs", other, d.Project)
		}
	}
}
