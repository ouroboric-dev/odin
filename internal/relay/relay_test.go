package relay

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

const (
	run     = "20261225-100000-abc123"
	another = "20261225-100000-abc124"
)

// patience is how long a test waits for what has to come. Nothing is right or wrong by how fast it came.
const patience = 20 * time.Second

// runtimeFolder is a user's runtime folder. t.TempDir holds the test's name, and a socket's path is short.
func runtimeFolder(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "rt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// server listens on 127.0.0.1 and gives every connection to serve, which closes it.
func server(t *testing.T, serve func(*net.TCPConn)) netip.AddrPort {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(c.(*net.TCPConn))
		}
	}()
	return netip.MustParseAddrPort(ln.Addr().String())
}

// echo sends back what comes, until the other side ends.
func echo(c *net.TCPConn) {
	_, _ = io.Copy(c, c)
	_ = c.Close()
}

func start(t *testing.T, runtime string, address netip.AddrPort) *Relay {
	t.Helper()
	r, err := Start(runtime, run, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func dial(t *testing.T, r *Relay) *net.UnixConn {
	t.Helper()
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: r.Path(), Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	_ = c.SetDeadline(time.Now().Add(patience))
	return c
}

func ask(t *testing.T, c net.Conn, text string) {
	t.Helper()
	got := make([]byte, len(text))
	if _, err := io.WriteString(c, text); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(c, got); err != nil || string(got) != text {
		t.Fatalf("read %q, %v; want %q", got, err, text)
	}
}

// ended waits for ch to be closed.
func ended(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(patience):
		t.Fatalf("%s did not end", what)
	}
}

func empty(t *testing.T, dir string) {
	t.Helper()
	if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
		t.Errorf("%v is left, %v", left, err)
	}
}

func TestOneAddress(t *testing.T) {
	t.Parallel()
	t.Run("the bytes choose nothing", func(t *testing.T) {
		t.Parallel()
		reached := make(chan struct{}, 1)
		other := server(t, func(c *net.TCPConn) { reached <- struct{}{}; _ = c.Close() })
		r := start(t, runtimeFolder(t), server(t, echo))
		for _, text := range []string{
			"CONNECT " + other.String() + " HTTP/1.1\r\nHost: " + other.String() + "\r\n\r\n",
			"GET http://" + other.String() + "/ HTTP/1.1\r\nHost: " + other.String() + "\r\n\r\n",
			"PROXY TCP4 127.0.0.1 127.0.0.1 1 " + other.Addr().String() + "\r\n",
			"\x05\x01\x00\x05\x01\x00\x01\x7f\x00\x00\x01\x00\x50",
			"\x00\xff\n\r",
		} {
			ask(t, dial(t, r), text)
		}
		select {
		case <-reached:
			t.Error("another address was reached")
		default:
		}
	})
	t.Run("an address of this machine alone", func(t *testing.T) {
		t.Parallel()
		runtime := runtimeFolder(t)
		for _, a := range []netip.AddrPort{
			{},
			netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), 0),
			netip.MustParseAddrPort("0.0.0.0:8080"),
			netip.MustParseAddrPort("[::]:8080"),
			netip.MustParseAddrPort("192.0.2.7:8080"),
			netip.MustParseAddrPort("169.254.169.254:80"),
			netip.MustParseAddrPort("[::ffff:127.0.0.1]:8080"),
			netip.MustParseAddrPort("[::1%lo]:8080"),
		} {
			r, err := Start(runtime, run, a)
			if err == nil {
				_ = r.Close()
				t.Errorf("%s was taken", a)
			} else if a.IsValid() && strings.Contains(err.Error(), a.Addr().String()) {
				t.Errorf("the message holds the address: %v", err)
			}
		}
		empty(t, runtime)
	})
	t.Run("two endpoints", func(t *testing.T) {
		t.Parallel()
		runtime := runtimeFolder(t)
		says := func(text string) netip.AddrPort {
			return server(t, func(c *net.TCPConn) { _, _ = io.WriteString(c, text); _ = c.Close() })
		}
		a, b := start(t, runtime, says("a")), start(t, runtime, says("b"))
		for r, want := range map[*Relay]string{a: "a", b: "b"} {
			if got, err := io.ReadAll(dial(t, r)); err != nil || string(got) != want {
				t.Errorf("read %q, %v; want %q", got, err, want)
			}
		}
		if filepath.Dir(a.Path()) == filepath.Dir(b.Path()) {
			t.Error("both are in one folder")
		}
	})
}

