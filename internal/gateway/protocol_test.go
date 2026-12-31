package gateway

import (
	"bufio"
	"bytes"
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
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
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

// What ygg writes is taken by the program that Gleipnir's sources build, and what that program writes is read whole:
// each line, read into Odin's types and written again, says what it said. The program runs here on 127.0.0.1, with a
// test's link-time values, and the provider is a stand-in. No engine.
func TestTheLinesAreTheProgramS(t *testing.T) {
	var status atomic.Int32
	providerPort, authority := standIn(t, &status)
	module, err := exec.CommandContext(t.Context(), "go", "list", "-f", "{{.Dir}}", "github.com/ouroboric-dev/gleipnir/gateway").Output()
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(t.TempDir(), "ygg-gateway")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", program, //nolint:gosec // the test's own paths
		"-ldflags", "-X main.portOverride="+providerPort+" -X main.authorityOverride="+authority,
		"github.com/ouroboric-dev/gleipnir/gateway/program")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	free, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, listens, _ := net.SplitHostPort(free.Addr().String())
	_ = free.Close()

	var mu sync.Mutex
	var raw []string
	w := newWorld()
	o := w.options()
	o.beat = 200 * time.Millisecond
	o.start = func(ctx context.Context, _ gleipnir.Engine, spec gleipnir.Spec) (*process, error) {
		cmd := exec.CommandContext(context.WithoutCancel(ctx), program, "-network", "127.0.0.0/8", "-port", listens,
			"-lists", filepath.Join(strings.TrimSpace(string(module)), "lists", "claude-code.json"))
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
				mu.Lock()
				raw = append(raw, s.Text())
				mu.Unlock()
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
	var lines []Line
	o.Observe = func(l Line) { mu.Lock(); lines = append(lines, l); mu.Unlock() }
	g := open(t, o)

	ask := func(placeholder, path string) {
		t.Helper()
		r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://127.0.0.1:"+listens+path,
			strings.NewReader(`{"model":"claude-sonnet-5","max_tokens":1,"messages":[{"role":"user","content":"made up"}]}`))
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range map[string]string{"authorization": "Bearer " + placeholder, "content-type": "application/json",
			"anthropic-version": "2023-06-01", "anthropic-beta": "oauth-2025-04-20"} {
			r.Header.Set(k, v)
		}
		if a, err := http.DefaultClient.Do(r); err == nil {
			_, _ = io.Copy(io.Discard, a.Body)
			_ = a.Body.Close()
		}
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
	seen := func(what func(Line) bool) func() bool {
		return func() bool { mu.Lock(); defer mu.Unlock(); return slices.ContainsFunc(lines, what) }
	}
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
	mu.Lock()
	defer mu.Unlock()
	for _, line := range raw {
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
	if len(raw) < 10 {
		t.Errorf("%d lines: %s", len(raw), strconv.Quote(strings.Join(raw, "\n")))
	}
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
