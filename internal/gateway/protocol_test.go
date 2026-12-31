package gateway

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gungnir/schema"
)

// standIn takes the provider's place on 127.0.0.1, under the provider's name with a certificate of its own. status
// says how it answers the next requests; 0 breaks the connection.
func standIn(t *testing.T, status *atomic.Int32) (port, authority string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "stand-in"},
		DNSNames: []string{"api.anthropic.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		code := int(status.Load())
		if code == 0 {
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("content-type", "application/json")
		body := `{}`
		switch code {
		case 429:
			w.Header().Set("anthropic-ratelimit-unified-status", "rejected")
			body = `{"type":"error","error":{"type":"rate_limit_error","message":"made up"}}`
		case 401:
			body = `{"type":"error","error":{"type":"authentication_error","message":"made up"}}`
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}))
	s.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{cert}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}
	s.StartTLS()
	t.Cleanup(s.Close)
	_, port, err = net.SplitHostPort(s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return port, base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}))
}

// toThisMachine puts the address of the stand-in into the lines for the program: ygg itself gives no gateway an
// address of this machine.
type toThisMachine struct{ io.WriteCloser }

func (w toThisMachine) Write(b []byte) (int, error) {
	_, err := w.WriteCloser.Write(bytes.ReplaceAll(b, []byte("192.0.2.7"), []byte("127.0.0.1")))
	return len(b), err
}

// real is the program that Gleipnir's sources build, on 127.0.0.1, as a gateway that ygg starts. No engine.
type real struct {
	listens string // its port
	mu      sync.Mutex
	raw     []string // what it wrote
	lines   []Line   // and what ygg read of it
}

// program has o start the program, built with the flags for the linker and with the lists of those names.
func (w *world) program(t *testing.T, o *oneOptions, flags string, lists ...string) *real {
	t.Helper()
	module, err := exec.CommandContext(t.Context(), "go", "list", "-f", "{{.Dir}}", "github.com/ouroboric-dev/gleipnir/gateway").Output()
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "ygg-gateway")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", program, "-ldflags", flags, //nolint:gosec // the test's own paths
		"github.com/ouroboric-dev/gleipnir/gateway/program")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	free, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &real{}
	_, r.listens, _ = net.SplitHostPort(free.Addr().String())
	_ = free.Close()
	args := []string{"-network", "127.0.0.0/8", "-port", r.listens}
	for _, l := range lists {
		args = append(args, "-lists", filepath.Join(strings.TrimSpace(string(module)), "lists", l+".json"))
	}
	o.beat = 200 * time.Millisecond
	o.start = func(ctx context.Context, _ gleipnir.Engine, _ gleipnir.Spec) (*process, error) {
		cmd := exec.CommandContext(context.WithoutCancel(ctx), program, args...)
		var reason bytes.Buffer
		cmd.Stderr = &reason
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		reader, writer := io.Pipe()
		go func() {
			for s := bufio.NewScanner(stdout); s.Scan(); {
				r.mu.Lock()
				r.raw = append(r.raw, s.Text())
				r.mu.Unlock()
				_, _ = io.WriteString(writer, s.Text()+"\n")
			}
			_ = writer.Close()
		}()
		w.note("start")
		w.mu.Lock()
		w.running["real"] = true
		w.mu.Unlock()
		return &process{name: "real", stdin: toThisMachine{stdin}, stdout: reader,
			address: func(context.Context) (string, error) { return "127.0.0.1", nil },
			wait: func() (int, string) {
				_ = cmd.Wait()
				return cmd.ProcessState.ExitCode(), strings.TrimSpace(reason.String())
			},
			remove: func(context.Context) error { w.mu.Lock(); delete(w.running, "real"); w.mu.Unlock(); return nil },
		}, nil
	}
	o.Observe = func(l Line) { r.mu.Lock(); defer r.mu.Unlock(); r.lines = append(r.lines, l) }
	return r
}

func (r *real) ask(t *testing.T, placeholder, path, body string, headers map[string]string) {
	t.Helper()
	q, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://127.0.0.1:"+r.listens+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	q.Header.Set("authorization", "Bearer "+placeholder)
	q.Header.Set("content-type", "application/json")
	for k, v := range headers {
		q.Header.Set(k, v)
	}
	if a, err := http.DefaultClient.Do(q); err == nil {
		_, _ = io.Copy(io.Discard, a.Body)
		_ = a.Body.Close()
	}
}

