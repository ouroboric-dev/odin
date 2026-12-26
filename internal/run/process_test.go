package run

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// flowGraph is the toy graph as a graph part of the library flow: its build node is a use of the step parts/build,
// and two graph parameters reach the step's parameters.
const flowGraph = `name: toy
version: 1.0.0
schema: 3
serves: [toy]
params:
  turns: { kind: count, default: TURNS, min: 1, max: 9, sets: build.turns }
  limit: { kind: duration, default: 30m, sets: build.limit }
nodes:
  - { id: design, kind: agent, role: planner, prompt: prompts/design.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }
  - { id: design-gate, kind: gate, gate: design }
  - { id: spec, kind: agent, role: planner, prompt: prompts/spec.md, repo: repos/app, input: [rejection], output: ygg.implement/v1 }
  - { id: spec-gate, kind: gate, gate: spec }
  - { id: plan, kind: agent, role: planner, prompt: prompts/plan.md, repo: repos/app, input: [rejection, refusal], output: ygg.plan/v1 }
  - { id: dor, kind: exec, run: [test, -s, plan.md], repo: repos/app }
  - { id: plan-gate, kind: gate, gate: plan, reruns: plan }
  - { id: build, step: parts/build, repo: repos/app }
  - { id: check, kind: exec, run: [grep, -q, done, build.txt], repo: repos/app }
  - { id: feature-gate, kind: gate, gate: feature }
  - { id: merge-gate, kind: gate, gate: merge }
  - { id: merge, kind: merge, repo: repos/app, checks: [unit] }
  - { id: pointer-gate, kind: gate, gate: pointer }
  - { id: pointer, kind: pointer, repo: repos/app, checks: [unit], acceptance: [e2e] }
`

const buildStep = `name: build
version: 1.0.0
role: implementer
prompt: prompt.md
input: [rejection, refusal]
output: ygg.implement/v1
params:
  turns: { kind: count, default: 3, min: 1, max: 20, sets: max_turns }
  limit: { kind: duration, default: 10m, sets: timeout }
`

// lgit runs git in dir with an identity of its own and no global config, as a person runs it in a library.
func lgit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return gitOut(t, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
}

func putFile(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// flowFiles writes the library flow's files into dir, with the graph parameter turns defaulting to turns.
func flowFiles(t *testing.T, dir, turns string) {
	t.Helper()
	putFile(t, dir, "library.yaml", "name: flow\nlevels: [graphs]\n")
	putFile(t, dir, "graphs/toy/graph.yaml", strings.Replace(flowGraph, "TURNS", turns, 1))
	for _, p := range []string{"design", "spec", "plan"} {
		b, err := os.ReadFile(filepath.Join(toy(t), "prompts", p+".md"))
		if err != nil {
			t.Fatal(err)
		}
		putFile(t, dir, "graphs/toy/prompts/"+p+".md", string(b))
	}
}

// libraryPair makes the fixture libraries in git repos of their own, each with one commit: flow, which holds the
// graph toy, and parts, which holds the step build.
func libraryPair(t *testing.T) (flow, parts string) {
	t.Helper()
	flow, parts = filepath.Join(t.TempDir(), "flow"), filepath.Join(t.TempDir(), "parts")
	for _, d := range []string{flow, parts} {
		lgit(t, filepath.Dir(d), "init", "-q", d)
	}
	flowFiles(t, flow, "5")
	putFile(t, parts, "library.yaml", "name: parts\nlevels: [steps]\n")
	putFile(t, parts, "steps/build/step.yaml", buildStep)
	putFile(t, parts, "steps/build/prompt.md", "Write build.\n")
	for _, d := range []string{flow, parts} {
		lgit(t, d, "add", "-A")
		lgit(t, d, "commit", "-q", "-m", "the library")
	}
	return flow, parts
}

// libraryConfig writes a factory.yaml with the toy realm in a realm and graph store, and the two libraries.
func libraryConfig(t *testing.T, flow, parts string) string {
	t.Helper()
	store, _ := realmStore(t, map[string]string{"toy": "0.3.0"})
	return writeConfig(t, t.TempDir(), scriptedRoles+fullCaps+"realms:\n  dir: "+store+"\ngraphs:\n  dir: "+store+"\n"+
		"libraries:\n  flow: { dir: "+flow+" }\n  parts: { dir: "+parts+" }\n")
}

// libraryProject is a project whose leaf repos/app pins the toy realm, and which pins no graph.
func libraryProject(t *testing.T) string {
	t.Helper()
	return treetest.Build(t, pinned("", "", map[string]treetest.Pin{"repos/app": {Realm: "toy", Version: "0.3.0"}}))
}

func readProcess(t *testing.T, r *Run) (schema.Process, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.Dir, "process", "process.json"))
	if err != nil {
		t.Fatal(err)
	}
	var p schema.Process
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	return p, raw
}