// serial: the umask is the whole process's.
func TestTheModes(t *testing.T) {
	address := server(t, echo)
	files := func() int {
		open, err := os.ReadDir("/dev/fd")
		if err != nil {
			t.Fatal(err)
		}
		return len(open)
	}
	before := files()
	defer func() { // no other test runs beside this one
		if after := files(); after != before {
			t.Errorf("%d files are open, and %d were before", after, before)
		}
	}()
	for _, umask := range []int{0, 0o022, 0o077, 0o777} {
		runtime := runtimeFolder(t)
		stop, watched := make(chan struct{}), make(chan struct{})
		go func() { // what is there while it starts
			defer close(watched)
			for {
				select {
				case <-stop:
					return
				default:
				}
				entries, _ := os.ReadDir(runtime)
				for _, e := range entries {
					dir := filepath.Join(runtime, e.Name())
					if st, err := os.Lstat(dir); err == nil && st.Mode().Perm()&0o077 != 0 {
						t.Errorf("umask %o: the folder was there with mode %o", umask, st.Mode().Perm())
						return
					}
					if st, err := os.Lstat(filepath.Join(dir, socketName)); err == nil && st.Mode().Perm() != 0o666 {
						t.Errorf("umask %o: the socket was there with mode %o", umask, st.Mode().Perm())
						return
					}
				}
			}
		}()
		old := syscall.Umask(umask)
		var relays []*Relay
		var err error
		for range 20 {
			var r *Relay
			if r, err = Start(runtime, run, address); err != nil {
				break
			}
			relays = append(relays, r)
		}
		syscall.Umask(old)
		close(stop)
		<-watched
		if err != nil {
			t.Errorf("umask %o: %v", umask, err)
		}
		for _, r := range relays {
			dir, errDir := os.Lstat(filepath.Dir(r.Path()))
			socket, errSocket := os.Lstat(r.Path())
			if err := errors.Join(errDir, errSocket); err != nil {
				t.Fatal(err)
			}
			if dir.Mode() != fs.ModeDir|0o700 || socket.Mode() != fs.ModeSocket|0o666 {
				t.Errorf("umask %o: the folder is %s, the socket %s", umask, dir.Mode(), socket.Mode())
			}
			if in, err := os.ReadDir(filepath.Dir(r.Path())); err != nil || len(in) != 1 {
				t.Errorf("the folder holds %v, %v", in, err)
			}
			if err := r.Close(); err != nil {
				t.Error(err)
			}
		}
		empty(t, runtime)
	}
}

