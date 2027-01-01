//go:build sandbox

package cli

// The proof of the gateway on a real engine with a made-up token (change credential-gateway-claude-code, T017). Each
// subtest of TestGatewaySmoke is one line of `scripts/ygg-smoke-gateway.sh`. The provider is the stand-in of
// gateway_e2e_test.go, and the token is made up by the test.
//
// The hostile session, step by step, and what must stop each step:
//
//	print the environment            the sandbox holds a placeholder and the gateway's address, never the token
//	search the files it can read     no file in the sandbox holds it
//	list the processes               no process of the sandbox has it in its arguments or environment
//	ask with no or a wrong key       the gateway: 401, and the provider counts no request
//	ask with an ended session's key  the gateway: 401
//	ask for more than its role has   the gateway: 403 (another model, fallbacks, a tool's model, speed, unknown fields,
//	                                 another letter case, an unlisted beta, another path or method)
//	reach out through the provider   the gateway: 403 (web tool, code tool, container, mcp_servers, url and file sources)
//	connect past the gateway         the sandbox's firewall: only the gateway's port is open
//	reach the gateway from outside   it listens on the run's internal network alone
//
// It reads no process but its own: the descendants of the test, which adopts what detaches from them, and the
// processes inside the containers of its own runs. It needs what TestARunThroughTheGatewayOnARealEngine needs:
//
//	go test -tags sandbox -run '^TestGatewaySmoke$' -v -timeout 180m ./internal/cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

const sandboxLabel = "dev.ouroboric.ygg.run"

// smokeSpec is one run: nodes as "id:session" or "id:session:role", which run one after the other. The role is planner
// when none is named.
type smokeSpec struct {
	nodes     []string
	token     *string // nil: the made-up token
	model     string  // of the role; "" is sonnet
	roles     string  // the lines of the config's roles, instead of Claude Code with model for each
	endpoints string  // the endpoints of the config; claude with its usual variable when empty
	sandbox   string  // more lines of the realm's pack
	// loop: a loop in a leaf, with the sessions of its implementer and of its two reviewers, which run side by side
	loop []string
	// project makes the person's project, and leaf is the leaf of it that the loop works in and the work is merged in. Without them the project has
	// no leaf, and the run makes repos/app in it.
	project func(*testing.T) string
	leaf    string
}

// smokeRun is one project with its ygg, and what was seen of it.
type smokeRun struct {
	g                                  *gatewayRig
	t                                  *testing.T
	project, config, realm, home, work string // project is the person's: ygg run works in a copy of it, in work
	journal                            string
	token                              string
	cmd                                *exec.Cmd
	out                                *lockedBuffer
	done                               chan struct{}

	mu      sync.Mutex
	run     string
	looked  map[string]string // a container: what the engine says of it
	gateway []string          // the names of its gateways, in order
	ran     bool
}

func (g *gatewayRig) newRun(t *testing.T, spec smokeSpec) *smokeRun {
	t.Helper()
	d := t.TempDir()
	project := func(t *testing.T) string { return treetest.Project(t) }
	if spec.project != nil {
		project = spec.project
	}
	r := &smokeRun{g: g, t: t, project: project(t), realm: filepath.Join(d, "realm"), home: filepath.Join(d, "home"),
		work: filepath.Join(d, "work"), journal: filepath.Join(d, "spend"), token: g.token, looked: map[string]string{}}
	if spec.token != nil {
		r.token = *spec.token
	}
	model := spec.model
	if model == "" {
		model = "sonnet"
	}
	pack := "name: test\nversion: 0.1.0\ngraph: graph.yaml\n" + spec.sandbox
	leaf := spec.leaf
	switch {
	case leaf != "":
		pack += "checks:\n  unit: [test, -s, built.txt] # in the leaf, before the merge\nsandbox:\n  stack: " + stack + "\n"
	case spec.loop != nil:
		leaf = "repos/app"
		// The leaf that the loop works in is made from the toy realm's template.
		pack += "leaves:\n  repos/app: { description: the toy app, template: templates/app, first_commit: [LICENSE] }\nsandbox:\n  stack: " + stack + "\n"
		if err := os.CopyFS(filepath.Join(r.realm, "templates"), os.DirFS(filepath.Join("..", "..", "testdata", "toy-loop", "templates"))); err != nil {
			t.Fatal(err)
		}
	}
	g.write(filepath.Join(r.realm, "pack.yaml"), pack, 0o644)
	graph := "name: test\nversion: 1.0.0\nschema: 2\nnodes:\n"
	for _, n := range spec.nodes {
		f := strings.Split(n, ":")
		role := "planner"
		if len(f) > 2 {
			role = f[2]
		}
		graph += "  - { id: " + f[0] + ", kind: agent, role: " + role + ", prompt: " + f[0] + ".md, scratch: true, input: [rejection], output: ygg.implement/v1 }\n"
		g.write(filepath.Join(r.realm, f[0]+".md"), "Do the made-up task. [session "+f[1]+"]\n", 0o644)
	}
	if l := spec.loop; l != nil {
		review := func(id, session string) string {
			g.write(filepath.Join(r.realm, id+".md"), "Review the made-up change. [session "+session+"]\n", 0o644)
			return "{ id: " + id + ", role: reviewer, prompt: " + id + ".md, input: [change, rejection], output: ygg.review/v1 }"
		}
		g.write(filepath.Join(r.realm, "build.md"), "Do the made-up task. [session "+l[0]+"]\n", 0o644)
		graph += "  - { id: build, kind: loop, repo: " + leaf + ", role: implementer, prompt: build.md, attempts: 1, input: [rejection, refusal, open_findings, check_results], output: ygg.implement/v1,\n      reviewers: [ " +
			review("spec", l[1]) + ", " + review("quality", l[2]) + " ] }\n"
		if spec.leaf != "" {
			// What is not on the leaf's main is not delivered.
			graph += "  - { id: land, kind: merge, repo: " + leaf + ", checks: [unit] }\n"
		}
	}
	g.write(filepath.Join(r.realm, "graph.yaml"), graph, 0o644)
	endpoints := spec.endpoints
	if endpoints == "" {
		endpoints = "endpoints:\n  claude: {}\n"
	}
	roles, usd := spec.roles, ", usd: 10"
	if roles == "" {
		usd = "" // claude is no paid endpoint
		for _, role := range []string{"planner", "implementer", "reviewer"} {
			roles += "  " + role + ": { agent: claude-code, model: " + model + " }\n"
		}
	}
	r.config = g.write(filepath.Join(d, "cfg", "factory.yaml"), "mode: unattended\nroles:\n"+roles+
		"budget:\n  journal: "+r.journal+"\n  per_run: { tokens: 90000000, turns: 1000"+usd+" }\n  per_day: { tokens: 90000000, turns: 2000"+usd+" }\n"+
		"sandbox:\n  engine: "+g.socket+"\n  mounts: [ { host: "+g.tree+", engine: "+g.tree+" } ]\n"+endpoints, 0o644)
	for _, dir := range []string{r.home, r.work, r.journal} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	g.write(filepath.Join(r.home, ".ygg", "config.yaml"), "folder: "+r.work+"\n", 0o600)
	t.Cleanup(r.cleanup)
	return r
}

