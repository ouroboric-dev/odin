package run

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gleipnir/skills"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/library"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// newRun is what tells what a run of the same command would take now. What guards is compared with that, and not with the folders
// that the run took its own from (change changes-across-repositories, T022).
type newRun struct {
	cfg      *schema.Factory
	config   string // the path of cfg
	operator Operator
	libs     func() (skills.Libraries, error)
	over     bool // the run is opened to run no stage: it is done, or it is only read
	retried  bool // the run is done, and a task that it gave up is to be taken up again
}

// wayOut ends a refusal: how is what puts things back, a sentence with no full stop, and command does it, "" for none.
func (n newRun) wayOut(how, command string) string {
	then := ". Then give the command again"
	if n.retried {
		how, then = how+" until the run is done", ". Then give the retry again; or start a new run"
	} else if !n.over {
		how, then = how+" until the run is done", ". Then answer the stop again; or start a new run"
	}
	if command != "" {
		how += ": " + command
	}
	return how + then
}

// source is the folder in which the config names the realm or the graph called name now. When it names none, that is recorded, the folder
// that the run took it from, and said is the sentence on that.
func (n newRun) source(kind, name, recorded string) (dir, said string, err error) {
	st := realm.Store{Kind: kind}
	if kind == "graph" && n.cfg.Graphs != nil {
		st.Dir = n.cfg.Graphs.Dir
	} else if kind == "realm" && n.cfg.Realms != nil {
		st.Dir = n.cfg.Realms.Dir
	}
	if st.Dir != "" { // the config has the section
		_, err := os.Stat(filepath.Join(st.Dir, name, "pack.yaml"))
		if err == nil {
			dir, err = st.Find(name)
			return dir, "", err
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", "", err
		}
	}
	return recorded, fmt.Sprintf(" The config %s does not name it any more, so it was compared in the folder that the run took it from, %s.", n.config, recorded), nil
}

// putBack says how a person puts source back to what the run id began with: at commit, when source is in a git repository, and else from
// the run's copy at kept, "" for none. The other one is set aside, not deleted. recorded is the folder that the run took it from. With
// uncommitted, source has changes that a command would take away.
func (n newRun) putBack(id, source, recorded, kept, commit string, uncommitted bool) string {
	switch {
	case source != recorded:
		return n.wayOut(fmt.Sprintf("The run took it from %s: have the config %s name that folder again", recorded, n.config), "")
	case uncommitted:
		return "It has changes that are not committed. " + n.wayOut("Put it back as it was", "")
	case commit != "" && realm.AtTop(source):
		return n.wayOut("Put it back", shell.Line("git", "-C", source, "checkout", "--detach", commit))
	case commit != "": // a folder of a repository, of which the rest stays
		return n.wayOut("Put it back", shell.Line("git", "-C", source, "restore", "--source", commit, "--", "."))
	case kept == "" || realm.CommitOf(source) != "":
		return n.wayOut("Put it back as it was", "")
	}
	return n.wayOut("Put it back", shell.Line("mv", source, source+".after-"+id)+" && "+shell.Line("cp", "-R", kept, source))
}

// pins is the umbrella.yaml that a new run would start from. For a run in a copy it is that of the last commit of the operator's branch, or
// of the commit that was named with --from. What it pins may not differ from what it pinned at the start, unless the run has it too: the
// run pins things itself, and another run can bring the same. A run in place reads its own pins at each open, and refuses there.
func (n newRun) pins(ctx context.Context, s *State, project string) (*schema.Umbrella, error) {
	from := n.operator
	if from.Project == "" {
		if s.ProcessSHA256 == "" {
			return nil, nil
		}
		return schema.LoadUmbrella(project)
	}
	now, err := umbrellaAt(ctx, project, from.Start) // the copy has that commit
	was, where, latest := now, filepath.Join(from.Project, schema.UmbrellaFile), ""
	if err == nil && from.Branch != "" {
		head := "HEAD"
		for _, ref := range []string{"refs/remotes/origin/" + from.Branch, "refs/heads/" + from.Branch} {
			if _, err := git.ForeignOutput(ctx, from.Project, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
				head = ref
			}
		}
		if head == "HEAD" {
			where += " at HEAD, since the branch " + from.Branch + " is not there any more"
		}
		now, err = umbrellaAt(ctx, from.Project, head)
		latest = head
	}
	var own *schema.Umbrella
	if err == nil {
		own, err = schema.LoadUmbrella(project)
	}
	if err != nil {
		return nil, n.unreadPins(where, err)
	}
	if err := n.samePins(s, "", where, was, now, own); err != nil {
		return nil, err
	}
	if latest == "" { // --from: a new run would begin at the same commit
		return now, nil
	}
	return now, n.pinsBelow(ctx, s, "", project, from.Project, from.Start, latest, was, now, own)
}

