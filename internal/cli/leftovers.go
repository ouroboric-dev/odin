package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/relay"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// The kinds of leftover a ygg that was killed leaves behind.
const (
	leftProcess = "process"
	leftSandbox = "sandbox"
	leftBump    = "bump sandbox"
	leftPod     = "pod"
	leftGrader  = "grader"

	leftGateway = "gateway container"
	leftNetwork = "gateway network"
	leftSocket  = "socket folder"

	leftBoxNetwork = "sandbox network"
)

// leftover is a thing that a run or a bump left running or standing: found by ygg doctor, which only names it, and
// applied by ygg run rm (and ygg run clean), which stops or removes it.
type leftover struct {
	kind  string // leftProcess, leftSandbox, leftBump, leftPod, leftGrader, leftGateway, leftNetwork, leftSocket or leftBoxNetwork
	id    string // the run or bump that left it
	thing string // the leaf, the pod, the container id or the process group, as the kind says
	state string
	verb  string // "stop" or "remove"
	node  string // the exec node, of a process
	bump  bool   // a bump left it, not a run
	apply func(ctx context.Context) error
}

// owner is "run <id>" or "bump <id>".
func (l leftover) owner() string {
	if l.bump {
		return "bump " + l.id
	}
	return "run " + l.id
}

// what is the left-hand side of the line that names it.
func (l leftover) what() string {
	switch l.kind {
	case leftProcess:
		return "run " + l.id
	case leftBump:
		return "sandboxes"
	case leftSandbox, leftBoxNetwork:
		return "sandboxes"
	case leftPod:
		return "pods"
	case leftGateway, leftNetwork:
		return "gateways"
	case leftSocket:
		return "sockets"
	}
	return "graders"
}

// describe says what the run left, without a next step.
func (l leftover) describe() string {
	switch l.kind {
	case leftProcess:
		return fmt.Sprintf("node %s left process group %s running", l.node, l.thing)
	case leftBump:
		return fmt.Sprintf("bump %s left the sandbox of %s (%s)", l.id, l.thing, l.state)
	case leftSandbox:
		return fmt.Sprintf("run %s left the sandbox of %s (%s)", l.id, l.thing, l.state)
	case leftPod:
		return fmt.Sprintf("%s left the empty pod %s (%s)", l.owner(), l.thing, l.state)
	case leftGateway:
		return fmt.Sprintf("run %s left the gateway container %s (%s)", l.id, l.thing, l.state)
	case leftNetwork:
		return fmt.Sprintf("run %s left the gateway network %s", l.id, l.thing)
	case leftBoxNetwork:
		return fmt.Sprintf("%s left the sandbox network %s, with no container", l.owner(), l.thing)
	case leftSocket:
		return fmt.Sprintf("run %s left the socket folder %s in that of XDG_RUNTIME_DIR", l.id, l.thing)
	}
	return fmt.Sprintf("run %s left the grader container %.12s (%s)", l.id, l.thing, l.state)
}

// advice is the line ygg doctor prints for it: it names the leftover and the command that cleans it.
func (l leftover) advice(project, config string) string {
	return l.describe() + "; run: " + cleanCommand(project, config)
}

// cleanCommand is ygg run clean of the project, with the config whose engine holds what is left, when it is known.
func cleanCommand(project, config string) string {
	words := []string{"ygg", "run", "clean", "--project", project}
	if config != "" {
		if path, err := filepath.Abs(config); err == nil {
			config = path
		}
		words = append(words, "--config", config)
	}
	return shell.Line(words...)
}