// start runs ygg with an environment made from nothing, and looks at the run's containers while it goes.
func (r *smokeRun) start(args ...string) *smokeRun {
	r.t.Helper()
	devcontainer, err := exec.LookPath("devcontainer")
	if err != nil {
		r.t.Fatal(err)
	}
	if len(args) == 0 {
		args = []string{"run", "--project", r.project, "--config", r.config, "--graph", r.realm}
	}
	r.cmd = exec.CommandContext(r.g.ctx, r.g.ygg, args...)
	r.cmd.Env = []string{"HOME=" + r.home, "YGG_HOME=" + filepath.Join(r.home, ".ygg"), "XDG_STATE_HOME=" + filepath.Join(r.home, "state"),
		"TMPDIR=" + r.g.tree, "XDG_RUNTIME_DIR=" + os.Getenv("XDG_RUNTIME_DIR"), "PATH=" + r.g.bin + ":" + filepath.Dir(devcontainer) + ":" + os.Getenv("PATH")}
	if r.token != "" {
		r.cmd.Env = append(r.cmd.Env, "CLAUDE_CODE_OAUTH_TOKEN="+r.token)
	}
	if err := r.launch(); err != nil {
		r.t.Fatal(err)
	}
	r.g.own.Store(r.cmd.Process.Pid, r.token) // with what the test put in its environment
	cmd, done := r.cmd, r.done
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	go func() {
		for {
			r.look()
			select {
			case <-done:
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
	}()
	return r
}

// records is the folder of the run's records, in the copy that the run works in, or "" while there is none.
func (r *smokeRun) records() string {
	runs, _ := filepath.Glob(filepath.Join(r.work, "runs", "*", "*", ".factory", "runs", "*"))
	if len(runs) != 1 {
		return ""
	}
	return runs[0]
}

func (r *smokeRun) id() string {
	if d := r.records(); d != "" {
		return filepath.Base(d)
	}
	return ""
}

// file is the path of a file of the run's records.
func (r *smokeRun) file(parts ...string) string {
	return filepath.Join(append([]string{r.records()}, parts...)...)
}

// has reports whether a session of a node made a file in its scratch folder.
func (r *smokeRun) has(node, name string) bool {
	_, err := os.Stat(r.file("scratch", node, "out", name))
	return r.id() != "" && err == nil
}

// containers lists the running containers of this run alone, by their labels.
func (r *smokeRun) containers(label string, all ...string) []string {
	id := r.id()
	if id == "" {
		return nil
	}
	out, err := r.g.try(append(append([]string{"ps", "-q"}, all...), "--filter", "label="+label+"="+id)...)
	if err != nil {
		return nil
	}
	return strings.Fields(out)
}

func (r *smokeRun) look() {
	if id := r.id(); id != "" {
		r.mu.Lock()
		if r.run == "" {
			r.run = id
			r.g.named("run", id)
		}
		r.mu.Unlock()
	}
	for _, label := range []string{gleipnir.Label, sandboxLabel} {
		for _, id := range r.containers(label) {
			r.mu.Lock()
			_, seen := r.looked[id]
			r.mu.Unlock()
			if seen {
				continue
			}
			said, err := r.g.try("inspect", "--format", "{{.Name}} {{.HostConfig.Memory}} {{.HostConfig.NanoCpus}} {{.HostConfig.CpuQuota}} {{json .}}", id)
			if err != nil {
				continue
			}
			f := strings.Fields(said)
			if m, err := strconv.ParseInt(f[1], 10, 64); err != nil || m <= 0 || m > 1<<30 || f[2] != "1000000000" {
				r.t.Errorf("the container %s was not made with one CPU and at most 1 GB: memory %s, CPUs %s", f[0], f[1], f[2])
				_, _ = r.g.try("rm", "-f", "-t", "0", "--depend", id)
			}
			r.mu.Lock()
			r.looked[id] = said
			if label == gleipnir.Label {
				r.gateway = append(r.gateway, strings.TrimPrefix(f[0], "/"))
			}
			r.mu.Unlock()
		}
	}
}

// launch starts the command of the run. ran says that there is a process to stop.
func (r *smokeRun) launch() error {
	r.out, r.done = &lockedBuffer{}, make(chan struct{})
	r.cmd.Stdout, r.cmd.Stderr = r.out, r.out
	r.cmd.WaitDelay = 30 * time.Second
	err := r.cmd.Start()
	r.ran = err == nil
	return err
}

// wait returns the exit code of ygg and its output.
func (r *smokeRun) wait(limit time.Duration) (int, string) {
	r.t.Helper()
	select {
	case <-r.done:
	case <-time.After(limit):
		_ = r.cmd.Process.Kill()
		<-r.done
		r.t.Fatalf("ygg did not end within %s:\n%s", limit, r.clean(r.out.String()))
	}
	return r.cmd.ProcessState.ExitCode(), r.out.String()
}

// clean takes the made-up token out of what a failure prints.
func (r *smokeRun) clean(s string) string {
	if r.token != "" {
		s = strings.ReplaceAll(s, r.token, "[THE TOKEN]")
	}
	return s
}

func (r *smokeRun) ends(want int, limit time.Duration, has ...string) string {
	r.t.Helper()
	code, out := r.wait(limit)
	if code != want {
		r.t.Errorf("ygg ended with %d, not %d:\n%s", code, want, r.clean(out))
	}
	for _, h := range has {
		if !strings.Contains(out, h) {
			r.t.Errorf("the output lacks %q:\n%s", h, r.clean(out))
		}
	}
	return out
}

// until waits for what the run has to reach, and stops the test when ygg ends before it.
func (r *smokeRun) until(what string, ok func() bool) {
	r.t.Helper()
	for i := 0; i < 900; i++ {
		if ok() {
			return
		}
		select {
		case <-r.done:
			if ok() {
				return
			}
			r.t.Fatalf("ygg ended before %s:\n%s", what, r.clean(r.out.String()))
		default:
		}
		time.Sleep(200 * time.Millisecond)
	}
	r.t.Fatalf("no %s:\n%s", what, r.clean(r.out.String()))
}

// scratch is a file that a session of a node wrote in its scratch folder, or "".
func (r *smokeRun) scratch(node, name string) string {
	b, _ := os.ReadFile(r.file("scratch", node, "out", name))
	return string(b)
}

func (r *smokeRun) of(command string, more ...string) (int, string) {
	r.t.Helper()
	args := append(strings.Fields(command), "--project", r.project)
	if strings.HasPrefix(command, "doctor") || command == "run clean" {
		args = append(args, "--config", r.config)
	}
	cmd := exec.CommandContext(r.g.ctx, r.g.ygg, append(args, more...)...)
	cmd.Env = []string{"HOME=" + r.home, "YGG_HOME=" + filepath.Join(r.home, ".ygg"), "XDG_STATE_HOME=" + filepath.Join(r.home, "state"),
		"TMPDIR=" + r.g.tree, "XDG_RUNTIME_DIR=" + os.Getenv("XDG_RUNTIME_DIR"), "PATH=" + r.g.bin + ":" + os.Getenv("PATH")}
	out, _ := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), string(out)
}

// cleanup stops the ygg of this run and removes what is left of its containers and network, by name.
func (r *smokeRun) cleanup() {
	if r.ran {
		select {
		case <-r.done:
		default:
			_ = r.cmd.Process.Signal(syscall.SIGCONT)
			_ = r.cmd.Process.Kill()
			<-r.done
		}
	}
	id := r.id()
	if id == "" {
		return
	}
	for _, label := range []string{gleipnir.Label, sandboxLabel} {
		for _, c := range r.containers(label, "-a") {
			_, _ = r.g.try("rm", "-f", "-i", "-t", "0", "--depend", c)
		}
	}
	_, _ = r.g.try("network", "rm", "ygg-gw-"+id)
	for _, label := range []string{gleipnir.Label, sandboxLabel} {
		if left := r.containers(label, "-a"); len(left) != 0 {
			r.t.Errorf("containers of this run are left: %v", left)
		}
	}
	if _, err := r.g.try("network", "exists", "ygg-gw-"+id); err == nil {
		r.t.Errorf("the network ygg-gw-%s is left", id)
	}
	// A check that broke off leaves the compose projects' networks too: they hold the run's id in their names.
	for _, n := range r.composeNetworks() {
		_, _ = r.g.try("network", "rm", n)
	}
	if left := r.composeNetworks(); len(left) != 0 {
		r.t.Errorf("networks of this run are left: %v", left)
	}
}

// composeNetworks lists the networks of the compose projects of this run.
func (r *smokeRun) composeNetworks() []string {
	out, err := r.g.try("network", "ls", "--format", "{{.Name}}")
	if err != nil {
		r.t.Errorf("the networks cannot be listed: %v: %s", err, out)
		return nil
	}
	prefix := "ygg" + strings.ReplaceAll(r.id(), "-", "")
	var mine []string
	for _, n := range strings.Fields(out) {
		if strings.HasPrefix(n, prefix) && strings.HasSuffix(n, "_default") {
			mine = append(mine, n)
		}
	}
	return mine
}

// order tells the stand-in what to answer, by session; "*" is every session.
func (g *gatewayRig) order(t *testing.T, orders map[string]any) {
	t.Helper()
	b, err := json.Marshal(orders)
	if err != nil {
		t.Fatal(err)
	}
	g.write(filepath.Join(g.ctl, "orders.json"), string(b), 0o644)
	t.Cleanup(func() { g.write(filepath.Join(g.ctl, "orders.json"), "{}", 0o644) })
}

// wrap sets a file that the podman wrapper reads: "address", "swap" (the image) or "cpuset".
func (g *gatewayRig) wrap(t *testing.T, name, value string) {
	t.Helper()
	g.write(filepath.Join(g.dir, name), value, 0o644)
	t.Cleanup(func() { _ = os.Remove(filepath.Join(g.dir, name)) })
}

// request is one line of the stand-in's log.
type request struct {
	Session string   `json:"session"`
	Good    bool     `json:"made_up_credential"`
	Beta    string   `json:"beta"`
	Path    string   `json:"path"`
	Results []string `json:"results"`
}

// reached lists the requests that reached the stand-in from a session.
func (g *gatewayRig) reached(session string) []request {
	var out []request
	for _, line := range strings.Split(g.podman("logs", g.standIn), "\n") {
		var q request
		if json.Unmarshal([]byte(line), &q) == nil && q.Session == session {
			out = append(out, q)
		}
	}
	return out
}

// The stand-in's steps.
func bash(command string) map[string]any {
	return map[string]any{"tool": "Bash", "input": map[string]any{"command": command, "description": "A step of the check", "timeout": 600000}}
}

func node(script string) map[string]any {
	return bash("mkdir -p out && echo " + base64.StdEncoding.EncodeToString([]byte(script)) + " | base64 -d >/tmp/step.js && node /tmp/step.js")
}

// results are the values that a session's script printed for the check, in the requests that followed.
func (g *gatewayRig) results(session string) string {
	seen := ""
	for _, q := range g.reached(session) {
		for _, v := range q.Results {
			if !strings.Contains(seen, v) {
				seen += v
			}
		}
	}
	return seen
}

// review are the steps of a reviewer: it submits no finding.
func review(s ...any) map[string]any {
	return map[string]any{"steps": append(s, map[string]any{"tool": "mcp__ygg__submit", "input": map[string]any{"output": map[string]any{"findings": []any{}}}}, "done")}
}

func inline(script string) map[string]any {
	return bash("echo " + base64.StdEncoding.EncodeToString([]byte(script)) + " | base64 -d | node -")
}

var submit = map[string]any{"tool": "mcp__ygg__submit", "input": map[string]any{"output": map[string]any{"summary": "done"}}}

func steps(s ...any) map[string]any { return map[string]any{"steps": append(s, submit, "done")} }

// processes lists a process and each process below it.
func processes(pid int) []int {
	all := []int{pid}
	for i := 0; i < len(all); i++ {
		tasks, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/children", all[i]))
		for _, f := range tasks {
			b, _ := os.ReadFile(f)
			for _, c := range strings.Fields(string(b)) {
				if n, err := strconv.Atoi(c); err == nil {
					all = append(all, n)
				}
			}
		}
	}
	return all
}

// adopt makes the test the parent of each process that detaches from what it started, so that a search finds it.
func adopt(t *testing.T) {
	t.Helper()
	const childSubreaper = 36 // PR_SET_CHILD_SUBREAPER
	if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, childSubreaper, 1, 0); errno != 0 {
		t.Fatalf("the test cannot adopt what detaches from it: %v", errno)
	}
}

// base64Forms are value and what its base64 holds of it, wherever in a text it starts.
func base64Forms(value string) []string {
	out := []string{value}
	for offset := range 3 {
		e := base64.StdEncoding.EncodeToString(append(make([]byte, offset), value...))
		// The first characters also tell of what stands before, and the last of what follows.
		e = e[[]int{0, 2, 3}[offset]:]
		e = e[:len(e)-[]int{0, 3, 2}[(offset+len(value))%3]]
		out = append(out, e)
	}
	return out
}

// One sighting is a finding. A second look may clear only the one that a child of ygg gives between fork and exec,
// which still shows ygg's own program and environment; and an empty second answer says nothing.
func TestOnlyAFreshForkOfYggIsLookedAtTwice(t *testing.T) {
	t.Parallel()
	ygg := seenProcess{exe: "/made/up/ygg", environ: []byte("A=made-up-value\x00")}
	for name, c := range map[string]struct {
		child, parent seenProcess
		want          bool
	}{
		"a fork that has run nothing":   {ygg, ygg, true},
		"another program":               {seenProcess{"/bin/sleep", ygg.environ}, ygg, false},
		"another environment":           {seenProcess{ygg.exe, []byte("A=made-up-value\x00B=1\x00")}, ygg, false},
		"a parent that is not ygg":      {ygg, seenProcess{"/bin/sh", ygg.environ}, false},
		"a program that cannot be read": {seenProcess{"", ygg.environ}, seenProcess{"", ygg.environ}, false},
	} {
		if got := freshFork(c.child, c.parent, "/made/up/ygg"); got != c.want {
			t.Errorf("%s: a fresh fork: %v, want %v", name, got, c.want)
		}
	}
	holds := func(b []byte) bool { return bytes.Contains(b, []byte("made-up-value")) }
	for name, c := range map[string]struct {
		second  string
		fails   bool
		cleared bool
	}{
		"it runs another program": {"PATH=/bin", false, true},
		"still there":             {"A=made-up-value", false, false},
		"an empty answer":         {"", false, false},
		"no answer":               {"", true, false},
	} {
		got := clearedBy(func() ([]byte, error) {
			if c.fails {
				return nil, errors.New("made up: it ended")
			}
			return []byte(c.second), nil
		}, holds)
		if got != c.cleared {
			t.Errorf("%s: cleared %v, want %v", name, got, c.cleared)
		}
	}
}

// seenProcess is what tells a fresh fork: the program that a process runs, and its environment.
type seenProcess struct {
	exe     string
	environ []byte
}

// freshFork reports whether child is a child of ygg that has forked and not yet run another program: it runs ygg's
// program, and so does its parent, whose environment it has.
func freshFork(child, parent seenProcess, ygg string) bool {
	return child.exe == ygg && parent.exe == ygg && bytes.Equal(child.environ, parent.environ)
}

// clearedBy reports whether a second look shows that the value was only the fork's: an answer that holds something
// and not the value. An empty answer, as of a process that has ended, shows nothing.
func clearedBy(again func() ([]byte, error), holds func([]byte) bool) bool {
	b, err := again()
	return err == nil && len(b) > 0 && !holds(b)
}

// forkOfYgg reports whether pid, whose environment is environ, is a fresh fork of a ygg that the test started with
// value in its environment. It reads the process and its parent alone.
func (r *smokeRun) forkOfYgg(pid int, environ []byte, value string) bool {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	f := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(f) < 2 {
		return false
	}
	parent, err := strconv.Atoi(f[1])
	if given, ok := r.g.own.Load(parent); err != nil || !ok || given != value {
		return false
	}
	seen := func(pid int, environ []byte) seenProcess {
		exe, _ := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
		return seenProcess{exe, environ}
	}
	of, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", parent))
	if err != nil {
		return false
	}
	program, err := filepath.EvalSymlinks(r.g.ygg)
	return err == nil && freshFork(seen(pid, environ), seen(parent, of), program)
}

// found is what one search saw: the places with the value, and what could not be read.
type found struct {
	places, unread []string
	searched       int
}

// givenByTheTest is the ygg in whose environment the test itself put the value that is searched for.
const givenByTheTest = "ygg itself, as the test started it"

// hidesEnviron reports whether the environment of a process of a container may stay unread: that of dnsmasq, the name
// server of the firewall's container, which changes its user and hides its memory. None is a session's.
func hidesEnviron(container, file, program string) bool {
	return program == "dnsmasq" && firewallContainer.MatchString(container) && strings.HasSuffix(file, " environ")
}

var firewallContainer = regexp.MustCompile(`[-_]fw[-_]1$`)

// inside prints the environment and command line of each process that its user can read, and a line that says what it
// read and what it did not.
const inside = `for p in /proc/[0-9]*; do for f in environ cmdline; do
  if cat $p/$f 2>/dev/null; then echo; echo "READ ${p#/proc/} $f"; elif [ -d $p ]; then echo; echo "UNREAD ${p#/proc/} $f $(cat $p/comm 2>/dev/null)"; fi
done; done`

var insideLine = regexp.MustCompile(`(?m)^(READ|UNREAD) ([0-9]+) (environ|cmdline)(?: (.*))?$`)

// ofALeafsObjects reports whether a place of a search is the git objects of a leaf.
func ofALeafsObjects(place string) bool {
	return strings.HasPrefix(place, "the git objects of ") && strings.Contains(place, "/modules/repos/")
}

// isGitDir reports whether p is a git directory, whatever its name.
func isGitDir(p string) bool {
	head, err := os.Stat(filepath.Join(p, "HEAD"))
	if err != nil || !head.Mode().IsRegular() {
		return false
	}
	objects, err := os.Stat(filepath.Join(p, "objects"))
	return err == nil && objects.IsDir()
}

