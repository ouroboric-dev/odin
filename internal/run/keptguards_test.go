package run

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
)

// eachField gives visit every value in v that is no struct, map, list or pointer, by the names of the Go fields that lead to it. What is
// empty on the way it fills first, with one of each, so that a field that gungnir adds is there too.
func eachField(v reflect.Value, path string, deep int, visit func(path string, v reflect.Value)) {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		eachField(v.Elem(), path, deep, visit)
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if !f.IsExported() || f.Name == "Body" && deep > 0 { // a body in a body is the same type again
				continue
			}
			next := deep
			if f.Name == "Body" {
				next++
			}
			eachField(v.Field(i), strings.TrimPrefix(path+"."+f.Name, "."), next, visit)
		}
	case reflect.Slice:
		if v.Len() == 0 {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		}
		eachField(v.Index(0), path, deep, visit)
	case reflect.Map:
		one := reflect.New(v.Type().Elem()).Elem()
		if v.Len() == 0 {
			v.Set(reflect.MakeMap(v.Type()))
		} else {
			one.Set(v.MapIndex(reflect.ValueOf("k").Convert(v.Type().Key())))
		}
		eachField(one, path, deep, visit)
		v.SetMapIndex(reflect.ValueOf("k").Convert(v.Type().Key()), one)
	default:
		visit(path, v)
	}
}

// other puts another value in v than the one that n gives.
func other(v reflect.Value, n int64) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(fmt.Sprint("v", n))
	case reflect.Bool:
		v.SetBool(n > 1)
	case reflect.Int, reflect.Int64:
		v.SetInt(n)
	case reflect.Float64:
		v.SetFloat(float64(n))
	default:
		panic("a kind of field that this test does not know: " + v.Kind().String())
	}
}

// mayDifferIn are the fields of T of which another value does not stop a run.
func mayDifferIn[T any](root string, noTemplates bool) []string {
	made := func(changed string) *T {
		out := new(T)
		eachField(reflect.ValueOf(out), "", 0, func(path string, v reflect.Value) {
			other(v, 1)
			if path == changed {
				other(v, 2)
			}
		})
		return out
	}
	var paths, out []string
	eachField(reflect.ValueOf(made("")), "", 0, func(path string, _ reflect.Value) { paths = append(paths, path) })
	for _, p := range paths {
		if len(differences(root, made(""), made(p), noTemplates)) == 0 {
			out = append(out, p)
		}
	}
	return out
}

// The list of what may differ is closed: these fields and no other, whatever gungnir adds.
func TestOnlyWhatIsListedMayDiffer(t *testing.T) {
	t.Parallel()
	limits := func(at string, more ...string) []string {
		var out []string
		for _, name := range append([]string{"Prompt", "Skills", "MaxTurns", "MaxTokens", "Timeout"}, more...) {
			out = append(out, at+name)
		}
		return out
	}
	setting := func(at string) []string {
		return []string{at + ".Value", at + ".Need", at + ".Consumes", at + ".Format", at + ".Secret"}
	}
	local := "Services.Local."
	for name, c := range map[string]struct{ got, want []string }{
		"a pack": {mayDifferIn[schema.Pack]("pack", false), []string{"Version", "Leaf.Implementer"}},
		"a pack of a run that writes no template any more": {mayDifferIn[schema.Pack]("pack", true), slices.Concat([]string{"Version", "Leaf.Implementer"}, setting("Leaf.Standalone.Settings"), setting("Settings"),
			[]string{local + "Volumes.Name", local + "Volumes.Path", local + "Healthcheck.Test", local + "Healthcheck.Interval", local + "Healthcheck.Timeout",
				local + "Healthcheck.Retries", local + "Entrypoint", local + "Command", local + "Secrets", local + "Env"})},
		"a graph": {mayDifferIn[schema.Graph]("graph", false), slices.Concat([]string{"Version", "Schema"}, limits("Nodes.", "ScenariosTimeout"), limits("Nodes.Reviewers."),
			limits("Nodes.Body.", "ScenariosTimeout"), limits("Nodes.Body.Reviewers."))},
		"what a project pins": {mayDifferIn[schema.Umbrella]("project", false), []string{"GraphVersion", "RuntimeVersion", "Children.RealmVersion"}},
	} {
		slices.Sort(c.got)
		slices.Sort(c.want)
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: these may differ:\n%q\nwant\n%q", name, c.got, c.want)
		}
	}
}