func (r *real) seen(what func(Line) bool) func() bool {
	return func() bool { r.mu.Lock(); defer r.mu.Unlock(); return slices.ContainsFunc(r.lines, what) }
}

// readWhole says that each line of the program, read into Odin's types and written again, says what it said.
func (r *real) readWhole(t *testing.T, least int) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, line := range r.raw {
		l, err := parse([]byte(line))
		if err != nil {
			t.Errorf("%s: %v", line, err)
			continue
		}
		again, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		var a, b any
		if json.Unmarshal([]byte(line), &a) != nil || json.Unmarshal(again, &b) != nil {
			t.Fatal(line)
		}
		if !reflect.DeepEqual(withoutNulls(a), withoutNulls(b)) {
			t.Errorf("the program says %s, and ygg reads %s", line, again)
		}
	}
	if len(r.raw) < least {
		t.Errorf("%d lines: %s", len(r.raw), strconv.Quote(strings.Join(r.raw, "\n")))
	}
}

// What ygg writes is taken by the program that Gleipnir's sources build, and what that program writes is read whole:
// each line, read into Odin's types and written again, says what it said. The program runs here on 127.0.0.1, with a
// test's link-time values, and the provider is a stand-in. No engine.
func TestTheLinesAreTheProgramS(t *testing.T) {
	var status atomic.Int32
	providerPort, authority := standIn(t, &status)
	w := newWorld()
	o := w.options()
	real := w.program(t, &o, "-X main.portOverride="+providerPort+" -X main.authorityOverride="+authority, "claude-code")
	g := open(t, o)

	ask := func(placeholder, path string) {
		t.Helper()
		real.ask(t, placeholder, path, `{"model":"claude-sonnet-5","max_tokens":1,"messages":[{"role":"user","content":"made up"}]}`,
			map[string]string{"anthropic-version": "2023-06-01", "anthropic-beta": "oauth-2025-04-20"})
	}
	s := begin(t, g)
	p := s.Gateway().Placeholder
	const messages = "/v1/messages?beta=true"
	for _, code := range []int32{200, 429, 0} {
		status.Store(code)
		ask(p, messages)
	}
	ask(p, "/v1/files")              // refused: a path of the session
	ask("made-up-unknown", messages) // refused: no live placeholder
	status.Store(401)
	ask(p, messages) // and the gateway asks about the token itself, which is rejected too
	seen := real.seen
	waitFor(t, "rejected", seen(func(l Line) bool { return l.Rejected != nil }))
	if !s.unauthorized.Load() {
		t.Error("the session's 401 was not seen")
	}
	ended, err := s.End(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	g.write(command{End: &Begun{Name: "never-begun"}})
	waitFor(t, "the unknown session", seen(func(l Line) bool { return l.Ended != nil && l.Ended.Unknown }))

	if ended.Name != s.name || ended.Unknown || ended.Last == nil || ended.Last.Status != 401 || ended.Last.Type != "authentication_error" {
		t.Errorf("the report: %+v, its last %+v", ended, ended.Last)
	}
	for _, want := range []Count{{"/v1/messages", "claude-sonnet-5", 200, 1}, {"/v1/messages", "claude-sonnet-5", 429, 1}} {
		if !slices.Contains(ended.Counts, want) {
			t.Errorf("no count %+v in %+v", want, ended.Counts)
		}
	}
	for what, is := range map[string]func(Line) bool{
		"a 429 with its header": func(l Line) bool {
			a := l.Answered
			return a != nil && a.Status == 429 && a.Ratelimit == "rejected" && a.Type == "rate_limit_error" && a.Name == s.name
		},
		"a cut": func(l Line) bool { return l.Cut != nil && l.Cut.Name == s.name && l.Cut.Path == "/v1/messages" },
		"a refusal": func(l Line) bool {
			r := l.Refused
			return r != nil && r.Name == s.name && r.Kind != "" && r.Status != 0
		},
		"a refusal of nobody's": func(l Line) bool { return l.Refused != nil && l.Refused.Name == "" },
	} {
		if !seen(is)() {
			t.Errorf("no line that is %s", what)
		}
	}
	if err := g.Close(); err != nil {
		t.Errorf("Close() = %v", err)
	}
	if g.gen.why.Error() != "the gateway ended: ygg-gateway: standard input closed (exit code 0)" {
		t.Errorf("it ended: %v", g.gen.why)
	}
	real.readWhole(t, 10)
}

func withoutNulls(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	out := map[string]any{}
	for k, e := range m {
		if e != nil {
			out[k] = withoutNulls(e)
		}
	}
	return out
}

// The same at an endpoint of the operator's own: a session of OpenCode, and the small requests.
func TestTheLinesAtAnEndpointOfOnesOwn(t *testing.T) {
	const usage = `"usage":{"prompt_tokens":10,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":4},"cost":0.25}`
	const good = `{"choices":[{"index":0,"message":{"role":"assistant","content":"made up"},"finish_reason":"stop"}],` + usage + `}`
	const signed = `{"choices":[{"index":0,"message":{"role":"assistant","content":"","reasoning_details":[{"type":"reasoning.text","signature":"bWFkZXVw"}]},"finish_reason":"stop"}]}`
	var status atomic.Int32
	var body atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("the server was asked for %s", r.URL.Path)
		}
		if status.Load() == 0 {
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(int(status.Load()))
		_, _ = io.WriteString(w, body.Load().(string))
	}))
	t.Cleanup(server.Close)
	answers := func(code int32, with string) { status.Store(code); body.Store(with) }
	_, port, _ := net.SplitHostPort(server.Listener.Addr().String())
	w := newWorld()
	o := w.options()
	o.Name, o.Config, o.Token = "home", schema.Endpoint{URL: "http://models.example:" + port + "/v1"}, nil
	real := w.program(t, &o, "", "opencode-own", "pi-own")
	g := open(t, o)

	answers(200, good)
	cost := 0.25
	spent := &Spent{Tokens: &Tokens{Input: 10, Cached: 4, Output: 5}, Cost: &cost}
	for program, effort := range map[string]string{"opencode": "", "pi": "low"} {
		a, err := g.Small(t.Context(), program, "qwen", effort)
		if err != nil {
			t.Fatal(err)
		}
		if !a.Passed || a.Status != 200 || a.Size == 0 || a.Program != program || a.Model != "qwen" || a.Effort != effort || !reflect.DeepEqual(a.Spent, spent) {
			t.Errorf("the small request came to %+v, spent %+v", a, a.Spent)
		}
	}
	answers(400, `{"error":{"message":"made up"}}`)
	if a, err := g.Small(t.Context(), "pi", "qwen", "off"); err != nil || a.Passed || a.Status != 400 || a.Effort != "none" {
		t.Errorf("a refused small request came to %+v, %v", a, err)
	}

	answers(200, signed)
	if a, err := g.Small(t.Context(), "opencode", "qwen", ""); err != nil || !a.Signed {
		t.Errorf("a small request whose answer is signed came to %+v, %v", a, err)
	}
	if a, err := g.Small(t.Context(), "opencode", "openrouter/auto", ""); err != nil || a.Passed || a.Refused == "" || a.Size != 0 {
		t.Errorf("a small request that is not sent came to %+v, %v", a, err)
	}

	s, err := g.Begin(t.Context(), "opencode", []string{"qwen"})
	if err != nil {
		t.Fatal(err)
	}
	ask := func(code int32, with string) {
		t.Helper()
		answers(code, with)
		real.ask(t, s.Gateway().Placeholder, "/v1/chat/completions", `{"model":"qwen","max_tokens":9,"messages":[{"role":"user","content":"made up"}]}`, nil)
	}
	ask(200, good)
	ask(200, `{"error":{"code":502,"message":"made up"}}`)
	ask(0, "")
	ask(401, `{"error":{"message":"made up"}}`)
	confirmed := func(l Line) bool { return l.Small != nil && l.Small.Confirms && l.Small.Status == 401 }
	waitFor(t, "the small request that follows a 401", real.seen(confirmed))
	select {
	case <-s.Signed():
		t.Error("a session with no signed answer is said to have one")
	default:
	}
	ask(200, signed)
	select {
	case <-s.Signed(): // while it is live
	case <-time.After(10 * time.Second):
		t.Error("the signed answer of a live session is not said")
	}
	r := s.Finish(t.Context())
	if !r.Signed || !r.Rejected || !r.Asked || r.Ended == nil || r.Ended.Spent == nil {
		t.Errorf("the report: %+v", r)
	}
	for what, is := range map[string]func(Line) bool{
		"an answer with its cost": func(l Line) bool {
			a := l.Answered
			return a != nil && a.Status == 200 && a.Size > 0 && reflect.DeepEqual(a.Spent, spent)
		},
		"an error inside an answer": func(l Line) bool {
			a := cmp.Or(l.Answered, l.Cut)
			return a != nil && a.Failed != nil && a.Failed.Code != nil && *a.Failed.Code == 502
		},
		"a cut of a request that was sent": func(l Line) bool { return l.Cut != nil && l.Cut.Size > 0 },
	} {
		if !real.seen(is)() {
			t.Errorf("no line that is %s: %q", what, real.raw)
		}
	}
	if err := g.Close(); err != nil {
		t.Errorf("Close() = %v", err)
	}
	real.readWhole(t, 10)
}