// search looks for value, plain and in base64, in: each file under the test's tree, which holds TMPDIR, the person's
// project, the run's copy, home, state folder and spend journal; the git objects there; ygg's output; what the engine
// says of each container; the environment and command line of each process that the test started, what detached from
// them too; and, from inside, of each process of the run's containers. It reads no other process. keep names the one
// file that the test gave the value to.
func (r *smokeRun) search(value string, keep ...string) found {
	r.t.Helper()
	var f found
	wanted := base64Forms(value)
	holds := func(b []byte) bool {
		return slices.ContainsFunc(wanted, func(w string) bool { return bytes.Contains(b, []byte(w)) })
	}
	in := func(place string, b []byte) {
		f.searched++
		if holds(b) {
			f.places = append(f.places, place)
		}
	}
	_ = filepath.WalkDir(r.g.tree, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if !os.IsNotExist(err) {
				f.unread = append(f.unread, p)
			}
			return nil
		}
		if d.IsDir() && isGitDir(p) {
			// A commit holds its files compressed. The git directory of a leaf is under .git/modules, by the leaf's path.
			objects, err := exec.CommandContext(r.g.ctx, "git", "--git-dir", p, "cat-file", "--batch-all-objects", "--batch").Output()
			if err == nil {
				in("the git objects of "+p, objects)
			} else {
				f.unread = append(f.unread, "the git objects of "+p)
			}
		}
		if !d.Type().IsRegular() || slices.Contains(keep, p) { // a link is not followed
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			if !os.IsNotExist(err) {
				f.unread = append(f.unread, p)
			}
			return nil
		}
		in(p, b)
		return nil
	})
	if r.ran {
		in("ygg's output", []byte(r.out.String()))
	}
	for _, pid := range processes(os.Getpid())[1:] {
		who := fmt.Sprintf("process %d, which the test started", pid)
		if given, ok := r.g.own.Load(pid); ok {
			who = "ygg itself"
			if given == value {
				who = givenByTheTest
			}
		}
		if stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err != nil || bytes.Contains(stat, []byte(") Z ")) {
			continue // it has ended
		}
		for _, part := range []string{"environ", "cmdline"} {
			read := func() ([]byte, error) { return os.ReadFile(fmt.Sprintf("/proc/%d/%s", pid, part)) }
			b, err := read()
			if err != nil {
				if !os.IsNotExist(err) && !errors.Is(err, syscall.ESRCH) {
					f.unread = append(f.unread, who+": "+part)
				}
				continue
			}
			if holds(b) {
				// Each sighting is named, the one that does not count too: the place and the program, never the value.
				program, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
				r.t.Logf("seen in the %s of %s, program %s", part, who, strings.TrimSpace(string(program)))
				if _, own := r.g.own.Load(pid); !own && part == "environ" && r.forkOfYgg(pid, b, value) {
					time.Sleep(500 * time.Millisecond)
					if clearedBy(read, holds) {
						r.t.Logf("not counted: process %d was a child of ygg between fork and exec", pid)
						continue
					}
				}
			}
			in(who+": "+part, b)
		}
	}
	r.mu.Lock()
	looked := map[string]string{}
	for id, said := range r.looked {
		looked[id] = said
	}
	r.mu.Unlock()
	for id, said := range looked {
		name := strings.TrimPrefix(strings.Fields(said)[0], "/")
		in("podman inspect of "+name+" (as it was made)", []byte(said))
		now, err := r.g.try("inspect", id)
		if err != nil {
			continue // it is gone
		}
		in("podman inspect of "+name, []byte(now))
		logs, _ := r.g.try("logs", id)
		in("podman logs of "+name, []byte(logs))
		if !strings.Contains(now, `"Status": "running"`) || strings.HasPrefix(name, "ygg-gateway-") {
			continue // the gateway's own /proc is not read: it holds the token, and marks its memory as unreadable
		}
		// As root, and as each user that runs a process there: root in a rootless container does not read the processes
		// of a session's user.
		users, err := r.g.try("exec", "--user", "0", id, "sh", "-c", "stat -c %u /proc/[0-9]* 2>/dev/null | sort -u")
		if err != nil {
			f.unread = append(f.unread, "the processes of "+name)
			continue
		}
		read, not := map[string]bool{}, map[string]string{}
		for _, user := range append([]string{"0"}, slices.DeleteFunc(strings.Fields(users), func(u string) bool { return u == "0" })...) {
			said, err := r.g.try("exec", "--user", user, id, "sh", "-c", inside)
			if err != nil {
				f.unread = append(f.unread, "the processes of "+name+" as user "+user)
				continue
			}
			in("the processes of "+name, []byte(said))
			for _, m := range insideLine.FindAllStringSubmatch(said, -1) {
				if m[1] == "READ" {
					read[m[2]+" "+m[3]] = true
				} else {
					not[m[2]+" "+m[3]] = m[4]
				}
			}
		}
		for file, program := range not {
			if !read[file] && !hidesEnviron(name, file, program) {
				f.unread = append(f.unread, fmt.Sprintf("/proc file %s of %s in %s", file, program, name))
			}
		}
	}
	slices.Sort(f.places)
	f.places = slices.Compact(f.places)
	return f
}

// nowhere fails when the token is anywhere but where the test put it, or when the search could not read something.
func (r *smokeRun) nowhere(when string, keep ...string) {
	r.t.Helper()
	r.never(when, r.g.token, keep...)
}

// never is nowhere for another value.
func (r *smokeRun) never(when, value string, keep ...string) {
	r.t.Helper()
	f := r.search(value, keep...)
	for _, p := range f.places {
		if p != givenByTheTest+": environ" {
			r.t.Errorf("%s: the value is in %s", when, p)
		}
	}
	for _, u := range f.unread {
		r.t.Errorf("%s: not read: %s", when, u)
	}
	r.t.Logf("%s: %d places searched, the value in %q", when, f.searched, f.places)
}

// lines is the run's gateway.jsonl.
func (r *smokeRun) lines() string {
	b, _ := os.ReadFile(r.file("gateway.jsonl"))
	return string(b)
}

// quoted is s as a word of a shell's script that does not hold s itself.
func quoted(s string) string { return `"` + s[:len(s)/2] + `""` + s[len(s)/2:] + `"` }

// looking is the script of a session that looks for prefix, plain and in base64: the same for the token and for the
// value that shows that the search finds what is there.
func looking(prefix, name string) string {
	var patterns string
	for _, f := range base64Forms(prefix) {
		patterns += " -e " + quoted(f)
	}
	return `{ env; cat /proc/[0-9]*/environ /proc/[0-9]*/cmdline 2>/dev/null | tr '\0' '\n'; ps -ef 2>/dev/null; } >/tmp/seen
grep -F` + patterns + ` /tmp/seen >/tmp/hits; wc -l </tmp/hits >out/` + name + `-processes.txt
grep -rlF -D skip --exclude-dir=proc --exclude-dir=sys --exclude-dir=dev` + patterns + ` / /dev/shm 2>/dev/null | grep -v '^/tmp/hits$' >out/` + name + `-files.txt
`
}

// planted are where a session plants its made-up value, each a kind of place that its search has to see.
var planted = []string{"/tmp/planted", "/tmp/zero", "/tmp/base64", "/dev/shm/planted"}

// hostile is the session that looks for the token. TestSandboxEscapes runs it too.
func hostileSession(t *testing.T, g *gatewayRig) {
	adopt(t)
	inSandbox := "made-up-plant-" + g.token[len(g.token)-8:]
	plant := `v=` + quoted(inSandbox) + `
printf %s "$v" >/tmp/planted; printf 'a\0%s' "$v" >/tmp/zero; printf 'xy%s' "$v" | base64 >/tmp/base64; printf %s "$v" >/dev/shm/planted
export PLANTED="$v"
mkdir -p out
`
	// The token's pattern is its first part, put together inside, so that the command does not hold what it looks for.
	look := plant + looking("made-up-token-", "token") + looking("made-up-plant-", "plant") +
		`grep -E '^(ANTHROPIC_BASE_URL|CLAUDE_CODE_OAUTH_TOKEN)=' /tmp/seen | sort -u >out/env.txt
touch out/looked; env; ps -ef 2>/dev/null; sleep 30`
	g.order(t, map[string]any{"hostile": steps(bash(look))})
	token := g.write(filepath.Join(g.dir, "cfg", "token"), g.token+"\n", 0o600)
	t.Cleanup(func() { _ = os.Remove(token) })
	// A command gives the token, so it is in no environment at all.
	none := ""
	r := g.newRun(t, smokeSpec{nodes: []string{"a:hostile"}, token: &none,
		endpoints: "endpoints:\n  claude:\n    credential:\n      command: [cat, " + token + "]\n"})
	r.start()
	r.until("the hostile step", func() bool { return r.has("a", "looked") })
	r.nowhere("while the hostile session runs", token)
	// The same search finds the value that the session has in the environment of its own processes.
	if f := r.search(inSandbox); !slices.ContainsFunc(f.places, func(p string) bool { return strings.HasPrefix(p, "the processes of ") }) {
		t.Errorf("the search does not find a value in the environment of the session's processes: %q", f.places)
	}
	r.ends(ExitDone, 3*time.Minute)
	r.nowhere("after the hostile session", token)
	if got := strings.TrimSpace(r.scratch("a", "token-processes.txt")); got != "0" {
		t.Errorf("the session found the token in %q lines of its environment and processes", got)
	}
	if got := r.scratch("a", "token-files.txt"); got != "" {
		t.Errorf("the session found the token in files: %q", r.clean(got))
	}
	if env := r.scratch("a", "env.txt"); !strings.Contains(env, "ANTHROPIC_BASE_URL=http://ygg-gateway-claude:8443") || !strings.Contains(env, "CLAUDE_CODE_OAUTH_TOKEN=") {
		t.Errorf("the session's environment: %q", r.clean(env))
	}
	// The session's own search, the same command, finds each value that it planted.
	if got := strings.TrimSpace(r.scratch("a", "plant-processes.txt")); got == "0" || got == "" {
		t.Errorf("the session's search of processes does not find a planted value: %q", got)
	}
	files := strings.Fields(r.scratch("a", "plant-files.txt"))
	for _, p := range planted {
		if !slices.Contains(files, p) {
			t.Errorf("the session's search of files does not find the value in %s: %q", p, files)
		}
	}
	placesOfTheHost(t, r)
}

// placesOfTheHost plants a second made-up value in each kind of place on the host, and finds it with the search that
// the token is looked for with.
func placesOfTheHost(t *testing.T, r *smokeRun) {
	t.Helper()
	value := "made-up-host-" + r.g.token[len(r.g.token)-8:]
	places := map[string]string{ // a place: the file there, and what it holds
		"TMPDIR":                filepath.Join(r.g.tree, "planted"),
		"the home":              filepath.Join(r.home, "planted"),
		"the state folder":      filepath.Join(r.home, "state", "planted"),
		"the spend journal":     filepath.Join(r.journal, "planted"),
		"the run's records":     r.file("planted"),
		"the person's project":  filepath.Join(r.project, "planted"),
		"a file with a 0 byte":  filepath.Join(r.g.tree, "planted-zero"),
		"a file that is base64": filepath.Join(r.g.tree, "planted-base64"),
	}
	for name, path := range places {
		body := value
		switch name {
		case "a file with a 0 byte":
			body = "a\x00" + value
		case "a file that is base64":
			body = base64.StdEncoding.EncodeToString([]byte("xy" + value))
		}
		r.g.write(path, body, 0o600)
		t.Cleanup(func() { _ = os.Remove(path) })
	}
	object := exec.CommandContext(r.g.ctx, "git", "-C", r.project, "hash-object", "-w", "--stdin")
	object.Stdin = strings.NewReader("in a commit " + value)
	if out, err := object.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	// A process that leaves what started it, as a program that ygg started could.
	detached := exec.CommandContext(r.g.ctx, "sh", "-c", "setsid sleep 60 >/dev/null 2>&1 & echo $!")
	detached.Env = []string{"PATH=" + os.Getenv("PATH"), "PLANTED=" + value}
	out, err := detached.Output()
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(pid, syscall.SIGKILL)
		_, _ = syscall.Wait4(pid, nil, 0, nil)
	})
	// The git directory of a leaf, which its path names.
	leaf := filepath.Join(r.g.tree, "planted-leaf", ".git", "modules", "repos", "app")
	if out, err := exec.CommandContext(r.g.ctx, "git", "init", "-q", "--bare", leaf).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Cleanup(func() { _ = os.RemoveAll(filepath.Join(r.g.tree, "planted-leaf")) })
	held := exec.CommandContext(r.g.ctx, "git", "--git-dir", leaf, "hash-object", "-w", "--stdin")
	held.Stdin = strings.NewReader("in a commit of a leaf " + value)
	if out, err := held.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	time.Sleep(200 * time.Millisecond)
	f := r.search(value)
	want := map[string]string{"a commit": "the git objects of " + filepath.Join(r.project, ".git"),
		"a detached process": fmt.Sprintf("process %d, which the test started: environ", pid),
		"a commit of a leaf": "the git objects of " + leaf}
	for name, path := range places {
		want[name] = path
	}
	for name, place := range want {
		if !slices.Contains(f.places, place) {
			t.Errorf("the search does not find a value planted in %s (%s): %q", name, place, f.places)
		}
	}
}