func TestTheRuntimeFolder(t *testing.T) {
	t.Parallel()
	address := server(t, echo)
	real, good, open, group := runtimeFolder(t), runtimeFolder(t), runtimeFolder(t), runtimeFolder(t)
	if err := errors.Join(os.Chmod(open, 0o777), os.Chmod(group, 0o770)); err != nil { //nolint:gosec // the case
		t.Fatal(err)
	}
	link, file := filepath.Join(real, "link"), filepath.Join(real, "file")
	if err := errors.Join(os.Symlink(good, link), os.WriteFile(file, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	for what, dir := range map[string]string{"none": "", "a relative one": "run", "one that is not there": filepath.Join(real, "no"),
		"a link": link, "a link with a slash": link + "/", "a file": file, "one that others may write in": open, "one that its group may write in": group, "another user's": "/"} {
		if dir == "/" && os.Geteuid() == 0 {
			continue // root's own
		}
		r, err := Start(dir, run, address)
		if err == nil {
			_ = r.Close()
			t.Errorf("%s was taken", what)
			continue
		}
		if dir != "" && dir != "/" && dir != "run" && strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "XDG_RUNTIME_DIR") {
			t.Errorf("%s: %v", what, err)
		}
		fault := map[string]string{"": "XDG_RUNTIME_DIR is not set: ", "run": "XDG_RUNTIME_DIR is no absolute path: "}[dir]
		if !filepath.IsAbs(dir) && !strings.Contains(err.Error(), fault+"set it to a private folder of yours, such as /run/user/<user id>") {
			t.Errorf("%s: %v", what, err)
		}
		if err := RemoveLeft(dir, run); err != nil { // nothing of ours is there, and a run without a socket goes on
			t.Errorf("RemoveLeft() with %s = %v", what, err)
		}
	}
	empty(t, open)
	empty(t, good)
	if f, err := hold(link); err == nil {
		_ = f.Close()
		t.Error("a link was opened as a folder")
	}
}

func TestWhenOneSideEnds(t *testing.T) {
	t.Parallel()
	const size = 8 << 20 // more than the sockets hold
	big := bytes.Repeat([]byte("0123456789abcdef"), size/16)

	t.Run("the session leaves", func(t *testing.T) {
		t.Parallel()
		left := make(chan struct{})
		r := start(t, runtimeFolder(t), server(t, func(c *net.TCPConn) { echo(c); close(left) }))
		c := dial(t, r)
		ask(t, c, "hello")
		_ = c.Close()
		ended(t, "the server's connection", left)
	})
	t.Run("the session leaves with an answer unread", func(t *testing.T) {
		t.Parallel()
		left, sent := make(chan struct{}), make(chan struct{})
		r := start(t, runtimeFolder(t), server(t, func(c *net.TCPConn) {
			_, _ = io.WriteString(c, "a piece")
			close(sent)
			_, _ = io.Copy(io.Discard, c) // silent from here on, so that only an end from the other side ends it
			_ = c.Close()
			close(left)
		}))
		c := dial(t, r)
		<-sent
		if _, err := io.ReadFull(c, make([]byte, 1)); err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
		ended(t, "the server's connection", left)
	})
	t.Run("the session sends no more", func(t *testing.T) { // R22: one side's end closes the other, also half of one
		t.Parallel()
		left := make(chan struct{})
		r := start(t, runtimeFolder(t), server(t, func(c *net.TCPConn) {
			got, _ := io.ReadAll(c)
			if !bytes.Equal(got, big) {
				t.Errorf("the server read %d bytes, want %d", len(got), len(big))
			}
			_ = c.Close()
			close(left)
		}))
		c := dial(t, r)
		if _, err := c.Write(big); err != nil {
			t.Fatal(err)
		}
		_ = c.CloseWrite()
		ended(t, "the server's connection", left)
		if got, err := io.ReadAll(c); err != nil || len(got) != 0 {
			t.Errorf("the session read %d bytes, %v", len(got), err)
		}
	})
	t.Run("the server ends, and all it sent arrives", func(t *testing.T) {
		t.Parallel()
		r := start(t, runtimeFolder(t), server(t, func(c *net.TCPConn) { _, _ = c.Write(big); _ = c.Close() }))
		if got, err := io.ReadAll(dial(t, r)); err != nil || !bytes.Equal(got, big) {
			t.Errorf("read %d bytes, %v; want %d", len(got), err, len(big))
		}
	})
	t.Run("the server sends no more", func(t *testing.T) {
		t.Parallel()
		left := make(chan struct{})
		r := start(t, runtimeFolder(t), server(t, func(c *net.TCPConn) {
			_, _ = io.WriteString(c, "bye")
			_ = c.CloseWrite()
			_, _ = io.Copy(io.Discard, c)
			_ = c.Close()
			close(left)
		}))
		c := dial(t, r)
		if got, err := io.ReadAll(c); err != nil || string(got) != "bye" {
			t.Errorf("read %q, %v", got, err)
		}
		ended(t, "the server's connection", left)
		var err error
		for err == nil { // a session that goes on is closed all the same
			_, err = c.Write(big)
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			t.Error("the session's side stays open")
		}
	})
	t.Run("the server takes no more, and answers", func(t *testing.T) { // as one does to a request that is too large
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			session, atRelay := net.Pipe()
			toServer, served := net.Pipe()
			go carry(whole{atRelay}, full{toServer})
			go func() {
				time.Sleep(time.Second) // the write has failed by then
				_, _ = io.WriteString(served, "too large")
				_ = served.Close()
			}()
			if _, err := io.WriteString(session, "a request"); err != nil {
				t.Fatal(err)
			}
			if got, err := io.ReadAll(session); err != nil || string(got) != "too large" {
				t.Errorf("read %q, %v", got, err)
			}
		})
	})
	t.Run("the server answers before it has the whole request", func(t *testing.T) { // the gateway has to read a 401 as one
		t.Parallel()
		refuse := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) })}
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = refuse.Serve(ln) }()
		t.Cleanup(func() { _ = refuse.Close() })
		r := start(t, runtimeFolder(t), netip.MustParseAddrPort(ln.Addr().String()))
		client := http.Client{Timeout: patience, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", r.Path())
		}}}
		lost := 0
		for i := range 100 {
			answer, err := client.Post("http://localhost/", "application/json", bytes.NewReader(big[:size>>(i%4)])) // 1 to 8 MiB
			if err != nil {
				lost++
				continue
			}
			if _ = answer.Body.Close(); answer.StatusCode != 401 {
				t.Errorf("status %d", answer.StatusCode)
			}
		}
		if lost != 0 {
			t.Errorf("%d answers of 100 were lost", lost)
		}
	})
	t.Run("both send before either reads", func(t *testing.T) { // the answer waits for the session, and no upload waits for that
		t.Parallel()
		much := bytes.Repeat(big, 3)
		r := start(t, runtimeFolder(t), server(t, func(c *net.TCPConn) {
			sent := make(chan struct{})
			go func() { _, _ = c.Write(much); close(sent) }()
			time.Sleep(2*lookAfter + lookAfter/2) // so that the relay looks after the session
			got := make([]byte, len(much))
			if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, much) {
				t.Errorf("the server did not get what was sent: %v", err)
			}
			<-sent
			_ = c.Close()
		}))
		c := dial(t, r)
		if n, err := c.Write(much); err != nil {
			t.Fatalf("%d bytes went out: %v", n, err)
		}
		if got, err := io.ReadAll(c); err != nil || !bytes.Equal(got, much) {
			t.Errorf("read %d bytes, %v; want %d", len(got), err, len(much))
		}
	})
	t.Run("the session leaves while the server reads nothing", func(t *testing.T) {
		t.Parallel()
		over := make(chan struct{})
		t.Cleanup(func() { close(over) })
		r := start(t, runtimeFolder(t), server(t, func(c *net.TCPConn) { <-over; _ = c.Close() }))
		c := dial(t, r)
		_ = c.SetWriteDeadline(time.Now().Add(500 * time.Millisecond))
		if _, err := c.Write(bytes.Repeat(big, 4)); err == nil {
			t.Fatal("all of it was taken, so nothing waits")
		}
		_ = c.Close()
		// One turn is always taken by the accept that waits.
		for from := time.Now(); len(r.turns) != 1; time.Sleep(20 * time.Millisecond) {
			if time.Since(from) > patience {
				t.Fatal("its turn is still taken")
			}
		}
	})
	t.Run("no server", func(t *testing.T) {
		t.Parallel()
		ln, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := netip.MustParseAddrPort(ln.Addr().String())
		_ = ln.Close()
		r := start(t, runtimeFolder(t), address)
		for range 3 { // and the socket stays
			if got, err := io.ReadAll(dial(t, r)); err != nil || len(got) != 0 {
				t.Errorf("read %q, %v", got, err)
			}
		}
	})
	t.Run("the run ends", func(t *testing.T) {
		t.Parallel()
		left, runtime := make(chan struct{}), runtimeFolder(t)
		r := start(t, runtime, server(t, func(c *net.TCPConn) { echo(c); close(left) }))
		c := dial(t, r)
		ask(t, c, "the first part of an answer")
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			for range 2 {
				if err := r.Close(); err != nil {
					t.Error(err)
				}
			}
		}()
		ended(t, "Close", closed)
		select {
		case <-r.served:
		default:
			t.Error("Close did not wait for the connections")
		}
		ended(t, "the server's connection", left)
		if got, err := io.ReadAll(c); err != nil || len(got) != 0 {
			t.Errorf("the session read %q, %v", got, err)
		}
		empty(t, runtime)
	})
}

