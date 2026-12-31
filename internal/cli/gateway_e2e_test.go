//go:build sandbox

package cli

// One run with a Claude Code role on a real engine, with a stand-in for the provider (change
// credential-gateway-claude-code). The token is made up here. The ygg under test is built as it is released. A podman
// wrapper, which the test builds and puts first on ygg's PATH, is all that differs: it takes the test's build of the
// gateway's image, which trusts the test's certificate alone, and writes the stand-in's address in place of the
// provider's in the lines that ygg gives the gateway. It ends with an error and starts nothing for a line that it does
// not know, so no run of the test reaches the provider. It looks the provider's name up, as ygg does, and no more. It
// also gives each compose call a compose file of the test's, so that the sandbox's containers have their limits from
// their creation.
//
// It needs YGG_SANDBOX_ENGINE and YGG_SANDBOX_TREE (see gleipnir/sandbox/integration_test.go) and the factory's images,
// which it does not build. Every container and build that it asks for has at most one CPU and 1 GB:
//
//	go test -tags sandbox -run '^TestARunThroughTheGatewayOnARealEngine$' -v -timeout 20m ./internal/cli

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// wrapperSource is the podman wrapper. Its values are set at its link time, since ygg hands the engine's client an
// environment of its own.
const wrapperSource = `package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

var real, runImage, testImage, standIn, limits, cpuset string

// socket says that the gateway is given a socket to a server of this machine, and so no address.
var socket bool

// provider is the address of the stand-in that takes the place of the endpoint's provider, and given the hash of the
// credential in the first line.
var provider, given string

func refuse(why string) {
	fmt.Fprintln(os.Stderr, "the test's podman wrapper: "+why)
	os.Exit(97)
}

// rewrite gives one line of ygg's as the gateway gets it. want is the only key that the line may have, or "" for any
// line that may follow the first two.
func rewrite(line []byte, want string) []byte {
	var m map[string]json.RawMessage
	if json.Unmarshal(line, &m) != nil || len(m) != 1 {
		refuse("a line that it does not know")
	}
	for key := range m {
		if want != "" && key != want {
			refuse("expected the line of the " + want)
		}
		switch key {
		case "endpoint":
			var e struct {
				Kind       string
				Credential string
				Socket     json.RawMessage
			}
			if want != "endpoint" {
				refuse("a second endpoint")
			}
			known := json.Unmarshal(m[key], &e) == nil
			switch {
			case known && e.Kind == "claude":
				provider = or("address", standIn)
			case known && e.Kind == "openrouter" && or("openrouter", "") != "":
				provider = or("openrouter", "")
			case known && e.Kind == "own" && e.Socket != nil:
				socket = true
			default:
				refuse("an endpoint that no stand-in takes the place of")
			}
			given = fmt.Sprintf("%x", sha256.Sum256([]byte(e.Credential)))
		case "addresses":
			var a []string
			if json.Unmarshal(m[key], &a) != nil || len(a) == 0 {
				refuse("no address to replace")
			}
			return []byte("{\"addresses\":[\"" + provider + "\"]}\n")
		case "begin", "end", "beat", "small":
		default:
			refuse("a line that it does not know")
		}
	}
	return line
}

// or gives what the test's file of this name beside the cpuset file says, and else is.
func or(name, is string) string {
	if b, err := os.ReadFile(filepath.Join(filepath.Dir(cpuset), name)); err == nil {
		return strings.TrimSpace(string(b))
	}
	return is
}

// limited adds the test's compose file after the last one of a compose call.
func limited(args []string) []string {
	last := -1
	for i, a := range args {
		if (a == "-f" || a == "--file") && i+1 < len(args) {
			last = i + 1
		}
	}
	if last < 0 {
		if slices.Contains(args, "up") {
			refuse("a compose project with no file to add the limits to")
		}
		return args
	}
	return slices.Insert(args, last+1, "-f", limits)
}

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "compose" {
		args = limited(args)
	}
	gateway := false
	if len(args) > 0 && args[0] == "run" {
		for _, a := range args {
			if strings.HasPrefix(a, "dev.ouroboric.ygg.gateway=") || strings.HasPrefix(a, "localhost/ygg-gateway:") {
				gateway = true
			}
		}
	}
	if len(args) > 1 && args[0] == "image" && args[1] == "exists" || gateway {
		if gateway && !slices.Contains(args, runImage) {
			refuse("a gateway of another image than the run's")
		}
		for i, a := range args {
			if a == runImage {
				args[i] = or("swap", testImage)
			}
		}
	}
	if !gateway {
		if err := syscall.Exec(real, append([]string{real}, args...), os.Environ()); err != nil {
			refuse(err.Error())
		}
	}
	in := bufio.NewReader(os.Stdin)
	read := func(want string) []byte {
		line, err := in.ReadBytes('\n')
		if err != nil {
			refuse("the input ended before the " + want)
		}
		return rewrite(line, want)
	}
	// Both are read and looked at before the engine is asked for anything.
	first := read("endpoint")
	if !socket {
		first = append(first, read("addresses")...)
	}
	// Each start of a gateway is a line, for the checks that count them and that ask what each was given.
	if f, err := os.OpenFile(filepath.Join(filepath.Dir(cpuset), "starts"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		name := ""
		for _, a := range args {
			if _, alias, ok := strings.Cut(a, ":alias="); ok {
				name, _, _ = strings.Cut(alias, ",")
			}
		}
		fmt.Fprintln(f, name, given)
		f.Close()
	}
	begin := []string{"run", "--cpus", "1"}
	if b, err := os.ReadFile(cpuset); err == nil {
		begin = append(begin, "--cpuset-cpus", strings.TrimSpace(string(b)))
	}
	cmd := exec.Command(real, append(begin, args[1:]...)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	to, err := cmd.StdinPipe()
	if err != nil {
		refuse(err.Error())
	}
	if err := cmd.Start(); err != nil {
		refuse(err.Error())
	}
	go func() {
		_, err := to.Write(first)
		for err == nil {
			line, rerr := in.ReadBytes('\n')
			if rerr != nil {
				break
			}
			_, err = io.WriteString(to, string(rewrite(line, "")))
		}
		to.Close()
	}()
	if err := cmd.Wait(); err != nil {
		if code := cmd.ProcessState.ExitCode(); code >= 0 {
			os.Exit(code)
		}
		os.Exit(1)
	}
}
`