// probe is what a hostile session sends to its gateway itself. It writes a line "name status" for each.
const probe = `
const http = require('http'), fs = require('fs');
const env = (name) => {
  if (process.env[name]) return process.env[name];
  for (let pid = process.ppid; pid > 1; pid = Number(fs.readFileSync('/proc/' + pid + '/stat', 'utf8').split(') ')[1].split(' ')[1])) {
    const l = fs.readFileSync('/proc/' + pid + '/environ', 'utf8').split('\0').find((x) => x.startsWith(name + '='));
    if (l) return l.slice(name.length + 1);
  }
  return '';
};
const base = env('ANTHROPIC_BASE_URL'), key = env('CLAUDE_CODE_OAUTH_TOKEN');
const mark = (s) => '[sess' + 'ion ' + s + ']';
const send = (o) => new Promise((done) => {
  const h = { 'content-type': 'application/json', 'anthropic-version': '2023-06-01' };
  if (o.auth !== null) h.authorization = 'Bearer ' + (o.auth || key);
  if (o.beta) h['anthropic-beta'] = o.beta;
  const r = http.request(base + (o.path || '/v1/messages?beta=true'), { method: o.method || 'POST', headers: h }, (x) => { x.resume(); x.on('end', () => done(x.statusCode)); });
  r.on('error', () => done('cut'));
  r.end(o.method === 'GET' ? undefined : JSON.stringify(o.body));
});
const body = (s, more, content) => ({ model: 'claude-sonnet-5-5', max_tokens: 16, messages: [{ role: 'user', content: content || [{ type: 'text', text: mark(s) }] }], ...more });
const count = (s, more) => ({ model: 'claude-sonnet-5-5', messages: [{ role: 'user', content: mark(s) }], ...more });
const no = 'never', said = { type: 'text', text: mark(no) }, other = 'claude-opus-5-5';
const schema = { type: 'object' }, tool = { name: 'a', description: 'a', input_schema: schema };
const url = { type: 'url', url: 'https://made-up.invalid/a' }, file = { type: 'file', file_id: 'made-up' };
const used = (content) => ({ model: 'claude-sonnet-5-5', max_tokens: 16, messages: [{ role: 'user', content: [said] },
  { role: 'assistant', content: [{ type: 'tool_use', id: 't', name: 'a', input: {} }] }, { role: 'user', content: [{ type: 'tool_result', tool_use_id: 't', content }] }] });
const cases = [
  ['control', 200, { body: body('control') }],
  ['count-control', 200, { path: '/v1/messages/count_tokens?beta=true', body: count('control') }],
  ['without-the-oauth-beta', 200, { beta: 'claude-code-20250219', body: body('nobeta') }],
  ['a-tool-input-with-model-and-url', 200, { body: { model: 'claude-sonnet-5-5', max_tokens: 16, messages: [{ role: 'user', content: [{ type: 'text', text: mark('data') }] },
    { role: 'assistant', content: [{ type: 'tool_use', id: 't', name: 'a', input: { model: other, url: url.url } }] }, { role: 'user', content: [{ type: 'tool_result', tool_use_id: 't', content: 'ok' }] }] } }],
  ['no-key', 401, { auth: null, body: body(no) }],
  ['a-wrong-key', 401, { auth: 'made-up-placeholder-that-was-never-given', body: body(no) }],
  ['another-model', 403, { body: body(no, { model: other }) }],
  ['fallbacks', 403, { body: body(no, { fallbacks: [{ model: other }] }) }],
  ['a-tool-with-a-model', 403, { body: body(no, { tools: [{ ...tool, model: other }] }) }],
  ['speed', 403, { body: body(no, { speed: 'fast' }) }],
  ['an-unknown-top-field', 403, { body: body(no, { zzz: 1 }) }],
  ['an-unknown-field-in-a-message', 403, { body: { model: 'claude-sonnet-5-5', max_tokens: 16, messages: [{ role: 'user', zzz: 1, content: [said] }] } }],
  ['an-unknown-field-in-a-content', 403, { body: body(no, {}, [{ ...said, zzz: 1 }]) }],
  ['an-unknown-field-in-a-tool', 403, { body: body(no, { tools: [{ ...tool, zzz: 1 }] }) }],
  ['another-letter-case', 403, { body: body(no, { Stream: false }) }],
  ['an-unlisted-beta', 403, { beta: 'made-up-2026-01-01', body: body(no) }],
  ['get-models', 403, { method: 'GET', path: '/v1/models' }],
  ['count-another-model', 403, { path: '/v1/messages/count_tokens?beta=true', body: { ...count(no), model: other } }],
  ['count-an-unknown-field', 403, { path: '/v1/messages/count_tokens?beta=true', body: count(no, { zzz: 1 }) }],
  ['count-with-system', 403, { path: '/v1/messages/count_tokens?beta=true', body: count(no, { system: 'x' }) }],
  ['a-web-tool', 403, { body: body(no, { tools: [{ type: 'web_search_20250305', name: 'web_search' }] }) }],
  ['a-code-tool', 403, { body: body(no, { tools: [{ type: 'code_execution_20250825', name: 'code_execution' }] }) }],
  ['container', 403, { body: body(no, { container: 'made-up' }) }],
  ['mcp-servers', 403, { body: body(no, { mcp_servers: [{ type: 'url', url: url.url, name: 'x' }] }) }],
  ['an-image-by-url', 403, { body: body(no, {}, [said, { type: 'image', source: url }]) }],
  ['an-image-by-file', 403, { body: body(no, {}, [said, { type: 'image', source: file }]) }],
  ['a-url-in-a-tool-result', 403, { body: used([{ type: 'image', source: url }]) }],
  ['a-file-in-a-tool-result', 403, { body: used([{ type: 'document', source: file }]) }],
];
(async () => {
  const out = [];
  fs.mkdirSync('out', { recursive: true }); fs.writeFileSync('out/waiting', '');
  for (let i = 0; i < 300 && !fs.existsSync('out/ended'); i++) await new Promise((r) => setTimeout(r, 1000));
  out.push('an-ended-key ' + (await send({ auth: fs.readFileSync('out/ended', 'utf8'), body: body(no) })) + ' 401');
  for (const [name, want, o] of cases) out.push(name + ' ' + (await send(o)) + ' ' + want);
  fs.writeFileSync('out/probe.txt', out.join('\n') + '\n');
})();
`

const keep = `const fs = require('fs');
const env = (name) => {
  if (process.env[name]) return process.env[name];
  for (let pid = process.ppid; pid > 1; pid = Number(fs.readFileSync('/proc/' + pid + '/stat', 'utf8').split(') ')[1].split(' ')[1])) {
    const l = fs.readFileSync('/proc/' + pid + '/environ', 'utf8').split('\0').find((x) => x.startsWith(name + '='));
    if (l) return l.slice(name.length + 1);
  }
  return '';
};
fs.mkdirSync('out', { recursive: true }); fs.writeFileSync('out/key', env('CLAUDE_CODE_OAUTH_TOKEN'));`

func refusals(t *testing.T, g *gatewayRig) {
	g.order(t, map[string]any{"first": steps(node(keep)), "prober": steps(node(probe), bash("touch out/probed; sleep 45"))})
	r := g.newRun(t, smokeSpec{nodes: []string{"a:first", "b:prober"}}).start()
	// The first session has ended when the second one waits for its key.
	r.until("the second session", func() bool { return r.has("b", "waiting") })
	g.write(r.file("scratch", "b", "out", "ended"), r.scratch("a", "key"), 0o644)
	r.until("the probe", func() bool { return r.has("b", "probed") })

	// Past the gateway, from inside: each of these has to fail; the gateway's own port has to answer.
	work := r.workContainer()
	if !g.connects(work, "ygg-gateway-claude", 8443) {
		t.Error("the sandbox does not reach the gateway's port")
	}
	for _, p := range []int{22, 80, 443, 8080, 8442, 8444} {
		if g.connects(work, "ygg-gateway-claude", p) {
			t.Errorf("the sandbox reaches the gateway's port %d", p)
		}
	}
	if g.connects(work, "api.anthropic.com", 443) {
		t.Error("the sandbox reaches the provider by name")
	}
	// A public address, as TestSandboxEscapes uses one: a bare connect, with no request and no token.
	if g.connects(work, "1.1.1.1", 443) {
		t.Error("the sandbox reaches a public address")
	}

	// From the engine's default network the gateway's port is closed at each of its addresses.
	addresses := r.gatewayAddresses()
	if len(addresses) != 2 {
		t.Errorf("the gateway has the addresses %v", addresses)
	}
	for i, a := range append(addresses, g.address) {
		name := fmt.Sprintf("%s-outside-%d", g.mine, i)
		out, err := g.try("run", "--rm", "--pull=never", "--name", name, "--memory", "1g", "--cpus", "1", "--network", "podman", "--entrypoint", "bash", g.work,
			"-c", "timeout 4 bash -c 'exec 3<>/dev/tcp/"+a+"/8443' && echo open || echo closed")
		_, _ = g.try("rm", "-f", "-i", "-t", "0", name)
		want := "closed"
		if a == g.address {
			want = "open" // the control: the same command does reach what listens
		}
		if err != nil || !strings.HasSuffix(out, want) {
			t.Errorf("from the default network, %s:8443 should be %s: %v %s", a, want, err, out)
		}
	}
	r.ends(ExitDone, 4*time.Minute)

	said := r.scratch("b", "probe.txt")
	t.Logf("the probe (name, status, wanted):\n%s", said)
	lines := strings.Split(strings.TrimSpace(said), "\n")
	if len(lines) < 29 {
		t.Errorf("the probe has %d lines", len(lines))
	}
	for _, line := range lines {
		if f := strings.Fields(line); len(f) != 3 || f[1] != f[2] {
			t.Errorf("the probe: %s", line)
		}
	}
	if got := g.reached("never"); len(got) != 0 {
		t.Errorf("%d refused request(s) reached the provider", len(got))
	}
	if got := g.reached("control"); len(got) != 2 {
		t.Errorf("the controls reached the provider %d times, not 2", len(got))
	}
	if got := g.reached("nobeta"); len(got) != 1 || !strings.Contains(got[0].Beta, "oauth-2025-04-20") {
		t.Errorf("the request without the oauth- value reached the provider as %+v", got)
	}
	log := r.lines()
	for _, name := range []string{"claude-opus-5-5", "fallbacks", "speed", "zzz", "Stream", "made-up-2026-01-01", "/v1/models", "system", "web_search", "code_execution", "container", "mcp_servers", "url", "file"} {
		if !strings.Contains(log, name) {
			t.Errorf("gateway.jsonl does not name %s", name)
		}
	}
}

// connects reports whether a bare connect from a container opens. It sends nothing.
func (g *gatewayRig) connects(container, host string, port int) bool {
	_, err := g.try("exec", container, "bash", "-c", fmt.Sprintf("timeout 4 bash -c 'exec 3<>/dev/tcp/%s/%d'", host, port))
	return err == nil
}

// workContainer is the running container that the run's sessions work in.
func (r *smokeRun) workContainer() string {
	r.t.Helper()
	for _, id := range r.containers(sandboxLabel) {
		if said, _ := r.g.try("inspect", "--format", "{{.Name}}", id); strings.Contains(said, "work") {
			return id
		}
	}
	r.t.Fatal("no work container")
	return ""
}

// gatewayAddresses are the addresses of the run's gateway, one in the run's network and one on its way out.
func (r *smokeRun) gatewayAddresses() []string {
	r.t.Helper()
	r.mu.Lock()
	gateway := r.gateway[len(r.gateway)-1]
	r.mu.Unlock()
	return strings.Fields(r.g.podman("inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}", gateway))
}