// What is new, gone or in another place, which no single field shows.
func TestWhatIsNewOrGone(t *testing.T) {
	t.Parallel()
	hosts := func(h ...string) *schema.Pack { return &schema.Pack{Sandbox: &schema.PackSandbox{Egress: h}} }
	graph := func(n ...schema.Node) *schema.Graph { return &schema.Graph{Nodes: n} }
	gate := schema.Node{ID: "gate", Kind: schema.KindGate}
	loop := func(id string, body ...schema.Node) schema.Node {
		return schema.Node{ID: id, Kind: schema.KindForeach, Body: body}
	}
	reviewed := func(ids ...string) *schema.Graph {
		n := schema.Node{ID: "build"}
		for _, id := range ids {
			n.Reviewers = append(n.Reviewers, schema.Reviewer{ID: id})
		}
		return graph(n)
	}
	children := func(names ...string) *schema.Umbrella {
		u := &schema.Umbrella{Children: map[string]schema.Child{}}
		for _, n := range names {
			u.Children[n] = schema.Child{Realm: "helheim-go"}
		}
		return u
	}
	for name, c := range map[string]struct {
		root     string
		was, now any
		want     string
	}{
		"fewer hosts":                      {"pack", hosts("a"), hosts("b", "a"), ""},
		"more hosts":                       {"pack", hosts("a", "b"), hosts("a"), "sandbox.egress"},
		"no host any more":                 {"pack", hosts("a"), &schema.Pack{}, "sandbox.egress"},
		"no host yet":                      {"pack", &schema.Pack{}, hosts("a"), ""},
		"a new check":                      {"pack", &schema.Pack{}, &schema.Pack{Checks: map[string][]string{"unit": {"x"}}}, "checks.unit is new"},
		"a check that is gone":             {"pack", &schema.Pack{Checks: map[string][]string{"unit": {"x"}}}, &schema.Pack{}, "checks.unit is gone"},
		"an empty list":                    {"pack", &schema.Pack{Needs: []string{}}, &schema.Pack{}, ""},
		"a stage that is gone":             {"graph", graph(gate), graph(), ""},
		"a new stage":                      {"graph", graph(), graph(gate), "the stage gate is new"},
		"a gate that moved into a loop":    {"graph", graph(gate, loop("tasks")), graph(loop("tasks", gate)), "the stage gate is new"},
		"a gate that moved to another":     {"graph", graph(loop("a", gate), loop("b")), graph(loop("a"), loop("b", gate)), "the stage gate is new"},
		"a stage that is gone from a loop": {"graph", graph(loop("a", gate)), graph(loop("a")), ""},
		"a new reviewer":                   {"graph", reviewed("spec"), reviewed("spec", "more"), "the stage build: reviewers.more is new"},
		"a reviewer that is gone":          {"graph", reviewed("spec", "more"), reviewed("spec"), "the stage build: reviewers.more is gone"},
		"reviewers in another order":       {"graph", reviewed("a", "b"), reviewed("b", "a"), "the stage build: reviewers.b comes before a now"},
		"a new repository":                 {"project", children("a"), children("a", "b"), ""},
		"a repository that is gone":        {"project", children("a", "b"), children("a"), "children.b is gone"},
	} {
		if got := strings.Join(texts(differences(c.root, c.was, c.now, false)), ", "); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A file counts as what guards when either side has it for that, whatever else its place or its name says.
func TestWhichFilesMayDiffer(t *testing.T) {
	t.Parallel()
	pack := func(more func(p *schema.Pack)) *schema.Pack {
		p := &schema.Pack{Leaf: &schema.PackRecipe{Template: "templates/api", Implementer: "prompts/implementer.txt"}}
		if more != nil {
			more(p)
		}
		return p
	}
	plain := pack(nil)
	steps := pack(func(p *schema.Pack) { p.Scenarios = &schema.PackScenarios{Steps: "templates/api/steps.md"} })
	image := pack(func(p *schema.Pack) { p.Sandbox = &schema.PackSandbox{Build: "templates/api/image"} })
	acceptance := pack(func(p *schema.Pack) {
		p.Sandbox = &schema.PackSandbox{Acceptance: &schema.PackStack{Build: "templates/api/image"}}
	})
	other := pack(func(p *schema.Pack) { p.Leaf.Implementer = "prompts/other.txt" })
	top := pack(func(p *schema.Pack) { p.Leaf.Template = "." })
	for _, c := range []struct {
		name, file string
		was, now   *schema.Pack
		stops      bool
	}{
		{"a prompt", "prompts/implementer.txt", plain, plain, false},
		{"a file beside it", "prompts/more.md", plain, plain, true},
		{"a template", "templates/api/Makefile", plain, plain, false},
		{"the steps of the scenarios", "templates/api/steps.md", steps, steps, true},
		{"what an image is made of", "templates/api/image/check.sh", image, image, true},
		{"what the acceptance image is made of", "templates/api/image/check.sh", acceptance, acceptance, true},
		{"a pack that is its own template", "check.sh", top, top, true},
		{"a prompt that was none", "prompts/other.txt", plain, other, true},
		{"a prompt that is none now", "prompts/other.txt", other, plain, true},
	} {
		was := taken{pack: c.was, files: realm.Files{c.file: "a"}}
		now := taken{pack: c.now, files: realm.Files{c.file: "b"}}
		got := slices.ContainsFunc(was.guardsThatDiffer(now, true), func(d difference) bool { return d.name == c.file })
		if got != c.stops {
			t.Errorf("%s: stops = %v", c.name, got)
		}
	}
}

// A run that has no stage left, and one that is opened only to be read, compare nothing: no stage uses it any more.
func TestNothingIsComparedForARunWithNoStageLeft(t *testing.T) {
	t.Parallel()
	done := func(t *testing.T, dir string) {
		t.Helper()
		s, err := LoadState(dir)
		if err != nil {
			t.Fatal(err)
		}
		s.Status = StatusDone
		if err := s.Save(dir); err != nil {
			t.Fatal(err)
		}
	}
	silent := func(t *testing.T, r *Run, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("Open() = %v", err)
		} else if len(r.Moved) != 0 {
			t.Errorf("the run says %q", r.Moved)
		}
	}
	t.Run("a library", func(t *testing.T) {
		t.Parallel()
		k := flowRun(t, nil)
		done(t, Dir(k.project, k.id))
		if err := os.Rename(k.flow, k.flow+"-gone"); err != nil {
			t.Fatal(err)
		}
		if lines, err := k.open(t, WithOperator(k.from(t, k.operator(t)))); err != nil || len(lines) != 0 {
			t.Errorf("Open() = %q, %v", lines, err)
		}
	})
	changed := func(t *testing.T) keeper {
		t.Helper()
		k := keepingRun(t)
		edit(t, filepath.Join(k.realm, "pack.yaml"), "-q, done", "-c, done")
		edit(t, filepath.Join(k.project, schema.UmbrellaFile), "0.2.0", "0.3.0")
		return k
	}
	t.Run("a realm and its pin", func(t *testing.T) {
		t.Parallel()
		k := changed(t)
		done(t, k.dir)
		r, err := k.open(t)
		silent(t, r, err)
		s, err := LoadState(k.dir)
		if err != nil {
			t.Fatal(err)
		}
		if lines, err := MovedToRead(ctx, k.dir, Operator{}, s); err != nil || len(lines) != 0 {
			t.Errorf("the status says %q, %v", lines, err)
		}
	})
	t.Run("a run that waits, to be read", func(t *testing.T) {
		t.Parallel()
		k := changed(t)
		r, err := OpenForExport(ctx, k.project, k.id, Hooks{})
		if err == nil {
			defer r.Close()
		}
		silent(t, r, err)
	})
	for name, open := range map[string]func(k keeper) (*Run, error){
		"done, with no copy":       func(k keeper) (*Run, error) { return Open(ctx, k.project, k.id, "") },
		"to be read, with no copy": func(k keeper) (*Run, error) { return OpenForExport(ctx, k.project, k.id, Hooks{}) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := keepingRun(t)
			keepsNothing(t, k.dir)
			if strings.HasPrefix(name, "done") {
				done(t, k.dir)
			}
			edit(t, filepath.Join(k.realm, "pack.yaml"), "-q, done", "-c, done")
			if _, err := open(k); err == nil || !strings.HasSuffix(err.Error(), "Put it back as it was. Then give the command again") || strings.Contains(err.Error(), "until the run is done") {
				t.Errorf("Open() = %v", err)
			}
		})
	}
}