func nodeOf(t *testing.T, r *Run, id string) schema.Node {
	t.Helper()
	for _, n := range r.Setup.Graph.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("the run's graph has no node %s", id)
	return schema.Node{}
}

func runFolders(t *testing.T, project string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(project, ".factory", "runs"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func hexSum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// serial: changes the process folder.
func TestGraphNamesAPackALibraryGraphOrAFolder(t *testing.T) {
	flow, parts := libraryPair(t)
	cfg := libraryConfig(t, flow, parts)
	parsed, err := schema.ParseFactory(cfg, mustRead(t, cfg), adapters.All)
	if err != nil {
		t.Fatal(err)
	}
	for ref, want := range map[string]bool{
		"flow/toy": true, "parts/build": true,
		"toy": false, "./flow/toy": false, "other/toy": false, "/flow/toy": false, "flow/toy/x": false, "flow/Toy": false,
		"flow-/toy": false, "flow": false,
	} {
		if got := LibraryGraph(ref, parsed); got != want {
			t.Errorf("LibraryGraph(%q) = %v, want %v", ref, got, want)
		}
	}

	// A library graph runs from its process pack.
	project := libraryProject(t)
	r, err := Start(ctx, Options{Project: project, Config: cfg, Graph: "flow/toy"})
	if err != nil {
		t.Fatalf("Start(flow/toy) = %v", err)
	}
	if r.State.GraphDir != filepath.Join(r.Dir, "process") || r.State.ProcessSHA256 == "" || r.State.Fingerprint == "" {
		t.Errorf("a library run: graph_dir %s, process_sha256 %q, fingerprint %q", r.State.GraphDir, r.State.ProcessSHA256, r.State.Fingerprint)
	}
	r.Close()

	// A name of the graph store is a pack, as before, and its run.json has neither field of a library run.
	legacy := treetest.Build(t, pinned("", "", map[string]treetest.Pin{"repos/app": {Realm: "toy", Version: "0.3.0"}}))
	r, err = Start(ctx, Options{Project: legacy, Config: cfg, Graph: "toy"})
	if err != nil {
		t.Fatalf("Start(toy) = %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(r.Dir, "run.json"))
	if strings.Contains(r.State.GraphDir, ".factory") || strings.Contains(string(raw), "process_sha256") || strings.Contains(string(raw), `"fingerprint"`) {
		t.Errorf("a pack run: graph_dir %s, run.json:\n%s", r.State.GraphDir, raw)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "process")); err == nil {
		t.Error("a pack run wrote a process pack")
	}
	r.Close()

	// --set and --library belong to a library graph; a pack run refuses them rather than drop them.
	for name, o := range map[string]Options{
		"--set":     {Set: []string{"turns=3"}},
		"--library": {Libraries: map[string]string{"flow": flow}},
	} {
		o.Project, o.Config, o.Graph = treetest.Project(t, "repos/app"), cfg, "toy"
		if _, err := Start(ctx, o); err == nil || !strings.Contains(err.Error(), name+" applies to a library graph") {
			t.Errorf("a pack run with %s: Start() = %v", name, err)
		}
	}

	// The key under libraries must be the library's own name.
	swapped := libraryConfig(t, parts, flow)
	if _, err := Start(ctx, Options{Project: libraryProject(t), Config: swapped, Graph: "flow/toy"}); err == nil ||
		!strings.Contains(err.Error(), "library flow") || !strings.Contains(err.Error(), "names the library parts") {
		t.Errorf("a library under another library's key: Start() = %v", err)
	}

	// ./ forces a path: a pack in the folder flow/toy of the working folder. Last, since the folder changes.
	work := t.TempDir()
	if err := os.CopyFS(filepath.Join(work, "flow", "toy"), os.DirFS(toy(t))); err != nil {
		t.Fatal(err)
	}
	t.Chdir(work)
	s, err := Prepare(ctx, Options{Project: treetest.Project(t, "repos/app"), Config: cfg, Graph: "./flow/toy"})
	if err != nil {
		t.Fatalf("Prepare(./flow/toy) = %v", err)
	}
	if s.GraphPack.Dir != filepath.Join(work, "flow", "toy") {
		t.Errorf("./flow/toy loaded %s", s.GraphPack.Dir)
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestALibraryRunWritesAndRunsItsProcessPack(t *testing.T) {
	t.Parallel()
	flow, parts := libraryPair(t)
	project := libraryProject(t)
	r, err := Start(ctx, Options{Project: project, Config: libraryConfig(t, flow, parts), Graph: "flow/toy"})
	if err != nil {
		t.Fatalf("Start() = %v", err)
	}
	defer r.Close()
	pack := filepath.Join(r.Dir, "process")
	p, err := schema.LoadPack(pack)
	if err != nil {
		t.Fatalf("pack.yaml: %v", err)
	}
	if p.Name != "toy" || p.Version != "1.0.0" || p.Graph != "graph.yaml" || p.DesignInput {
		t.Errorf("pack.yaml = %+v", p)
	}
	flat := mustRead(t, filepath.Join(pack, "graph.yaml"))
	for file, want := range map[string]string{
		"parts/parts/steps/build/prompt.md":       "Write build.\n",
		"parts/flow/graphs/toy/prompts/design.md": string(mustRead(t, filepath.Join(toy(t), "prompts", "design.md"))),
	} {
		if got := string(mustRead(t, filepath.Join(pack, file))); got != want {
			t.Errorf("%s = %q, want %q", file, got, want)
		}
	}
	rec, raw := readProcess(t, r)
	if rec.Schema != "ygg.process/v1" || rec.Graph != "flow/toy" || rec.Version != "1.0.0" || rec.Local {
		t.Errorf("process.json: schema %s graph %s version %s local %v", rec.Schema, rec.Graph, rec.Version, rec.Local)
	}
	if rec.FlatSHA256 != hexSum(flat) {
		t.Errorf("flat_sha256 %s is not the hash of graph.yaml", rec.FlatSHA256)
	}
	if rec.SkillsSHA256 == "" || rec.SkillsSHA256 != r.State.Skills.Hash {
		t.Errorf("skills_sha256 %q, the run's skills record %q", rec.SkillsSHA256, r.State.Skills.Hash)
	}
	if err := rec.Check(); err != nil || rec.Fingerprint != schema.ProcessFingerprint(rec) {
		t.Errorf("process.json's fingerprint: %v", err)
	}
	if r.State.ProcessSHA256 != hexSum(raw) || r.State.Fingerprint != rec.Fingerprint {
		t.Errorf("run.json: process_sha256 %s fingerprint %s; process.json hashes %s, fingerprint %s", r.State.ProcessSHA256, r.State.Fingerprint, hexSum(raw), rec.Fingerprint)
	}
	// Prepare ran on the pack: the graph is the flat one, read from the run's folder, and the run reads its prompts.
	if r.Setup.GraphPack.Dir != pack || r.State.GraphDir != pack || r.State.Graph != "toy" || r.State.GraphVersion != "1.0.0" {
		t.Errorf("graph pack %s, run.json graph %s %s at %s", r.Setup.GraphPack.Dir, r.State.Graph, r.State.GraphVersion, r.State.GraphDir)
	}
	if b := nodeOf(t, r, "build"); b.Prompt != "parts/parts/steps/build/prompt.md" || b.MaxTurns != 5 || time.Duration(b.Timeout) != 30*time.Minute {
		t.Errorf("node build = prompt %s, max_turns %d, timeout %v", b.Prompt, b.MaxTurns, b.Timeout)
	}
	if got, err := r.ReadPrompt("", "parts/parts/steps/build/prompt.md"); err != nil || string(got) != "Write build.\n" {
		t.Errorf("ReadPrompt(build) = %q, %v", got, err)
	}
	if r.State.PromptSHA256["parts/flow/graphs/toy/prompts/design.md"] == "" {
		t.Errorf("run.json keeps no hash of the design prompt: %v", r.State.PromptSHA256)
	}
}

func TestTheFirstLibraryRunPinsInOneCommitOrNotAtAll(t *testing.T) {
	t.Parallel()
	flow, parts := libraryPair(t)
	cfg := libraryConfig(t, flow, parts)
	flowHead, partsHead := lgit(t, flow, "rev-parse", "HEAD"), lgit(t, parts, "rev-parse", "HEAD")

	project := libraryProject(t)
	before := gitOut(t, project, "rev-list", "--count", "HEAD")
	r, err := Start(ctx, Options{Project: project, Config: cfg, Graph: "flow/toy"})
	if err != nil {
		t.Fatalf("Start() = %v", err)
	}
	r.Close()
	u, err := schema.LoadUmbrella(project)
	if err != nil || u.Libraries["flow"] != flowHead || u.Libraries["parts"] != partsHead || len(u.Libraries) != 2 || u.Graph != "" {
		t.Fatalf("umbrella.yaml = %+v, %v", u, err)
	}
	want := "Pin the libraries flow " + flowHead[:12] + ", parts " + partsHead[:12]
	if msg := gitOut(t, project, "log", "-1", "--format=%s"); msg != want {
		t.Errorf("the pin's commit says %q, want %q", msg, want)
	}
	if n := gitOut(t, project, "rev-list", "--count", "HEAD"); n != incr(before) {
		t.Errorf("the project has %s commits, had %s: the pin is not one commit", n, before)
	}
	if st := gitOut(t, project, "status", "--porcelain", "--", "umbrella.yaml"); st != "" {
		t.Errorf("umbrella.yaml is left uncommitted: %q", st)
	}
	// The next run reads the pins and pins nothing.
	r, err = Start(ctx, Options{Project: project, Config: cfg, Graph: "flow/toy"})
	if err != nil {
		t.Fatalf("a second Start() = %v", err)
	}
	r.Close()
	if n := gitOut(t, project, "rev-list", "--count", "HEAD"); n != incr(before) {
		t.Errorf("the second run committed: %s commits", n)
	}

	// umbrella.yaml with changes: refused before any session, and the run folder is gone.
	dirty := libraryProject(t)
	f, err := os.OpenFile(filepath.Join(dirty, "umbrella.yaml"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("# the operator's own edit\n")
	f.Close()
	head := gitOut(t, dirty, "rev-parse", "HEAD")
	_, err = Start(ctx, Options{Project: dirty, Config: cfg, Graph: "flow/toy"})
	if err == nil || !strings.Contains(err.Error(), "has changes that are not committed, so the run can't pin the libraries flow "+flowHead[:12]+", parts "+partsHead[:12]) {
		t.Errorf("Start() with umbrella.yaml changed = %v", err)
	} else if strings.Contains(err.Error(), "<nil>") {
		t.Errorf("the refusal ends in a nil error: %v", err)
	}
	if got := runFolders(t, dirty); len(got) != 0 {
		t.Errorf("the refused run left %v", got)
	}
	if gitOut(t, dirty, "rev-parse", "HEAD") != head || !strings.Contains(string(mustRead(t, filepath.Join(dirty, "umbrella.yaml"))), "the operator's own edit") {
		t.Error("the refused run changed the project")
	}

	// A project that pins a graph pack refuses a library run, naming the pin.
	byGraph := treetest.Build(t, pinned("toy", "0.3.0", map[string]treetest.Pin{"repos/app": {Realm: "toy", Version: "0.3.0"}}))
	_, err = Start(ctx, Options{Project: byGraph, Config: cfg, Graph: "flow/toy"})
	if err == nil || !strings.Contains(err.Error(), "pins the graph toy 0.3.0") {
		t.Errorf("Start() in a project that pins a graph = %v", err)
	}
	if got := runFolders(t, byGraph); len(got) != 0 {
		t.Errorf("the refused run left %v", got)
	}
	// And the reverse: a project that pins libraries refuses a graph pack, naming the pins.
	_, err = Start(ctx, Options{Project: project, Config: cfg, Graph: "toy"})
	if err == nil || !strings.Contains(err.Error(), "pins the libraries flow "+flowHead[:12]+", parts "+partsHead[:12]) {
		t.Errorf("Start(toy) in a project that pins libraries = %v", err)
	}
}

// incr is a count that git printed, plus one.
func incr(n string) string {
	i, _ := strconv.Atoi(n)
	return strconv.Itoa(i + 1)
}

func TestALibraryRunReadsThePinnedCommit(t *testing.T) {
	t.Parallel()
	flow, parts := libraryPair(t)
	cfg := libraryConfig(t, flow, parts)
	first := lgit(t, flow, "rev-parse", "HEAD")
	project := libraryProject(t)
	r, err := Start(ctx, Options{Project: project, Config: cfg, Graph: "flow/toy"})
	if err != nil {
		t.Fatalf("Start() = %v", err)
	}
	r.Close()
	// flow moves on: its HEAD holds 7 turns, and its working tree 8, uncommitted.
	flowFiles(t, flow, "7")
	lgit(t, flow, "commit", "-q", "-am", "seven turns")
	second := lgit(t, flow, "rev-parse", "HEAD")
	flowFiles(t, flow, "8")

	r, err = Start(ctx, Options{Project: project, Config: cfg, Graph: "flow/toy"})
	if err != nil {
		t.Fatalf("Start() at the pin = %v", err)
	}
	if b := nodeOf(t, r, "build"); b.MaxTurns != 5 {
		t.Errorf("the run read build with %d turns, want the pinned commit's 5", b.MaxTurns)
	}
	rec, _ := readProcess(t, r)
	for _, part := range rec.Parts {
		if strings.HasPrefix(part.Ref, "flow/") && part.Commit != first {
			t.Errorf("part %s at %s, want the pin %s", part.Ref, part.Commit, first)
		}
	}
	if len(r.Notes) != 0 {
		t.Errorf("a run at the pin notes %v", r.Notes)
	}
	r.Close()

	// A project that pins nothing reads HEAD, not the working tree, and says so on one line.
	fresh := libraryProject(t)
	r, err = Start(ctx, Options{Project: fresh, Config: cfg, Graph: "flow/toy"})
	if err != nil {
		t.Fatalf("Start() at HEAD = %v", err)
	}
	if b := nodeOf(t, r, "build"); b.MaxTurns != 7 {
		t.Errorf("the run read build with %d turns, want HEAD's 7", b.MaxTurns)
	}
	if len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "library flow") || !strings.Contains(r.Notes[0], second[:12]) ||
		!strings.Contains(r.Notes[0], "graphs/toy/graph.yaml") || strings.Contains(r.Notes[0], "\n") {
		t.Errorf("notes = %q, want one line on flow's changes", r.Notes)
	}
	r.Close()

	// A pin the library does not hold is refused, and leaves no run.
	missing := strings.Repeat("ab", 20)
	u, err := schema.LoadUmbrella(project)
	if err != nil {
		t.Fatal(err)
	}
	u.Libraries["flow"] = missing
	if err := u.Save(project); err != nil {
		t.Fatal(err)
	}
	lgit(t, project, "commit", "-q", "-am", "a pin to nowhere")
	runs := runFolders(t, project)
	if _, err := Start(ctx, Options{Project: project, Config: cfg, Graph: "flow/toy"}); err == nil || !strings.Contains(err.Error(), "does not hold the commit "+missing) {
		t.Errorf("Start() with a pin flow lacks = %v", err)
	}
	if got := runFolders(t, project); len(got) != len(runs) {
		t.Errorf("the refused run left a folder: %v", got)
	}
}

func TestALocalLibraryPinsNothingAndSaysSo(t *testing.T) {
	t.Parallel()
	flow, parts := libraryPair(t)
	cfg := libraryConfig(t, flow, parts)
	// The local copy is a plain folder, not a repo, with 8 turns.
	local := filepath.Join(t.TempDir(), "flow-copy")
	flowFiles(t, local, "8")
	project := libraryProject(t)
	r, err := Start(ctx, Options{Project: project, Config: cfg, Graph: "flow/toy", Libraries: map[string]string{"flow": local}})
	if err != nil {
		t.Fatalf("Start() = %v", err)
	}
	defer r.Close()
	if b := nodeOf(t, r, "build"); b.MaxTurns != 8 {
		t.Errorf("build has %d turns, want the folder's 8", b.MaxTurns)
	}
	rec, _ := readProcess(t, r)
	if !rec.Local {
		t.Error("process.json says local: false")
	}
	for _, part := range rec.Parts {
		if lib, _, _ := strings.Cut(part.Ref, "/"); (lib == "flow") != (part.Commit == "") {
			t.Errorf("part %s has commit %q", part.Ref, part.Commit)
		}
	}
	u, err := schema.LoadUmbrella(project)
	if err != nil {
		t.Fatal(err)
	}
	if _, pinned := u.Libraries["flow"]; pinned || u.Libraries["parts"] != lgit(t, parts, "rev-parse", "HEAD") {
		t.Errorf("umbrella.yaml libraries = %v, want parts alone", u.Libraries)
	}
	if msg := gitOut(t, project, "log", "-1", "--format=%s"); !strings.HasPrefix(msg, "Pin the libraries parts ") || strings.Contains(msg, "flow") {
		t.Errorf("the pin's commit says %q", msg)
	}

	// --library names a library of factory.yaml.
	if _, err := Start(ctx, Options{Project: libraryProject(t), Config: cfg, Graph: "flow/toy", Libraries: map[string]string{"mine": local}}); err == nil ||
		!strings.Contains(err.Error(), "--library mine") || !strings.Contains(err.Error(), "flow, parts") {
		t.Errorf("--library mine = %v", err)
	}
}

func TestAResumeReadsItsProcessPackNotTheLibrary(t *testing.T) {
	t.Parallel()
	flow, parts := libraryPair(t)
	project := libraryProject(t)
	r, err := Start(ctx, Options{Project: project, Config: libraryConfig(t, flow, parts), Graph: "flow/toy", Set: []string{"turns=6"}})
	if err != nil {
		t.Fatalf("Start() = %v", err)
	}
	id, sha, fp := r.State.ID, r.State.ProcessSHA256, r.State.Fingerprint
	r.Close()
	// The libraries move on and then go: a resume reads neither.
	flowFiles(t, flow, "2")
	lgit(t, flow, "commit", "-q", "-am", "two turns")
	for _, d := range []string{flow, parts} {
		if err := os.Rename(d, d+"-gone"); err != nil {
			t.Fatal(err)
		}
	}
	r, err = Open(ctx, project, id, "")
	if err != nil {
		t.Fatalf("Open() = %v", err)
	}
	defer r.Close()
	if r.State.ProcessSHA256 != sha || r.State.Fingerprint != fp || sha == "" || fp == "" {
		t.Errorf("run.json read back: process_sha256 %q fingerprint %q, want %q %q", r.State.ProcessSHA256, r.State.Fingerprint, sha, fp)
	}
	if b := nodeOf(t, r, "build"); b.MaxTurns != 6 {
		t.Errorf("the resume's build has %d turns, want the run's 6", b.MaxTurns)
	}
	if r.Setup.GraphPack.Dir != filepath.Join(Dir(project, id), "process") {
		t.Errorf("the resume read the graph from %s", r.Setup.GraphPack.Dir)
	}
}

func TestAResumeRefusesAChangedProcessPack(t *testing.T) {
	t.Parallel()
	flow, parts := libraryPair(t)
	project := libraryProject(t)
	r, err := Start(ctx, Options{Project: project, Config: libraryConfig(t, flow, parts), Graph: "flow/toy"})
	if err != nil {
		t.Fatalf("Start() = %v", err)
	}
	id := r.State.ID
	r.Close()
	pack := filepath.Join(Dir(project, id), "process")
	record := filepath.Join(pack, "process.json")
	orig := mustRead(t, record)
	if err := os.WriteFile(record, append(orig, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, project, id, ""); err == nil || !strings.Contains(err.Error(), "the process pack changed since the run started") {
		t.Errorf("Open() after process.json changed = %v", err)
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, project, id, ""); err == nil || !strings.Contains(err.Error(), "process.json") {
		t.Errorf("Open() with process.json gone = %v", err)
	}
	if err := os.WriteFile(record, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	r, err = Open(ctx, project, id, "")
	if err != nil {
		t.Fatalf("Open() with the pack put back = %v", err)
	}
	r.Close()
	// A prompt of the pack is part of the pack's hash.
	if err := os.WriteFile(filepath.Join(pack, "parts/parts/steps/build/prompt.md"), []byte("Write something else.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, project, id, ""); err == nil || !strings.Contains(err.Error(), "the graph toy changed since the run started") {
		t.Errorf("Open() after a prompt of the pack changed = %v", err)
	}
}

func TestSetValuesAreParsedByKind(t *testing.T) {
	t.Parallel()
	flow, parts := libraryPair(t)
	cfg := libraryConfig(t, flow, parts)
	project := libraryProject(t)
	r, err := Start(ctx, Options{Project: project, Config: cfg, Graph: "flow/toy", Set: []string{" turns = 7 ", "limit=45m"}})
	if err != nil {
		t.Fatalf("Start() = %v", err)
	}
	if b := nodeOf(t, r, "build"); b.MaxTurns != 7 || time.Duration(b.Timeout) != 45*time.Minute {
		t.Errorf("build: max_turns %d, timeout %v", b.MaxTurns, b.Timeout)
	}
	rec, _ := readProcess(t, r)
	var got []string
	for _, p := range rec.Params {
		if p.Path == "turns" || p.Path == "limit" {
			v, _ := json.Marshal(p.Value)
			got = append(got, p.Path+"="+string(v)+"@"+p.Layer)
		}
	}
	if strings.Join(got, " ") != `limit="45m"@run turns=7@run` {
		t.Errorf("process.json params = %v", got)
	}
	r.Close()
	for _, c := range []struct {
		set  []string
		want string
	}{
		{[]string{"turns=x"}, "x is not a whole number"},
		{[]string{"turns=99"}, "99 is outside 1 to 9"},
		{[]string{"limit=soon"}, `"soon" is not a duration`},
		{[]string{"turns=3", " turns=4"}, "--set turns is given twice"},
		{[]string{"turns"}, `--set "turns" is not <name>=<value>`},
		{[]string{"=3"}, `--set "=3" is not <name>=<value>`},
		{[]string{"nope=1"}, "declares no parameter nope"},
	} {
		dir := libraryProject(t)
		_, err := Start(ctx, Options{Project: dir, Config: cfg, Graph: "flow/toy", Set: c.set})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("--set %q: Start() = %v, want %q", c.set, err, c.want)
		}
		if got := runFolders(t, dir); len(got) != 0 {
			t.Errorf("--set %q left %v", c.set, got)
		}
	}
}

// A factory.yaml that cannot be read is refused for what it is, with --set or --library given or not: the words of
// the config error, never a word about library graphs.
func TestAnUnreadableConfigIsRefusedForWhatItIs(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "factory.yaml")
	project := treetest.Project(t, "repos/app")
	_, want := Start(ctx, Options{Project: project, Config: missing, Graph: "flow/toy"})
	if want == nil || !strings.Contains(want.Error(), "no such file") {
		t.Fatalf("Start() with no factory.yaml = %v", want)
	}
	for name, o := range map[string]Options{
		"--set":     {Set: []string{"turns=3"}},
		"--library": {Libraries: map[string]string{"flow": t.TempDir()}},
	} {
		o.Project, o.Config, o.Graph = project, missing, "flow/toy"
		if _, err := Start(ctx, o); err == nil || err.Error() != want.Error() {
			t.Errorf("%s with no factory.yaml: Start() = %v, want %v", name, err, want)
		}
	}
}

// A library of factory.yaml is the top of a git work tree (spec §3.9, ruling P18): a plain folder, or a folder inside
// a larger repo, is refused when the graph reaches it, and no run is left.
func TestALibraryFolderIsTheTopOfAGitWorkTree(t *testing.T) {
	t.Parallel()
	_, parts := libraryPair(t)
	plain := filepath.Join(t.TempDir(), "flow")
	flowFiles(t, plain, "5")
	repo := filepath.Join(t.TempDir(), "repo")
	lgit(t, filepath.Dir(repo), "init", "-q", repo)
	sub := filepath.Join(repo, "libs", "flow")
	flowFiles(t, sub, "5")
	lgit(t, repo, "add", "-A")
	lgit(t, repo, "commit", "-q", "-m", "a repo that holds a library in a folder")
	for dir, want := range map[string]string{
		plain: "library " + plain + " is not a git work tree",
		sub:   "library " + sub + " is not the top of a git work tree",
	} {
		project := libraryProject(t)
		_, err := Start(ctx, Options{Project: project, Config: libraryConfig(t, dir, parts), Graph: "flow/toy"})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("flow at %s: Start() = %v, want %q", dir, err, want)
		}
		if got := runFolders(t, project); len(got) != 0 {
			t.Errorf("flow at %s: the refused run left %v", dir, got)
		}
	}
}

func TestALibraryRunTakesAnID(t *testing.T) {
	t.Parallel()
	const id = "20261226-090000-a1b2c3"
	flow, parts := libraryPair(t)
	project := libraryProject(t)
	o := Options{Project: project, Config: libraryConfig(t, flow, parts), Graph: "flow/toy", ID: id}
	r, err := Start(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	if r.State.ID != id || r.Dir != Dir(r.Project, id) {
		t.Errorf("the run is %s in %s", r.State.ID, r.Dir)
	}
	before := mustRead(t, filepath.Join(r.Dir, "run.json"))
	if r, err := Start(t.Context(), o); err == nil {
		r.Close()
		t.Fatal("a second run of one id started")
	} else if !strings.Contains(err.Error(), "is there already") {
		t.Errorf("Start() = %v", err)
	}
	if string(mustRead(t, filepath.Join(r.Dir, "run.json"))) != string(before) {
		t.Error("the records that were there are changed")
	}
}
