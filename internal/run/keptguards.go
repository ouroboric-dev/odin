package run

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/starter"
)

// What a run kept may differ from what a new run would take only in what is listed here. Everything else stops the run, a field that
// gungnir adds and a file that nobody thought of too: which of two checks or images is the looser one nobody can tell (change
// changes-across-repositories, T022). Of the files of a pack, those that no run reads (unread.go) are no difference at all.
var (
	// mayDiffer are fields by their keys in pack.yaml, in a graph and in umbrella.yaml; * is any key of a map, and the stages of a loop
	// are as those of the graph.
	mayDiffer = map[string]bool{
		"pack.version": true, "graph.version": true, "graph.schema": true,
		"project.graph_version": true, "project.runtime_version": true, "project.children.*.realm_version": true,

		"pack.leaf.implementer": true, "graph.nodes.prompt": true, "graph.nodes.skills": true,
		"graph.nodes.reviewers.prompt": true, "graph.nodes.reviewers.skills": true,

		"graph.nodes.max_turns": true, "graph.nodes.max_tokens": true, "graph.nodes.timeout": true, "graph.nodes.scenarios_timeout": true,
		"graph.nodes.reviewers.max_turns": true, "graph.nodes.reviewers.max_tokens": true, "graph.nodes.reviewers.timeout": true,
	}
	// asTemplate are fields that a stage writes into the files of the project, as it does a template. They may differ with noTemplates.
	asTemplate = map[string]bool{"pack.settings": true, "pack.leaf.standalone.settings": true, "pack.services.*.local": true}
	mayBeGone  = map[string]bool{"graph.nodes": true}        // a stage or an approval point that a new run would not have
	mayBeNew   = map[string]bool{"project.children.*": true} // a repository that the run does not know
	mayBeFewer = map[string]bool{"pack.sandbox.egress": true}
)

// difference is one that stops a run: the name of what differs, and how, "" when that is long.
type difference struct{ name, how string }

func (d difference) String() string { return d.name + d.how }

// differences names what differs between was and now, two of the same type, and may not. root is pack, graph or project, and noTemplates is as
// guardsThatDiffer has it.
func differences(root string, was, now any, noTemplates bool) []difference {
	d := differ{noTemplates: noTemplates}
	d.walk(root, "", reflect.ValueOf(was), reflect.ValueOf(now))
	return d.out
}

type differ struct {
	noTemplates bool
	out         []difference
}

func (d *differ) add(name, how string, args ...any) {
	d.out = append(d.out, difference{name, fmt.Sprintf(how, args...)})
}

// walk compares a and b, which are at the keys at and which a person knows as name.
func (d *differ) walk(at, name string, a, b reflect.Value) {
	if mayDiffer[at] || d.noTemplates && asTemplate[at] {
		return
	}
	in := func(key string) string {
		switch {
		case name == "":
			return key
		case strings.HasPrefix(name, "the stage ") && !strings.Contains(name, ": "):
			return name + ": " + key
		}
		return name + "." + key
	}
	switch a.Kind() {
	case reflect.Pointer: // none is as an empty one
		of := func(p reflect.Value) reflect.Value {
			if p.IsNil() {
				return reflect.Zero(p.Type().Elem())
			}
			return p.Elem()
		}
		d.walk(at, name, of(a), of(b))
	case reflect.Struct:
		for i := range a.NumField() {
			f := a.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			key, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			if key == "" || key == "-" {
				key = strings.ToLower(f.Name)
			}
			to := at + "." + key
			if at == "graph.nodes" && key == "nodes" {
				to = at
			}
			d.walk(to, in(key), a.Field(i), b.Field(i))
		}
	case reflect.Map:
		keys := map[string]reflect.Value{}
		for _, k := range slices.Concat(a.MapKeys(), b.MapKeys()) {
			keys[k.String()] = k
		}
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			d.both(at+".*", in(key), a.MapIndex(keys[key]), b.MapIndex(keys[key]))
		}
	case reflect.Slice:
		if e := a.Type().Elem(); e.Kind() == reflect.Struct {
			if _, ok := e.FieldByName("ID"); ok {
				d.byID(at, in, a, b)
				return
			}
		}
		if a.Len() == 0 && b.Len() == 0 || reflect.DeepEqual(a.Interface(), b.Interface()) {
			return
		}
		if hosts, ok := a.Interface().([]string); ok && mayBeFewer[at] &&
			!slices.ContainsFunc(hosts, func(h string) bool { return !slices.Contains(b.Interface().([]string), h) }) {
			return
		}
		d.add(name, "")
	default:
		if a.Interface() != b.Interface() {
			show := func(v reflect.Value) any {
				if v.Kind() == reflect.String && v.Len() == 0 {
					return "none"
				}
				return v.Interface()
			}
			d.add(name, " (was %v, is %v)", show(a), show(b))
		}
	}
}