func (n newRun) unreadPins(where string, err error) error {
	return fmt.Errorf("what the project pins can't be read now (%s), so nobody can tell what guards a new run would have: %w. %s", where, err, n.wayOut("Put it back", ""))
}

func umbrellaAt(ctx context.Context, dir, commit string) (*schema.Umbrella, error) {
	data, err := git.ForeignOutput(ctx, dir, "cat-file", "blob", commit+":./"+schema.UmbrellaFile)
	if err != nil {
		return nil, err
	}
	return schema.ParseUmbrella(schema.UmbrellaFile+" of "+commit+" in "+dir, data)
}

// pinsBelow is pins for the umbrellas that the one at the path at lists, was at the start and now. The run has it in dir and the operator in
// theirs. Each is compared at the commits that the one above pins: at start in dir, and at latest in theirs. One that came after the start
// is compared once the run has it too, own, as the run has it.
func (n newRun) pinsBelow(ctx context.Context, s *State, at, dir, theirs, start, latest string, was, now, own *schema.Umbrella) error {
	for _, p := range now.Paths() {
		start := start
		if _, had := was.Children[p]; !had {
			start = "HEAD"
			if own.Children[p].Kind != schema.ChildUmbrella {
				continue
			}
		} else if was.Children[p].Kind != schema.ChildUmbrella {
			continue // samePins refused what is gone or of another kind
		}
		if now.Children[p].Kind != schema.ChildUmbrella {
			continue
		}
		name, mine, other := path.Join(at, p), filepath.Join(dir, p), filepath.Join(theirs, p)
		where := filepath.Join(other, schema.UmbrellaFile)
		pinned := func(in, commit, repository string) (at string, u *schema.Umbrella, err error) {
			out, err := git.ForeignOutput(ctx, in, "rev-parse", "--verify", "--quiet", commit+":./"+p)
			if err != nil {
				return "", nil, fmt.Errorf("%s does not pin %s at %.12s", in, p, commit)
			}
			at = strings.TrimSpace(string(out))
			u, err = umbrellaAt(ctx, repository, at)
			return at, u, err
		}
		if _, err := os.Lstat(filepath.Join(other, ".git")); errors.Is(err, fs.ErrNotExist) { // git would take the repository above it
			return n.unreadPins(where, fmt.Errorf("%s is not checked out there. Run: %s", name, shell.Line("git", "-C", theirs, "submodule", "update", "--init", "--", p)))
		}
		began, before, err := pinned(dir, start, mine)
		if err != nil {
			return n.unreadPins(where, err)
		}
		goes, after, err := pinned(theirs, latest, other)
		if err != nil {
			return n.unreadPins(where, fmt.Errorf("%w. If the commit is not there yet, run: %s", err, shell.Line("git", "-C", other, "fetch")))
		}
		own, err := schema.LoadUmbrella(mine)
		if err != nil {
			return n.unreadPins(where, err)
		}
		if err := n.samePins(s, name, where, before, after, own); err != nil {
			return err
		}
		if err := n.pinsBelow(ctx, s, name, mine, other, began, goes, before, after, own); err != nil {
			return err
		}
	}
	return nil
}

// samePins refuses what the umbrella at the path at pins now and did not pin at the start, was, in what guards, unless the run has it too, as
// own. where is its file. The graph and the libraries of a run are those of the project itself, "".
func (n newRun) samePins(s *State, at, where string, was, now, own *schema.Umbrella) error {
	// A repository that came after the start is compared once the run has it too, as it has it.
	since := *was
	since.Children = maps.Clone(was.Children)
	for path, child := range own.Children {
		_, had := was.Children[path]
		if _, has := now.Children[path]; has && !had {
			if since.Children == nil {
				since.Children = map[string]schema.Child{}
			}
			since.Children[path] = child
		}
	}
	compared := func(u *schema.Umbrella) *schema.Umbrella {
		c := *u
		if s.ProcessSHA256 != "" || at != "" {
			c.Libraries = nil // the graph that is made from them is compared
		}
		if at != "" {
			c.Graph, c.GraphVersion = "", ""
		}
		return &c
	}
	d := differences("project", compared(&since), compared(now), false)
	notOwn := differences("project", compared(own), compared(now), false)
	d = slices.DeleteFunc(d, func(x difference) bool {
		return !slices.ContainsFunc(notOwn, func(y difference) bool { return x.name == y.name })
	})
	if len(d) > 0 {
		said := listSome(texts(d), 5)
		if at != "" {
			said = at + ": " + said
		}
		return fmt.Errorf("what the project pins changed since the run started, in what guards: %s (%s). %s %s",
			said, where, olderGuards, n.wayOut("Put it back there", ""))
	}
	return nil
}