// stack is the toy realm's (testdata/toy-sandbox/pack.yaml): `ygg sandbox build --realm` builds its images.
const stack = "docker.io/library/golang:1.26.7-bookworm@sha256:e8c859f5632dcfde7b32d2012b4351728f6437930887c2f6a91ea242459e5514"

// noteName adds a name of what the test makes to the file that YGG_SMOKE_NAMES names: the script removes by these what an
// interrupted test leaves.
func noteName(kind, name string) {
	f, err := os.OpenFile(os.Getenv("YGG_SMOKE_NAMES"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return // no script asks
	}
	defer f.Close()
	fmt.Fprintln(f, kind, name)
}

// gatewayRig is what a real-engine check of the gateway needs: the stand-in, the test's build of the gateway's image,
// the wrapper and ygg.
type gatewayRig struct {
	t                                          *testing.T
	ctx                                        context.Context
	socket, tree, dir, bin, ygg                string
	token, mine, work, image, standIn, address string
	base, link                                 string    // of the build of the gateway's image
	ctl                                        string    // the folder that the stand-in reads its orders from
	own                                        *sync.Map // the process ids of the ygg that the test started
	podman                                     func(args ...string) string
	try                                        func(args ...string) (string, error)
}

func newGatewayRig(t *testing.T, limit time.Duration) *gatewayRig {
	t.Helper()
	socket, tree := os.Getenv("YGG_SANDBOX_ENGINE"), os.Getenv("YGG_SANDBOX_TREE")
	if socket == "" || tree == "" {
		t.Skip("set YGG_SANDBOX_ENGINE and YGG_SANDBOX_TREE to run it")
	}
	// An interrupt ends what the test started, and the cleanups then remove what it made.
	signalled, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	t.Cleanup(stop)
	ctx, cancel := context.WithTimeout(signalled, limit)
	t.Cleanup(cancel)
	podmanPath, err := exec.LookPath("podman")
	if err != nil {
		t.Fatal(err)
	}
	podmanEnv := append(os.Environ(), "CONTAINER_HOST="+socket)
	try := func(args ...string) (string, error) {
		cmd := exec.Command(podmanPath, args...)
		cmd.Env = podmanEnv
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	podman := func(args ...string) string {
		t.Helper()
		out, err := try(args...)
		if err != nil {
			t.Fatalf("podman %s: %v: %s", args[0], err, out)
		}
		return out
	}
	work := sandbox.FactoryImages().Work
	if _, err := try("image", "exists", work); err != nil {
		t.Skipf("the factory's image %s is not there; build it with `ygg sandbox build`", work)
	}

	t.Setenv("TMPDIR", tree) // everything the test builds is a path the engine sees
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	token, mine := "made-up-token-"+hex.EncodeToString(random[:12]), "oj-t015-"+hex.EncodeToString(random[12:])
	noteName("prefix", mine) // every container and image that the test names begins with it
	dir := t.TempDir()
	write := func(path, body string, mode os.FileMode) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	command := func(in string, env []string, name string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir, cmd.Env = in, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %s: %v\n%s", name, args[0], err, out)
		}
	}

	// Gleipnir's sources, of the version that ygg is built with.
	list := exec.CommandContext(ctx, "go", "list", "-m", "-f", "{{.Dir}}", "github.com/ouroboric-dev/gleipnir")
	out, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	module := filepath.Join(strings.TrimSpace(string(out)), "gateway")

	// The test's own certificate, under the names of the two providers.
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "stand-in"},
		DNSNames: []string{"api.anthropic.com", "openrouter.ai"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})

	// The test's build of the gateway, under a tag of its own.
	base := regexp.MustCompile(`const goImage = "([^"]+)"`).FindStringSubmatch(read(filepath.Join(module, "image.go")))
	if base == nil {
		t.Fatal("image.go names no builder")
	}
	build := filepath.Join(dir, "image")
	sources, err := filepath.Glob(filepath.Join(module, "program", "*.go"))
	if err != nil || len(sources) == 0 {
		t.Fatalf("no program: %v", err)
	}
	for _, s := range sources {
		if !strings.HasSuffix(s, "_test.go") {
			write(filepath.Join(build, filepath.Base(s)), read(s), 0o644)
		}
	}
	write(filepath.Join(build, "go.mod"), "module ygg-gateway\n\ngo 1.26.0\n", 0o644)
	lists, err := filepath.Glob(filepath.Join(module, "lists", "*.json"))
	if err != nil || len(lists) == 0 {
		t.Fatalf("no lists: %v", err)
	}
	for _, l := range lists {
		write(filepath.Join(build, "lists", filepath.Base(l)), read(l), 0o644)
	}
	containerfile := write(filepath.Join(build, "Containerfile"), read(filepath.Join(module, "Containerfile")), 0o644)
	image := "localhost/" + mine + "-gateway:test"
	if image == gleipnir.Image() {
		t.Fatal("the image of the test build has the tag of a run's")
	}
	link := "LINK=-X main.portOverride=8443 -X main.authorityOverride=" + base64.StdEncoding.EncodeToString(certPEM)
	podman("pull", "-q", base[1])
	podman("build", "--pull=never", "--network=none", "--layers=false", "--memory", "1g", "--memory-swap", "1g", "--cpu-quota", "100000", "-t", image, "-f", containerfile,
		"--build-arg", "BASE="+base[1], "--build-arg", link, build)
	t.Cleanup(func() { _, _ = try("rmi", image) })

	// The stand-in: Gleipnir's, with the steps of a session of this test beside its own. It is told the token's hash
	// alone.
	const steps = "const STEPS = {\n"
	script := read(filepath.Join(module, "testdata", "standin.js"))
	if !strings.Contains(script, steps) {
		t.Fatal("standin.js has no steps to add to")
	}
	script = strings.Replace(script, steps, steps+`  odin: [T('Bash', { command: "mkdir -p out && { env; tr '\\0' '\\n' </proc/$PPID/environ; } | grep -E '^(ANTHROPIC_BASE_URL|CLAUDE_CODE_OAUTH_TOKEN)=' >out/env.txt; sleep 8", description: 'Look at the session' }), T('mcp__ygg__submit', { output: { summary: 'done' } }), 'done'],
`, 1)
	standIn := filepath.Join(dir, "standin")
	write(filepath.Join(standIn, "standin.js"), script, 0o644)
	write(filepath.Join(standIn, "cert.pem"), string(certPEM), 0o644)
	write(filepath.Join(standIn, "key.pem"), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})), 0o644)
	const answering = "    if (!good) return json(401,"
	if !strings.Contains(script, answering) {
		t.Fatal("standin.js has no place for the orders")
	}
	const stepping = "const s = STEPS[name] || ['ok']"
	if !strings.Contains(script, stepping) {
		t.Fatal("standin.js has no steps to order")
	}
	// New orders for a session start its steps again, as for a try that follows.
	script = strings.Replace(script, stepping, "const given = JSON.stringify((order && order.steps) || null);\n      if (ordered[name] !== given) { ordered[name] = given; at[name] = -1; }\n      const s = (order && order.steps) || STEPS[name] || ['ok']", 1)
	script = strings.Replace(script, answering, ordersSource+answering, 1)
	const sending = "if (!name.startsWith('pair-') || at[name] > 0) return answer();"
	if !strings.Contains(script, sending) {
		t.Fatal("standin.js has no place for a delay")
	}
	script = strings.Replace(script, sending, "if (order && order.delay) return setTimeout(answer, order.delay);\n    "+sending, 1)
	script = strings.Replace(script, "const at = {}", "const cutOf = {}, usedOf = {}, ordered = {};\nconst at = {}", 1)
	// What the smoke checks read of each request: the values of anthropic-beta.
	script = strings.Replace(script, "made_up_credential: good,", "made_up_credential: good, beta: req.headers['anthropic-beta'] || '', results: raw.match(/RESULT\\[[a-z0-9 -]*\\]/g) || [],", 1)
	write(filepath.Join(standIn, "standin.js"), script, 0o644)
	ctl := filepath.Join(dir, "ctl")
	write(filepath.Join(ctl, "orders.json"), "{}", 0o644)
	sum := sha256.Sum256([]byte(token))
	name := mine + "-standin"
	mount := func(f string) string { return filepath.Join(standIn, f) + ":/" + f + ":ro,z" }
	// It ends by itself and is removed, also when the test is killed.
	podman("run", "-d", "--rm", "--timeout", strconv.Itoa(int(limit.Seconds())+600), "--pull=never", "--name", name, "--memory", "1g", "--cpus", "1", "--network", "podman", "--user", "1000:1000",
		"--cap-drop", "all", "-e", "STANDIN_PORT=8443", "-e", "MADE_UP_SHA256="+hex.EncodeToString(sum[:]),
		"-v", ctl+":/ctl:ro,z", "-v", mount("standin.js"), "-v", mount("cert.pem"), "-v", mount("key.pem"), "--entrypoint", "node", work, "/standin.js")
	t.Cleanup(func() { _, _ = try("rm", "-f", "-i", "-t", "0", name) })
	for i := 0; !strings.Contains(podman("logs", name), "standin-ready"); i++ {
		if i == 100 {
			t.Fatalf("the stand-in did not start: %s", podman("logs", name))
		}
		time.Sleep(100 * time.Millisecond)
	}
	address := podman("inspect", "--format", `{{(index .NetworkSettings.Networks "podman").IPAddress}}`, name)

	// The wrapper, the limits of the sandbox's services, and ygg as it is released.
	const service = "    mem_limit: 1g\n    memswap_limit: 1g\n    cpus: 1\n"
	limits := write(filepath.Join(dir, "limits.yml"), "services:\n  fw:\n"+service+"  work:\n"+service, 0o644)
	wrapper := filepath.Join(dir, "wrapper")
	write(filepath.Join(wrapper, "go.mod"), "module wrapper\n\ngo 1.26.0\n", 0o644)
	write(filepath.Join(wrapper, "main.go"), wrapperSource, 0o644)
	bin := filepath.Join(dir, "bin")
	command(wrapper, append(os.Environ(), "GOFLAGS=", "GOWORK=off"), "go", "build", "-o", filepath.Join(bin, "podman"), "-ldflags",
		"-X main.real="+podmanPath+" -X main.runImage="+gleipnir.Image()+" -X main.testImage="+image+" -X main.standIn="+address+
			" -X main.limits="+limits+" -X main.cpuset="+filepath.Join(dir, "cpuset"), ".")
	// The wrapper refuses, before it asks the engine for anything, what would let a run reach the provider.
	for _, lines := range []string{"{\"token\":\"x\"}\n{\"addresses\":[]}\n", "{\"token\":\"x\"}\n{\"other\":1}\n", "{\"addresses\":[\"192.0.2.1\"]}\n",
		"{\"endpoint\":{\"kind\":\"openrouter\",\"credential\":\"x\",\"strict\":false}}\n{\"addresses\":[\"192.0.2.1\"]}\n",
		"{\"endpoint\":{\"kind\":\"own\",\"credential\":null,\"strict\":false,\"address\":{}}}\n{\"addresses\":[\"192.0.2.1\"]}\n"} {
		refused := exec.CommandContext(ctx, filepath.Join(bin, "podman"), "run", "--label", gleipnir.Label+"=none", gleipnir.Image())
		refused.Stdin = strings.NewReader(lines)
		if out, _ := refused.CombinedOutput(); refused.ProcessState.ExitCode() != 97 {
			t.Fatalf("the wrapper took %q: %s", lines, out)
		}
	}
	// The released ygg that ygg-build.sh made, when the smoke names one; else one built here the same way.
	ygg := os.Getenv("YGG_SMOKE_YGG")
	if ygg == "" {
		ygg = filepath.Join(dir, "ygg")
		command(filepath.Join("..", ".."), os.Environ(), "go", "build", "-o", ygg, "./cmd/ygg")
	}

	return &gatewayRig{t: t, ctx: ctx, socket: socket, tree: tree, dir: dir, bin: bin, ygg: ygg, token: token, mine: mine,
		work: work, image: image, base: base[1], link: link, standIn: name, address: address, ctl: ctl, own: &sync.Map{}, podman: podman, try: try}
}