// What a repository or the project is born with is not compared once it is sure that no stage writes it any more.
func TestTheTemplatesOfARunThatWritesNone(t *testing.T) {
	t.Parallel()
	const leaf = "leaf:\n  description: x\n  template: templates/api\n  first_commit: [LICENSE]\n  implementer: prompts/build.md\n  checks: [unit]\n  standalone: { template: templates/alone }\n"
	for name, c := range map[string]struct {
		pack   string
		files  []string
		fields [][3]string // the text in pack.yaml, the one in its place, and what the run says of it
	}{
		"a build realm": {leaf, []string{"templates/app/.golangci.yml", "templates/api/Makefile", "templates/api/docs/more.md", "templates/alone/Makefile"}, nil},
		"the settings of a leaf": {strings.Replace(leaf, "templates/alone }", "templates/alone, settings: { KEY: { value: alone } } }", 1) + "settings: { KEY: { value: plain } }\n", []string{"templates/api/README.md"}, [][3]string{
			{"value: plain", "secret: true", "settings.KEY.value (was plain, is none), settings.KEY.secret (was false, is true)"},
			{"value: alone", "value: other", "leaf.standalone.settings.KEY.value (was alone, is other)"}}},
		"a runtime realm": {"product: { start: product/start.sh }\n", []string{"templates/starter/Makefile.tmpl", "templates/starter/README.md", "product/start.sh", "product/lib.sh"}, nil},
		"the services of a local run": {"product: { start: product/start.sh }\nservices: { db: { image: docker.io/library/x:1@sha256:" + strings.Repeat("a", 64) + ", ports: [5432], local: { command: [run, open] } } }\n",
			[]string{"product/start.sh"}, [][3]string{{"[run, open]", "[run]", "services.db.local.command"}}},
		"a start at the top": {"product: { start: start.sh }\n", []string{"start.sh"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testTemplates(t, c.pack, c.files, c.fields)
		})
	}
}