// full is a connection that takes no more bytes, and can still be read.
type full struct{ net.Conn }

func (full) Write([]byte) (int, error) { return 0, syscall.EPIPE }

// whole is a pipe as a session. It has no half to close, so all of it closes.
type whole struct{ net.Conn }

func (w whole) CloseWrite() error { return w.Close() }

func TestALongSilence(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		session, atRelay := net.Pipe()
		toServer, served := net.Pipe()
		done := make(chan struct{})
		go func() { carry(whole{atRelay}, toServer); close(done) }()
		go func() {
			_, _ = io.ReadFull(served, make([]byte, len("ask")))
			for range 3 {
				_, _ = io.WriteString(served, "piece ")
				time.Sleep(time.Hour)
			}
			_ = served.Close()
		}()
		from := time.Now()
		if _, err := io.WriteString(session, "ask"); err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(session)
		if err != nil || string(got) != "piece piece piece " || time.Since(from) != 3*time.Hour {
			t.Errorf("read %q, %v after %s", got, err, time.Since(from))
		}
		<-done
	})
}

func TestManyConnections(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var now, most int
	count := func(n int) {
		mu.Lock()
		defer mu.Unlock()
		now += n
		most = max(most, now)
	}
	runtime := runtimeFolder(t)
	r := start(t, runtime, server(t, func(c *net.TCPConn) { count(1); echo(c); count(-1) }))
	var all sync.WaitGroup
	for range 3 * connections { // each waits for its turn, and none is lost
		all.Go(func() {
			c, err := net.Dial("unix", r.Path())
			if err != nil {
				t.Error(err)
				return
			}
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(patience))
			got := make([]byte, 5)
			_, _ = io.WriteString(c, "hello")
			if _, err := io.ReadFull(c, got); err != nil || string(got) != "hello" {
				t.Errorf("read %q, %v", got, err)
			}
			time.Sleep(20 * time.Millisecond) // so that they are there together
		})
	}
	all.Wait()
	mu.Lock()
	// The server may count one before it saw the end of the one whose turn it took.
	if most < connections/2 || most > 2*connections {
		t.Errorf("%d were open at once, want about %d", most, connections)
	}
	mu.Unlock()

	// All turns are taken and more wait: the end does not wait for them.
	for range connections + 5 {
		dial(t, r)
	}
	closed := make(chan struct{})
	go func() { _ = r.Close(); close(closed) }()
	ended(t, "Close", closed)
	empty(t, runtime)
}