// libraryGraph compares the library graph that the run began with, was, with the one that a new run would take from the pins of u: the
// line that says that it is another one, "" when it is the same. The error is why the run can't go on.
func (n newRun) libraryGraph(s *State, project string, was *schema.Graph, u *schema.Umbrella) (string, error) {
	rec, err := s.checkProcessPack()
	if err != nil {
		return "", err
	}
	goesOn := fmt.Sprintf("Run %s goes on with the graph %s, with which it began.", s.ID, rec.Graph)
	if rec.Local && len(s.LocalLibraries) == 0 { // of an older ygg
		return goesOn + " It came from a folder that the run did not record (--library), so nobody can tell whether it changed.", nil
	}
	refuse := func(why, how, command string) error {
		return fmt.Errorf("%s. %s %s", why, olderGuards, n.wayOut(how, command))
	}
	if n.operator.Project != "" {
		project = n.operator.Project
	}
	if err := refuseGraphPin(u, project, rec.Graph); err != nil {
		return "", refuse(err.Error(), "Take that pin out", "")
	}
	names := map[string]string{} // library: the commit of the run
	for _, p := range rec.Parts {
		lib, _, _ := strings.Cut(p.Ref, "/")
		names[lib] = p.Commit
		if _, ok := n.cfg.Libraries[lib]; !ok {
			return "", refuse(fmt.Sprintf("the graph %s needs the library %s, and the config %s names none of that name now", rec.Graph, lib, n.config), "Put it back there", "")
		}
	}
	o := Options{Graph: rec.Graph, Libraries: s.LocalLibraries, Set: s.Set}
	for _, p := range rec.Params { // an older ygg recorded no --set: those that the graph itself has
		if s.Set == nil && p.Layer == "run" && !strings.Contains(p.Path, ".") {
			o.Set = append(o.Set, p.Path+"="+rawValue(p.Value))
		}
	}
	rv, err := resolveProcess(o, n.cfg, u)
	if err != nil {
		return "", refuse(fmt.Sprintf("the graph %s can't be made from its libraries now, so nobody can tell what guards a new run would have: %v", rec.Graph, err),
			"Put them back as they were", "")
	}
	now := rv.res.Record
	if now.FlatSHA256 == rec.FlatSHA256 && reflect.DeepEqual(partHashes(now), partHashes(rec)) {
		return "", nil
	}
	var commands []string
	for _, p := range now.Parts {
		lib, _, _ := strings.Cut(p.Ref, "/")
		old := names[lib]
		if old == "" || old == p.Commit {
			continue
		}
		dir := n.cfg.Libraries[lib].Dir
		if has, err := library.Has(dir, old); err != nil || !has {
			return "", refuse(fmt.Sprintf("the library %s that the config %s names now (%s) is another one: it does not have the commit %.12s, from which the run took the graph %s",
				lib, n.config, dir, old, rec.Graph), "Have the config name the one that has it", "")
		}
		command := shell.Line("git", "-C", dir, "checkout", "--detach", old)
		if u.Libraries[lib] != "" {
			command = shell.Line("ygg", "library", "pin", lib, old, "--project", project, "--config", n.config)
		}
		if !slices.Contains(commands, command) {
			commands = append(commands, command)
		}
	}
	pack, err := schema.LoadPack(s.GraphDir)
	if err != nil {
		return "", err
	}
	how := "Put it back"
	if len(commands) == 0 {
		how = "Put the library, or the params of the graph in the config, back as they were"
	}
	// Which agent and model a graph chooses is no guard, and has its own way out.
	kept := taken{pack: pack, graph: withoutChoice(was)}
	made := taken{pack: &schema.Pack{Name: rv.res.Name, Version: rv.res.Version, Graph: pack.Graph, DesignInput: rv.res.DesignInput}, graph: withoutChoice(rv.res.Flat)}
	if d := kept.guardsThatDiffer(made, false); len(d) > 0 {
		return "", refuse(fmt.Sprintf("the graph %s changed since the run started, in what guards: %s (made from the libraries that the config %s names)",
			rec.Graph, listSome(texts(d), 5), n.config), how, strings.Join(commands, " && "))
	}
	if d, role := changedChoices(was, rv.res.Flat, n.cfg.Replace[rec.Graph]); len(d) > 0 {
		return "", fmt.Errorf("the graph %s chooses other agents or models than it did when the run started: %s (made from the libraries that the config %s names). "+
			"To go on with a choice of your own, put it under replace.%s.%s in %s. Or go on with the old one. %s",
			rec.Graph, listSome(d, 5), n.config, rec.Graph, role, n.config, n.wayOut(how, strings.Join(commands, " && ")))
	}
	return goesOn + " It changed since, and a new run takes that.", nil
}