func testTemplates(t *testing.T, shapes string, files []string, fields [][3]string) {
	t.Helper()
	k := keepingRunOf(t, func(realm string) {
		pack := filepath.Join(realm, "pack.yaml")
		if err := os.WriteFile(pack, append(mustRead(t, pack), shapes...), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, f := range append(files, "templates/api/LICENSE", "templates/alone/LICENSE") {
			putFile(t, realm, f, "x\n")
		}
	})
	at := func(position int, kind schema.NodeKind) error {
		t.Helper()
		s, err := LoadState(k.dir)
		if err != nil {
			t.Fatal(err)
		}
		s.Position = position
		g, err := s.graphOf(k.dir)
		if err != nil {
			t.Fatal(err)
		}
		g.Nodes[len(g.Nodes)-1].Kind = kind
		if got, want := s.makesNoRepository(k.project, g), position > 0 && kind != schema.KindInit; got != want {
			t.Errorf("at %d, with a last stage %s: makesNoRepository() = %v", position, kind, got)
		}
		_, err = moved(ctx, k.dir, s, newRunOf(t, s))
		return err
	}
	if err := at(0, schema.KindPointer); err != nil {
		t.Errorf("nothing changed: %v", err)
	}
	for _, f := range files {
		putFile(t, k.realm, f, "y\n")
		if err := at(0, schema.KindPointer); err == nil || !strings.Contains(err.Error(), "in what guards: "+f+" (") {
			t.Errorf("%s before the first stage: %v", f, err)
		}
		if err := at(1, schema.KindPointer); err != nil {
			t.Errorf("%s after it: %v", f, err)
		}
		putFile(t, k.realm, f, "x\n")
	}
	for _, f := range fields {
		edit(t, filepath.Join(k.realm, "pack.yaml"), f[0], f[1])
		if err := at(0, schema.KindPointer); err == nil || !strings.Contains(err.Error(), "in what guards: "+f[2]+" (") {
			t.Errorf("%s before the first stage: %v, want %q", f[0], err, f[2])
		}
		if err := at(1, schema.KindPointer); err != nil {
			t.Errorf("%s after it: %v", f[0], err)
		}
		edit(t, filepath.Join(k.realm, "pack.yaml"), f[1], f[0])
	}
	_ = at(1, schema.KindInit) // which writes them each time that it runs
	putFile(t, k.realm, files[0], "y\n")
	if err := os.Rename(filepath.Join(k.project, "repos/app"), filepath.Join(k.project, "app-gone")); err != nil {
		t.Fatal(err)
	}
	s, err := LoadState(k.dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Position = 1
	if _, err := moved(ctx, k.dir, s, newRunOf(t, s)); err == nil {
		t.Error("a leaf is not there, and the templates were not compared")
	}
}

// The project can pin another recipe than the one that the run goes on with.
func TestWhatTheProjectPinsNow(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ was, now, want string }{
		"another realm":      {"realm: helheim-go", "realm: midgard-react", "children.repos/api.realm (was helheim-go, is midgard-react)"},
		"a graph pack":       {"children:", "graph: other\ngraph_version: 0.1.0\nchildren:", "graph (was none, is other)"},
		"a runtime":          {"children:", "runtime: niflheim-local\nruntime_version: 0.1.0\nchildren:", "runtime (was none, is niflheim-local)"},
		"a library":          {"children:", "libraries: { flow: " + strings.Repeat("a", 40) + " }\nchildren:", "libraries.flow is new"},
		"what a leaf needs":  {"realm: helheim-go", "consumes: [repos/app]\n    realm: helheim-go", "children.repos/api.consumes"},
		"another version":    {"realm_version: 0.2.0", "realm_version: 0.3.0", ""},
		"one more leaf":      {"children:\n", "children:\n  repos/more: { kind: leaf, owner: ouroboric-dev, visibility: private, realm: midgard-react, realm_version: 0.1.0 }\n", ""},
		"nothing but a word": {"children:", "# more\nchildren:", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := keepingRun(t)
			operator := filepath.Join(t.TempDir(), "operator")
			lgit(t, k.project, "clone", "-q", ".", operator)
			file := filepath.Join(operator, schema.UmbrellaFile)
			edit(t, file, c.was, c.now)
			from := madeFrom(t, operator, k.start)
			if r, err := k.open(t, WithOperator(from)); err != nil || len(r.Moved) != 0 {
				t.Fatalf("before the commit, Open() = %v", err)
			} else {
				r.Close()
			}
			lgit(t, operator, "commit", "-q", "-am", "pin")
			r, err := k.open(t, WithOperator(from))
			if c.want == "" {
				if err != nil || len(r.Moved) != 0 {
					t.Errorf("Open() = %v", err)
				}
				return
			}
			want := "what the project pins changed since the run started, in what guards: " + c.want + " (" + file + "). A run does not go on with older guards. Put it back there until the run is done. Then answer the stop again; or start a new run"
			if err == nil || err.Error() != want {
				t.Errorf("Open() = %v\nwant %s", err, want)
			}
			// What the run has itself by now is no other pin: another run brought the same.
			edit(t, filepath.Join(k.project, schema.UmbrellaFile), c.was, c.now)
			s, err := LoadState(k.dir)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := MovedToRead(ctx, k.dir, from, s); err != nil {
				t.Errorf("when the run has it too: %v", err)
			}
		})
	}
}