// An accept that fails, as for want of open files, is tried again: the endpoint is not lost for the rest of the run.
func TestAnAcceptThatFails(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ln := &failing{}
		r := newRelay(ln, netip.MustParseAddrPort("127.0.0.1:1"))
		go r.serve()
		time.Sleep(time.Minute)
		synctest.Wait()
		if ln.tries <= connections || ln.tries > 1000 { // each gives its turn back
			t.Errorf("%d tries in a minute", ln.tries)
		}
		r.stop()
		<-r.served
	})
}

type failing struct {
	net.Listener
	tries int
}

func (f *failing) Accept() (net.Conn, error) { f.tries++; return nil, syscall.EMFILE }

func TestAPathTooLong(t *testing.T) {
	t.Parallel()
	address, parent := server(t, echo), runtimeFolder(t)
	r := start(t, parent, address)
	add := longest - len(r.Path()) // what the runtime folder's path may be longer by
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	fits, tooLong := filepath.Join(parent, strings.Repeat("x", add-1)), filepath.Join(parent, strings.Repeat("y", add))
	if err := errors.Join(os.Mkdir(fits, 0o700), os.Mkdir(tooLong, 0o700)); err != nil {
		t.Fatal(err)
	}
	r = start(t, fits, address)
	if len(r.Path()) != 107 {
		t.Errorf("the path has %d bytes, want 107", len(r.Path()))
	}
	ask(t, dial(t, r), "hello")
	r, err := Start(tooLong, run, address)
	if err == nil {
		_ = r.Close()
		t.Fatal("a path of 108 bytes was taken")
	}
	for _, want := range []string{"108", "107", "XDG_RUNTIME_DIR"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%v lacks %s", err, want)
		}
	}
	if strings.Contains(err.Error(), parent) {
		t.Errorf("the message holds the path: %v", err)
	}
	empty(t, tooLong)
}

// The form of the path, written out as in TestWhatIsMounted of Gleipnir's gateway/start_test.go, which mounts no other.
func TestTheFormOfThePath(t *testing.T) {
	t.Parallel()
	r := start(t, runtimeFolder(t), server(t, echo))
	if !regexp.MustCompile(`^/.+/ygg-relay-20261225-100000-abc123-[0-9a-f]{8}/socket$`).MatchString(r.Path()) {
		t.Errorf("the path is %s", r.Path())
	}
}