// An interrupt while a server is silent, as one that loads a model is: nothing is left of the request, at the gateway or at
// the server, once the run has closed its gateways.
func TestAnInterruptLeavesNothingOfASmallRequest(t *testing.T) {
	asked, dropped := make(chan struct{}, 1), make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		asked <- struct{}{}
		<-r.Context().Done()
		dropped <- struct{}{}
	}))
	t.Cleanup(server.Close)
	_, port, _ := net.SplitHostPort(server.Listener.Addr().String())
	w := newWorld()
	o := w.options()
	o.Name, o.Config, o.Token = "home", schema.Endpoint{URL: "http://models.example:" + port + "/v1"}, nil
	w.program(t, &o, "", "pi-own")
	g := open(t, o)
	ctx, cancel := context.WithCancel(t.Context())
	go func() { <-asked; cancel() }()
	began := time.Now()
	if a, err := g.Small(ctx, "pi", "qwen", ""); !errors.Is(err, context.Canceled) || a == nil || a.Lost != 1 {
		t.Errorf("Small() = %+v, %v", a, err)
	}
	if err := g.Close(); err != nil {
		t.Errorf("Close() = %v", err)
	}
	select {
	case <-dropped:
	case <-time.After(10 * time.Second):
		t.Error("the server still has the request")
	}
	if took := time.Since(began); took > 20*time.Second {
		t.Errorf("it took %s", took)
	}
	if len(w.running) != 0 || len(w.networks) != 0 {
		t.Errorf("left %v and %v", w.running, w.networks)
	}
}

