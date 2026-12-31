package graphserve

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
)

// repoTestdata is the folder of the toy realms of the repo: midgard-toy is a lead graph pack whose loop takes its
// prompt from the realm of the task's leaf, and helheim-toy is a realm with a leaf recipe and no graph.
func repoTestdata(t *testing.T, parts ...string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join(append([]string{"..", "..", "testdata"}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// copyPack copies the toy lead pack into a folder of its own.
func copyPack(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "midgard-toy")
	if err := os.CopyFS(dir, os.DirFS(repoTestdata(t, "realms", "midgard-toy"))); err != nil {
		t.Fatal(err)
	}
	return dir
}

// prependFile puts text before the first line of one file of a pack.
func prependFile(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append([]byte(text), b...), 0o644); err != nil {
		t.Fatal(err)
	}
}

// editFile changes one file of a pack: old is replaced by new, and the test fails when old is not in the file.
func editFile(t *testing.T, dir, name, old, new string) {
	t.Helper()
	p := filepath.Join(dir, name)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("%s has no %q", p, old)
	}
	if err := os.WriteFile(p, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// factory is a factory.yaml with the roles the toy pack names, and the script they run.
func factory(t *testing.T, roles ...string) (*schema.Factory, string) {
	t.Helper()
	script := filepath.Join(repoTestdata(t, "toy"), "script.yaml")
	text := "roles:\n"
	for _, r := range roles {
		text += "  " + r + ": { agent: scripted, model: none, options: { script: " + script + " } }\n"
	}
	text += "budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n"
	path := filepath.Join(t.TempDir(), "factory.yaml")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := schema.LoadFactory(path, adapters.All)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, path
}

// valid checks a view or a store against its contract, as the server will before it answers.
func valid(t *testing.T, c schema.Contract, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(c, raw); err != nil {
		t.Errorf("%s: %v\n%s", c, err, raw)
	}
}

func viewOf(t *testing.T, cfg *schema.Factory, cfgPath, dir string, preview *realm.Realm) *schema.GraphView {
	t.Helper()
	v, err := View(cfg, cfgPath, dir, preview)
	if err != nil {
		t.Fatalf("View(%s) = %v", dir, err)
	}
	valid(t, schema.ContractGraphView, v)
	if err := v.Check(); err != nil {
		t.Errorf("View(%s).Check() = %v", dir, err)
	}
	return v
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	if _, err := git.Run(context.Background(), dir, args...); err != nil {
		t.Fatal(err)
	}
}

func TestViewAcceptedPack(t *testing.T) {
	cfg, cfgPath := factory(t, "planner", "implementer")
	v := viewOf(t, cfg, cfgPath, copyPack(t), nil)
	if !v.Verdict.Contract.OK || v.Verdict.Machine == nil || !v.Verdict.Machine.OK || v.Verdict.Machine.Refusal != "" || v.Verdict.Realm != "" {
		t.Errorf("verdict = %+v, machine %+v; want both parts ok and no realm", v.Verdict, v.Verdict.Machine)
	}
	if len(v.Nodes) == 0 || v.Text == "" {
		t.Errorf("the view holds %d nodes and %d bytes of text; want the map of the pack", len(v.Nodes), len(v.Text))
	}
}

// The machine part has the words of the check a run makes, for a role factory.yaml lacks.
func TestViewMachineRefusal(t *testing.T) {
	cfg, cfgPath := factory(t, "planner")
	dir := copyPack(t)
	v := viewOf(t, cfg, cfgPath, dir, nil)
	if !v.Verdict.Contract.OK || v.Verdict.Machine == nil || v.Verdict.Machine.OK {
		t.Fatalf("verdict = %+v, machine %+v; want contract ok and machine refused", v.Verdict, v.Verdict.Machine)
	}
	pack, err := realm.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	g, err := schema.LoadGraph(filepath.Join(pack.Dir, pack.Pack.Graph))
	if err != nil {
		t.Fatal(err)
	}
	want := run.GraphChecks(cfg, cfgPath, pack, g)
	if want == nil || v.Verdict.Machine.Refusal != want.Error() {
		t.Errorf("refusal = %q, want %v", v.Verdict.Machine.Refusal, want)
	}
	if !strings.Contains(v.Verdict.Machine.Refusal, "implementer") {
		t.Errorf("refusal = %q, want it to name the role implementer", v.Verdict.Machine.Refusal)
	}
}

// Spec criterion 4: an uncommitted change to a file of a pack in a work tree is what realm.Load refuses.
func TestViewUncommitted(t *testing.T) {
	cfg, cfgPath := factory(t, "planner", "implementer")
	dir := copyPack(t)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "--", "pack.yaml", "graph.yaml", "prompts", "templates")
	gitIn(t, dir, "commit", "-q", "-m", "pack")
	if v := viewOf(t, cfg, cfgPath, dir, nil); !v.Verdict.Machine.OK {
		t.Fatalf("a committed pack: machine = %+v, want ok", v.Verdict.Machine)
	}
	prependFile(t, dir, "prompts/design.md", "A line nobody committed.\n\n")
	_, loadErr := realm.Load(dir)
	if loadErr == nil {
		t.Fatal("realm.Load accepts a changed tracked file; the fixture is wrong")
	}
	v := viewOf(t, cfg, cfgPath, dir, nil)
	if !v.Verdict.Contract.OK || v.Verdict.Machine == nil || v.Verdict.Machine.OK {
		t.Fatalf("verdict = %+v, machine %+v; want contract ok and machine refused", v.Verdict, v.Verdict.Machine)
	}
	if v.Verdict.Machine.Refusal != loadErr.Error() {
		t.Errorf("refusal = %q, want realm.Load's %q", v.Verdict.Machine.Refusal, loadErr)
	}
}

// A pack given by a link to its folder: Build maps it, and a run refuses it, on realm.Load's words.
func TestViewPackBehindALink(t *testing.T) {
	cfg, cfgPath := factory(t, "planner", "implementer")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(copyPack(t), link); err != nil {
		t.Fatal(err)
	}
	_, loadErr := realm.Load(link)
	if loadErr == nil {
		t.Fatal("realm.Load accepts a link; the fixture is wrong")
	}
	v := viewOf(t, cfg, cfgPath, link, nil)
	if !v.Verdict.Contract.OK || v.Verdict.Machine == nil || v.Verdict.Machine.OK || v.Verdict.Machine.Refusal != loadErr.Error() {
		t.Errorf("verdict = %+v, machine %+v; want contract ok and machine refused with %q", v.Verdict, v.Verdict.Machine, loadErr)
	}
}

func TestViewPreviewRealm(t *testing.T) {
	cfg, cfgPath := factory(t, "planner", "implementer")
	dir := copyPack(t)
	bare, err := realm.Load(filepath.Join(copyStore(t), "realms", "bare"))
	if err != nil {
		t.Fatal(err)
	}
	leafyDir := filepath.Join(t.TempDir(), "helheim-toy") // a copy: the repo's commit state is not the test's
	if err := os.CopyFS(leafyDir, os.DirFS(repoTestdata(t, "realms", "helheim-toy"))); err != nil {
		t.Fatal(err)
	}
	leafy, err := realm.Load(leafyDir)
	if err != nil {
		t.Fatal(err)
	}
	g, err := schema.LoadGraph(filepath.Join(dir, "graph.yaml"))
	if err != nil {
		t.Fatal(err)
	}

	t.Run("a realm with no leaf recipe refuses a graph that takes its realm from the leaf", func(t *testing.T) {
		want := run.RealmChecks(g, bare)
		if want == nil {
			t.Fatal("RealmChecks accepts the bare realm; the fixture is wrong")
		}
		v := viewOf(t, cfg, cfgPath, dir, bare)
		if !v.Verdict.Contract.OK || v.Verdict.Machine == nil || v.Verdict.Machine.OK || v.Verdict.Machine.Refusal != want.Error() || v.Verdict.Realm != "bare" {
			t.Errorf("verdict = %+v, machine %+v; want machine refused with %q, realm bare", v.Verdict, v.Verdict.Machine, want)
		}
	})
	t.Run("a realm with a leaf recipe accepts it", func(t *testing.T) {
		v := viewOf(t, cfg, cfgPath, dir, leafy)
		if !v.Verdict.Machine.OK || v.Verdict.Realm != "helheim-toy" {
			t.Errorf("verdict = %+v, machine %+v; want machine ok, realm helheim-toy", v.Verdict, v.Verdict.Machine)
		}
	})
	t.Run("with no realm the same pack is accepted", func(t *testing.T) {
		v := viewOf(t, cfg, cfgPath, dir, nil)
		if !v.Verdict.Machine.OK || v.Verdict.Realm != "" {
			t.Errorf("verdict = %+v, machine %+v; want machine ok, no realm", v.Verdict, v.Verdict.Machine)
		}
	})
	t.Run("the realm is named when the machine part refuses before it", func(t *testing.T) {
		cfgNone, pathNone := factory(t, "planner")
		v := viewOf(t, cfgNone, pathNone, dir, leafy)
		if v.Verdict.Machine.OK || v.Verdict.Realm != "helheim-toy" {
			t.Errorf("verdict = %+v, machine %+v; want machine refused by GraphChecks, realm helheim-toy", v.Verdict, v.Verdict.Machine)
		}
	})
}

// The contract part refuses: there is no machine part. A role factory.yaml lacks and an uncommitted change would
// each refuse a machine part that ran, but the test sees only that the view has none, not that no check ran.
func TestViewContractRefused(t *testing.T) {
	cfg, cfgPath := factory(t, "planner") // no implementer role
	dir := copyPack(t)
	gitIn(t, dir, "init", "-q")
	gitIn(t, dir, "add", "--", "pack.yaml", "graph.yaml", "prompts", "templates")
	gitIn(t, dir, "commit", "-q", "-m", "pack")
	prependFile(t, dir, "prompts/design.md", "uncommitted\n\n")
	editFile(t, dir, "graph.yaml", "prompts/design.md", "prompts/nope.md")
	gitIn(t, dir, "add", "--", "graph.yaml")
	gitIn(t, dir, "commit", "-q", "-m", "broken")
	v := viewOf(t, cfg, cfgPath, dir, nil)
	if v.Verdict.Contract.OK || v.Verdict.Contract.Refusal == "" {
		t.Fatalf("contract = %+v, want a refusal", v.Verdict.Contract)
	}
	if v.Verdict.Machine != nil {
		t.Errorf("machine = %+v, want none after a refused contract", v.Verdict.Machine)
	}
	if len(v.Nodes) != 0 {
		t.Errorf("a refused view holds %d nodes, want none", len(v.Nodes))
	}
	preview, err := realm.Load(filepath.Join(copyStore(t), "realms", "bare"))
	if err != nil {
		t.Fatal(err)
	}
	if v := viewOf(t, cfg, cfgPath, dir, preview); v.Verdict.Machine != nil || v.Verdict.Realm != "" {
		t.Errorf("with a preview realm: machine = %+v, realm = %q; want none and empty", v.Verdict.Machine, v.Verdict.Realm)
	}
}

// A run names factory.yaml by its absolute path in a refusal, so the view does, whatever path it is given.
func TestViewRelativeConfigPath(t *testing.T) {
	cfg, cfgPath := factory(t, "planner")
	dir := copyPack(t)
	pack, err := realm.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	g, err := schema.LoadGraph(filepath.Join(pack.Dir, pack.Pack.Graph))
	if err != nil {
		t.Fatal(err)
	}
	want := run.GraphChecks(cfg, cfgPath, pack, g)
	if want == nil || !strings.Contains(want.Error(), cfgPath) {
		t.Fatalf("GraphChecks = %v; want a refusal that names %s", want, cfgPath)
	}
	t.Chdir(filepath.Dir(cfgPath))
	v := viewOf(t, cfg, "factory.yaml", dir, nil)
	if v.Verdict.Machine == nil || v.Verdict.Machine.Refusal != want.Error() {
		t.Errorf("machine = %+v, want the refusal %q", v.Verdict.Machine, want)
	}
}

// A pack that cannot be read at all is Build's error, unchanged: a caller can test it.
func TestViewErrorsAreBuilds(t *testing.T) {
	cfg, cfgPath := factory(t, "planner", "implementer")
	_, err := View(cfg, cfgPath, filepath.Join(t.TempDir(), "nowhere"), nil)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("View(a folder that does not exist) = %v, want fs.ErrNotExist", err)
	}
	empty := t.TempDir()
	if _, err := View(cfg, cfgPath, empty, nil); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("View(a folder with no pack.yaml) = %v, want fs.ErrNotExist", err)
	}
}