// The gateway refuses a path that another user can change, or that says more than one thing to the engine. The relay
// says so first, with the name of what is to be changed.
func TestThePathToTheRuntimeFolder(t *testing.T) {
	t.Parallel()
	address := server(t, echo)
	for what, c := range map[string]struct {
		above  string // the name of the folder above
		mode   os.FileMode
		linked bool
		want   string // of the message; empty when the folder is taken
	}{
		"a folder of the user's":            {above: "a", mode: 0o755},
		"one like /tmp":                     {above: "a", mode: 0o777 | os.ModeSticky},
		"one that others may write in":      {above: "a", mode: 0o757, want: "can be changed by another user"},
		"one that its group may write in":   {above: "a", mode: 0o775, want: "can be changed by another user"},
		"a link":                            {above: "a", mode: 0o755, linked: true, want: "is a link"},
		"a comma":                           {above: "a,b", mode: 0o755, want: "a comma, a quote or a control character"},
		"a quote":                           {above: `a"b`, mode: 0o755, want: "a comma, a quote or a control character"},
		"a line feed":                       {above: "a\nb", mode: 0o755, want: "a comma, a quote or a control character"},
		"a space and a letter not of ASCII": {above: "a é", mode: 0o755},
	} {
		// Two folders lie between, so the whole path is looked at and not the next folder alone.
		top := runtimeFolder(t)
		above := filepath.Join(top, c.above)
		runtime := filepath.Join(above, "b", "c")
		if err := errors.Join(os.MkdirAll(runtime, 0o700), os.Chmod(above, c.mode)); err != nil {
			t.Fatal(err)
		}
		if c.linked {
			if err := os.Symlink(above, filepath.Join(top, "l")); err != nil {
				t.Fatal(err)
			}
			runtime = filepath.Join(top, "l", "b", "c")
		}
		r, err := Start(runtime, run, address)
		if err == nil {
			_ = r.Close()
		}
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: %v", what, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "XDG_RUNTIME_DIR") || strings.Contains(err.Error(), top) {
			t.Errorf("%s: %v", what, err)
		}
		if err := RemoveLeft(runtime, run); err != nil { // nothing of ours is there, and a run without a socket goes on
			t.Errorf("RemoveLeft() with %s = %v", what, err)
		}
		empty(t, runtime)
	}
}

// Without root a test cannot make a folder of another user's.
func TestWhoCanChangeAFolder(t *testing.T) {
	t.Parallel()
	const user, other = 1000, 1001
	for _, c := range []struct {
		owner uint32
		mode  os.FileMode
		want  bool
	}{
		{0, 0o755, false}, {user, 0o755, false}, {user, 0o700, false},
		{other, 0o755, true}, {other, 0o700, true}, {other, 0o777 | os.ModeSticky, true}, // the owner can always change it
		{0, 0o777 | os.ModeSticky, false}, {user, 0o770 | os.ModeSticky, false},
		{0, 0o777, true}, {0, 0o775, true}, {user, 0o757, true}, {user, 0o720, true},
	} {
		if got := othersCanChange(c.owner, user, c.mode|os.ModeDir); got != c.want {
			t.Errorf("a folder of %d with mode %s: %v, want %v", c.owner, c.mode, got, c.want)
		}
	}
}

// dead makes what a killed ygg leaves: the folder and the socket's file, which nobody listens on or holds.
func dead(t *testing.T, runtime, run, end string, sockets ...string) string {
	t.Helper()
	dir := filepath.Join(runtime, "ygg-relay-"+run+"-"+end)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range sockets {
		ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, name), Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		ln.SetUnlinkOnClose(false)
		_ = ln.Close()
	}
	return dir
}