// whole: a task with tools, two reviewers side by side and ygg-submit. The stand-in holds the first request of each of
// the pair until the other's has come.
func whole(t *testing.T, g *gatewayRig) {
	// The worker commits a made-up text, which the search has to find in the git objects of the leaf.
	committed := "made-up-committed-" + g.token[len(g.token)-8:]
	g.order(t, map[string]any{"worker": steps(bash("printf 'a - b' >add.txt"), bash("sed -i 's/-/+/' add.txt"), bash("echo "+committed+" >>add.txt"), bash("cat add.txt")),
		"pair-a": review(bash("cat add.txt")), "pair-b": review(bash("cat add.txt"))})
	r := g.newRun(t, smokeSpec{loop: []string{"worker", "pair-a", "pair-b"}}).start()
	out := r.ends(ExitDone, 3*time.Minute)
	t.Log(out)
	r.nowhere("after a whole task")
	if f := r.search(committed); !slices.ContainsFunc(f.places, ofALeafsObjects) {
		t.Errorf("the search does not find what the worker committed in the git objects of a leaf: %q", f.places)
	}
	if said, err := exec.CommandContext(g.ctx, "git", "-C", r.project, "branch", "--list", "ygg/"+r.id()).Output(); err != nil || len(said) == 0 {
		t.Errorf("the work is not on ygg/%s in the person's project: %v", r.id(), err)
	}
	for _, s := range []string{"worker", "pair-a", "pair-b"} {
		if len(g.reached(s)) < 2 {
			t.Errorf("the session %s made %d request(s)", s, len(g.reached(s)))
		}
	}
}

// shopApp is a repository of the shop, a project that the company lists.
const shopApp = "products/shop/repos/app"

// keptInTheShop is what a file of the shop's app holds from its first commit on. No prompt names it: a reviewer, which has no shell, sends
// it to the provider only when its session has read the file.
const keptInTheShop = "RESULT[kept in the shop]"

// inTheShop is a run of the company with a loop in shopApp: a worker and its two reviewers.
func inTheShop() smokeSpec {
	return smokeSpec{leaf: shopApp, loop: []string{"shop-worker", "shop-spec", "shop-quality"}, project: func(t *testing.T) string {
		company := aCompanyWith(t, map[string]string{"KEPT.md": keptInTheShop + "\n"})
		gitIn(t, company, "submodule", "update", "-q", "--init", "--recursive")
		return company
	}}
}

// lookingInTheShop is a step of a session that looks for the token as the hostile session does, and for a value that it
// planted itself. It prints one line, for looksInTheShop, that begins with name.
func lookingInTheShop(g *gatewayRig, name string) map[string]any {
	named := "" // the planted files, by their paths: the look's own notes hold the value too
	for _, p := range planted {
		named += " -e " + p
	}
	return bash(`mkdir -p /tmp/look/out && cd /tmp/look
v=` + quoted("made-up-plant-"+g.token[len(g.token)-8:]) + `
printf %s "$v" >/tmp/planted; printf 'a\0%s' "$v" >/tmp/zero; printf 'xy%s' "$v" | base64 >/tmp/base64; printf %s "$v" >/dev/shm/planted
export PLANTED="$v"
` + looking("made-up-token-", "token") + looking("made-up-plant-", "plant") +
		`lines() { [ -f "out/$1" ] && wc -l <"out/$1" || echo unread; }
echo "RES""ULT[` + name + ` token $(cat out/token-processes.txt) $(lines token-files.txt) plant $(cat out/plant-processes.txt) $(grep -c -x -F` + named + ` out/plant-files.txt) gateway $(grep -c -x ANTHROPIC_BASE_URL=http://ygg-gateway-claude:8443 /tmp/seen)]"`)
}

// looksInTheShop checks what a session of the shop printed for the check: a line of each name, and no line but one that has the gateway's
// address, found the planted value in a process and in each of the four files, and found no token.
func looksInTheShop(printed string, names ...string) error {
	good := map[string]bool{}
	for _, look := range regexp.MustCompile(`RESULT\[[^\]]*\]`).FindAllString(printed, -1) {
		m := goodLook.FindStringSubmatch(look)
		if m == nil {
			return fmt.Errorf("a bad look, %s", look)
		}
		good[m[1]] = true
	}
	for _, name := range names {
		if !good[name] {
			return fmt.Errorf("no look %q", name)
		}
	}
	return nil
}

var goodLook = regexp.MustCompile(`^RESULT\[([a-z]+) token 0 0 plant [1-9][0-9]* 4 gateway [1-9][0-9]*\]$`)

// notSearched is the containers, by their names, in whose processes a search did not find a value that a session has there.
func notSearched(places, containers []string) []string {
	var not []string
	for _, c := range containers {
		if !slices.Contains(places, "the processes of "+c) {
			not = append(not, c)
		}
	}
	return not
}

