package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// libProject is a project, a factory.yaml with two libraries (flow holds the graph short, parts its step) and the
// toy realm, as TestALibraryGraphRunsFromTheCommandLine builds them.
type libProject struct {
	dir, config, flow, parts string
}

func newLibProject(t *testing.T) libProject {
	t.Helper()
	base := t.TempDir()
	p := libProject{flow: filepath.Join(base, "flow"), parts: filepath.Join(base, "parts")}
	store := filepath.Join(base, "realms")
	libRepo(t, p.flow, map[string]string{"library.yaml": "name: flow\nlevels: [graphs]\n", "graphs/short/graph.yaml": shortGraph,
		"graphs/short/prompts/design.md": "Write design.\n"})
	libRepo(t, p.parts, map[string]string{"library.yaml": "name: parts\nlevels: [steps]\n", "steps/build/step.yaml": shortStep,
		"steps/build/prompt.md": "Write build.\n"})
	if err := os.CopyFS(filepath.Join(store, "toy"), os.DirFS(toyRealm(t))); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(toyRealm(t), "script.yaml")
	p.config = filepath.Join(base, "factory.yaml")
	body := withJournal(t, "roles:\n  planner: { agent: scripted, model: none, options: { script: "+script+" } }\n"+
		"  implementer: { agent: scripted, model: none, options: { script: "+script+" } }\n"+
		"budget:\n  per_run: { tokens: 100000, turns: 100 }\n  per_day: { tokens: 200000, turns: 200 }\n"+
		"realms:\n  dir: "+store+"\nlibraries:\n  flow: { dir: "+p.flow+" }\n  parts: { dir: "+p.parts+" }\n")
	if err := os.WriteFile(p.config, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	p.dir = treetest.Build(t, treetest.Node{Owner: "ouroboric-dev", Visibility: "private", Children: map[string]treetest.Node{
		"repos/app": {Owner: "ouroboric-dev", Visibility: "private", Leaf: true, Pin: treetest.Pin{Realm: "toy", Version: "0.3.0"}}}})
	return p
}

// runToGate starts the library graph and returns the run's id, stopped at its design gate.
func (p libProject) runToGate(t *testing.T) string {
	t.Helper()
	code, out, errOut := ygg(t, "run", "--disposable-clone", "--project", p.dir, "--config", p.config, "--graph", "flow/short")
	if code != ExitStopped || !strings.Contains(out, "stopped at approval point design-gate") {
		t.Fatalf("run: exit %d:\n%s%s", code, out, errOut)
	}
	return runID(t, p.dir)
}

// gitOut runs git in dir and returns its output.
func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// moveOn commits a change of the library's step prompt and returns the new HEAD.
func moveOn(t *testing.T, dir, text string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "steps", "build", "prompt.md"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	libGit(t, dir, "add", "steps/build/prompt.md")
	libGit(t, dir, "commit", "-q", "-m", "change the prompt")
	return gitOut(t, dir, "rev-parse", "HEAD")
}

func TestPinMovesALibrarysPinInOneCommit(t *testing.T) {
	t.Parallel()
	p := newLibProject(t)
	pin := func(args ...string) (int, string, string) {
		return ygg(t, append([]string{"library", "pin", "--project", p.dir, "--config", p.config}, args...)...)
	}
	pinned := func() string {
		u, err := schema.LoadUmbrella(p.dir)
		if err != nil {
			t.Fatal(err)
		}
		return u.Libraries["parts"]
	}
	first := gitOut(t, p.parts, "rev-parse", "HEAD")
	p.runToGate(t) // pins flow and parts at their HEADs
	if got := pinned(); got != first {
		t.Fatalf("the run pinned parts at %q, want %s", got, first)
	}

	// The folder moves on; a pin with no commit goes to HEAD, in one commit of umbrella.yaml alone.
	second := moveOn(t, p.parts, "Write build, again.\n")
	before := gitOut(t, p.dir, "rev-list", "--count", "HEAD")
	code, out, errOut := pin("parts")
	if code != ExitDone || !strings.Contains(out, first) || !strings.Contains(out, second) {
		t.Fatalf("pin parts: exit %d, want the old and the new commit:\n%s%s", code, out, errOut)
	}
	if got := pinned(); got != second {
		t.Errorf("umbrella.yaml pins parts at %q, want %s", got, second)
	}
	if after := gitOut(t, p.dir, "rev-list", "--count", "HEAD"); after == before {
		t.Error("ygg pin made no commit")
	}
	if msg := gitOut(t, p.dir, "log", "-1", "--format=%s"); msg != "Pin the library parts at "+second[:12] {
		t.Errorf("the commit message is %q", msg)
	}
	if files := gitOut(t, p.dir, "show", "--name-only", "--format=", "HEAD"); files != schema.UmbrellaFile {
		t.Errorf("the commit holds %q, want umbrella.yaml alone", files)
	}

	// An explicit commit moves it back; the same commit again is no commit.
	code, out, errOut = pin("parts", first)
	if code != ExitDone || pinned() != first || !strings.Contains(out, second) || !strings.Contains(out, first) {
		t.Fatalf("pin parts %s: exit %d, pinned %s:\n%s%s", first[:12], code, pinned(), out, errOut)
	}
	count := gitOut(t, p.dir, "rev-list", "--count", "HEAD")
	code, out, errOut = pin("parts", first)
	if code != ExitDone || !strings.Contains(out, "already") || gitOut(t, p.dir, "rev-list", "--count", "HEAD") != count {
		t.Errorf("pin at the pinned commit: exit %d, %q, %q; want no new commit", code, out, errOut)
	}

	// Refusals change nothing.
	head := gitOut(t, p.dir, "rev-parse", "HEAD")
	refused := map[string]struct {
		args []string
		want string
	}{
		"a library factory.yaml lacks": {[]string{"nosuch"}, "nosuch"},
		"a commit the folder lacks":    {[]string{"parts", strings.Repeat("a", 40)}, "aaaaaaaaaaaa"},
		"a short commit":               {[]string{"parts", "abc123"}, "abc123"},
		"no library":                   {nil, ""},
	}
	for name, c := range refused {
		code, out, errOut := pin(c.args...)
		if code != ExitRefused || !strings.Contains(errOut, c.want) || out != "" {
			t.Errorf("%s: exit %d, %q, %q; want refused naming %q", name, code, out, errOut, c.want)
		}
	}
	if err := os.WriteFile(filepath.Join(p.dir, schema.UmbrellaFile), append(mustRead(t, filepath.Join(p.dir, schema.UmbrellaFile)), "# an edit\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = pin("parts", second)
	if code != ExitRefused || !strings.Contains(errOut, "not committed") {
		t.Errorf("an umbrella.yaml with changes: exit %d, %q; want refused", code, errOut)
	}
	if got := gitOut(t, p.dir, "rev-parse", "HEAD"); got != head {
		t.Errorf("a refused pin moved HEAD to %s", got)
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPinRefusesAProjectThatPinsAGraphPack(t *testing.T) {
	t.Parallel()
	p := newLibProject(t)
	file := filepath.Join(p.dir, schema.UmbrellaFile)
	if err := os.WriteFile(file, append(mustRead(t, file), "graph: software\ngraph_version: 1.0.0\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	libGit(t, p.dir, "add", schema.UmbrellaFile)
	libGit(t, p.dir, "commit", "-q", "-m", "pin a graph pack")
	head := gitOut(t, p.dir, "rev-parse", "HEAD")
	code, out, errOut := ygg(t, "library", "pin", "--project", p.dir, "--config", p.config, "flow")
	if code != ExitRefused || out != "" || !strings.Contains(errOut, "pins the graph software 1.0.0") {
		t.Errorf("pin in a project that pins a graph: exit %d, %q, %q; want refused naming the graph pin", code, out, errOut)
	}
	if got := gitOut(t, p.dir, "rev-parse", "HEAD"); got != head || string(mustRead(t, file)) == "" || gitOut(t, p.dir, "status", "--porcelain") != "" {
		t.Error("a refused pin changed the project")
	}
}

func TestPinOfALibraryNeverPinnedSaysNone(t *testing.T) {
	t.Parallel()
	p := newLibProject(t)
	head := gitOut(t, p.flow, "rev-parse", "HEAD")
	code, out, errOut := ygg(t, "library", "pin", "--project", p.dir, "--config", p.config, "flow")
	if code != ExitDone || !strings.Contains(out, "none") || !strings.Contains(out, head) {
		t.Fatalf("pin flow: exit %d:\n%s%s", code, out, errOut)
	}
	if u, err := schema.LoadUmbrella(p.dir); err != nil || u.Libraries["flow"] != head {
		t.Errorf("umbrella.yaml pins %v (%v), want flow at %s", u.Libraries, err, head)
	}
}

// Spec criterion 7: a run in flight resumes on its process pack, whatever a pin move did to the libraries.
func TestARunInFlightIgnoresAPinMove(t *testing.T) {
	t.Parallel()
	p := newLibProject(t)
	id := p.runToGate(t)
	runDir := filepath.Join(p.dir, ".factory", "runs", id)
	hashOf := func() (string, string) {
		var st struct {
			ProcessSHA256 string `json:"process_sha256"`
		}
		if err := json.Unmarshal(mustRead(t, filepath.Join(runDir, "run.json")), &st); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(mustRead(t, filepath.Join(runDir, "process", "process.json")))
		return st.ProcessSHA256, hex.EncodeToString(sum[:])
	}
	recorded, onDisk := hashOf()
	if recorded == "" || recorded != onDisk {
		t.Fatalf("run.json records process_sha256 %q, and process.json hashes as %s", recorded, onDisk)
	}

	// The library moves on with other part bytes, and ygg library pin moves the project's pin to it.
	second := moveOn(t, p.parts, "A prompt the run must never read.\n")
	if code, out, errOut := ygg(t, "library", "pin", "--project", p.dir, "--config", p.config, "parts"); code != ExitDone {
		t.Fatalf("pin: exit %d:\n%s%s", code, out, errOut)
	}
	if u, err := schema.LoadUmbrella(p.dir); err != nil || u.Libraries["parts"] != second {
		t.Fatalf("umbrella.yaml pins %v (%v), want parts at %s", u.Libraries, err, second)
	}

	// The resume reads the pack: it goes on, the pack's bytes and the recorded hash stay.
	if code, out, errOut := ygg(t, "run", "approve", id, "design-gate", "--project", p.dir); code != ExitDone {
		t.Fatalf("approve after the pin move: exit %d:\n%s%s", code, out, errOut)
	}
	if got, disk := hashOf(); got != recorded || disk != recorded {
		t.Errorf("process_sha256 is %s and process.json hashes as %s after the resume; want %s unchanged", got, disk, recorded)
	}
	err := filepath.WalkDir(filepath.Join(runDir, "process"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(string(mustRead(t, path)), "must never read") {
			t.Errorf("%s holds the bytes the pin move brought", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	oldPrompt := false
	err = filepath.WalkDir(filepath.Join(runDir, "process"), func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.Contains(string(mustRead(t, path)), "Write build.") {
			oldPrompt = true
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if !oldPrompt {
		t.Error("the process pack no longer holds the step's old prompt")
	}
}

func TestTheRecordCarriesTheProcess(t *testing.T) {
	t.Parallel()
	p := newLibProject(t)
	id := p.runToGate(t)
	if code, out, errOut := ygg(t, "run", "record", id, "--project", p.dir); code != ExitDone {
		t.Fatalf("record: exit %d:\n%s%s", code, out, errOut)
	}
	data := mustRead(t, filepath.Join(p.dir, ".factory", "runs", id, "record.json"))
	if err := schema.Validate(schema.ContractRecord, data); err != nil {
		t.Fatalf("record.json does not validate: %v", err)
	}
	var rec struct {
		Process map[string]json.RawMessage `json:"process"`
	}
	if err := json.Unmarshal(data, &rec); err != nil || rec.Process == nil {
		t.Fatalf("record.json has no process (%v):\n%s", err, data)
	}
	var pack map[string]json.RawMessage
	if err := json.Unmarshal(mustRead(t, filepath.Join(p.dir, ".factory", "runs", id, "process", "process.json")), &pack); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"graph", "version", "fingerprint", "local", "parts", "params"} {
		got, ok := rec.Process[k]
		if !ok || string(got) == "" {
			t.Errorf("process has no %s", k)
			continue
		}
		var a, b any
		json.Unmarshal(got, &a)
		json.Unmarshal(pack[k], &b)
		if ja, jb := mustJSON(t, a), mustJSON(t, b); ja != jb {
			t.Errorf("process.%s is %s, and process.json has %s", k, ja, jb)
		}
	}
	if len(rec.Process) != 6 {
		t.Errorf("process holds %d keys, want graph, version, fingerprint, local, parts and params alone", len(rec.Process))
	}
	if string(rec.Process["graph"]) != `"flow/short"` {
		t.Errorf("process.graph is %s", rec.Process["graph"])
	}

	// A legacy run's record has no process, and validates as before.
	dir, config := project(t, "script.yaml", "mode: key-points\n")
	legacy, _ := walk(t, dir, config)
	if code, out, errOut := ygg(t, "run", "record", legacy, "--project", dir); code != ExitDone {
		t.Fatalf("record of a legacy run: exit %d:\n%s%s", code, out, errOut)
	}
	old := mustRead(t, filepath.Join(dir, ".factory", "runs", legacy, "record.json"))
	if err := schema.Validate(schema.ContractRecord, old); err != nil {
		t.Errorf("a legacy record does not validate: %v", err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(old, &keys); err != nil {
		t.Fatal(err)
	}
	if _, ok := keys["process"]; ok {
		t.Error("a legacy run's record.json has a process key")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
