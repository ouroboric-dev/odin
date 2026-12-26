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
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gleipnir/skills"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/havamal"
	"github.com/ouroboric-dev/odin/internal/realm"
)

// A run can wait for days, and its realms, its skills or the folder of its graph move on meanwhile. So it keeps a copy of each in
// <run>/kept/ and reads those alone, from its first session on (change changes-across-repositories, T022). A library graph is kept in
// <run>/process/ already. run.json records the hash of each at the start, and every open checks the copies by it.
//
// What is recorded and not kept is read from its source, as long as that still has the recorded hash, and is then kept: a run of an
// older ygg, a realm that has just joined, a copy that a kill cut off. A copy is made in keptPart and moved into its place whole.
const (
	keptDir    = "kept"
	keptPart   = "kept.part"
	keptGraph  = "graph"
	keptRealms = "realms"
	keptSkills = "skills.json"
)

// KeptFolders are the names, in a run's folder, that nothing gives out: the copies can have skills of the operator's private folder.
var KeptFolders = []string{keptDir, keptPart}

// keptSkill is a skill as the run's sessions get it.
type keptSkill struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"` // of its files, as run.json's skill_sha256
	Text   string `json:"text"`   // the section of a prompt that names this skill alone
}

// keptPath is the path of the copy called name in the run folder dir, "" when it is not kept.
func keptPath(dir, name string) (string, error) {
	if dir == "" {
		return "", nil
	}
	path := filepath.Join(dir, keptDir, name)
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	return path, nil
}

// keptRealmsOf are the realms that the run keeps under kept/realms: a graph pack that is also a realm is kept as the graph.
func (s *State) keptRealmsOf() []string {
	return slices.DeleteFunc(slices.Sorted(maps.Keys(s.Realms)), func(name string) bool { return s.Realms[name].Dir == s.GraphDir })
}

// checkKept refuses copies in the run folder dir that are not, file for file, what run.json recorded. Nothing of them is read before.
func (s *State) checkKept(dir string) error {
	refuse := func(path string, why any) error {
		return fmt.Errorf("what the run kept of its start was changed (%s: %v), so it can't go on; start a new run", path, why)
	}
	// holds refuses anything in the folder at but the names, and says whether the folder is there.
	holds := func(at string, names ...string) error {
		st, err := os.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !st.IsDir() {
			return refuse(at, "it is no folder")
		}
		entries, err := os.ReadDir(at)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !slices.Contains(names, e.Name()) {
				return refuse(filepath.Join(at, e.Name()), "the run did not keep it")
			}
		}
		return nil
	}
	is := func(name, want string) error {
		path, err := keptPath(dir, name)
		if err != nil || path == "" {
			return err
		}
		if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil { // which the hash leaves out
			return refuse(filepath.Join(path, ".git"), "the run did not keep it")
		}
		if got, err := realm.HashPlain(path); err != nil {
			return refuse(path, err)
		} else if got != want {
			return refuse(path, fmt.Sprintf("its sha256 is %s, and the run recorded %s", shortHash(got), shortHash(want)))
		}
		return nil
	}
	root, names := filepath.Join(dir, keptDir), []string{keptRealms, keptSkills}
	if s.ProcessSHA256 == "" {
		names = append(names, keptGraph)
	}
	if err := holds(root, names...); err != nil {
		return err
	}
	if err := holds(filepath.Join(root, keptRealms), s.keptRealmsOf()...); err != nil {
		return err
	}
	if err := is(keptGraph, s.GraphPackSHA256); err != nil {
		return err
	}
	for _, name := range s.keptRealmsOf() {
		if err := is(filepath.Join(keptRealms, name), s.Realms[name].SHA256); err != nil {
			return err
		}
	}
	_, err := s.readKeptSkills(dir)
	return err
}

// readKeptSkills reads the skills that the run in dir kept, nil when it kept none yet.
func (s *State) readKeptSkills(dir string) ([]keptSkill, error) {
	path, err := keptPath(dir, keptSkills)
	if err != nil || path == "" || s.KeptSkillsSHA256 == "" { // with no hash, a kill came between the file and run.json
		return nil, err
	}
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	var data []byte
	if st.Mode().IsRegular() {
		if data, err = os.ReadFile(path); err != nil {
			return nil, err
		}
	}
	if !st.Mode().IsRegular() || sum(data) != s.KeptSkillsSHA256 {
		return nil, fmt.Errorf("the skills that the run kept were changed (%s), so it can't go on; start a new run", path)
	}
	var out []keptSkill
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out, nil
}

// skillTexts are the skills names as a session gets them, read from libs.
func skillTexts(libs skills.Libraries, names []string) ([]keptSkill, error) {
	loaded, err := havamal.Select(names, libs.Pinned, libs.Private)
	if err != nil {
		return nil, err
	}
	var out []keptSkill
	for _, l := range loaded {
		text, err := libs.Load([]string{l.Name})
		if err != nil {
			return nil, err
		}
		out = append(out, keptSkill{Name: l.Name, SHA256: havamal.SetHash([]havamal.Entry{l.Entry}), Text: text})
	}
	return out, nil
}