func TestWhatADeadOneLeft(t *testing.T) {
	t.Parallel()
	there := func(path string) bool { _, err := os.Lstat(path); return err == nil }

	t.Run("goes, and nothing else does", func(t *testing.T) {
		t.Parallel()
		runtime, elsewhere := runtimeFolder(t), runtimeFolder(t)
		gone := []string{dead(t, runtime, run, "00000001", socketName), dead(t, runtime, run, "00000002", newName),
			dead(t, runtime, run, "00000003")} // killed at three moments
		kept := []string{dead(t, runtime, another, "00000001", socketName), dead(t, runtime, run, "00000004x", socketName),
			dead(t, runtime, "x"+run, "00000001", socketName), dead(t, runtime, run, "0000000g", socketName), filepath.Join(elsewhere, socketName),
			filepath.Join(runtime, "ygg-relay-"+run+"-0000000a"), filepath.Join(runtime, "ygg-relay-"+run+"-0000000b")}
		if err := errors.Join(os.WriteFile(kept[4], nil, 0o600), os.Symlink(elsewhere, kept[5]), os.WriteFile(kept[6], nil, 0o600)); err != nil {
			t.Fatal(err)
		}
		var want []Left
		for _, dir := range gone {
			want = append(want, Left{Run: run, Name: filepath.Base(dir)})
		}
		want = append(want, Left{Run: another, Name: filepath.Base(kept[0])})
		slices.SortFunc(want, func(a, b Left) int { return strings.Compare(a.Name, b.Name) })
		if all, err := Leftovers(runtime); err != nil || !slices.Equal(all, want) {
			t.Errorf("Leftovers() = %v, %v; want %v", all, err, want)
		}
		if err := RemoveLeft(runtime, run); err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(gone, there) {
			t.Errorf("one of %v is left", gone)
		}
		for _, path := range kept {
			if !there(path) {
				t.Errorf("%s was removed", path)
			}
		}
	})
	t.Run("a living one stays", func(t *testing.T) {
		t.Parallel()
		runtime := runtimeFolder(t)
		r := start(t, runtime, server(t, echo))
		gone := dead(t, runtime, run, "00000001", socketName)
		err := RemoveLeft(runtime, run)
		if err == nil || !strings.Contains(err.Error(), filepath.Base(filepath.Dir(r.Path()))) || strings.Contains(err.Error(), runtime) {
			t.Errorf("RemoveLeft() = %v", err)
		}
		if there(gone) {
			t.Error("the dead one beside it is left")
		}
		ask(t, dial(t, r), "hello")
	})
	t.Run("a file that is not ours stays", func(t *testing.T) {
		t.Parallel()
		runtime := runtimeFolder(t)
		dir := dead(t, runtime, run, "00000001", socketName)
		if err := os.WriteFile(filepath.Join(dir, "notes"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := RemoveLeft(runtime, run); err == nil || strings.Contains(err.Error(), runtime) {
			t.Errorf("RemoveLeft() = %v", err)
		}
		if !there(filepath.Join(dir, "notes")) {
			t.Error("it was removed")
		}
	})
	t.Run("a killed process", func(t *testing.T) {
		t.Parallel()
		runtime := runtimeFolder(t)
		p := helper(t, runtime)
		if all, err := Leftovers(runtime); err != nil || len(all) != 1 { // and the look does not hold it
			t.Errorf("Leftovers() = %v, %v", all, err)
		}
		if err := RemoveLeft(runtime, run); err == nil {
			t.Error("the folder of a living process was removed")
		}
		if err := p.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = p.Wait()
		if entries, err := os.ReadDir(runtime); err != nil || len(entries) != 1 {
			t.Fatalf("it left %v, %v", entries, err)
		}
		if err := RemoveLeft(runtime, run); err != nil {
			t.Error(err)
		}
		empty(t, runtime)
	})
}

func TestOnlyARunId(t *testing.T) {
	t.Parallel()
	runtime := runtimeFolder(t)
	left := dead(t, runtime, run, "00000001", socketName)
	for _, id := range []string{"", ".*", "20261225", "../x", run + "/..", run + "\n"} {
		if r, err := Start(runtime, id, server(t, echo)); err == nil {
			_ = r.Close()
			t.Errorf("Start took %q", id)
		}
		if err := RemoveLeft(runtime, id); err == nil {
			t.Errorf("RemoveLeft took %q", id)
		}
	}
	if _, err := os.Lstat(left); err != nil {
		t.Error(err)
	}
	state, err := os.ReadFile(filepath.Join("..", "run", "state.go"))
	if err != nil || !strings.Contains(string(state), "`"+runID.String()+"`") {
		t.Errorf("the rule %s is not the run package's: %v", runID, err)
	}
}

// helper starts this test's program as a process that holds a relay in runtime, and waits until it does.
func helper(t *testing.T, runtime string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], helperArg, runtime) //nolint:gosec // the test's own program
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("the process said %q, %v", line, err)
	}
	return cmd
}

const helperArg = "hold-a-relay"

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == helperArg {
		if _, err := Start(os.Args[2], run, netip.MustParseAddrPort("127.0.0.1:1")); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		fmt.Println("ready")
		time.Sleep(time.Minute) // it is killed long before
		os.Exit(1)
	}
	os.Exit(m.Run())
}