// A run stops for a change of a source, and never for one that nobody made.
func TestARunThatNobodyUpdatedGoesOn(t *testing.T) {
	t.Parallel()
	t.Run("changes in a library that are not committed", func(t *testing.T) {
		t.Parallel()
		k := flowRun(t, nil)
		edit(t, filepath.Join(k.flow, "graphs/toy/graph.yaml"), "gate: feature }", "gate: pointer }")
		k.wants(t, k.operator(t), "", "")
	})
	t.Run("files that were touched", func(t *testing.T) {
		t.Parallel()
		k := keepingRunOf(t, func(realm string) {
			lgit(t, realm, "init", "-q")
			lgit(t, realm, "add", "-A")
			lgit(t, realm, "commit", "-q", "-m", "the realm")
		})
		later := time.Now().Add(time.Hour)
		for _, dir := range []string{k.realm, k.graph} {
			if err := os.Chtimes(filepath.Join(dir, "pack.yaml"), later, later); err != nil {
				t.Fatal(err)
			}
		}
		if r, err := k.open(t); err != nil || len(r.Moved) != 0 {
			t.Errorf("Open() = %v", err)
		}
	})
	t.Run("started with --from", func(t *testing.T) {
		t.Parallel()
		k := flowRun(t, nil)
		operator := k.operator(t)
		file := filepath.Join(operator, schema.UmbrellaFile)
		if err := os.WriteFile(file, append(mustRead(t, file), "graph: toy\ngraph_version: 0.3.0\n"...), 0o644); err != nil {
			t.Fatal(err)
		}
		lgit(t, operator, "commit", "-q", "-am", "it was so before the run started from an older commit")
		k.wantsOf(t, Operator{Project: operator, Start: k.start}, "", "")
	})
	t.Run("another branch is checked out", func(t *testing.T) {
		t.Parallel()
		k := flowRun(t, nil)
		operator := k.operator(t)
		from := k.from(t, operator)
		lgit(t, operator, "checkout", "-q", "-b", "more")
		file := filepath.Join(operator, schema.UmbrellaFile)
		if err := os.WriteFile(file, append(mustRead(t, file), "graph: toy\ngraph_version: 0.3.0\n"...), 0o644); err != nil {
			t.Fatal(err)
		}
		lgit(t, operator, "commit", "-q", "-am", "pin")
		k.wantsOf(t, from, "", "")
		from.Branch = "gone" // then it is what is checked out
		k.wantsOf(t, from, "", "in what guards: graph (was none, is toy) ("+file+" at HEAD, since the branch gone is not there any more).")
	})
	t.Run("a project below the top of its repository", func(t *testing.T) {
		t.Parallel()
		k := flowRun(t, nil)
		top := t.TempDir()
		putFile(t, top, "products/app/"+schema.UmbrellaFile, lgit(t, k.project, "show", k.start+":"+schema.UmbrellaFile)+"\n")
		lgit(t, top, "init", "-q")
		lgit(t, top, "add", "-A")
		lgit(t, top, "commit", "-q", "-m", "a company")
		k.wants(t, filepath.Join(top, "products/app"), "", "")
	})
	t.Run("relative paths", func(t *testing.T) {
		t.Parallel()
		here, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		relative := func(path string) string {
			rel, err := filepath.Rel(here, path)
			if err != nil {
				t.Fatal(err)
			}
			return rel
		}
		local := filepath.Join(t.TempDir(), "flow-copy")
		flowFiles(t, local, "8")
		k := flowRun(t, func(o *Options) {
			o.Project, o.Config, o.Libraries = relative(o.Project), relative(o.Config), map[string]string{"flow": relative(local)}
		})
		k.project = relative(k.project)
		k.wants(t, k.operator(t), "", "")
	})
}