// withoutChoice is g with no choice of an agent and a model at any step.
func withoutChoice(g *schema.Graph) *schema.Graph {
	var strip func([]schema.Node) []schema.Node
	strip = func(nodes []schema.Node) []schema.Node {
		nodes = slices.Clone(nodes)
		for i := range nodes {
			n := &nodes[i]
			n.Choice, n.Body, n.Reviewers = nil, strip(n.Body), slices.Clone(n.Reviewers)
			for j := range n.Reviewers {
				n.Reviewers[j].Choice = nil
			}
		}
		return nodes
	}
	out := *g
	out.Nodes = strip(g.Nodes)
	return &out
}

// changedChoices says of each step that was and now both have, and whose role replaced lacks, how the graph chooses another
// agent, model or effort for it now. role is that of the first one.
func changedChoices(was, now *schema.Graph, replaced map[string]schema.Choice) (d []string, role string) {
	text := func(st Step) string {
		if st.Graph == "" {
			return "chosen by no graph"
		}
		return choiceText(st.Choice)
	}
	then := map[string]Step{}
	for _, st := range stepsOf(was) {
		then[st.Name] = st
	}
	for _, st := range stepsOf(now) {
		old, had := then[st.Name]
		if _, ok := replaced[st.Role]; ok || !had || text(old) == text(st) {
			continue
		}
		d, role = append(d, fmt.Sprintf("the step %s was %s, and is %s", st.Name, text(old), text(st))), cmp.Or(role, st.Role)
	}
	return d, role
}

// texts are the differences as a person reads them.
func texts(d []difference) []string {
	var out []string
	for _, x := range d {
		out = append(out, x.String())
	}
	return out
}

// partHashes is what a graph was made from, by the hash of each part.
func partHashes(p schema.Process) map[string]string {
	out := map[string]string{}
	for _, part := range p.Parts {
		out[part.Ref] = part.SHA256
	}
	return out
}

// rawValue is a value of the process record as --set gives it.
func rawValue(v any) string {
	if text, ok := v.(string); ok {
		return text
	}
	raw, err := json.Marshal(v)
	if err != nil { // it came from JSON
		return fmt.Sprint(v)
	}
	return string(raw)
}

// makesNoRepository says whether it is sure that no stage of the run writes a repository or the files of the project from a template any
// more, whatever comes back to an earlier stage: its graph g has no init stage, and every leaf that the run began with is there.
func (s *State) makesNoRepository(project string, g *schema.Graph) bool {
	if s.Position == 0 || slices.ContainsFunc(g.All(), func(n schema.Node) bool { return n.Kind == schema.KindInit }) {
		return false
	}
	for path := range s.Leaves {
		if _, err := os.Lstat(filepath.Join(project, filepath.FromSlash(path), ".git")); err != nil {
			return false
		}
	}
	return true
}

// graphOf reads the graph of the run from the pack that it reads: its copy, its process pack, or the source of a run with no copy.
func (s *State) graphOf(dir string) (*schema.Graph, error) {
	pack, err := keptPath(dir, keptGraph)
	if err != nil {
		return nil, err
	}
	if pack == "" {
		pack = s.GraphDir
	}
	p, err := schema.LoadPack(pack)
	if err != nil {
		return nil, err
	}
	file := filepath.Join(pack, filepath.FromSlash(p.Graph))
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if s.ProcessSHA256 != "" { // the resolver wrote it, with a choice at each step
		return schema.ParseRunGraph(file, data)
	}
	return schema.ParseGraph(file, data)
}