// copyStore copies the fixture store out of the work tree of the repo: realm.Load of a folder inside this repo's
// work tree depends on its commit state, and a test must not.
func copyStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "store"))); err != nil {
		t.Fatal(err)
	}
	return dir
}

func storeConfig(t *testing.T) *schema.Factory {
	t.Helper()
	dir := copyStore(t)
	return &schema.Factory{
		Roles: map[string]schema.Role{
			"reviewer": {Agent: "opencode", Model: "qwen"},
			"planner":  {Agent: "claude", Model: "opus"},
			"builder":  {Agent: "scripted", Model: "none"},
		},
		Graphs: &schema.Graphs{Dir: filepath.Join(dir, "graphs")},
		Realms: &schema.Realms{Dir: filepath.Join(dir, "realms")},
	}
}

func TestStoreBrokenPack(t *testing.T) {
	cfg := storeConfig(t)
	s, err := Store(cfg)
	if err != nil {
		t.Fatal(err)
	}
	valid(t, schema.ContractGraphStore, s)
	if s.GraphsDir != cfg.Graphs.Dir {
		t.Errorf("graphs_dir = %q, want %q", s.GraphsDir, cfg.Graphs.Dir)
	}
	var names []string
	for _, p := range s.Packs {
		names = append(names, p.Name)
	}
	if got, want := strings.Join(names, ","), "alpha,beta,broken"; got != want {
		t.Fatalf("packs = %s, want %s: the realm helheim-toy has no graph and is left out", got, want)
	}
	_, loadErr := realm.Load(filepath.Join(cfg.Graphs.Dir, "broken"))
	if loadErr == nil {
		t.Fatal("realm.Load accepts the broken pack; the fixture is wrong")
	}
	if p := s.Packs[2]; p.Error != loadErr.Error() || p.Version != "" || p.Dir != "" {
		t.Errorf("broken = %+v, want only its name and %q", p, loadErr)
	}
	if p := s.Packs[0]; p.Version != "0.1.0" || p.Dir != filepath.Join(cfg.Graphs.Dir, "alpha") || p.Error != "" {
		t.Errorf("alpha = %+v", p)
	}
	if p := s.Packs[1]; p.Version != "0.2.0" || p.Error != "" {
		t.Errorf("beta = %+v", p)
	}
}