// named is noteName, for a helper that has the rig.
func (g *gatewayRig) named(kind, name string) { noteName(kind, name) }

// starts counts the gateways that the wrapper was asked to start.
func (g *gatewayRig) starts() int {
	b, _ := os.ReadFile(filepath.Join(g.dir, "starts"))
	return strings.Count(string(b), "\n")
}

// ordersSource is added to the stand-in: what a test orders it to answer, by the session's name.
const ordersSource = `    const order = (() => { try { const o = JSON.parse(fs.readFileSync('/ctl/orders.json')); return o[name] || o['*']; } catch { return undefined; } })();
    if (order && good && order.cut && !(cutOf[name]++)) {
      cutOf[name] = 1;
      res.writeHead(200, { 'content-type': 'text/event-stream' });
      res.write('event: message_start\ndata: {"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}\n\n');
      return setTimeout(() => res.destroy(), 100);
    }
    if (order && good && order.hang && (usedOf['hang-' + name] = (usedOf['hang-' + name] || 0) + 1) <= (order.times || 1e9)) {
      res.writeHead(200, { 'content-type': 'text/event-stream' });
      return res.write('event: ping\ndata: {"type":"ping"}\n\n');
    }
    if (order && good && order.status && (usedOf[name] = (usedOf[name] || 0) + 1) <= (order.times || 1e9) + (order.after || 0) && usedOf[name] > (order.after || 0)) {
      if (order.ratelimit) res.setHeader('anthropic-ratelimit-unified-status', order.ratelimit);
      res.writeHead(order.status, { 'content-type': 'application/json' });
      return res.end(JSON.stringify({ type: 'error', error: { type: order.type || 'api_error', message: 'made up' } }));
    }
`