// joinSkills is what skills.Libraries.Load gives for the skills together: the opening of the first, then the section of each.
func joinSkills(all []keptSkill) string {
	var b strings.Builder
	for i, k := range all {
		at := max(strings.Index(k.Text, "\n### "), 0)
		if i == 0 {
			b.WriteString(k.Text[:at])
		}
		b.WriteString(k.Text[at:])
	}
	return b.String()
}

// keep copies what run.json recorded and the run does not keep yet, and has the run read the copies from then on. The caller has saved
// run.json with the record of each, and saves it again after: it gets the hash of the skills, and the commit of each source.
func (r *Run) keep() error {
	root, part := filepath.Join(r.Dir, keptDir), filepath.Join(r.Dir, keptPart)
	defer os.RemoveAll(part)
	place := func(name string) (string, error) { // what a kill left in keptPart goes
		to := filepath.Join(root, name)
		return to, errors.Join(os.RemoveAll(part), os.MkdirAll(filepath.Dir(to), 0o755)) //nolint:gosec // as readable as the run's folder
	}
	pack := func(x *realm.Realm, want, name string, at func(commit string)) error {
		if x.Dir == filepath.Join(root, name) {
			return nil
		}
		to, err := place(name)
		if err != nil {
			return err
		}
		got, err := realm.Copy(x.Dir, part)
		if err != nil {
			return fmt.Errorf("keeping a copy of %s for the run: %w", x.Name, err)
		}
		if got != want {
			return fmt.Errorf("%s changed while the run made its copy of it; run the command again", x.Dir)
		}
		at(realm.CommitOf(x.Dir))
		if err := os.Rename(part, to); err != nil {
			return err
		}
		x.Dir = to
		return nil
	}
	if r.State.ProcessSHA256 == "" {
		if err := pack(r.Setup.GraphPack, r.State.GraphPackSHA256, keptGraph, func(c string) { r.State.GraphCommit = c }); err != nil {
			return err
		}
	}
	for _, name := range r.State.keptRealmsOf() {
		if x := r.Setup.Realms.Realms[name]; x != nil {
			rec := r.State.Realms[name]
			if err := pack(x, rec.SHA256, filepath.Join(keptRealms, name), func(c string) { rec.Commit = c; r.State.Realms[name] = rec }); err != nil {
				return err
			}
		}
	}
	if have, err := r.State.readKeptSkills(r.Dir); err != nil || have != nil || len(r.Setup.skills) == 0 {
		return err
	}
	data, err := json.MarshalIndent(r.Setup.skills, "", "  ")
	if err != nil {
		return err
	}
	to, err := place(keptSkills)
	if err != nil {
		return err
	}
	if err := os.WriteFile(part, data, 0o644); err != nil { //nolint:gosec // as above
		return err
	}
	r.State.KeptSkillsSHA256 = sum(data)
	return os.Rename(part, to)
}

// olderGuards is why a run stops when a new run would take another guard than it kept.
const olderGuards = "A run does not go on with older guards."