// findLeftovers lists what the project's runs and bumps left in the engine, when no live ygg holds it: the containers
// of their sandboxes, their empty pods, the networks of sandboxes with no container and, with a grader, its containers. It stops and removes nothing. A thing of
// another project, or of a run or bump that may be live (mayBeLive), is reported, not listed. runs is the project's runs:
// those in copies count when it holds them. standing is what findGateways says stands. settled is true when no
// container of a bump is listed.
func (c *command) findLeftovers(d *sandbox.Driver, project string, runs []runcopy.Run, f *schema.Factory, report func(level, what, msg string)) (left, standing []leftover, settled bool) {
	listed, err := d.Leftovers(c.ctx)
	if err != nil {
		report("ERROR", "sandboxes", err.Error())
		return nil, nil, false
	}
	settled = true // no container of a bump is listed
	seen := map[string]bool{}
	for _, l := range listed {
		if isBump(project, l.Run) { // a bump names its sandbox by its own id; a live bump holds the runs lock
			settled = false
			if seen[l.Project] {
				continue
			}
			seen[l.Project] = true
			held, known := bumpLocked(project)
			if mayBeLive("sandboxes", "bump "+l.Run, "sandbox of "+l.Leaf, held, known, report) {
				continue
			}
			left = append(left, leftover{kind: leftBump, bump: true, id: l.Run, thing: l.Leaf, state: l.State, verb: "stop", node: l.Project,
				apply: func(ctx context.Context) error { return c.stopLeftover(ctx, d, l) }})
			continue
		}
		switch dirs := dirsOf(project, runs, l.Run); {
		case len(dirs) == 0:
			report("WARN", "sandboxes", fmt.Sprintf("container %.12s of run %s belongs to another project; ygg run clean in that project removes it", l.Container, l.Run))
		case seen[l.Project]:
		default:
			seen[l.Project] = true
			if idMayBeLive("sandboxes", l.Run, "sandbox of "+l.Leaf, dirs, report) {
				continue
			}
			left = append(left, leftover{kind: leftSandbox, id: l.Run, thing: l.Leaf, state: l.State, verb: "stop", node: l.Project,
				apply: func(ctx context.Context) error { return c.stopLeftover(ctx, d, l) }})
		}
	}
	report("OK", "sandboxes", fmt.Sprintf("%d container(s) of ygg runs", len(listed)))
	left = append(left, c.findPods(d, project, runs, report)...)
	left = append(left, c.findSandboxNetworks(d, project, runs, listed, report)...) // after the pods, which can hold one
	if f.Grader != nil {
		left = append(left, c.findGraders(d, project, runs, report)...)
	}
	// Last: a network goes only once nothing is on it, the sandboxes above among it.
	gone, standing := c.findGateways(d, project, runs, report)
	return append(append(left, gone...), findSockets(project, runs, report)...), standing, settled
}

