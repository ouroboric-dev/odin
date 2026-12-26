package delivery

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"go.yaml.in/yaml/v3"
)

const modulesFile = ".gitmodules"

// reportFile is where ygg run report --commit puts the report of run id in the project.
func reportFile(id string) string { return "docs/runs/" + id + ".md" }

// umbrella is the entry of the project itself, nil when the run changed no more of it than the pointers of repositories
// that were there before. Its commit is made in the copy, where refs/ygg/<run-id>/umbrella holds it.
func (d *delivery) umbrella(ctx context.Context, start, now map[string]string, created []*entry, was schema.DeliveredRepo) (*entry, error) {
	e, err := d.entry(ctx, projectPath, umbrella, d.copy.GitDir, was)
	if err != nil {
		return nil, err
	}
	e.source, e.Base = d.own, d.copy.Start
	e.Address = addressIn(ctx, d.copy.GitDir)
	head := d.head
	if why, err := d.changedOld(ctx, start, now); err != nil {
		return nil, err
	} else if why != "" {
		e.Landed, e.refused = head, why
		return e, nil
	}
	made, whole, err := d.tree(ctx, start, created, was.Landed)
	if err != nil {
		return nil, fmt.Errorf("the umbrella's branch: %w", err)
	}
	if whole {
		e.note = "the branch has the run's whole " + schema.UmbrellaFile + ", since the run's changes could not be put into your text: your comments and layout are not in it"
	}
	treeOf := func(commit string) (string, error) { return repo(d.own).Run(ctx, "rev-parse", commit+"^{tree}") }
	parent := d.copy.Start
	if e.Previous != "" {
		parent = e.Previous
	}
	if same, err := treeOf(parent); err != nil {
		return nil, err
	} else if same == made {
		if e.Previous == "" {
			return nil, nil
		}
		e.Landed = e.Previous
		return e, nil
	}
	ref := "refs/ygg/" + d.id + "/umbrella"
	held, err := resolve(ctx, d.own, ref)
	if err != nil {
		return nil, err
	}
	if was.State == statePending && held != "" && held == was.Landed { // a try that was stopped; the commit may hold a report
		if same, err := treeOf(held); err != nil {
			return nil, err
		} else if same == made {
			e.Landed = held
			return e, nil
		}
	}
	date, err := repo(d.own).Run(ctx, "log", "-1", "--no-show-signature", "--format=@%cd", "--date=raw", head)
	if err != nil {
		return nil, err
	}
	at := repo(d.own)
	at.Env = append(at.Env, "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	if e.Landed, err = at.Run(ctx, "commit-tree", "-p", parent, "-m", "Documents and pins of run "+d.id, made); err != nil {
		return nil, err
	}
	if _, err := repo(d.own).Run(ctx, "update-ref", ref, e.Landed); err != nil {
		return nil, err
	}
	step("commit of the umbrella")
	return e, nil
}

// UmbrellaTree is the tree that the umbrella's branch of run id gets from the copy as it is now, whatever the state of the run;
// or why it gets none. recorded is the entries of its delivery.json. It writes in the folder scratch alone.
func UmbrellaTree(ctx context.Context, p runcopy.Place, id string, recorded map[string]schema.DeliveredRepo, scratch string) (tree, refused string, err error) {
	if err := os.MkdirAll(filepath.Join(scratch, "objects"), 0o700); err != nil {
		return "", "", err
	}
	d := &delivery{id: id, copy: p.Copy, own: filepath.Join(p.Dir, ".git"), branch: "refs/heads/" + run.Branch(id), scratch: scratch}
	if d.head, err = commitOf(ctx, d.own, mainRef); err != nil {
		return "", "", err
	}
	start, now, created, err := d.pointers(ctx, recorded)
	if err != nil {
		return "", "", err
	}
	for _, e := range created { // an address that the operator gave it since is in their own repository
		e.Address = recorded[e.Path].Address
	}
	if refused, err = d.changedOld(ctx, start, now); err != nil || refused != "" {
		return "", refused, err
	}
	tree, _, err = d.tree(ctx, start, created, recorded[projectPath].Landed)
	return tree, "", err
}

// changedOld says which submodule of the start commit is gone from the copy's main or has another entry in .gitmodules,
// "" when none is. No run does that, so such a tree is not delivered.
func (d *delivery) changedOld(ctx context.Context, start, now map[string]string) (string, error) {
	for path := range start {
		if now[path] == "" {
			return "the run's tree has no submodule at " + path + " any more", nil
		}
	}
	if len(start) == 0 {
		return "", nil
	}
	before, err := moduleSettings(ctx, d.own, d.copy.Start)
	if err != nil {
		return "", err
	}
	after, err := moduleSettings(ctx, d.own, mainRef)
	if err != nil {
		return "", err
	}
	for name, settings := range before {
		if !slices.Equal(settings, after[name]) {
			return fmt.Sprintf("the run changed the entry of the submodule %q in %s", name, modulesFile), nil
		}
	}
	return "", nil
}