// moved is one line for each realm, skill and graph that the run of s, in dir, goes on with although a new run would take another one
// now. The error is why the run can't go on: what a new run would take differs in more than may differ (keptguards.go), or can't be read.
// A run that has no stage left, or runs none now, uses nothing of it any more, so nothing is compared.
func moved(ctx context.Context, dir string, s *State, n newRun) ([]string, error) {
	if n.over {
		return nil, nil
	}
	var lines []string
	project := filepath.Dir(filepath.Dir(filepath.Dir(dir))) // <project>/.factory/runs/<id>
	u, err := n.pins(ctx, s, project)
	if err != nil {
		return nil, err
	}
	g, err := s.graphOf(dir)
	if err != nil {
		return nil, err
	}
	noTemplates := s.makesNoRepository(project, g)
	// one compares what the run keeps as name with the folder source of now. said is a sentence on that folder.
	one := func(what, name, source, said, recorded, version, hash, commit string) error {
		path, err := keptPath(dir, name)
		if err != nil {
			return err
		}
		wasRealm, files, err := realm.LoadFiles(cmp.Or(path, recorded), path != "")
		if err != nil && path != "" {
			return err
		}
		if err == nil && wasRealm.Hash != hash {
			return fmt.Errorf("%s changed since the run started (%s; it was %s and is now %s), and the run has no copy of it. %s",
				what, recorded, shortHash(hash), shortHash(wasRealm.Hash), n.putBack(s.ID, recorded, recorded, "", commit, false))
		}
		var nowRealm *realm.Realm
		var nowFiles realm.Files
		if err == nil {
			nowRealm, nowFiles, err = realm.LoadFiles(source, false)
		}
		var uncommitted *realm.UncommittedError
		if errors.As(err, &uncommitted) && path != "" {
			nowRealm, nowFiles, err = realm.LoadOnDisk(source, files)
		}
		var was, now taken
		if err == nil {
			now, err = takenFrom(nowRealm, nowFiles)
		}
		if err != nil {
			return fmt.Errorf("%s can't be read now, so nobody can tell whether what guards in it changed: %w. %s", what, err, n.wayOut("Put it back", ""))
		}
		goesOn := fmt.Sprintf("Run %s goes on with %s %s, with which it began.", s.ID, what, version)
		if was, err = takenFrom(wasRealm, files); err != nil {
			return err
		}
		same := nowRealm.Hash == hash || len(was.differing(now)) == 0
		if same && uncommitted == nil {
			if said != "" {
				lines = append(lines, goesOn+said)
			}
			return nil
		}
		if d := was.guardsThatDiffer(now, noTemplates); len(d) > 0 {
			return fmt.Errorf("%s changed since the run started, in what guards: %s (%s; it was %s and is now %s). %s %s",
				what, listSome(texts(d), 5), source, shortHash(hash), shortHash(nowRealm.Hash), olderGuards, n.putBack(s.ID, source, recorded, path, commit, uncommitted != nil))
		}
		if uncommitted != nil {
			lines = append(lines, goesOn+" The folder "+source+" has changes that are not committed; a new run refuses it."+said)
			return nil
		}
		is := "It changed since"
		if nowRealm.Version != version {
			is = "It is " + nowRealm.Version + " now"
		}
		lines = append(lines, goesOn+" "+is+", and a new run takes that."+said)
		return nil
	}
	// named is one for a pack that is looked for by its name.
	named := func(kind, name, recorded string, compare func(source, said string) error) error {
		source, said, err := n.source(kind, name, recorded)
		if err != nil {
			return fmt.Errorf("the %s %s can't be read now, so nobody can tell whether what guards in it changed: %w. %s", kind, name, err, n.wayOut("Put it back", ""))
		}
		return compare(source, said)
	}
	if s.ProcessSHA256 != "" {
		line, err := n.libraryGraph(s, project, g, u)
		if err != nil {
			return nil, err
		}
		if line != "" {
			lines = append(lines, line)
		}
	} else {
		compare := func(source, said string) error {
			if s.GraphNamed == nil && source != s.GraphDir {
				source, said = s.GraphDir, " An older ygg did not record whether it was named, so it was compared in the folder that the run took it from, "+s.GraphDir+"."
			}
			return one("the graph "+s.Graph, keptGraph, source, said, s.GraphDir, s.GraphVersion, s.GraphPackSHA256, s.GraphCommit)
		}
		if s.GraphNamed != nil && !*s.GraphNamed { // it was given as a folder, and so it is to a new run
			err = compare(s.GraphDir, "")
		} else {
			err = named("graph", s.Graph, s.GraphDir, compare)
		}
		if err != nil {
			return nil, err
		}
	}
	for _, name := range s.keptRealmsOf() {
		rec := s.Realms[name]
		if err := named("realm", name, rec.Dir, func(source, said string) error {
			return one("the realm "+name, filepath.Join(keptRealms, name), source, said, rec.Dir, rec.Version, rec.SHA256, rec.Commit)
		}); err != nil {
			return nil, err
		}
	}
	have, err := s.readKeptSkills(dir)
	if err != nil {
		return nil, err
	}
	if len(have) == 0 {
		return lines, nil
	}
	// A skill is text for a prompt and guards nothing, so one that changed, or went, never stops the run.
	open, oerr := n.libs()
	for _, k := range have {
		if oerr != nil {
			lines = append(lines, fmt.Sprintf("Run %s goes on with the skill %s, with which it began. Whether it changed since can't be read now: %v", s.ID, k.Name, oerr))
		} else if now, err := skillTexts(open, []string{k.Name}); err != nil {
			lines = append(lines, fmt.Sprintf("Run %s goes on with the skill %s, with which it began. A new run does not find it now.", s.ID, k.Name))
		} else if now[0].SHA256 != k.SHA256 {
			lines = append(lines, fmt.Sprintf("Run %s goes on with the skill %s, with which it began. It changed since, and a new run takes that.", s.ID, k.Name))
		}
	}
	return lines, nil
}

// MovedToRead is what Open says of the run in dir that moved on, for a command that only reads it: with the config that run.json names. operator is
// as WithOperator takes it.
func MovedToRead(ctx context.Context, dir string, operator Operator, s *State) ([]string, error) {
	return movedToRead(ctx, dir, s, newRun{operator: operator, over: s.Status == StatusDone})
}

func movedToRead(ctx context.Context, dir string, s *State, n newRun) ([]string, error) {
	if err := s.checkKept(dir); err != nil {
		return nil, err
	}
	cfg, _, err := readFactory(s.ConfigPath)
	if err != nil {
		return nil, err
	}
	n.cfg, n.config, n.libs = cfg, s.ConfigPath, func() (skills.Libraries, error) { return openLibraries(cfg) }
	return moved(ctx, dir, s, n)
}

// RetryRefused is why ygg run retry can't take up a task of the run in dir, which is done; nil when it can, or has none to take up.
func RetryRefused(ctx context.Context, dir string, operator Operator, s *State) error {
	if s.Status != StatusDone || !slices.ContainsFunc(s.Features, func(f schema.FeatureRecord) bool { return f.Status == schema.TaskBlocked }) {
		return nil
	}
	_, err := movedToRead(ctx, dir, s, newRun{operator: operator, retried: true})
	return err
}
