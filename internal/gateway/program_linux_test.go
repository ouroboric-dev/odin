package gateway

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
	"github.com/ouroboric-dev/gungnir/schema"
)

// realProgram builds the gateway's own program, which here reaches its endpoint at the socket, and returns what starts it
// on this machine with no engine, and the address where it listens.
func realProgram(t *testing.T, socket string) (func(context.Context, gleipnir.Engine, gleipnir.Spec) (*process, error), string) {
	t.Helper()
	const of = "github.com/ouroboric-dev/gleipnir/gateway"
	bin := filepath.Join(t.TempDir(), "ygg-gateway")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "-ldflags", "-X main.socketOverride="+socket, of+"/program").CombinedOutput(); err != nil {
		t.Fatalf("the build: %v\n%s", err, out)
	}
	dir, err := exec.CommandContext(t.Context(), "go", "list", "-f", "{{.Dir}}", of).Output()
	if err != nil {
		t.Fatal(err)
	}
	free, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	free.Close()
	_, at, _ := net.SplitHostPort(address)
	return func(_ context.Context, _ gleipnir.Engine, spec gleipnir.Spec) (*process, error) {
		cmd := exec.Command(bin, "-network", "127.0.0.0/8", "-port", at, "-lists", filepath.Join(strings.TrimSpace(string(dir)), "lists", "opencode-own.json"))
		cmd.Env = []string{}
		in, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		out, err := cmd.StdoutPipe()
		if err != nil {
			return nil, err
		}
		if err := cmd.Start(); err != nil {
			return nil, err
		}
		return &process{name: "ygg-gateway-" + spec.Run + "-0", stdin: in, stdout: out,
			wait:    func() (int, string) { _ = cmd.Wait(); return cmd.ProcessState.ExitCode(), "it ended" },
			remove:  func(context.Context) error { _ = in.Close(); return nil }, // which ends it
			address: func(context.Context) (string, error) { return "127.0.0.1", nil }}, nil
	}, address
}

// aServer is a stand-in at a socket that answers "say N" with the status N, and "say 0" never: then it tells silent. begin
// starts a session at it through the gateway's own program, with what asks for one answer in it. down ends the server: then
// nothing listens at the socket, or, with hangsUp, each connection is closed at once, as the relay does that finds no server.
func aServer(t *testing.T) (begin func(*testing.T) (*Session, func(context.Context, int) error), silent chan struct{}, down func(t *testing.T, hangsUp bool)) {
	t.Helper()
	folder, err := os.MkdirTemp("", "s") // a socket's path has to be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(folder) })
	socket := filepath.Join(folder, "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	silent = make(chan struct{}, 9)
	server := &http.Server{ReadHeaderTimeout: time.Minute, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_, asked, _ := strings.Cut(string(b), "say ")
		status, _ := strconv.Atoi(strings.TrimRight(asked, `"}]`))
		if status == 0 {
			silent <- struct{}{}
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status == 200 {
			fmt.Fprint(w, `{"choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1}}`)
			return
		}
		fmt.Fprint(w, `{"error":{"message":"made up"}}`)
	})}
	go server.Serve(l) //nolint:errcheck // it ends with the test
	t.Cleanup(func() { server.Close() })
	start, address := realProgram(t, socket)

	return func(t *testing.T) (*Session, func(context.Context, int) error) {
			t.Helper()
			w := newWorld()
			o := w.options()
			o.beat = 100 * time.Millisecond
			o.start = func(ctx context.Context, e gleipnir.Engine, spec gleipnir.Spec) (*process, error) {
				p, err := start(ctx, e, spec)
				if err == nil {
					w.mu.Lock()
					w.running[p.name] = true // the network holds it
					w.mu.Unlock()
				}
				return p, err
			}
			o.Endpoint = Endpoint{Name: "home", Config: schema.Endpoint{URL: "http://127.0.0.1:1/v1"}, Socket: socket}
			g := open(t, o)
			s, err := g.Begin(t.Context(), "opencode", []string{"m"})
			if err != nil {
				t.Fatal(err)
			}
			return s, func(ctx context.Context, status int) error {
				r, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+address+"/v1/chat/completions",
					strings.NewReader(fmt.Sprintf(`{"model":"m","max_tokens":9,"messages":[{"role":"user","content":"say %d"}]}`, status)))
				r.Header.Set("Authorization", "Bearer "+s.Gateway().Placeholder)
				r.Header.Set("Content-Type", "application/json")
				answer, err := http.DefaultClient.Do(r)
				if err != nil {
					return err
				}
				defer answer.Body.Close()
				if answer.StatusCode != status {
					b, _ := io.ReadAll(answer.Body)
					t.Errorf("answered %d, want %d: %s", answer.StatusCode, status, b)
				}
				return nil
			}
		}, silent, func(t *testing.T, hangsUp bool) {
			server.Close()
			if !hangsUp {
				return
			}
			os.Remove(socket)
			l, err := net.Listen("unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { l.Close() })
			go func() {
				for {
					c, err := l.Accept()
					if err != nil {
						return
					}
					c.Close()
				}
			}()
		}
}