// dirsOf is the folders that hold the records of run id: the one in place in project, and those in runs, more than one
// when a copy has the id of a run in place.
func dirsOf(project string, runs []runcopy.Run, id string) (dirs []string) {
	if dir := run.Dir(project, id); run.ValidID(id) {
		if _, err := os.Stat(dir); err == nil {
			dirs = append(dirs, dir)
		}
	}
	for _, r := range runs {
		if dir := r.Records(); r.ID == id && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// anyLocked is runLocked of the run folders dirs of one id: held when a ygg holds one of them, for the engine's labels
// name the id alone, and known when that is so or all of them could be told.
func anyLocked(dirs []string) (held, known bool) {
	known = true
	for _, dir := range dirs {
		h, k := runLocked(dir)
		held, known = held || h, known && k
	}
	return held, known || held
}

// lockedElsewhere is anyLocked of the places of run id that dirs, its run folders, lack: its copy in the work folder,
// whichever project it is of, for a copy the operator's project, and each folder that the run index holds for the id. A ygg
// that works in the copy holds the copy's runs lock too. The engine's labels name the id alone, so what is live there may own
// what looks left here. known is false for a copy or an index that cannot be read, and why says so. A run in place that
// the index lacks is not found.
func lockedElsewhere(id string, dirs []string) (held, known bool, why error) {
	ix, err := index()
	if err != nil {
		return false, false, err
	}
	all, err := ix.All()
	if err != nil {
		return false, false, err
	}
	var others []string
	add := func(dir string) {
		if !slices.Contains(dirs, dir) && !slices.Contains(others, dir) {
			others = append(others, dir)
		}
	}
	for _, r := range all {
		if r.Run == id {
			add(filepath.Clean(r.Dir))
		}
	}
	copied := ""
	if work, err := copiesFolder(); err == nil { // else no command finds a run in a copy, and each says so
		at, found, err := runcopy.CopyOf(work, id)
		if err != nil {
			return false, false, err
		}
		if found {
			copied = at.Dir
			add(run.Dir(at.Dir, id))
			add(run.Dir(at.Project, id))
		}
	}
	held, known = anyLocked(others)
	if copied != "" && !slices.Contains(dirs, run.Dir(copied, id)) && !held {
		busy, sure := lock.HeldOrUnknown(run.RunsLock(copied))
		held, known = busy, busy || known && sure
	}
	return held, known, nil
}

// idMayBeLive is mayBeLive of the run id, whose run folders in the project that is looked at are dirs. A run that is live
// in another place of that id is said, since the project itself shows no live run.
func idMayBeLive(what, id, thing string, dirs []string, report func(level, what, msg string)) bool {
	held, known := anyLocked(dirs)
	if mayBeLive(what, "run "+id, thing, held, known, report) {
		return true
	}
	held, known, _ = lockedElsewhere(id, dirs)
	if held {
		report("WARN", what, fmt.Sprintf("run %s is live in another place of that id, so its %s is left alone", id, thing))
	}
	return mayBeLive(what, "run "+id, thing, held, known, report)
}

// mayBeLive reports whether a ygg works on owner, a run or a bump whose lock says held and known, or may. What the
// engine holds of it is then left alone; when it cannot tell, a warning says so.
func mayBeLive(what, owner, thing string, held, known bool, report func(level, what, msg string)) bool {
	if !known {
		report("WARN", what, fmt.Sprintf("cannot tell whether a ygg works on %s, so its %s is left alone", owner, thing))
	}
	return held || !known
}

// findPods lists the empty pods that compose left when a sandbox went (backlog B-138) and no live run holds. A pod
// has no label, so it is tied to a run by its project name starting with the run's prefix: a pod of a run or bump
// that a live ygg holds is left, since a sandbox that is still starting has an empty pod for a moment. Nothing is
// said when there is no empty pod.
func (c *command) findPods(d *sandbox.Driver, project string, runs []runcopy.Run, report func(level, what, msg string)) (left []leftover) {
	pods, err := d.PodLeftovers(c.ctx)
	if err != nil {
		report("ERROR", "pods", err.Error())
		return nil
	}
	if len(pods) == 0 {
		return nil
	}
	ids := idsOf(project, runs)
	for _, l := range pods {
		i := slices.IndexFunc(ids, func(id string) bool { return strings.HasPrefix(l.Project, sandbox.RunPrefix(id)) })
		if i < 0 {
			report("WARN", "pods", fmt.Sprintf("pod %s belongs to another project; ygg run clean in that project removes it", l.Pod))
			continue
		}
		id := ids[i]
		if isBump(project, id) {
			held, known := bumpLocked(project)
			if mayBeLive("pods", "bump "+id, "empty pod "+l.Pod, held, known, report) {
				continue
			}
		} else if idMayBeLive("pods", id, "empty pod "+l.Pod, dirsOf(project, runs, id), report) {
			continue
		}
		left = append(left, leftover{kind: leftPod, bump: isBump(project, id), id: id, thing: l.Pod, state: l.State, verb: "remove",
			apply: func(ctx context.Context) error { return d.RemovePod(ctx, l) }})
	}
	report("OK", "pods", fmt.Sprintf("%d empty pod(s) of ygg runs", len(pods)))
	return left
}

// findSandboxNetworks lists the networks of sandboxes that have no container any more and that no live run holds: a ygg that
// was killed while it stopped a sandbox had removed the containers, by whose label a sandbox is found, and not the
// networks. A network has no label of ygg's, so it is tied to a run by the name of its compose project, as an empty pod is.
// listed are the containers of all sandboxes: the networks of one with a container go with it. Nothing is said when there
// is none.
func (c *command) findSandboxNetworks(d *sandbox.Driver, project string, runs []runcopy.Run, listed []sandbox.Leftover, report func(level, what, msg string)) (left []leftover) {
	networks, err := gateway.ComposeNetworks(c.ctx, gateway.EngineOf(d, ""))
	if err != nil {
		report("ERROR", "sandboxes", err.Error())
		return nil
	}
	ids := idsOf(project, runs)
	for _, n := range networks {
		if !sandboxProject.MatchString(n.Project) || !strings.HasPrefix(n.Name, n.Project+"_") || slices.ContainsFunc(listed, func(l sandbox.Leftover) bool { return l.Project == n.Project }) {
			continue
		}
		i := slices.IndexFunc(ids, func(id string) bool { return strings.HasPrefix(n.Project, sandbox.RunPrefix(id)) })
		if i < 0 {
			report("WARN", "sandboxes", fmt.Sprintf("the sandbox network %s, with no container, belongs to another project; ygg run clean in that project removes it. "+
				"If no folder has the run any more: %s", n.Name, shell.Line("podman", "network", "rm", n.Name)))
			continue
		}
		id := ids[i]
		live := func() (held, known bool) { return liveNow(id, dirsOf(project, runs, id)) }
		if isBump(project, id) {
			live = func() (held, known bool) { return bumpLocked(project) }
			held, known := live()
			if mayBeLive("sandboxes", "bump "+id, "sandbox network "+n.Name, held, known, report) {
				continue
			}
		} else if idMayBeLive("sandboxes", id, "sandbox network "+n.Name, dirsOf(project, runs, id), report) {
			continue
		}
		left = append(left, leftover{kind: leftBoxNetwork, bump: isBump(project, id), id: id, thing: n.Name, verb: "remove", apply: func(ctx context.Context) error {
			if held, known := live(); held || !known { // a ygg took the run since the look
				return errors.New("a ygg may be working on the project now, so it is left")
			}
			return gateway.RemoveComposeNetwork(ctx, gateway.EngineOf(d, ""), n.Name)
		}})
	}
	return left
}

// sandboxProject is the form of the compose project of a sandbox (sandbox.Project): the run's id first, a hash last.
var sandboxProject = regexp.MustCompile(`^ygg[0-9]{14}[0-9a-f]{6}[0-9a-z]*[0-9a-f]{8}$`)

// idsOf is the ids of the project's runs and bumps, with those of runs. A folder whose name is no id is left out: its
// sandbox.RunPrefix would be the start of other runs' names.
func idsOf(project string, runs []runcopy.Run) []string {
	ids := slices.Concat(dirNames(filepath.Join(project, ".factory", "runs")), dirNames(filepath.Join(project, ".factory", "deps")))
	for _, r := range runs {
		ids = append(ids, r.ID)
	}
	return slices.DeleteFunc(ids, func(id string) bool { return !run.ValidID(id) })
}

// findGraders lists the grader containers a killed ygg left, by their label, that no live run holds: a container of
// the grader is removed by Grade itself, so one that is left means ygg died while it ran.
func (c *command) findGraders(d *sandbox.Driver, project string, runs []runcopy.Run, report func(level, what, msg string)) (left []leftover) {
	graders, err := d.GraderLeftovers(c.ctx)
	if err != nil {
		report("ERROR", "graders", err.Error())
		return nil
	}
	for _, l := range graders {
		short := l.Container[:min(12, len(l.Container))]
		switch dirs := dirsOf(project, runs, l.Run); {
		case len(dirs) == 0:
			report("WARN", "graders", fmt.Sprintf("container %s of run %s belongs to another project; ygg run clean in that project removes it", short, l.Run))
		default:
			if idMayBeLive("graders", l.Run, "grader container "+short, dirs, report) {
				continue // it may be grading
			}
			left = append(left, leftover{kind: leftGrader, id: l.Run, thing: l.Container, state: l.State, verb: "remove",
				apply: func(ctx context.Context) error { return d.RemoveGrader(ctx, l.Container) }})
		}
	}
	report("OK", "graders", fmt.Sprintf("%d grader container(s) of ygg runs", len(graders)))
	return left
}

// findGateways lists the gateway containers and networks that a killed ygg left, by their label, that no live run
// holds, whatever status the run records. A container that runs or is paused stays, with the run's others and its
// network: a gateway whose ygg is gone ends by itself after eight seconds, so one that runs may be fed by a ygg that no
// lock here shows. These, and what a run holds whose lock cannot be told, are standing: ygg run rm takes no folder of
// such a run, since the folder is what ties a gateway to its run. Nothing is said when there is none.
func (c *command) findGateways(d *sandbox.Driver, project string, runs []runcopy.Run, report func(level, what, msg string)) (left, standing []leftover) {
	e := gateway.EngineOf(d, "")
	all, err := gateway.Leftovers(c.ctx, e)
	if err != nil {
		report("ERROR", "gateways", err.Error())
		return nil, nil
	}
	if len(all) == 0 {
		return nil, nil
	}
	feeds := func(g gateway.Leftover) bool { return !g.Network && (g.State == "running" || g.State == "paused") }
	fed := map[string]bool{} // the runs with a gateway that runs, known before the loop: the engine lists them in any order
	for _, g := range all {
		fed[g.Run] = fed[g.Run] || feeds(g)
	}
	containers := 0
	for _, g := range all { // the containers come first
		kind, thing := leftGateway, "gateway container "+g.Name
		if g.Network {
			kind, thing = leftNetwork, "gateway network "+g.Name
		} else {
			containers++
		}
		l := leftover{kind: kind, id: g.Run, thing: g.Name, state: g.State, verb: "remove"}
		dirs := dirsOf(project, runs, g.Run)
		if len(dirs) == 0 {
			report("WARN", "gateways", fmt.Sprintf("%s of run %s: this project's folder holds no record of that run: it is of "+
				"another project, or of another copy of this one, and ygg run clean there removes it. If no folder has the run "+
				"any more: %s", thing, g.Run, byHand(g)))
			continue
		}
		if idMayBeLive("gateways", g.Run, thing, dirs, report) {
			if held, known := liveNow(g.Run, dirs); !held && !known {
				l.state = stateUntold
				standing = append(standing, l)
			}
			continue
		}
		switch {
		case feeds(g):
			standing = append(standing, l)
			report("WARN", "gateways", l.stands())
		case fed[g.Run]:
		default:
			l.apply = func(ctx context.Context) error {
				// A ygg that took the run since the look has a network of this name, with nothing on it yet.
				if g.Network {
					if held, known := liveNow(g.Run, dirs); held || !known {
						return errors.New("a ygg may be working on the run now, so it is left")
					}
				}
				return gateway.RemoveLeftover(ctx, e, g)
			}
			left = append(left, l)
		}
	}
	report("OK", "gateways", fmt.Sprintf("%d gateway container(s) and %d network(s) of ygg runs", containers, len(all)-containers))
	return left, standing
}

// findSockets lists the folders of the sockets to servers of this machine (internal/relay) that a killed ygg left and that
// no live run holds. The runs of other projects are not named: such a folder is empty but for a socket that nobody
// listens at, and the run's next resume removes it. Nothing is said when there is none.
func findSockets(project string, runs []runcopy.Run, report func(level, what, msg string)) (left []leftover) {
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	all, err := relay.Leftovers(runtime)
	if err != nil {
		report("ERROR", "sockets", err.Error())
		return nil
	}
	for _, s := range all {
		dirs := dirsOf(project, runs, s.Run)
		if len(dirs) == 0 {
			continue
		}
		if idMayBeLive("sockets", s.Run, "socket folder "+s.Name, dirs, report) {
			continue
		}
		left = append(left, leftover{kind: leftSocket, id: s.Run, thing: s.Name, verb: "remove", apply: func(context.Context) error {
			if held, known := liveNow(s.Run, dirs); held || !known { // a ygg took the run since the look
				return errors.New("a ygg may be working on the run now, so it is left")
			}
			return relay.RemoveLeft(runtime, s.Run) // all of the run's at once
		}})
	}
	return left
}

// killedWithGateway says whether a ygg that had opened the gateways of a run was killed: run.json says that the run goes on.
func killedWithGateway(dir string) bool {
	s, err := run.LoadStateToRead(dir)
	if err != nil || s.Status != run.StatusRunning || runMayBeLive(dir) {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, "gateway.jsonl"))
	return err == nil
}

// sayLeft says that something of a run that is done may be left, when a ygg ended before it had cleaned up: gateway
// says that this is so of the gateways, or run.json still names a sandbox, or the folder of a socket is there. It asks no
// engine, so it is silent when a ygg was killed while it closed the gateways of a run that was done, and no socket is left.
func (c *command) sayLeft(place runcopy.Place, id string, gateway bool) {
	dir := run.Dir(place.Dir, id)
	s, err := run.LoadStateToRead(dir)
	if err != nil || s.Status != run.StatusDone || runMayBeLive(dir) {
		return
	}
	sockets, _ := relay.Leftovers(os.Getenv("XDG_RUNTIME_DIR"))
	if !gateway && len(s.Sandboxes) == 0 && !slices.ContainsFunc(sockets, func(l relay.Left) bool { return l.Run == id }) {
		return
	}
	shell.Tell(c.err, "ygg: A ygg that worked on run %s ended before it had cleaned up, so sandboxes, networks or sockets of the run may be left. "+
		"To see them, run: %s. With --apply it removes them.\n", id, cleanCommand(place.Project, s.ConfigPath))
}

// stateUntold is the state of a standing leftover of a run whose lock cannot be told.
const stateUntold = "untold"

// liveNow says whether a ygg holds the run id, whose folders here are dirs, in any of its places; known is false
// when that cannot be told.
func liveNow(id string, dirs []string) (held, known bool) {
	if held, known = anyLocked(dirs); held || !known {
		return held, known
	}
	held, known, _ = lockedElsewhere(id, dirs)
	return held, known
}

// byHand is the engine's own command that removes g.
func byHand(g gateway.Leftover) string {
	switch {
	case g.Network:
		return shell.Line("podman", "network", "rm", g.Name)
	case g.State == "running" || g.State == "paused":
		return shell.Line("podman", "rm", "-f", g.Name)
	}
	return shell.Line("podman", "rm", g.Name)
}

// stands says why a standing gateway is left, and what to do.
func (l leftover) stands() string {
	what := fmt.Sprintf("the %s %s of run %s", l.kind, l.thing, l.id)
	switch l.state {
	case stateUntold:
		return fmt.Sprintf("cannot tell whether a ygg works on run %s, which has %s %s", l.id, l.kind, l.thing)
	case "paused":
		return what + " is paused, so it is left alone. It does not end by itself, and it still holds the credential; " +
			"if no ygg works on the run: " + shell.Line("podman", "rm", "-f", l.thing)
	}
	return what + " is " + l.state + ", so a ygg may be working on the run, and it is left alone. After a ygg that ended " +
		"seconds ago: run this again in ten seconds; if it still runs and no ygg works on the run: " + shell.Line("podman", "rm", "-f", l.thing)
}

// findProcess is the process group that the exec node of a run left running, when no live ygg holds the run. When
// that cannot be told there is none to stop.
func findProcess(dir string, exec *run.ExecProcess) (leftover, bool) {
	if exec == nil || runMayBeLive(dir) || !run.LeftoverProcess(exec) {
		return leftover{}, false
	}
	return leftover{kind: leftProcess, id: filepath.Base(dir), thing: fmt.Sprint(exec.PGID), node: exec.Node, verb: "stop",
		apply: func(context.Context) error { return run.StopLeftoverProcess(exec) }}, true
}

// stopLeftover stops a leftover sandbox. One that left only a volume is stopped: that is a warning.
func (c *command) stopLeftover(ctx context.Context, d *sandbox.Driver, l sandbox.Leftover) error {
	err := d.StopLeftover(ctx, l)
	if sandbox.OnlyVolumesLeft(err) {
		c.warnVolume(l.Leaf, err)
		return nil
	}
	return err
}

func (c *command) warnVolume(name string, err error) {
	shell.Tell(c.err, "ygg: warning: %s.\n", run.VolumeWarning(name, err))
}

// applyLeftovers stops or removes what left lists and says so, one WARN line each, as ygg run rm prints them. A
// pod that can't be removed is a warning: it does no harm. Any other failure is an ERROR.
func (c *command) applyLeftovers(project string, left []leftover, report func(level, what, msg string)) {
	for _, l := range left {
		if err := l.apply(c.ctx); err != nil {
			switch l.kind {
			case leftPod:
				report("WARN", "pods", fmt.Sprintf("couldn't remove %s of %s: %v", l.thing, l.owner(), err))
			case leftBump:
				report("ERROR", "sandboxes", fmt.Sprintf("couldn't stop %s of bump %s: %v", l.node, l.id, err))
			case leftSandbox:
				report("ERROR", "sandboxes", fmt.Sprintf("couldn't stop %s of run %s: %v", l.node, l.id, err))
			case leftGateway, leftNetwork, leftSocket, leftBoxNetwork:
				report("ERROR", l.what(), fmt.Sprintf("couldn't remove the %s %s of %s: %v", l.kind, l.thing, l.owner(), err))
			case leftGrader:
				report("ERROR", "graders", fmt.Sprintf("couldn't remove %.12s of run %s: %v", l.thing, l.id, err))
			default:
				report("ERROR", l.what(), err.Error())
			}
			continue
		}
		done := "; removed it"
		if l.verb == "stop" {
			done = "; stopped it"
		}
		if l.kind == leftBump {
			done += ". " + c.nextForProduct(project, l.thing, l.id)
		}
		report("WARN", l.what(), l.describe()+done)
	}
}