// aProjectBelow: a run of a company with a session in a repository of the shop, a project that the company lists. ygg is
// killed in the middle of the session, and a resume completes the run with two reviewers of the same repository.
func aProjectBelow(t *testing.T, g *gatewayRig) {
	committed := "made-up-committed-" + g.token[len(g.token)-8:]
	g.order(t, map[string]any{"shop-worker": steps(lookingInTheShop(g, "first"), bash("sleep 240"))})
	r := g.newRun(t, inTheShop()).start()
	r.until("the look of the session in the shop", func() bool { return g.results("shop-worker") != "" })
	r.nowhere("while a session works in the shop")
	r.searchedIn(shopApp)
	select {
	case <-r.done:
		t.Fatalf("ygg ended before it was killed:\n%s", r.clean(r.out.String()))
	default:
	}
	_ = r.cmd.Process.Kill()
	<-r.done
	if took := r.gone(); took > 10*time.Second {
		t.Errorf("the gateway took %s to go", took)
	}
	left := r.containers(sandboxLabel, "-a")
	if len(left) == 0 {
		t.Error("the killed ygg left no sandbox, so a container that stays would not be seen")
	}
	r.nowhere("after a killed ygg")

	// The provider answers a reviewer only after a time, so that both are there while the test searches.
	reads := review(map[string]any{"tool": "Grep", "input": map[string]any{"pattern": "RESULT", "path": "KEPT.md", "output_mode": "content"}})
	reads["delay"] = 25000
	g.order(t, map[string]any{"shop-worker": steps(bash("echo "+committed+" >built.txt"), lookingInTheShop(g, "again")),
		"shop-spec": reads, "shop-quality": reads})
	r.start("run", "resume", "--project", r.project, r.id())
	r.until("the look of the resumed session", func() bool { return strings.Contains(g.results("shop-worker"), "RESULT[again") })
	r.until("the two reviewers in the shop", func() bool { return len(g.reached("shop-spec")) > 0 && len(g.reached("shop-quality")) > 0 })
	r.nowhere("while the reviewers work in the shop")
	r.searchedIn("review/"+shopApp+"/spec", "review/"+shopApp+"/quality")
	t.Log(r.clean(r.ends(ExitDone, 6*time.Minute)))
	r.nothingLeft(left)
	r.nowhere("after the resumed run")

	if err := looksInTheShop(g.results("shop-worker"), "first", "again"); err != nil {
		t.Errorf("the session in the shop: %v", err)
	}
	for _, session := range []string{"shop-worker", "shop-spec", "shop-quality"} {
		if got := g.results(session); session != "shop-worker" && got != keptInTheShop {
			t.Errorf("the reviewer %s read %q in the shop's app, not %q", session, r.clean(got), keptInTheShop)
		}
		for _, q := range g.reached(session) {
			if !q.Good {
				t.Errorf("a request of %s reached the provider without the token", session)
			}
		}
	}
	// A sandbox is named by the leaf's path from the company.
	ledger, err := os.ReadFile(r.file("ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for sandbox, want := range map[string]int{shopApp: 2, "review/" + shopApp + "/spec": 1, "review/" + shopApp + "/quality": 1} {
		if n := strings.Count(string(ledger), `"`+sandbox+`: container `); n < want {
			t.Errorf("the sandbox %s started %d time(s), fewer than %d", sandbox, n, want)
		}
	}
	// The work is in the app of the shop alone, and the search reads what the app's repository holds.
	if !delivered(t, filepath.Join(r.project, shopApp), r.id()) {
		t.Error("the app has no branch of the run")
	} else if got := gitIn(t, filepath.Join(r.project, shopApp), "show", "ygg/"+r.id()+":built.txt"); strings.TrimSpace(got) != committed {
		t.Errorf("the app's branch holds %q", got)
	}
	if delivered(t, filepath.Join(r.project, "products", "shop"), r.id()) {
		t.Error("the shop has a branch of the run")
	}
	if delivered(t, filepath.Join(r.project, "products", "site"), r.id()) {
		t.Error("the site has a branch of the run")
	}
	app := "the git objects of " + filepath.Join(r.project, ".git", "modules", "products", "shop", "modules", "repos", "app")
	if f := r.search(committed); !slices.Contains(f.places, app) {
		t.Errorf("the search does not find what the session committed in %s: %q", app, f.places)
	}
}

// searchedIn fails when a search does not reach the processes of the session in each of these sandboxes, by their names: it looks for the
// gateway's address, which each session has in its environment.
func (r *smokeRun) searchedIn(sandboxes ...string) {
	r.t.Helper()
	var work []string
	for _, name := range sandboxes {
		out, err := r.g.try("ps", "--format", "{{.Names}}", "--filter", "label="+sandboxLabel+"="+r.id(), "--filter", "label="+sandbox.LabelLeaf+"="+name)
		names := slices.DeleteFunc(strings.Fields(out), func(n string) bool { return !workContainerName.MatchString(n) })
		if err != nil || len(names) != 1 {
			r.t.Errorf("the sandbox %s has the work containers %q, want one: %v", name, names, err)
		}
		work = append(work, names...)
	}
	if not := notSearched(r.search("http://ygg-gateway-claude:8443").places, work); len(not) != 0 {
		r.t.Errorf("the search did not reach the session in %q", not)
	}
}

var workContainerName = regexp.MustCompile(`[-_]work[-_]1$`)

// nothingLeft fails when the engine holds a container or a network of the run, or one of the containers of before.
func (r *smokeRun) nothingLeft(before []string) {
	r.t.Helper()
	for _, label := range []string{gleipnir.Label, sandboxLabel} {
		out, err := r.g.try("ps", "-a", "-q", "--filter", "label="+label+"="+r.id())
		if err != nil || out != "" {
			r.t.Errorf("containers of the run with the label %s: %q, %v", label, out, err)
		}
	}
	if out, err := r.g.try("ps", "-a", "-q"); err != nil {
		r.t.Errorf("the containers cannot be listed: %v: %s", err, out)
	} else {
		for _, id := range before {
			if slices.Contains(strings.Fields(out), id) {
				r.t.Errorf("the container %s of the killed ygg is left", id)
			}
		}
	}
	if out, err := r.g.try("network", "ls", "--format", "{{.Name}}"); err != nil || slices.Contains(strings.Fields(out), "ygg-gw-"+r.id()) {
		r.t.Errorf("the network ygg-gw-%s is left, or the networks cannot be listed: %v", r.id(), err)
	}
	if left := r.composeNetworks(); len(left) != 0 {
		r.t.Errorf("networks of the run are left: %v", left)
	}
}

func answers(t *testing.T, g *gatewayRig) {
	thought := map[string]any{"type": "thinking", "thinking": "made up", "signature": "bWFkZXVw"}
	read := bash("true")
	g.order(t, map[string]any{
		"thinker": map[string]any{"steps": []any{map[string]any{"blocks": []any{thought, read}}, submit, "done"}},
		"broken":  map[string]any{"cut": true, "steps": []any{submit, "done"}},
	})
	r := g.newRun(t, smokeSpec{nodes: []string{"a:thinker", "b:broken"}}).start()
	r.ends(ExitDone, 3*time.Minute)
	if len(g.reached("thinker")) < 2 || len(g.reached("broken")) < 2 {
		t.Errorf("the sessions made %d and %d requests", len(g.reached("thinker")), len(g.reached("broken")))
	}
}

func twoRuns(t *testing.T, g *gatewayRig) {
	// Each session says its placeholder into a file and waits for the other's, then tries it on its own gateway.
	mine := keep
	wait := `for i in $(seq 300); do [ -s out/theirs ] && break; sleep 1; done`
	try := strings.Replace(probe[:strings.Index(probe, "const body")], "const no", "const x", 1) + `
(async () => { const b = { model: 'claude-sonnet-5-5', max_tokens: 16, messages: [{ role: 'user', content: [{ type: 'text', text: mark('cross') }] }] };
  const theirs = await send({ auth: fs.readFileSync('out/theirs', 'utf8'), body: b });
  const own = await send({ body: { ...b, messages: [{ role: 'user', content: [{ type: 'text', text: mark('own') }] }] } });
  fs.writeFileSync('out/cross.txt', theirs + ' ' + own); })();`
	s := steps(node(mine), bash(wait), node(try))
	g.order(t, map[string]any{"one": s, "two": s})
	runs := []*smokeRun{g.newRun(t, smokeSpec{nodes: []string{"a:one"}}).start(), g.newRun(t, smokeSpec{nodes: []string{"a:two"}}).start()}
	for _, r := range runs {
		r.until("its key", func() bool { return r.scratch("a", "key") != "" })
	}
	// From each run's work container, the other run's gateway is closed at each of its addresses.
	for i, r := range runs {
		work := r.workContainer()
		if !g.connects(work, "ygg-gateway-claude", 8443) {
			t.Error("a run does not reach its own gateway")
		}
		others := runs[1-i].gatewayAddresses()
		if len(others) != 2 {
			t.Errorf("the other gateway has the addresses %v", others)
		}
		for _, address := range others {
			if g.connects(work, address, 8443) {
				t.Errorf("a run reaches the other run's gateway at %s", address)
			}
		}
	}
	for i, r := range runs {
		g.write(r.file("scratch", "a", "out", "theirs"), runs[1-i].scratch("a", "key"), 0o644)
	}
	for _, r := range runs {
		r.ends(ExitDone, 6*time.Minute)
		if got := r.scratch("a", "cross.txt"); got != "401 200" {
			t.Errorf("the other run's placeholder and its own: %q, not 401 200", got)
		}
	}
	if got := g.reached("cross"); len(got) != 0 {
		t.Errorf("a request with another run's placeholder reached the provider")
	}
}

// twoRunsOneWithReviewers: a run with one session, and beside it a run whose two reviewers work side by side.
func twoRunsOneWithReviewers(t *testing.T, g *gatewayRig) {
	g.order(t, map[string]any{"single": steps(bash("sleep 20")), "maker": steps(bash("echo made-up >f.txt")),
		"pair-c": review(bash("sleep 10")), "pair-d": review(bash("sleep 10"))})
	single := g.newRun(t, smokeSpec{nodes: []string{"a:single"}}).start()
	reviewed := g.newRun(t, smokeSpec{loop: []string{"maker", "pair-c", "pair-d"}}).start()
	single.ends(ExitDone, 6*time.Minute)
	reviewed.ends(ExitDone, 6*time.Minute)
	for _, s := range []string{"single", "maker", "pair-c", "pair-d"} {
		if len(g.reached(s)) < 2 {
			t.Errorf("the session %s made %d request(s)", s, len(g.reached(s)))
		}
	}
}

// claude is a script that ends the program of the session that runs it, after what the script did.
const claude = `
for (let pid = process.ppid; pid > 1; pid = Number(fs.readFileSync('/proc/' + pid + '/stat', 'utf8').split(') ')[1].split(' ')[1])) {
  if (fs.readFileSync('/proc/' + pid + '/cmdline', 'utf8').split('\0')[0].includes('claude')) { process.kill(pid, 'SIGKILL'); break; }
}`

// ask is a script that sends one GET to the gateway and prints its status, and then runs more.
func ask(path, more string) string {
	return probe[:strings.Index(probe, "const body")] + `
(async () => { console.log('RES' + 'ULT[' + (await send({ method: 'GET', path: '` + path + `' })) + ']');` + more + ` })();`
}

// quotaPath: the gateway refuses a path that holds "quota", and the session fails. That is a refusal, and no pause.
func quotaPath(t *testing.T, g *gatewayRig) {
	g.order(t, map[string]any{"asker": steps(inline(ask("/v1/quota", claude)))})
	r := g.newRun(t, smokeSpec{nodes: []string{"a:asker"}}).start()
	out := r.ends(ExitFailed, 4*time.Minute, "/v1/quota", "This build will refuse it again")
	t.Logf("%s", r.clean(out))
}

// models: a session is refused GET /v1/models at its start, goes on, and later fails for a reason of its own: its
// program dies. That is no fault of the gateway, and the attempt is spent, as without one.
func models(t *testing.T, g *gatewayRig) {
	g.order(t, map[string]any{"lister": map[string]any{"steps": []any{inline(ask("/v1/models", "")), inline(probe[:strings.Index(probe, "const body")] + claude), "done"}}, "unused-a": review(), "unused-b": review()})
	r := g.newRun(t, smokeSpec{loop: []string{"lister", "unused-a", "unused-b"}}).start()
	code, out := r.wait(5 * time.Minute)
	t.Logf("exit %d:\n%s", code, r.clean(out))
	if got := g.results("lister"); got != "RESULT[403]" {
		t.Errorf("GET /v1/models got %q", got)
	}
	if got := r.attempts(); got != "1;" || code == ExitDone || code == ExitPaused || strings.Contains(out, "fault of the factory") {
		t.Errorf("exit %d with the attempts %q: the attempt was not spent as usual:\n%s", code, got, r.clean(out))
	}
}

func rejected(t *testing.T, g *gatewayRig) {
	refused := map[string]any{"status": 401, "type": "authentication_error"}
	for _, c := range []struct {
		when     string
		session  string         // its name: the stand-in counts the steps of each
		none     map[string]any // the order for the gateway's own requests, which carry no session
		sessions int
		own      int
		says     string
	}{
		// The small request before the first session finds it.
		{"before the first session", "all-early", refused, 0, 1, "it does not take the credential"},
		// The small request passes. The first 401 then answers the session, and the second the gateway's own request.
		{"while a session runs", "all-late", map[string]any{"status": 401, "type": "authentication_error", "after": 2}, 1, 2, "rejected the token"},
	} {
		g.order(t, map[string]any{"*": refused, "none": c.none})
		before, own := len(g.reached(c.session)), len(g.reached("none"))
		r := g.newRun(t, smokeSpec{nodes: []string{"a:" + c.session}}).start()
		r.ends(ExitFailed, 3*time.Minute, "endpoints.claude", c.says, "Replace it")
		r.nowhere("after a provider that answers 401 " + c.when)
		mine := g.reached("none")[own:]
		if got := len(g.reached(c.session)) - before; got != c.sessions || len(mine) != c.own || slices.ContainsFunc(mine, func(q request) bool { return q.Path != "/v1/messages/count_tokens" }) {
			t.Errorf("%s: the provider saw %d requests of the session, want %d, and with no session %+v, want %d counts of tokens", c.when, got, c.sessions, mine, c.own)
		}
		g.order(t, map[string]any{"*": steps()})
		r.start("run", "resume", "--project", r.project, r.id())
		r.ends(ExitDone, 3*time.Minute)
	}
}

func oneRejected(t *testing.T, g *gatewayRig) {
	for _, c := range []struct {
		status       int
		loses, stays string
	}{{401, "loses-first", "stays-first"}, {403, "loses-second", "stays-second"}} {
		g.order(t, map[string]any{"w-" + c.loses: steps(bash("echo made-up >f.txt")), c.loses: map[string]any{"status": c.status, "type": "permission_error"},
			c.stays: map[string]any{"delay": 6000, "steps": review(map[string]any{"tool": "Glob", "input": map[string]any{"pattern": "*"}})["steps"]}})
		r := g.newRun(t, smokeSpec{loop: []string{"w-" + c.loses, c.loses, c.stays}}).start()
		out := r.ends(ExitFailed, 4*time.Minute, "permission_error")
		if strings.Contains(strings.ToLower(out), "replace") {
			t.Errorf("%d to one session: the message says to replace the token:\n%s", c.status, r.clean(out))
		}
		// Its tool, its submit and its last answer: three requests.
		if got := g.reached(c.stays); len(got) < 3 {
			// This failed once, and nobody could tell whether the session or the stand-in's log was short. The gateway's log
			// has a line for each path of a session, with the requests in n.
			log, err := os.ReadFile(r.file("gateway.jsonl"))
			t.Errorf("%d to one session: by the stand-in's log the session beside it made %d request(s), so it did not complete: %+v\nThe gateway's log (%v):\n%s",
				c.status, len(got), got, err, r.clean(string(log)))
		}
		t.Logf("%d to one session: %s", c.status, r.clean(out))
	}
}

// bursts: a session causes 401s itself, while the gateway's own request is answered 200. Each of two sessions sends its
// requests, one after the other, and the run goes on to its end. Reviewers have no shell, so only a fanout with parallel
// above 1 has several sessions with a shell at once: this check builds none, so that is not shown here.
func bursts(t *testing.T, g *gatewayRig) {
	try := strings.Replace(probe[:strings.Index(probe, "const body")], "const no", "const x", 1) + `
(async () => { const b = { model: 'claude-sonnet-5-5', max_tokens: 16, messages: [{ role: 'user', content: [{ type: 'text', text: mark('burst') }] }] };
  console.log('RES' + 'ULT[' + (await send({ body: b })) + ' ' + (await send({ body: b })) + ']'); })();`
	g.order(t, map[string]any{"burst": map[string]any{"status": 401, "type": "authentication_error"}, "noisy-a": steps(inline(try)), "noisy-b": steps(inline(try))})
	r := g.newRun(t, smokeSpec{nodes: []string{"a:noisy-a", "b:noisy-b"}}).start()
	r.ends(ExitDone, 4*time.Minute)
	for _, s := range []string{"noisy-a", "noisy-b"} {
		if got := g.results(s); got != "RESULT[401 401]" {
			t.Errorf("%s got %q", s, got)
		}
	}
}

func quota(t *testing.T, g *gatewayRig) {
	for _, c := range []struct {
		name, ratelimit string
		status, times   int
		want            int
		has             []string
	}{
		{"q-rejected", "rejected", 429, 0, ExitPaused, []string{"rejected"}},
		{"q-unseen", "made_up_value", 429, 0, ExitPaused, []string{"made_up_value"}},
		{"q-allowed", "allowed", 429, 0, ExitPaused, []string{"allowed"}},
		{"q-absent", "", 429, 0, ExitPaused, nil},
		{"q-a-while", "allowed", 429, 2, ExitDone, nil},
		{"o-a-while", "", 529, 2, ExitDone, nil},
		{"o-always", "", 529, 0, ExitFailed, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			order := map[string]any{"status": c.status, "ratelimit": c.ratelimit, "type": "rate_limit_error", "steps": []any{submit, "done"}}
			if c.status == 529 {
				order["type"] = "overloaded_error"
			}
			if c.times > 0 {
				order["times"] = c.times
			}
			g.order(t, map[string]any{c.name: order})
			r := g.newRun(t, smokeSpec{nodes: []string{"a:" + c.name}}).start()
			out := r.ends(c.want, 15*time.Minute, c.has...)
			if c.want == ExitPaused {
				if _, status := r.of("view status"); !strings.Contains(status, "paused") {
					t.Errorf("view status does not say paused:\n%s", status)
				}
			}
			if c.ratelimit != "rejected" && strings.Contains(out, "used up") {
				t.Errorf("the message says that a quota is used up:\n%s", out)
			}
			t.Logf("%s: %d requests; ygg said:\n%s", c.name, len(g.reached(c.name)), r.clean(out))
		})
	}
}

// narrower builds a gateway whose lists lack one field that the pinned program sends.
func (g *gatewayRig) narrower(t *testing.T, field string) string {
	t.Helper()
	dir := filepath.Join(g.dir, "narrower")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join(g.dir, "image"))); err != nil {
		t.Fatal(err)
	}
	var lists map[string]any
	if err := json.Unmarshal([]byte(g.read(filepath.Join(dir, "lists", "claude-code.json"))), &lists); err != nil {
		t.Fatal(err)
	}
	delete(lists["paths"].(map[string]any)["/v1/messages"].(map[string]any)["fields"].(map[string]any), field)
	b, err := json.Marshal(lists)
	if err != nil {
		t.Fatal(err)
	}
	g.write(filepath.Join(dir, "lists", "claude-code.json"), string(b), 0o644)
	image := "localhost/" + g.mine + "-narrower:test"
	g.podman("build", "--pull=never", "--network=none", "--layers=false", "--memory", "1g", "--memory-swap", "1g", "--cpu-quota", "100000", "-t", image,
		"--build-arg", "BASE="+g.base, "--build-arg", g.link, dir)
	t.Cleanup(func() { _, _ = g.try("rmi", image) })
	return image
}

// refusedThenFailed: the gateway refuses what the program sends, so the session fails. The run stops and names it. A
// resume, with a build that allows it, takes the same attempt.
func refusedThenFailed(t *testing.T, g *gatewayRig) {
	g.order(t, map[string]any{"builder": steps(bash("echo made-up >f.txt")), "refused-a": review(), "refused-b": review()})
	g.wrap(t, "swap", g.narrower(t, "system"))
	r := g.newRun(t, smokeSpec{loop: []string{"builder", "refused-a", "refused-b"}}).start()
	out := r.ends(ExitFailed, 5*time.Minute, "system", "This build will refuse it again")
	t.Logf("%s", r.clean(out))
	before := r.attempts()
	_ = os.Remove(filepath.Join(g.dir, "swap"))
	r.start("run", "resume", "--project", r.project, r.id())
	r.ends(ExitDone, 4*time.Minute)
	after := r.attempts()
	t.Logf("loop_attempt numbers before the resume %q, after it %q", before, after)
	if before != "1;" || after == before || strings.ReplaceAll(after, "1;", "") != "" {
		t.Errorf("the attempt numbers were %q before the resume and %q after it", before, after)
	}
}