// A realm can be a folder of a repository that holds more: the command turns back that folder alone.
func TestARealmInARepositoryIsPutBackAlone(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T) (k keeper, top string) {
		t.Helper()
		k = keepingRunOf(t, func(realm string) {
			top = filepath.Dir(realm)
			putFile(t, realm, "old.txt", "x\n")
			putFile(t, top, "more.txt", "x\n")
			lgit(t, top, "init", "-q")
			lgit(t, top, "add", "-A")
			lgit(t, top, "commit", "-q", "-m", "the realms")
		})
		return k, top
	}
	t.Run("the command", func(t *testing.T) {
		t.Parallel()
		k, top := start(t)
		commit := lgit(t, top, "rev-parse", "HEAD")
		edit(t, filepath.Join(k.realm, "pack.yaml"), "-q, done", "-c, done")
		putFile(t, k.realm, "new.txt", "x\n")
		putFile(t, top, "more.txt", "y\n")
		if err := os.Remove(filepath.Join(k.realm, "old.txt")); err != nil {
			t.Fatal(err)
		}
		lgit(t, top, "add", "-A")
		lgit(t, top, "commit", "-q", "-m", "another check")
		putFile(t, k.realm, "mine.txt", "x\n") // in no commit
		_, err := k.open(t)
		want := "Put it back until the run is done: git -C " + k.realm + " restore --source " + commit + " -- .. Then answer the stop again"
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("Open() = %v, want %q", err, want)
		}
		if out, err := exec.Command("git", "-C", k.realm, "restore", "--source", commit, "--", ".").CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got := string(mustRead(t, filepath.Join(top, "more.txt"))); got != "y\n" {
			t.Errorf("the rest of the repository went back too: %q", got)
		}
		// The folder is as at the start, and is not what its repository has now: a new run refuses that, and the run says so.
		if r, err := k.open(t); err != nil || len(r.Moved) != 1 || !strings.HasSuffix(r.Moved[0], " has changes that are not committed; a new run refuses it.") {
			t.Errorf("Open() after it = %v", err)
		} else {
			r.Close()
		}
		if out, err := exec.Command("git", "-C", k.realm, "restore", ".").CombinedOutput(); err != nil { // the newer one again
			t.Fatalf("%v\n%s", err, out)
		}
		if _, err := k.open(t); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Open() with the newer one back = %v", err)
		}
	})
	t.Run("changes that are not committed", func(t *testing.T) {
		t.Parallel()
		k, _ := start(t)
		edit(t, filepath.Join(k.realm, "pack.yaml"), "version: 0.2.0", "version: 0.3.0")
		if r, err := k.open(t); err != nil || len(r.Moved) != 1 || !strings.HasSuffix(r.Moved[0], "with which it began. The folder "+k.realm+" has changes that are not committed; a new run refuses it.") {
			t.Errorf("another version: Open() = %v", err)
		} else {
			r.Close()
		}
		edit(t, filepath.Join(k.realm, "pack.yaml"), "-q, done", "-c, done")
		want := "in what guards: checks.unit (" + k.realm
		if _, err := k.open(t); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "It has changes that are not committed. Put it back as it was until the run is done. Then") {
			t.Errorf("another check: Open() = %v", err) // and no command that takes the changes away
		}
	})
}