// recorded waits until the gateway has the lines of n requests: a line can come after its client has the answer, or went.
func recorded(t *testing.T, s *Session, n int) {
	t.Helper()
	got := 0
	for range 500 {
		s.g.mu.Lock()
		got = len(s.seen.Sent)
		s.g.mu.Unlock()
		if got >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the gateway has the lines of %d requests, want %d", got, n)
}

// A request that its session left before any answer came is sent, and is no answer: what the server said to another one,
// beside it or before it, stays the last. All of it through the gateway's own program.
func TestARequestThatWasLeftIsNoAnswer(t *testing.T) {
	begin, silent, _ := aServer(t)
	for _, c := range []struct {
		name  string
		first int // answered before the request that gets none, 0 for none
		then  int // answered while that one is open
		last  int
	}{
		{"402 beside it", 0, 402, 402}, {"400 beside it", 0, 400, 400}, {"503 beside it", 0, 503, 503},
		{"402 before it", 402, 0, 402}, {"400 before it", 400, 0, 400}, {"503 before it", 503, 0, 503},
		{"no answer at all", 0, 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, ask := begin(t)
			sent := 1
			for _, status := range []int{c.first, c.then} {
				if status != 0 {
					sent++
				}
			}
			if c.first != 0 {
				if err := ask(t.Context(), c.first); err != nil {
					t.Fatal(err)
				}
			}
			ctx, leave := context.WithCancel(t.Context())
			left := make(chan error, 1)
			go func() { left <- ask(ctx, 0) }()
			select {
			case <-silent:
			case err := <-left:
				t.Fatalf("the request did not reach the server: %v", err)
			}
			if c.then != 0 {
				if err := ask(t.Context(), c.then); err != nil {
					t.Fatal(err)
				}
			}
			leave()
			<-left
			recorded(t, s, sent)
			r := s.Finish(t.Context())
			if r.Ended == nil || !r.Asked || len(r.Sent) != sent {
				t.Fatalf("report %+v; want its end and %d requests sent", r, sent)
			}
			switch {
			case c.last == 0 && r.Last != nil:
				t.Errorf("the last answer is %+v, want none", *r.Last)
			case c.last != 0 && (r.Last == nil || r.Last.Status != c.last):
				t.Errorf("the last answer is %+v, want %d", r.Last, c.last)
			}
		})
	}
}

// A session that is ended while its server is silent has a request open that no answer came to. Its line comes with the
// session's end, so Finish has it, whether the program that asked was ended first or not.
func TestARequestThatIsOpenAtTheEnd(t *testing.T) {
	begin, silent, _ := aServer(t)
	for _, c := range []struct {
		name  string
		first []int
		open  bool
		kill  bool // the program that asked is ended first, as the guard of its session does
		then  int  // answered after it
	}{
		{"before the first answer", nil, true, true, 0},
		{"after two good answers", []int{200, 200}, true, true, 0},
		{"the session ends first", []int{200}, true, false, 0},
		{"a tool that hangs", []int{200, 200}, false, false, 0},
		{"one that was left before a good answer", nil, true, true, 200},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, ask := begin(t)
			for _, status := range c.first {
				if err := ask(t.Context(), status); err != nil {
					t.Fatal(err)
				}
			}
			recorded(t, s, len(c.first)) // Left is read only for a session that stalled, long after its last answer
			ctx, kill := context.WithCancel(t.Context())
			defer kill()
			left := make(chan error, 1)
			if c.open {
				go func() { left <- ask(ctx, 0) }()
				select {
				case <-silent:
				case err := <-left:
					t.Fatalf("the request did not reach the server: %v", err)
				}
				if c.kill {
					kill()
					<-left
				}
			}
			if c.then != 0 {
				recorded(t, s, 1)
				if err := ask(t.Context(), c.then); err != nil {
					t.Fatal(err)
				}
			}
			r := s.Finish(t.Context()) // at once: nothing waits for the line
			if want := c.open && c.then == 0; r.Ended == nil || r.Left != want {
				t.Errorf("Left is %v, want %v: %+v", r.Left, want, r)
			}
			if len(c.first) > 0 && (r.Last == nil || r.Last.Status != 200) {
				t.Errorf("the last answer is %+v, want the good one", r.Last)
			}
		})
	}
}

// With no server to connect to, each try of the session's program is a connection that broke, whatever was answered before.
func TestAServerThatIsGone(t *testing.T) {
	begin, _, down := aServer(t)
	for _, c := range []struct {
		name    string
		good    int // answered before
		hangsUp bool
	}{{"after two good answers", 2, false}, {"from the start", 0, false}, {"behind the relay", 0, true}} { // in this order: the server ends in the first
		t.Run(c.name, func(t *testing.T) {
			s, ask := begin(t)
			for range c.good {
				if err := ask(t.Context(), 200); err != nil {
					t.Fatal(err)
				}
			}
			recorded(t, s, c.good)
			down(t, c.hangsUp)
			for range 2 {
				if err := ask(t.Context(), 502); err != nil { // the gateway's own
					t.Fatal(err)
				}
			}
			r := s.Finish(t.Context())
			if r.Ended == nil || !r.Cut || r.Left {
				t.Errorf("%+v", r)
			}
			if c.good == 0 {
				return
			}
			// A try that the old connection still took was sent, and is the last answer, with no status. Else the good one is.
			status, cut := 200, len(r.Sent) > c.good
			if cut {
				status = 0
			}
			if r.Last == nil || r.Last.Status != status || r.Last.Cut != cut || r.Last.Size == 0 {
				t.Errorf("the last answer is %+v, want the status %d: %+v", r.Last, status, r)
			}
		})
	}
}