// moduleSettings is the settings of each submodule in the .gitmodules of rev, by its name, in the file's order.
func moduleSettings(ctx context.Context, gitDir, rev string) (map[string][]string, error) {
	have, err := entryAt(ctx, gitDir, rev, modulesFile)
	if err != nil || have.blob == "" {
		return nil, err
	}
	out, err := repo(gitDir).Output(ctx, "config", "--blob", have.blob, "--null", "--list")
	if err != nil {
		return nil, err
	}
	all := map[string][]string{}
	for setting := range strings.SplitSeq(string(out), "\x00") {
		key, _, _ := strings.Cut(setting, "\n")
		if sub, ok := strings.CutPrefix(key, "submodule."); ok {
			name := sub[:max(strings.LastIndex(sub, "."), 0)]
			all[name] = append(all[name], setting)
		}
	}
	return all, nil
}

// tree makes the tree that the umbrella's branch gets, and returns its id: that of the copy's main, with the start commit's pin
// for each submodule that was there before, each created repository at its landed commit and with its own address, and
// umbrella.yaml with the start commit's text where the run changed nothing; whole says that the run's file was taken as it is. The report in the commit last is kept. Git's
// plumbing makes it with an index of its own, so nothing of the copy's working tree is read.
func (d *delivery) tree(ctx context.Context, start map[string]string, created []*entry, last string) (made string, whole bool, err error) {
	aside := filepath.Join(cmp.Or(d.scratch, d.own), "ygg-delivery") // a kill can leave it, with the lock of its index
	if err := os.RemoveAll(aside); err != nil {
		return "", false, err
	}
	if err := os.Mkdir(aside, 0o700); err != nil {
		return "", false, err
	}
	defer os.RemoveAll(aside)
	r := d.mine()
	r.Env = append(r.Env, "GIT_INDEX_FILE="+filepath.Join(aside, "index"))
	if _, err := r.Run(ctx, "read-tree", mainRef); err != nil {
		return "", false, err
	}
	set := func(mode, object, path string) error {
		_, err := r.Run(ctx, "update-index", "--add", "--cacheinfo", mode+","+object+","+path)
		return err
	}
	for path, pin := range start {
		if err := set("160000", pin, path); err != nil {
			return "", false, err
		}
	}
	modules := filepath.Join(aside, "gitmodules")
	addressed := false
	for _, e := range created {
		if e.refused != "" {
			continue // the branch is not delivered
		}
		if err := set("160000", e.Landed, e.Path); err != nil {
			return "", false, err
		}
		if e.Address == "" {
			continue
		}
		if !addressed {
			data, err := r.Output(ctx, "cat-file", "blob", mainRef+":"+modulesFile)
			if err != nil {
				return "", false, err
			}
			if err := os.WriteFile(modules, data, 0o600); err != nil {
				return "", false, err
			}
			addressed = true
		}
		name, err := filepath.Rel(filepath.Join(d.copy.GitDir, "modules"), e.GitDir)
		if err != nil {
			return "", false, err
		}
		if _, err := r.Run(ctx, "config", "--file", modules, "submodule."+name+".url", e.Address); err != nil {
			return "", false, err
		}
	}
	if addressed {
		blob, err := r.Run(ctx, "hash-object", "-w", "--no-filters", "--", modules)
		if err != nil {
			return "", false, err
		}
		if err := set("100644", blob, modulesFile); err != nil {
			return "", false, err
		}
	}
	if whole, err = d.umbrellaFile(ctx, aside, set); err != nil {
		return "", false, err
	}
	if last != "" {
		// The commit of the last try can be gone with a copy that was put back from elsewhere: it then holds no report.
		if held, err := resolve(ctx, d.own, last); err != nil {
			return "", false, err
		} else if held != "" {
			report, err := entryAt(ctx, d.own, last, reportFile(d.id))
			if err != nil {
				return "", false, err
			}
			if report.blob != "" {
				if err := set(report.mode, report.blob, reportFile(d.id)); err != nil {
					return "", false, err
				}
			}
		}
	}
	made, err = r.Run(ctx, "write-tree")
	return made, whole, err
}

// umbrellaFile puts umbrella.yaml into the index with set, as withRunsEntries puts it together, and says when that is the run's whole file.
func (d *delivery) umbrellaFile(ctx context.Context, aside string, set func(mode, object, path string) error) (whole bool, err error) {
	was, err := entryAt(ctx, d.own, d.copy.Start, schema.UmbrellaFile)
	if err != nil {
		return false, err
	}
	is, err := entryAt(ctx, d.own, mainRef, schema.UmbrellaFile)
	if err != nil {
		return false, err
	}
	if is.blob == "" || is.blob == was.blob || !strings.HasPrefix(was.mode, "100") || !strings.HasPrefix(is.mode, "100") {
		return false, nil // as the run has it
	}
	var text [2][]byte
	for i, blob := range []string{was.blob, is.blob} {
		if text[i], err = repo(d.own).Output(ctx, "cat-file", "blob", blob); err != nil {
			return false, err
		}
	}
	made, whole := withRunsEntries(text[0], text[1])
	file := filepath.Join(aside, schema.UmbrellaFile)
	if err := os.WriteFile(file, made, 0o600); err != nil {
		return false, err
	}
	blob, err := d.mine().Run(ctx, "hash-object", "-w", "--no-filters", "--", file)
	if err != nil {
		return false, err
	}
	return whole, set(is.mode, blob, schema.UmbrellaFile)
}