// A server on this machine is reached through a socket, and the gateway gets no address.
func TestTheLinesThroughASocket(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	paths := make(chan string, 1)
	server := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths <- r.Host + r.URL.Path
		_, _ = io.WriteString(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"made up"},"finish_reason":"stop"}]}`)
	})}
	go func() { _ = server.Serve(l) }()
	t.Cleanup(func() { _ = server.Close() })
	w := newWorld()
	o := w.options()
	o.Name, o.Config, o.Socket, o.Token = "home", schema.Endpoint{URL: "http://localhost:8088/v1"}, socket, nil
	real := w.program(t, &o, "-X main.socketOverride="+socket, "pi-own")
	g := open(t, o)
	a, err := g.Small(t.Context(), "pi", "qwen", "")
	if err != nil || !a.Passed {
		t.Fatalf("Small() = %+v, %v", a, err)
	}
	if got := <-paths; !strings.HasSuffix(got, "/v1/chat/completions") || !strings.HasPrefix(got, "localhost") {
		t.Errorf("the server was asked for %s", got)
	}
	if a.Spent == nil || a.Spent.Tokens != nil || a.Spent.Cost != nil {
		t.Errorf("an answer that says no cost has %+v", a.Spent)
	}
	if w.lookups != 0 {
		t.Errorf("%d look-ups", w.lookups)
	}
	if err := g.Close(); err != nil {
		t.Error(err)
	}
	real.readWhole(t, 2)
}

// The program ends, and with it every session at the endpoint, at a line that it does not take. So each value that comes
// from a config, a graph or a session is written here at its limit and taken, and one beyond it is refused with no line
// written (ruling 73).
func TestNoValueEndsTheProgram(t *testing.T) {
	label := strings.Repeat("a", 63)
	host := strings.Join([]string{label, label, label, label[:61]}, ".") // 253 characters
	long := "/" + strings.Repeat("Az09._~-", 500)
	name := strings.Repeat("n", MaxName)
	many := slices.Repeat([]netip.Addr{netip.MustParseAddr("192.0.2.7")}, 250) // which the program gets as 127.0.0.1
	for what, c := range map[string]struct {
		change  func(*oneOptions)
		program string
		models  [][]string // each a begin
	}{
		"claude": {func(*oneOptions) {}, "claude-code", [][]string{{name}, {name, "claude-sonnet-5", name[1:]}}},
		"an own one": {func(o *oneOptions) {
			o.Name, o.Config = strings.Repeat("e", 32), schema.Endpoint{URL: "https://" + host + ":65535" + long}
		}, "pi", [][]string{{name}, {strings.Repeat("\u00e9", MaxName/2)}, {strings.Repeat("<&>\"\\", MaxName/5)}, {"/models/a b/c.gguf"}}},
		"with no credential, at an address": {func(o *oneOptions) {
			o.Name, o.Config, o.Token, o.Strict = "e", schema.Endpoint{URL: "http://255.255.255.255:1"}, nil, false
		}, "opencode", [][]string{{name}}},
		"on this machine": {func(o *oneOptions) {
			o.Name, o.Config, o.Token, o.Socket = "e", schema.Endpoint{URL: "http://localhost:65535" + long}, nil, "/made/up/socket"
		}, "opencode", [][]string{{name}}},
	} {
		t.Run(what, func(t *testing.T) {
			w := newWorld()
			w.addresses = many
			o := w.options()
			o.Strict, o.Sessions = true, 9
			o.Token = func(context.Context) (string, error) { return strings.Repeat("~", 64<<10), nil }
			c.change(&o)
			w.program(t, &o, "", map[string][]string{"claude-code": {"claude-code"}, "pi": {"pi-own"}, "opencode": {"opencode-own"}}[c.program]...)
			g := open(t, o)
			for _, models := range c.models {
				if _, err := g.Begin(t.Context(), c.program, models); err != nil {
					t.Errorf("a session of %d models, %d bytes the first: %v", len(models), len(models[0]), err)
				}
			}
			before := len(w.lines())
			for _, bad := range []string{"", name + "n", strings.Repeat("\u00e9", MaxName/2) + "n", strings.Repeat("\xff", 70)} {
				if _, err := g.Begin(t.Context(), c.program, []string{bad}); err == nil {
					t.Errorf("a session with a name of %d bytes was begun", len(bad))
				}
				if _, err := g.Small(t.Context(), c.program, bad, ""); err == nil {
					t.Errorf("a small request with a name of %d bytes was asked for", len(bad))
				}
			}
			for _, effort := range []string{"High", "very high", "x-high", strings.Repeat("h", 33)} {
				if _, err := g.Small(t.Context(), c.program, name, effort); err == nil {
					t.Errorf("a small request with the effort %q was asked for", effort)
				}
			}
			if n := len(slices.DeleteFunc(w.lines()[before:], func(l string) bool { return strings.Contains(l, "beat") })); n != 0 {
				t.Errorf("%d lines were written for what was refused", n)
			}
			for _, effort := range []string{"", "off", "low", "medium", "high"} {
				if _, err := g.Small(t.Context(), c.program, name, effort); err != nil {
					t.Errorf("a small request with the effort %q: %v", effort, err)
				}
			}
			if n := len(slices.DeleteFunc(w.calls(), func(c string) bool { return c != "start" })); n != 1 || g.Lost() != nil {
				t.Errorf("%d starts of the gateway, %v", n, g.Lost())
			}
		})
	}
}