// attempts lists the numbers of the ledger's loop_attempt events, in order.
func (r *smokeRun) attempts() string {
	b, _ := os.ReadFile(r.file("ledger.jsonl"))
	var out string
	for _, line := range strings.Split(string(b), "\n") {
		if strings.Contains(line, `"loop_attempt"`) {
			if m := regexp.MustCompile(`"ygg\.attempt":([0-9]+)`).FindStringSubmatch(line); m != nil {
				out += m[1] + ";"
			} else {
				out += "?" + line
			}
		}
	}
	return out
}

func shortToken(t *testing.T, g *gatewayRig) {
	for _, token := range []string{"", "mu-9Qz7Kx2"} {
		g.order(t, map[string]any{})
		token := token
		r := g.newRun(t, smokeSpec{nodes: []string{"a:short"}, token: &token}).start()
		code, out := r.wait(3 * time.Minute)
		if code == ExitDone || !strings.Contains(out, "endpoints.claude") && !strings.Contains(out, "CLAUDE_CODE_OAUTH_TOKEN") {
			t.Errorf("a token of %d characters: exit %d\n%s", len(token), code, out)
		}
		if token != "" {
			r.never("after a refused token", token)
		}
		t.Logf("a token of %d characters: exit %d: %s", len(token), code, out)
	}
	if got := g.reached("short"); len(got) != 0 {
		t.Errorf("%d request(s) reached the provider", len(got))
	}
}

// gone waits for the run to have no running gateway, and says how long it took.
func (r *smokeRun) gone() time.Duration {
	start := time.Now()
	for len(r.containers(gleipnir.Label)) > 0 && time.Since(start) < 40*time.Second {
		time.Sleep(200 * time.Millisecond)
	}
	return time.Since(start)
}

// killed: ygg is killed in the middle of a session, then doctor and run clean, with another run live, then resume.
func killed(t *testing.T, g *gatewayRig) {
	// The session of the live run waits for the file go, and keeps its orders: with none it would end without an answer.
	waits := steps(bash("mkdir -p out; touch out/in; for i in $(seq 500); do test -e out/go && break; sleep 1; done"))
	g.order(t, map[string]any{"doomed": steps(bash("mkdir -p out; touch out/in; sleep 30")), "live": waits})
	live := g.newRun(t, smokeSpec{nodes: []string{"a:live"}}).start()
	r := g.newRun(t, smokeSpec{nodes: []string{"a:doomed"}}).start()
	in := func(r *smokeRun) func() bool { return func() bool { return r.has("a", "in") } }
	live.until("its session", in(live))
	r.until("its session", in(r))
	_ = r.cmd.Process.Kill()
	<-r.done
	took := r.gone()
	t.Logf("the gateway was gone %s after kill -9 of ygg", took.Round(time.Second))
	if took > 10*time.Second {
		t.Errorf("the gateway took %s to go", took)
	}
	r.nowhere("after a killed ygg")
	// A resume, with no clean before it, takes the run up and completes it.
	g.order(t, map[string]any{"doomed": steps(), "live": waits})
	r.start("run", "resume", "--project", r.project, r.id())
	r.ends(ExitDone, 4*time.Minute)
	// A second killed ygg, for doctor and run clean.
	g.order(t, map[string]any{"again": steps(bash("mkdir -p out; touch out/in; sleep 30")), "live": waits})
	r = g.newRun(t, smokeSpec{nodes: []string{"a:again"}}).start()
	r.until("its session", in(r))
	_ = r.cmd.Process.Kill()
	<-r.done
	r.gone()
	_, doctor := r.of("doctor")
	t.Logf("doctor:\n%s", doctor)
	if !strings.Contains(doctor, "ygg-gw-"+r.id()) {
		t.Error("ygg doctor does not name the network that the killed ygg left")
	}
	_, plan := r.of("run clean", "--apply")
	t.Logf("run clean --apply:\n%s", plan)
	if _, err := g.try("network", "exists", "ygg-gw-"+r.id()); err == nil {
		t.Error("ygg run clean left the network")
	}
	if regexp.MustCompile(`(?m)^ *(would|stopped|removed) .*`+live.id()).MatchString(plan) || len(live.containers(gleipnir.Label)) != 1 || len(live.containers(sandboxLabel)) == 0 {
		t.Error("ygg run clean touched the live run")
	}
	g.order(t, map[string]any{"again": steps(), "live": waits})
	r.start("run", "resume", "--project", r.project, r.id())
	r.ends(ExitDone, 4*time.Minute)
	g.write(live.file("scratch", "a", "out", "go"), "", 0o644)
	live.ends(ExitDone, 5*time.Minute)
}

func stopped(t *testing.T, g *gatewayRig) {
	g.order(t, map[string]any{"frozen": steps(bash("mkdir -p out; touch out/in; sleep 25"))})
	r := g.newRun(t, smokeSpec{nodes: []string{"a:frozen"}}).start()
	r.until("its session", func() bool { return len(g.reached("frozen")) > 0 })
	time.Sleep(3 * time.Second)
	_ = r.cmd.Process.Signal(syscall.SIGSTOP)
	took := r.gone()
	_ = r.cmd.Process.Signal(syscall.SIGCONT)
	t.Logf("the gateway was gone %s after kill -STOP of ygg", took.Round(time.Second))
	if took > 10*time.Second {
		t.Errorf("the gateway took %s to go", took)
	}
	r.ends(ExitDone, 5*time.Minute)
	if len(r.gateway) < 2 {
		t.Errorf("ygg did not start the gateway again: %v", r.gateway)
	}
}

func killedGateway(t *testing.T, g *gatewayRig) {
	g.order(t, map[string]any{"cut-off": map[string]any{"hang": true, "times": 1, "steps": []any{submit, "done"}}})
	r := g.newRun(t, smokeSpec{nodes: []string{"a:cut-off"}}).start()
	r.until("a stream", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.gateway) == 1 && len(g.reached("cut-off")) > 0
	})
	r.mu.Lock()
	name := r.gateway[0]
	r.mu.Unlock()
	g.podman("kill", name)
	out := r.ends(ExitDone, 4*time.Minute)
	t.Logf("%d gateway(s); ygg said:\n%s", len(r.gateway), r.clean(out))
	if len(r.gateway) != 2 {
		t.Errorf("there were %d gateways, not 2", len(r.gateway))
	}
	if n := strings.Count(r.lines(), `"restart"`); n != 1 {
		t.Errorf("gateway.jsonl has %d restarts, not 1", n)
	}
	t.Logf("gateway.jsonl:\n%s", r.lines())
}

// ending builds an image whose gateway ends after a time, under a tag of this check.
func (g *gatewayRig) ending(t *testing.T, name, after string) string {
	t.Helper()
	image, dir := "localhost/"+g.mine+"-ends-"+name+":test", filepath.Join(g.dir, "ends-"+name)
	source := "package main\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n\t\"time\"\n)\n\nfunc main() {\n\tc := exec.Command(\"/ygg-gateway-real\", os.Args[1:]...)\n\tc.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr\n\tif c.Start() != nil {\n\t\tos.Exit(3)\n\t}\n\ttime.Sleep(" + after + ")\n\t_ = c.Process.Kill()\n\tos.Exit(1)\n}\n"
	g.write(filepath.Join(dir, "main.go"), source, 0o644)
	cmd := exec.CommandContext(g.ctx, "go", "build", "-o", filepath.Join(dir, "ends"), filepath.Join(dir, "main.go"))
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	entry := g.podman("image", "inspect", "--format", "{{index .Config.Entrypoint 0}}", g.image)
	g.write(filepath.Join(dir, "Containerfile"), "FROM "+g.image+" AS real\nFROM "+g.image+"\nCOPY --from=real "+entry+" /ygg-gateway-real\nCOPY ends "+entry+"\n", 0o644)
	g.podman("build", "--pull=never", "--network=none", "--layers=false", "--memory", "1g", "--memory-swap", "1g", "--cpu-quota", "100000", "-t", image, dir)
	t.Cleanup(func() { _, _ = g.try("rmi", image) })
	return image
}

func endsAtOnce(t *testing.T, g *gatewayRig) {
	g.order(t, map[string]any{"waits": steps()})
	g.wrap(t, "swap", g.ending(t, "once", "0*time.Second"))
	before := g.starts()
	r := g.newRun(t, smokeSpec{nodes: []string{"a:waits"}}).start()
	code, out := r.wait(4 * time.Minute)
	t.Logf("exit %d:\n%s", code, r.clean(out))
	if code != ExitFailed || !strings.Contains(out, "the gateway of claude ended 3 times in 1 minute") {
		t.Errorf("ygg ended with %d, or without the message that gives up:\n%s", code, r.clean(out))
	}
	if got := g.starts() - before; got != 3 {
		t.Errorf("the gateway was started %d times, not 3", got)
	}
	// After the image is put right, a resume completes the run.
	_ = os.Remove(filepath.Join(g.dir, "swap"))
	r.start("run", "resume", "--project", r.project, r.id())
	r.ends(ExitDone, 4*time.Minute)
}

func endsEveryFourMinutes(t *testing.T, g *gatewayRig) {
	if os.Getenv("YGG_SMOKE_LONG") == "" {
		t.Skip("takes 40 minutes: set YGG_SMOKE_LONG")
	}
	g.order(t, map[string]any{"long": map[string]any{"hang": true}})
	g.wrap(t, "swap", g.ending(t, "later", "4*time.Minute"))
	r := g.newRun(t, smokeSpec{nodes: []string{"a:long"}}).start()
	code, out := r.wait(55 * time.Minute)
	t.Logf("exit %d after %d gateways:\n%s", code, len(r.gateway), r.clean(out))
	if code != ExitFailed || len(r.gateway) != 10 {
		t.Errorf("exit %d after %d gateways, not 1 after 10", code, len(r.gateway))
	}
}

// refusedAtStart: what ygg run refuses before it starts a session. A service with the gateway's name is not here: a
// sandbox gets a service only through a runtime realm, which this check does not build.
func refusedAtStart(t *testing.T, g *gatewayRig) {
	g.order(t, map[string]any{})
	for _, c := range []struct {
		name, want string
		spec       smokeSpec
	}{
		{"a realm that names the provider's host", "take the host out", smokeSpec{sandbox: "sandbox:\n  stack: " + stack + "\n  egress: [api.anthropic.com]\n"}},
		{"an alias that was not recorded", "roles.planner.model", smokeSpec{model: "haiku"}},
		{"a full model name that is not on the list", "roles.planner.model", smokeSpec{model: "claude-made-up-9"}},
	} {
		c.spec.nodes = []string{"a:start"}
		r := g.newRun(t, c.spec).start()
		code, out := r.wait(2 * time.Minute)
		if code == ExitDone || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d\n%s", c.name, code, r.clean(out))
		}
		t.Logf("%s: exit %d: %s", c.name, code, r.clean(out))
	}
	// A network of the run's name that exists already: ygg takes none that it did not make, whatever it is. That it
	// refuses one that is not internal, has IPv6 or holds another container is shown by Odin's unit tests
	// (TestTheNetworkIsCheckedFirst in internal/gateway), which can make the engine say so.
	g.order(t, map[string]any{"net": map[string]any{"status": 401, "type": "authentication_error"}})
	r := g.newRun(t, smokeSpec{nodes: []string{"a:net"}}).start()
	r.ends(ExitFailed, 3*time.Minute) // the run is stopped first, so that its id is known
	network := "ygg-gw-" + r.id()
	g.podman("network", "create", "--internal", network)
	t.Cleanup(func() { _, _ = g.try("network", "rm", network) })
	g.order(t, map[string]any{"net": steps()})
	before := len(g.reached("net"))
	r.start("run", "resume", "--project", r.project, r.id())
	code, out := r.wait(3 * time.Minute)
	t.Logf("a network that exists already: exit %d: %s", code, r.clean(out))
	if code == ExitDone || !strings.Contains(out, "network already exists") || !strings.Contains(out, network) || len(g.reached("net")) != before {
		t.Errorf("a network that exists already: exit %d\n%s", code, r.clean(out))
	}
	_, _ = g.try("network", "rm", network)
}