// withRunsEntries is the umbrella.yaml start with the top-level entries that the file of the run changed, added or took out,
// and all else as start has it. When that does not read as the run's file does, it is the run's file, and whole is true.
func withRunsEntries(start, theirs []byte) (file []byte, whole bool) {
	want, err := schema.ParseUmbrella(schema.UmbrellaFile, theirs)
	if err != nil {
		return theirs, true
	}
	old, okOld := entriesOf(start)
	changed, okNew := entriesOf(theirs)
	if !okOld || !okNew {
		return theirs, true
	}
	var out []byte
	next := 0 // of the lines of start, the first that is not dealt with
	lines := bytes.SplitAfter(start, []byte("\n"))
	add := func(more []byte) {
		if len(out) > 0 && len(more) > 0 && out[len(out)-1] != '\n' {
			out = append(out, '\n')
		}
		out = append(out, more...)
	}
	in := map[string]bool{}
	for _, o := range old {
		in[o.key] = true
		i := slices.IndexFunc(changed, func(c topEntry) bool { return c.key == o.key })
		if i >= 0 && reflect.DeepEqual(changed[i].value, o.value) {
			continue
		}
		add(bytes.Join(lines[next:o.from], nil))
		if i >= 0 {
			add(changed[i].text)
		}
		next = o.to
	}
	add(bytes.Join(lines[next:], nil))
	for _, c := range changed {
		if !in[c.key] {
			add(c.text)
		}
	}
	if got, err := schema.ParseUmbrella(schema.UmbrellaFile, out); err != nil || !reflect.DeepEqual(got, want) {
		return theirs, true
	}
	return out, false
}

// topEntry is a top-level entry of a YAML file: its lines from from up to, and not with, to, counted from 0. The blank lines
// and the comments after it belong to what follows.
type topEntry struct {
	key      string
	value    any
	from, to int
	text     []byte
}

// entriesOf is the top-level entries of data in their order. ok is false when data is not one mapping with each entry on lines of
// its own.
func entriesOf(data []byte) (all []topEntry, ok bool) {
	// YAML ends a line at each of these too, so its line numbers would not be those of lines.
	if bytes.ContainsAny(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")), "\r\u0085\u2028\u2029") {
		return nil, false
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false
	}
	var values map[string]any
	if err := yaml.Unmarshal(data, &values); err != nil {
		return nil, false
	}
	lines := bytes.SplitAfter(data, []byte("\n"))
	top := doc.Content[0].Content
	for i := 0; i < len(top); i += 2 {
		key := top[i]
		e := topEntry{key: key.Value, value: values[key.Value], from: key.Line - 1, to: len(lines)}
		if i+2 < len(top) {
			e.to = top[i+2].Line - 1
		}
		if key.Column != 1 || e.from < 0 || e.from >= e.to || e.to > len(lines) {
			return nil, false
		}
		for e.to > e.from+1 {
			if line := bytes.TrimSpace(lines[e.to-1]); len(line) > 0 && lines[e.to-1][0] != '#' {
				break
			}
			e.to--
		}
		e.text = bytes.Join(lines[e.from:e.to], nil)
		all = append(all, e)
	}
	return all, true
}

// treeEntry is an entry of a commit's tree: its mode and its blob or commit, "" when it is not there.
type treeEntry struct{ mode, blob string }

func entryAt(ctx context.Context, gitDir, rev, path string) (treeEntry, error) {
	out, err := repo(gitDir).Output(ctx, "--literal-pathspecs", "ls-tree", "-z", rev, "--", path)
	if err != nil {
		return treeEntry{}, err
	}
	meta, _, _ := strings.Cut(string(out), "\t")
	if f := strings.Fields(meta); len(f) == 3 {
		return treeEntry{f[0], f[2]}, nil
	}
	return treeEntry{}, nil
}

// pins is the commit of each submodule in the tree of rev, by its path.
func pins(ctx context.Context, gitDir, rev string) (map[string]string, error) {
	out, err := repo(gitDir).Output(ctx, "ls-tree", "-r", "-z", "--full-tree", rev)
	if err != nil {
		return nil, err
	}
	all := map[string]string{}
	for line := range strings.SplitSeq(string(out), "\x00") {
		meta, path, _ := strings.Cut(line, "\t")
		if f := strings.Fields(meta); len(f) == 3 && f[0] == "160000" {
			all[path] = f[2]
		}
	}
	return all, nil
}