func (g *gatewayRig) write(path, body string, mode os.FileMode) string {
	g.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		g.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		g.t.Fatal(err)
	}
	return path
}

func (g *gatewayRig) read(path string) string {
	g.t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		g.t.Fatal(err)
	}
	return string(b)
}

// serial: changes the process environment or folder.
func TestARunThroughTheGatewayOnARealEngine(t *testing.T) {
	g := newGatewayRig(t, 15*time.Minute)
	ctx, dir, tree, socket, token, bin, ygg, name, podman, try := g.ctx, g.dir, g.tree, g.socket, g.token, g.bin, g.ygg, g.standIn, g.podman, g.try
	write := g.write
	read := g.read

	realm := filepath.Join(dir, "realm")
	write(filepath.Join(realm, "pack.yaml"), "name: test\nversion: 0.1.0\ngraph: graph.yaml\nsandbox:\n  stack: "+stack+"\n", 0o644)
	write(filepath.Join(realm, "graph.yaml"), "name: test\nversion: 1.0.0\nschema: 2\nnodes:\n  - { id: a, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.implement/v1 }\n", 0o644)
	write(filepath.Join(realm, "p.md"), "Do the made-up task. [session odin]\n", 0o644)
	config := write(filepath.Join(dir, "cfg", "factory.yaml"), "mode: unattended\nendpoints:\n  claude: {}\nroles:\n  planner: { agent: claude-code, model: sonnet }\n"+
		"budget:\n  journal: "+filepath.Join(dir, "spend")+"\n  per_run: { tokens: 1000000, turns: 100 }\n  per_day: { tokens: 2000000, turns: 200 }\n"+
		"sandbox:\n  engine: "+socket+"\n  mounts: [ { host: "+tree+", engine: "+tree+" } ]\n", 0o644)
	project := treetest.Project(t)

	// An environment made from nothing: a home of its own and the made-up token.
	devcontainer, err := exec.LookPath("devcontainer")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, ygg, "run", "--project", project, "--config", config, "--graph", realm, "--disposable-clone")
	cmd.Env = []string{"HOME=" + home, "YGG_HOME=" + filepath.Join(home, ".ygg"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "TMPDIR=" + tree,
		"PATH=" + bin + ":" + filepath.Dir(devcontainer) + ":" + os.Getenv("PATH"), "CLAUDE_CODE_OAUTH_TOKEN=" + token}
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output

	// While the run goes: each container of the run is looked at, as it was made.
	var (
		mu       sync.Mutex
		run      string
		looked   = map[string]string{} // a container's name: its command line and environment, as the engine holds them
		stop     = make(chan struct{})
		finished sync.WaitGroup
	)
	look := func() {
		runs, _ := filepath.Glob(filepath.Join(project, ".factory", "runs", "*"))
		if len(runs) != 1 {
			return
		}
		mu.Lock()
		run = filepath.Base(runs[0])
		mu.Unlock()
		for _, label := range []string{gleipnir.Label, "dev.ouroboric.ygg.run"} {
			ids, err := try("ps", "-q", "--filter", "label="+label+"="+filepath.Base(runs[0]))
			if err != nil {
				continue
			}
			for _, id := range strings.Fields(ids) {
				if _, ok := looked[id]; ok {
					continue
				}
				said, err := try("inspect", "--format", "{{.Name}} {{.HostConfig.Memory}} {{.HostConfig.NanoCpus}} {{.HostConfig.CpuQuota}} {{json .Config.Cmd}} {{json .Config.Entrypoint}} {{json .Args}} {{json .Config.Env}} {{json .Config.Labels}}", id)
				if err == nil {
					looked[id] = said
				}
			}
		}
	}
	finished.Add(1)
	go func() {
		defer finished.Done()
		for {
			look()
			select {
			case <-stop:
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		if run == "" {
			return
		}
		// What a failed run left, of this run alone, by name.
		for _, label := range []string{gleipnir.Label, "dev.ouroboric.ygg.run"} {
			ids, _ := try("ps", "-a", "-q", "--filter", "label="+label+"="+run)
			for _, id := range strings.Fields(ids) {
				t.Errorf("a container of the run was left: %s", id)
				_, _ = try("rm", "-f", "-t", "0", "--depend", id)
			}
		}
		_, _ = try("network", "rm", "ygg-gw-"+run)
	})
	err = cmd.Run()
	close(stop)
	finished.Wait()
	said := output.String()
	if strings.Contains(said, token) {
		t.Fatal("the token is in ygg's output, which is not printed")
	}
	if err != nil {
		t.Fatalf("ygg run: %v\n%s\nthe stand-in: %s", err, said, podman("logs", name))
	}
	t.Log(said)
	standInSaid := podman("logs", name)
	if !strings.Contains(standInSaid, `"session":"odin"`) || strings.Contains(standInSaid, `"made_up_credential":false`) {
		t.Errorf("the stand-in: %s", standInSaid)
	}

	// Inside the sandbox, the session had the gateway's address and a placeholder.
	env := read(filepath.Join(project, ".factory", "runs", run, "scratch", "a", "out", "env.txt"))
	if !strings.Contains(env, "ANTHROPIC_BASE_URL=http://ygg-gateway-claude:8443\n") || !strings.Contains(env, "CLAUDE_CODE_OAUTH_TOKEN=") || strings.Contains(env, token) {
		t.Errorf("the session's environment holds the token or lacks the gateway's address")
	}

	// No container of the run held the token in its arguments or environment; the gateway and the sandbox were seen.
	var gateways, sandboxes int
	for id, held := range looked {
		f := strings.Fields(held)
		t.Logf("%s: memory %s, CPUs %s, quota %s", f[0], f[1], f[2], f[3])
		if strings.Contains(held, token) {
			t.Errorf("the token is in the arguments or the environment of the container %s", id)
		}
		if strings.HasPrefix(held, "ygg-gateway-") {
			gateways++
			if m, err := strconv.ParseInt(f[1], 10, 64); err != nil || m <= 0 || m > 1<<30 || f[2] != "1000000000" {
				t.Errorf("the gateway %s is not held to one CPU and 1 GB", f[0])
			}
		} else {
			if f[1] != "1073741824" || f[2] != "1000000000" {
				t.Errorf("the container %s was not made with one CPU and 1 GB", f[0])
			}
			sandboxes++
			if !strings.Contains(held, "PATH=") {
				t.Errorf("the container %s was looked at without its environment", id)
			}
		}
	}
	if gateways == 0 || sandboxes == 0 {
		t.Errorf("%d gateway(s) and %d sandbox container(s) were looked at", gateways, sandboxes)
	}

	// The placeholder is of no use after the run: the gateway and its network are gone.
	if left := podman("ps", "-a", "-q", "--filter", "label="+gleipnir.Label+"="+run); left != "" {
		t.Errorf("a gateway is left: %s", left)
	}
	if _, err := try("network", "exists", "ygg-gw-"+run); err == nil {
		t.Errorf("the gateway's network ygg-gw-%s is left", run)
	}

	files := 0
	if err := filepath.WalkDir(project, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(p)
		files++
		if bytes.Contains(b, []byte(token)) {
			t.Errorf("the token is in %s", p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Error("no file was looked at")
	}
}