// both compares a and b, of which one can be missing.
func (d *differ) both(at, name string, a, b reflect.Value) {
	switch {
	case !a.IsValid() && !mayBeNew[at]:
		d.add(name, " is new")
	case !b.IsValid() && !mayBeGone[at]:
		d.add(name, " is gone")
	case a.IsValid() && b.IsValid():
		d.walk(at, name, a, b)
	}
}

// byID compares two lists, of stages or of reviewers, by the id of each one, and the order of those that both have.
func (d *differ) byID(at string, in func(string) string, a, b reflect.Value) {
	call := in
	if at == "graph.nodes" {
		call = func(id string) string { return "the stage " + id }
	}
	list := func(v reflect.Value) (ids []string, byID map[string]reflect.Value) {
		byID = map[string]reflect.Value{}
		for i := range v.Len() {
			id := v.Index(i).FieldByName("ID").String()
			ids, byID[id] = append(ids, id), v.Index(i)
		}
		return ids, byID
	}
	idsA, was := list(a)
	idsB, now := list(b)
	for _, id := range idsB {
		d.both(at, call(id), was[id], now[id])
	}
	for _, id := range idsA {
		if !now[id].IsValid() {
			d.both(at, call(id), was[id], now[id])
		}
	}
	idsA = slices.DeleteFunc(idsA, func(id string) bool { return !now[id].IsValid() })
	idsB = slices.DeleteFunc(idsB, func(id string) bool { return !was[id].IsValid() })
	for i, id := range idsB {
		if id != idsA[i] {
			d.add(call(id), " comes before %s now", idsA[i])
			return
		}
	}
}

// taken is what a run takes from a realm, a plain graph or a library graph.
type taken struct {
	dir   string // where the files are
	pack  *schema.Pack
	graph *schema.Graph // nil for none
	files realm.Files   // nil for a library graph, whose files are prompts
}

// takenFrom is what a run takes from the realm x, which has the files.
func takenFrom(x *realm.Realm, files realm.Files) (taken, error) {
	t := taken{dir: x.Dir, pack: x.Pack, files: files}
	var err error
	if x.Pack.Graph != "" {
		t.graph, err = schema.LoadGraph(filepath.Join(x.Dir, filepath.FromSlash(x.Pack.Graph)))
	}
	return t, err
}

// guardsThatDiffer names what a new run would take now in another way than t, and may not. With noTemplates no stage of the run writes
// what a repository or the project is born with any more, and that is not compared.
func (t taken) guardsThatDiffer(now taken, noTemplates bool) []difference {
	d := differ{out: slices.Concat(differences("pack", t.pack, now.pack, noTemplates), differences("graph", t.graph, now.graph, noTemplates))}
	for _, p := range t.differing(now) {
		_, had := t.files[p]
		_, has := now.files[p]
		if had && !t.fileMayDiffer(p, noTemplates) || has && !now.fileMayDiffer(p, noTemplates) {
			d.add(p, "")
		}
	}
	return d.out
}

// fileMayDiffer says whether the file p of the pack may differ: a prompt, a file of a template with noTemplates, and the two files that are
// compared by their fields. The prose of a template is no exception: a check can look for it.
func (t taken) fileMayDiffer(p string, noTemplates bool) bool {
	if p == "pack.yaml" || t.pack.Graph != "" && p == path.Clean(t.pack.Graph) {
		return true
	}
	if s := t.pack.Scenarios; s != nil && p == path.Clean(s.Steps) {
		return false
	}
	if s := t.pack.Sandbox; s != nil {
		if below(s.Build, p) {
			return false
		}
		if s.Acceptance != nil {
			if below(s.Acceptance.Build, p) {
				return false
			}
		}
	}
	for _, folder := range t.templates() {
		if below(folder, p) {
			return noTemplates
		}
	}
	if s := t.pack.Product; s != nil && p == path.Clean(s.Start) { // at the top of the pack
		return noTemplates
	}
	return slices.ContainsFunc(t.prompts(), func(prompt string) bool { return p == path.Clean(prompt) })
}

// prompts are the files of the pack that are prompts.
func (t taken) prompts() []string {
	var out []string
	if t.graph != nil {
		out = PackPrompts(t.graph)
	}
	if t.pack.Leaf != nil {
		out = append(out, t.pack.Leaf.Implementer)
	}
	return out
}

// templates are the folders of the pack from which a stage writes a repository or files of the project.
func (t taken) templates() []string {
	out := []string{starter.TemplatesDir}
	if l := t.pack.Leaf; l != nil {
		out = append(out, l.Template)
		if l.Standalone != nil {
			out = append(out, l.Standalone.Template)
		}
	}
	for _, l := range t.pack.Leaves {
		out = append(out, l.Template)
	}
	if t.pack.Product != nil {
		out = append(out, path.Dir(t.pack.Product.Start))
	}
	return out
}

// below says whether the path p is in the folder. The top of a pack is no such folder.
func below(folder, p string) bool {
	folder = path.Clean(folder)
	return folder != "." && strings.HasPrefix(p, folder+"/")
}