func TestStoreRolesAndRealms(t *testing.T) {
	cfg := storeConfig(t)
	s, err := Store(cfg)
	if err != nil {
		t.Fatal(err)
	}
	valid(t, schema.ContractGraphStore, s)
	wantRoles := []schema.GraphStoreRole{
		{Name: "builder", Agent: "scripted", Model: "none"},
		{Name: "planner", Agent: "claude", Model: "opus"},
		{Name: "reviewer", Agent: "opencode", Model: "qwen"},
	}
	if len(s.Roles) != len(wantRoles) {
		t.Fatalf("roles = %+v, want %+v", s.Roles, wantRoles)
	}
	for i, r := range wantRoles {
		if !reflect.DeepEqual(s.Roles[i], r) {
			t.Errorf("roles[%d] = %+v, want %+v", i, s.Roles[i], r)
		}
	}
	if len(s.Realms) != 2 {
		t.Fatalf("realms = %+v, want bare and lint-unit", s.Realms)
	}
	if r := s.Realms[0]; r.Name != "bare" || r.Version != "0.2.0" || r.Checks == nil || len(r.Checks) != 0 {
		t.Errorf("realms[0] = %+v, want bare 0.2.0 with an empty ladder", r)
	}
	if r := s.Realms[1]; r.Name != "lint-unit" || r.Version != "0.3.0" || strings.Join(r.Checks, ",") != "lint,unit" {
		t.Errorf("realms[1] = %+v, want lint-unit 0.3.0 with the ladder lint, unit", r)
	}
}