// An older ygg did not record whether the graph was named, so the run says where it looked.
func TestAGraphWhoseNameIsNotRecorded(t *testing.T) {
	t.Parallel()
	flow, parts := libraryPair(t)
	config := libraryConfig(t, flow, parts)
	cfg, _, err := readFactory(config)
	if err != nil {
		t.Fatal(err)
	}
	project := libraryProject(t)
	r, err := Start(ctx, Options{Project: project, Config: config, Graph: "toy"})
	if err != nil {
		t.Fatal(err)
	}
	id, dir := r.State.ID, r.Dir
	r.Close()
	s, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.GraphNamed = nil
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	says := func(want string) {
		t.Helper()
		if lines, err := MovedToRead(ctx, dir, Operator{}, s); err != nil || strings.Join(lines, "\n") != want {
			t.Errorf("the run says %q, %v\nwant %q", lines, err, want)
		}
	}
	says("") // the config names the same folder
	store := filepath.Join(t.TempDir(), "store")
	if err := os.CopyFS(store, os.DirFS(cfg.Graphs.Dir)); err != nil {
		t.Fatal(err)
	}
	edit(t, config, "graphs:\n  dir: "+cfg.Graphs.Dir, "graphs:\n  dir: "+store)
	says("Run " + id + " goes on with the graph toy 0.3.0, with which it began. An older ygg did not record whether it was named, so it was compared in the folder that the run took it from, " + filepath.Join(cfg.Graphs.Dir, "toy") + ".")
}

// Only a folder that is not there makes the run look where it took the realm from.
func TestAStoreThatCannotBeLookedInto(t *testing.T) {
	t.Parallel()
	k := keepingRun(t)
	s, err := LoadState(k.dir)
	if err != nil {
		t.Fatal(err)
	}
	store := t.TempDir()
	putFile(t, store, "helheim-go", "a file\n")
	edit(t, s.ConfigPath, filepath.Dir(k.realm), store)
	if _, err := k.open(t); err == nil || !strings.Contains(err.Error(), "the realm helheim-go can't be read now, so nobody can tell whether what guards in it changed") {
		t.Errorf("Open() = %v", err)
	}
}

// A run of an older ygg has its --set values in the record of its graph alone.
func TestTheSetOfAnOlderRun(t *testing.T) {
	t.Parallel()
	k := flowRun(t, nil)
	dir := Dir(k.project, k.id)
	s, err := LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Set = nil
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	k.wants(t, k.operator(t), "", "")
}

// A repository that came after the start is new to the run until the run has it too. Then what it pins is compared.
func TestARepositoryThatCameAfterTheStart(t *testing.T) {
	t.Parallel()
	child := func(realm string) string {
		return "children:\n  repos/more: { kind: leaf, owner: ouroboric-dev, visibility: private, realm: " + realm + ", realm_version: 0.1.0 }\n"
	}
	for name, c := range map[string]struct{ own, head, want string }{
		"in the run alone":      {"midgard-react", "", ""},
		"in the project alone":  {"", "midgard-react", ""},
		"the same in both":      {"midgard-react", "midgard-react", ""},
		"another realm in each": {"midgard-react", "helheim-go", "in what guards: children.repos/more.realm (was midgard-react, is helheim-go) ("},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := keepingRun(t)
			operator := filepath.Join(t.TempDir(), "operator")
			lgit(t, k.project, "clone", "-q", ".", operator)
			for dir, realm := range map[string]string{k.project: c.own, operator: c.head} {
				if realm != "" {
					edit(t, filepath.Join(dir, schema.UmbrellaFile), "children:\n", child(realm))
				}
			}
			if c.head != "" {
				lgit(t, operator, "commit", "-q", "-am", "one more")
			}
			s, err := LoadState(k.dir)
			if err != nil {
				t.Fatal(err)
			}
			_, err = MovedToRead(ctx, k.dir, madeFrom(t, operator, k.start), s)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("the status says %v, want %q", err, c.want)
			}
		})
	}
}

// What the run moved itself, of a repository that was there at the start, is no pin that a new run would take.
func TestAPinThatTheRunAloneMoved(t *testing.T) {
	t.Parallel()
	k := keepingRun(t)
	operator := filepath.Join(t.TempDir(), "operator")
	lgit(t, k.project, "clone", "-q", ".", operator)
	edit(t, filepath.Join(k.project, schema.UmbrellaFile), "realm: helheim-go", "realm: midgard-react")
	s, err := LoadState(k.dir)
	if err != nil {
		t.Fatal(err)
	}
	if lines, err := MovedToRead(ctx, k.dir, madeFrom(t, operator, k.start), s); err != nil || len(lines) != 0 {
		t.Errorf("the status says %q, %v", lines, err)
	}
}