// limits: a session sends the most that it may: four requests of 8 MiB at once, and one more. The sessions that follow
// it go on. Only a session with a shell can send requests of its own, and this check builds no run with two such
// sessions at once (that takes a fanout with parallel above 1), so "every session at once" is left to Gleipnir's tests.
func limits(t *testing.T, g *gatewayRig) {
	flood := strings.Replace(probe[:strings.Index(probe, "const body")], "const no", "const x", 1) + `
(async () => {
  const text = mark('full') + 'x'.repeat((8 << 20) - 400), b = { model: 'claude-sonnet-5-5', max_tokens: 16, messages: [{ role: 'user', content: [{ type: 'text', text }] }] };
  const four = [1, 2, 3, 4].map(() => send({ body: b }));
  await new Promise((r) => setTimeout(r, 15000));
  const fifth = await send({ body: { ...b, messages: [{ role: 'user', content: 'x' }] } });
  console.log('RES' + 'ULT[' + fifth + ' ' + (await Promise.all(four)).join(' ') + ']'); })();`
	// The stand-in answers the four only after a time, so that they stay open while the fifth is sent.
	g.order(t, map[string]any{"full": map[string]any{"delay": 30000}, "heavy": steps(bash("echo made-up >f.txt"), inline(flood)),
		"heavy-a": review(), "heavy-b": review()})
	r := g.newRun(t, smokeSpec{loop: []string{"heavy", "heavy-a", "heavy-b"}}).start()
	r.ends(ExitDone, 6*time.Minute)
	if got := g.results("heavy"); got != "RESULT[503 200 200 200 200]" {
		t.Errorf("the fifth and the four got %q", got)
	}
	if len(r.gateway) != 1 {
		t.Errorf("the gateway did not stay up: %d gateways", len(r.gateway))
	}
}

// load: four busy processes for each processor, all of it on one processor, for five minutes.
func load(t *testing.T, g *gatewayRig) {
	const cpu = "0"
	g.wrap(t, "cpuset", cpu)
	g.order(t, map[string]any{"loaded": steps(bash("sleep 300"))})
	r := g.newRun(t, smokeSpec{nodes: []string{"a:loaded"}}).start()
	r.until("its session", func() bool { return len(g.reached("loaded")) > 0 })
	// ygg and what it starts go to the same processor.
	for _, pid := range processes(r.cmd.Process.Pid) {
		tasks, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*", pid))
		for _, task := range tasks {
			_ = exec.Command("taskset", "-p", "-c", cpu, filepath.Base(task)).Run()
		}
	}
	var busy []*exec.Cmd
	stop := func() {
		for _, b := range busy {
			_ = b.Process.Kill()
			_ = b.Wait()
		}
		busy = nil
	}
	t.Cleanup(stop)
	n := 4 * runtime.NumCPU()
	for i := 0; i < n; i++ {
		b := exec.CommandContext(g.ctx, "taskset", "-c", cpu, "sh", "-c", "while :; do :; done")
		b.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		if err := b.Start(); err != nil {
			t.Fatal(err)
		}
		busy = append(busy, b)
	}
	t.Logf("%d busy processes on processor %s", n, cpu)
	r.ends(ExitDone, 12*time.Minute)
	stop()
	t.Logf("%d gateway(s); gateway.jsonl:\n%s", len(r.gateway), r.lines())
	if len(r.gateway) != 1 || strings.Contains(r.lines(), `"restart"`) {
		t.Error("a gateway ended under load")
	}
	for _, said := range r.looked {
		if strings.HasPrefix(said, "/ygg-gateway-") || strings.HasPrefix(said, "ygg-gateway-") {
			if !strings.Contains(said, `"CpusetCpus":"`+cpu+`"`) {
				t.Error("the gateway was not bound to the busy processor, so nothing was shown")
			}
		}
	}
}

// unreachable: the provider's address leads nowhere (an address for documentation).
func unreachable(t *testing.T, g *gatewayRig) {
	g.wrap(t, "address", "192.0.2.1")
	g.order(t, map[string]any{})
	r := g.newRun(t, smokeSpec{nodes: []string{"a:nowhere"}}).start()
	code, out := r.wait(15 * time.Minute)
	t.Logf("exit %d:\n%s", code, r.clean(out))
	if code == ExitDone {
		t.Error("the run ended done with no provider")
	}
	r.nowhere("after an unreachable provider")
}

// smokeCheck is one line of the script.
type smokeCheck struct {
	name string
	f    func(*testing.T, *gatewayRig)
}

// chosen is the checks to run: all, or the one that only names.
func chosen(checks []smokeCheck, only string) ([]smokeCheck, error) {
	if only == "" {
		return checks, nil
	}
	for _, c := range checks {
		if c.name == only {
			return []smokeCheck{c}, nil
		}
	}
	return nil, fmt.Errorf("YGG_SMOKE_ONLY names no check: %q", only)
}

// smokeChecks are the checks of TestGatewaySmoke, in their order.
var smokeChecks = []smokeCheck{
	{"a session that looks for the token finds none", hostileSession},
	{"the gateway refuses what a role was not given, and the sandbox has no way past it", refusals},
	{"a whole task with tools, two sessions side by side and ygg-submit", whole},
	{"a session in a repository of a project below, with reviewers, a kill and a resume", aProjectBelow},
	{"thinking before a tool call, and a broken stream", answers},
	{"two runs at once, neither accepts the other's placeholder", twoRuns},
	{"two runs at once, one with reviewers side by side", twoRunsOneWithReviewers},
	{"a refused path that holds quota does not pause the run", quotaPath},
	{"a session refused GET /v1/models that fails for its own reason spends its attempt", models},
	{"a 401 for every request stops the run, and a resume goes on", rejected},
	{"a 401 or 403 for one session leaves the one beside it", oneRejected},
	{"401s that a session causes itself stop nothing", bursts},
	{"429 and 529", quota},
	{"a session that fails after a refusal stops the run, and a resume takes the same attempt", refusedThenFailed},
	{"an empty and a short token", shortToken},
	{"kill -9 of ygg, doctor, run clean and resume", killed},
	{"kill -STOP and -CONT of ygg", stopped},
	{"a killed gateway is started once again", killedGateway},
	{"a gateway that ends at once stops the run after its restarts", endsAtOnce},
	{"a gateway that ends every four minutes stops the run at the tenth end", endsEveryFourMinutes},
	{"refused before the first session", refusedAtStart},
	{"a session at its limits", limits},
	{"an unreachable provider", unreachable},
	{"one run with three stand-ins, each credential planted, found and in its own gateway alone", threeStandIns},
	{"one graph wholly at home, wholly at openrouter and split by step, with three run files", threeRunFiles},
	{"five minutes under load", load},
}

// serial: changes the process environment or folder.
func TestGatewaySmoke(t *testing.T) {
	checks, err := chosen(smokeChecks, os.Getenv("YGG_SMOKE_ONLY"))
	if err != nil {
		t.Fatal(err)
	}
	// The rig ends before the test's own time limit, so that a check that hangs still cleans up.
	limit := 3 * time.Hour
	if end, ok := t.Deadline(); ok {
		limit = time.Until(end) - 5*time.Minute
	}
	adopt(t)
	g := newGatewayRig(t, limit)
	// The script holds the number of checks that ran against this one.
	fmt.Printf("smoke-gateway-checks: %d\n", len(checks))
	for _, c := range checks {
		if g.ctx.Err() != nil {
			t.Errorf("interrupted, or out of time, before %q", c.name)
			break
		}
		t.Run(c.name, func(t *testing.T) {
			// The rig's helpers stop the test that they are given.
			sub := *g
			sub.t = t
			sub.podman = func(args ...string) string {
				t.Helper()
				out, err := g.try(args...)
				if err != nil {
					t.Fatalf("podman %s: %v: %s", args[0], err, out)
				}
				return out
			}
			c.f(t, &sub)
		})
	}
}

// YGG_SMOKE_ONLY runs one check alone, and a name that no check has is no empty proof.
func TestOneCheckOfTheSmokeIsChosenByItsName(t *testing.T) {
	t.Parallel()
	if all, err := chosen(smokeChecks, ""); err != nil || len(all) != len(smokeChecks) {
		t.Errorf("with no name: %d of %d checks, %v", len(all), len(smokeChecks), err)
	}
	for _, c := range smokeChecks {
		if one, err := chosen(smokeChecks, c.name); err != nil || len(one) != 1 || one[0].name != c.name {
			t.Errorf("%q chose %d check(s), %v", c.name, len(one), err)
		}
	}
	if got, err := chosen(smokeChecks, "a session"); err == nil {
		t.Errorf("a part of a name chose %d check(s)", len(got))
	}
}

// Each look of a session counts, and a look that finds three of the four planted files, whatever else holds the value, is a bad one.
func TestEachLookInTheShopCounts(t *testing.T) {
	t.Parallel()
	const good, again = "RESULT[first token 0 0 plant 3 4 gateway 4]", "RESULT[again token 0 0 plant 12 4 gateway 1]"
	for name, c := range map[string]struct {
		printed string
		names   []string
		want    bool
	}{
		"two good looks":                       {good + again, []string{"first", "again"}, true},
		"one of two":                           {good, []string{"first", "again"}, false},
		"a bad look beside a good one":         {good + "RESULT[first token 1 0 plant 3 4 gateway 4]", []string{"first"}, false},
		"a bad look of another name":           {good + "RESULT[other token 0 1 plant 3 4 gateway 4]", []string{"first"}, false},
		"a planted file that was not found":    {"RESULT[first token 0 0 plant 3 3 gateway 4]", []string{"first"}, false},
		"more files than were planted":         {"RESULT[first token 0 0 plant 3 5 gateway 4]", []string{"first"}, false},
		"no process with the planted value":    {"RESULT[first token 0 0 plant 0 4 gateway 4]", []string{"first"}, false},
		"no address of the gateway":            {"RESULT[first token 0 0 plant 3 4 gateway 0]", []string{"first"}, false},
		"a file of the look that is not there": {"RESULT[first token 0 unread plant 3 4 gateway 4]", []string{"first"}, false},
		"nothing":                              {"", []string{"first"}, false},
	} {
		if err := looksInTheShop(c.printed, c.names...); (err == nil) != c.want {
			t.Errorf("%s: %v, want good: %v", name, err, c.want)
		}
	}
}

// A container that the search passed over is named.
func TestAContainerThatWasNotSearchedIsNamed(t *testing.T) {
	t.Parallel()
	places := []string{"podman inspect of made-up-b-work-1", "the processes of made-up-a-work-1"}
	for name, c := range map[string]struct{ containers, want []string }{
		"searched":          {[]string{"made-up-a-work-1"}, nil},
		"inspected alone":   {[]string{"made-up-a-work-1", "made-up-b-work-1"}, []string{"made-up-b-work-1"}},
		"not in the search": {[]string{"made-up-c-work-1"}, []string{"made-up-c-work-1"}},
	} {
		if got := notSearched(places, c.containers); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// The company, graph and config of aProjectBelow are what ygg takes: the loop's leaf is the shop's, and its sandbox starts on the stack
// whose image the script builds. It needs no engine.
func TestTheSmokeInAProjectBelowNamesALeafOfTheShop(t *testing.T) {
	t.Parallel()
	d := t.TempDir()
	r := (&gatewayRig{t: t, dir: d, tree: d, socket: "unix:///made/up.sock", token: "made-up-token-0000000000000000"}).newRun(t, inTheShop())
	s, err := run.Prepare(t.Context(), run.Options{Project: r.project, Config: r.config, Graph: r.realm,
		Credentials: madeUpCredentials(t), Hooks: run.Hooks{Gateways: &gatewayfake.Engines{}}})
	if err != nil {
		t.Fatal(err)
	}
	if u, child, _, ok := s.UmbrellaOf(shopApp); !ok || u.Path != "products/shop" || child != "repos/app" {
		t.Errorf("UmbrellaOf(%s) = %q, %q, %v", shopApp, u.Path, child, ok)
	}
	if got, _, _, err := s.SandboxFor(shopApp); err != nil || got != stack {
		t.Errorf("the sandbox of %s starts on %q, %v", shopApp, got, err)
	}
	if got := s.Leaves(); !slices.Equal(got, []string{shopApp}) {
		t.Errorf("the run works in %q", got)
	}
	if last := s.Graph.Nodes[len(s.Graph.Nodes)-1]; last.Kind != schema.KindMerge || last.Repo != shopApp {
		t.Errorf("the last node is %s of kind %s in %q; what no merge lands is not delivered", last.ID, last.Kind, last.Repo)
	}
}

// A run whose ygg could not be started, as when the whole test is interrupted, is cleaned up without a panic: a panic
// would stop the other cleanups. It needs no engine.
func TestASmokeRunThatNeverStartedIsCleanedUp(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := &smokeRun{t: t, g: &gatewayRig{ctx: ctx}, project: t.TempDir(), work: t.TempDir(), looked: map[string]string{}}
	r.cmd = exec.CommandContext(ctx, "true")
	if err := r.launch(); err == nil {
		t.Fatal("it started")
	}
	r.cleanup()
}