// Each pack that loads says who does each step of its graph, and where, as far as the config alone tells: a step that
// nobody gives an agent and a model is left out (ruling 33), and one that several endpoints serve has no place yet.
func TestStoreHasTheChoiceOfEachStep(t *testing.T) {
	cfg := storeConfig(t)
	step := func(id, role string) string {
		return "  - { id: " + id + ", kind: agent, role: " + role + ", prompt: p.md, repo: ., input: [rejection], output: ygg.implement/v1 }\n"
	}
	for name, nodes := range map[string]string{"alpha": step("plan", "planner"), "beta": step("plan", "planner") + step("build", "implementer") + step("look", "critic") + step("ask", "asker")} {
		text := "name: " + name + "\nversion: 0.1.0\nschema: 2\nnodes:\n" + nodes
		if err := os.WriteFile(filepath.Join(cfg.Graphs.Dir, name, "graph.yaml"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	model := func(as string) schema.EndpointModel {
		return schema.EndpointModel{As: as, Context: 32768, Output: 4096, Efforts: []string{"high"}}
	}
	cfg.Roles = map[string]schema.Role{"planner": {Agent: "claude-code", Model: "opus"}, "implementer": {Agent: "opencode", Model: "glimmer", Reasoning: "high"}, "asker": {Agent: "pi", Model: "both"}}
	cfg.Endpoints = map[string]schema.Endpoint{schema.EndpointClaude: {API: schema.APIAnthropic},
		"home": {API: schema.APIOpenAI, Models: map[string]schema.EndpointModel{"glimmer": model("glimmer-q8"), "both": model("both")}},
		"rack": {API: schema.APIOpenAI, Paid: true, Models: map[string]schema.EndpointModel{"qwen": model("qwen"), "both": model("both")}}}
	cfg.Replace = map[string]map[string]schema.Choice{"beta": {"planner": {Agent: "pi", Model: "qwen"}}}
	s, err := Store(cfg)
	if err != nil {
		t.Fatal(err)
	}
	valid(t, schema.ContractGraphStore, s)
	got := map[string]map[string]schema.StepChoice{}
	for _, p := range s.Packs {
		got[p.Name] = p.Steps
	}
	paid, free := true, false
	want := map[string]map[string]schema.StepChoice{
		"alpha": {"plan": {Agent: "claude-code", Model: "opus", Endpoint: "claude", EndpointModel: "opus", Paid: &free}},
		"beta": {"plan": {Agent: "pi", Model: "qwen", Effort: "high", Endpoint: "rack", EndpointModel: "qwen", Paid: &paid},
			"build": {Agent: "opencode", Model: "glimmer", Effort: "high", Endpoint: "home", EndpointModel: "glimmer-q8", Paid: &free},
			"ask":   {Agent: "pi", Model: "both"}},
		"broken": nil,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the steps are %+v, want %+v", got, want)
	}
}

func TestStoreWithoutSections(t *testing.T) {
	s, err := Store(&schema.Factory{})
	if err != nil {
		t.Fatal(err)
	}
	valid(t, schema.ContractGraphStore, s)
	raw, _ := json.Marshal(s)
	if strings.Contains(string(raw), "null") {
		t.Errorf("the store has a null: %s", raw)
	}
	if s.GraphsDir != "" || len(s.Packs) != 0 || len(s.Roles) != 0 || len(s.Realms) != 0 {
		t.Errorf("store = %+v, want it empty", s)
	}
}

func TestStoreFolderMissing(t *testing.T) {
	cfg := &schema.Factory{Graphs: &schema.Graphs{Dir: filepath.Join(t.TempDir(), "nowhere")}}
	if _, err := Store(cfg); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Store(a graphs.dir that does not exist) = %v, want fs.ErrNotExist", err)
	}
}

func TestStoreNameMismatch(t *testing.T) {
	cfg := storeConfig(t)
	graphs := cfg.Graphs.Dir
	if err := os.Rename(filepath.Join(graphs, "beta"), filepath.Join(graphs, "gamma")); err != nil {
		t.Fatal(err)
	}
	s, err := Store(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var got *schema.GraphStorePack
	for i := range s.Packs {
		if s.Packs[i].Name == "gamma" {
			got = &s.Packs[i]
		}
	}
	dir := filepath.Join(graphs, "gamma")
	want := dir + " holds the graph beta, so --graph gamma can't find it"
	if got == nil || got.Error != want || got.Version != "" || got.Dir != "" {
		t.Errorf("gamma = %+v, want only its name and %q", got, want)
	}
}

// A realm that does not load, or carries another name than its folder, is not in the list, and is no error.
func TestStoreRealmsLeftOut(t *testing.T) {
	cfg := storeConfig(t)
	realms := cfg.Realms.Dir
	for name, pack := range map[string]string{
		"broken": "name: broken\nversion: 0.1.0\nsurprise: yes\n",
		"other":  "name: another\nversion: 0.1.0\n",
	} {
		if err := os.MkdirAll(filepath.Join(realms, name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(realms, name, "pack.yaml"), []byte(pack), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Store(cfg)
	if err != nil {
		t.Fatalf("Store = %v, want no error", err)
	}
	var names []string
	for _, r := range s.Realms {
		names = append(names, r.Name)
	}
	if got := strings.Join(names, ","); got != "bare,lint-unit" {
		t.Errorf("realms = %s, want bare,lint-unit", got)
	}
}

func TestStoreRealmsFolderMissing(t *testing.T) {
	cfg := &schema.Factory{Realms: &schema.Realms{Dir: filepath.Join(t.TempDir(), "nowhere")}}
	if _, err := Store(cfg); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Store(a realms.dir that does not exist) = %v, want fs.ErrNotExist", err)
	}
}

// The store carries the contract's words, and each role carries what factory.yaml sets for it and nothing else.
func TestStoreHoldsTheWordsAndTheRoles(t *testing.T) {
	cfg := storeConfig(t)
	cfg.Roles = map[string]schema.Role{
		"plain": {Agent: "claude", Model: "opus"},
		"full":  {Agent: "opencode", Model: "qwen", Reasoning: "medium", Inactivity: "10m"},
		"some":  {Agent: "opencode", Model: "qwen", Reasoning: "off"},
	}
	s, err := Store(cfg)
	if err != nil {
		t.Fatal(err)
	}
	valid(t, schema.ContractGraphStore, s)
	want := []schema.GraphStoreRole{
		{Name: "full", Agent: "opencode", Model: "qwen", Reasoning: "medium", Inactivity: "10m"},
		{Name: "plain", Agent: "claude", Model: "opus"},
		{Name: "some", Agent: "opencode", Model: "qwen", Reasoning: "off"},
	}
	if !reflect.DeepEqual(s.Roles, want) {
		t.Errorf("roles = %+v, want %+v", s.Roles, want)
	}
	if !reflect.DeepEqual(s.About, schema.About()) {
		t.Errorf("about = %+v, want what schema.About gives", s.About)
	}
	if len(s.About.Kinds) == 0 || len(s.About.Fields) == 0 || len(s.About.Sources) == 0 || len(s.About.Contracts) == 0 {
		t.Errorf("about has an empty map: %+v", s.About)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Roles []map[string]any }
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"reasoning", "images", "inactivity"} {
		if _, ok := doc.Roles[1][key]; ok {
			t.Errorf("the role with nothing set carries %q", key)
		}
	}
	if _, ok := doc.Roles[2]["images"]; ok {
		t.Error("images: false is written, it should read as unset")
	}
	// A factory with no section still says its words.
	empty, err := Store(&schema.Factory{})
	if err != nil {
		t.Fatal(err)
	}
	valid(t, schema.ContractGraphStore, empty)
	if !reflect.DeepEqual(empty.About, schema.About()) {
		t.Error("an empty factory's store has no words")
	}
}

func TestTheEditorShowsOptionsAsAMap(t *testing.T) {
	cfg := storeConfig(t)
	opts := map[string]any{"script": "replay.yaml"}
	cfg.Roles["builder"] = schema.Role{Agent: "scripted", Model: "none", Options: opts}
	s, err := Store(cfg)
	if err != nil {
		t.Fatal(err)
	}
	valid(t, schema.ContractGraphStore, s)
	for _, r := range s.Roles {
		switch r.Name {
		case "builder":
			if !reflect.DeepEqual(r.Options, opts) {
				t.Errorf("builder options = %v, want %v", r.Options, opts)
			}
		default:
			if r.Options != nil {
				t.Errorf("%s options = %v, want none", r.Name, r.Options)
			}
		}
	}
}