// Each pin is compared for itself: one that moved in the run and in the project alike, beside one that moved in the run alone.
func TestAPinThatBothMovedBesideOneThatTheRunMoved(t *testing.T) {
	t.Parallel()
	const realm, own = "realm: helheim-go", "\nchildren:"
	for name, c := range map[string]struct{ head, want string }{
		"alike":      {"realm: midgard-react", ""},
		"to another": {"realm: nidavellir-go", "in what guards: children.repos/api.realm (was helheim-go, is nidavellir-go) ("},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := keepingRun(t)
			operator := filepath.Join(t.TempDir(), "operator")
			lgit(t, k.project, "clone", "-q", ".", operator)
			edit(t, filepath.Join(k.project, schema.UmbrellaFile), realm, "realm: midgard-react")
			edit(t, filepath.Join(k.project, schema.UmbrellaFile), own, "\nruntime: niflheim-local\nruntime_version: 0.1.0"+own)
			edit(t, filepath.Join(operator, schema.UmbrellaFile), realm, c.head)
			lgit(t, operator, "commit", "-q", "-am", "another realm")
			s, err := LoadState(k.dir)
			if err != nil {
				t.Fatal(err)
			}
			lines, err := MovedToRead(ctx, k.dir, madeFrom(t, operator, k.start), s)
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) || len(lines) != 0 {
				t.Errorf("the status says %q, %v, want %q", lines, err, c.want)
			}
		})
	}
}

// A run that is done goes on when a task that it gave up is taken up again, so what would refuse that is told before.
func TestWhyARetryIsRefused(t *testing.T) {
	t.Parallel()
	k := keepingRun(t)
	s, err := LoadState(k.dir)
	if err != nil {
		t.Fatal(err)
	}
	refused := func(status Status, task schema.TaskStatus) error {
		s.Status, s.Features = status, []schema.FeatureRecord{{Status: task}}
		return RetryRefused(ctx, k.dir, Operator{}, s)
	}
	if err := refused(StatusDone, schema.TaskBlocked); err != nil {
		t.Errorf("nothing changed: %v", err)
	}
	edit(t, filepath.Join(k.realm, "pack.yaml"), "-q, done", "-c, done")
	if err := refused(StatusDone, schema.TaskBlocked); err == nil || !strings.Contains(err.Error(), "in what guards: checks.unit (") || !strings.HasSuffix(err.Error(), ". Then give the retry again; or start a new run") {
		t.Errorf("another check: %v", err)
	}
	if err := refused(StatusDone, schema.TaskDone); err != nil {
		t.Errorf("a run with no task to take up: %v", err)
	}
	if err := refused(StatusStopped, schema.TaskBlocked); err != nil {
		t.Errorf("a run that waits, of which the status tells it: %v", err)
	}
	s.Status, s.Features = StatusDone, nil
	if err := s.Save(k.dir); err != nil {
		t.Fatal(err)
	}
	if r, err := OpenForRetry(ctx, k.project, k.id, ""); err == nil {
		r.Close()
		t.Error("OpenForRetry() took it up")
	} else if !strings.HasSuffix(err.Error(), ". Then give the retry again; or start a new run") {
		t.Errorf("OpenForRetry() = %v", err)
	}
}

// The status of a run that has no copy reads the realm itself, which can have changes that are not committed.
func TestTheStatusOfARunWithNoCopyAndARealmThatIsNotCommitted(t *testing.T) {
	t.Parallel()
	k := keepingRunOf(t, func(realm string) {
		lgit(t, realm, "init", "-q")
		lgit(t, realm, "add", "-A")
		lgit(t, realm, "commit", "-q", "-m", "the realm")
	})
	keepsNothing(t, k.dir)
	edit(t, filepath.Join(k.realm, "pack.yaml"), "version: 0.2.0", "version: 0.3.0")
	s, err := LoadState(k.dir)
	if err != nil {
		t.Fatal(err)
	}
	if lines, err := MovedToRead(ctx, k.dir, Operator{}, s); err == nil || !strings.Contains(err.Error(), "the realm helheim-go can't be read now, so nobody can tell whether what guards in it changed") {
		t.Errorf("the status says %q, %v", lines, err)
	}
}
