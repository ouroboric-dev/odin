// Package relay lets a gateway's container reach a model server that listens on this machine alone (change
// model-endpoints, R22). The container cannot dial 127.0.0.1 of the host, so ygg listens on a Unix socket, which is
// mounted into the container, and passes the bytes of each connection to the one address of the endpoint.
//
// What is in the container is not trusted. It chooses nothing here: the address is given before the socket is there,
// and no byte of a connection is looked at. No message holds the address or the path of the socket.
package relay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

const (
	// The names of the folder and the socket belong together with checkSocket in Gleipnir's gateway/start.go, which
	// mounts no other: change both.
	folderStart = "ygg-relay-"
	socketName  = "socket"
	newName     = "new"            // the socket until it has its mode
	longest     = 107              // the bytes of a socket's path that the kernel takes
	connections = 128              // at once for one endpoint, two open files each: a container cannot use up those of ygg
	dialWait    = 10 * time.Second // for the server to take a connection
	acceptPause = 100 * time.Millisecond
	lastRead    = time.Second // for what a session still sends once the server has ended
	lookAfter   = time.Second // of a server that reads nothing, for whether the session is still there
)

// runID is the form of a run's id, as in the package run. An empty id would match the folders of every run.
var runID = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

// Relay is the socket of one endpoint of a run.
type Relay struct {
	path    string
	address string
	ln      net.Listener
	turns   chan struct{} // holds one for each connection
	ctx     context.Context
	stop    context.CancelFunc
	served  chan struct{} // closed when no connection is left
	end     func() error
}

// Start listens on a new socket for run, in a folder of its own below runtime, the user's runtime folder
// (XDG_RUNTIME_DIR), and passes every connection to address. The address is one of this machine that was looked up and
// checked before: never a name, which could lead to another address the next time.
func Start(runtime, run string, address netip.AddrPort) (*Relay, error) {
	ip := address.Addr()
	if !ip.IsLoopback() || ip.Is4In6() || ip.Zone() != "" || address.Port() == 0 {
		return nil, errors.New("the socket of a model server: its address is not one of this machine with a port")
	}
	if !runID.MatchString(run) {
		return nil, fmt.Errorf("the socket of a model server: %q is no run id", run)
	}
	if err := Check(runtime, run); err != nil {
		return nil, err
	}
	// The name cannot be guessed, so nothing that is there already can be in its place.
	end := make([]byte, 4)
	_, _ = rand.Read(end) // it never fails
	dir := folder(runtime, run, hex.EncodeToString(end))
	path := filepath.Join(dir, socketName)
	if err := os.Mkdir(dir, 0o700); err != nil { // it refuses whatever is there, a link too
		return nil, fmt.Errorf("the folder of a model server's socket cannot be made: %w", reason(err))
	}
	held, ln, err := listen(dir)
	if err != nil {
		err = errors.Join(fmt.Errorf("the socket of a model server cannot be made: %w", reason(err)), remove(dir))
		if held != nil {
			_ = held.Close()
		}
		return nil, err
	}
	r := newRelay(ln, address)
	r.path = path
	r.end = sync.OnceValue(func() error {
		r.stop()
		_ = ln.Close()
		<-r.served
		defer held.Close() // after the folder is gone, so that nobody takes it for a dead one's
		return remove(dir)
	})
	go r.serve()
	return r, nil
}

// Check says why Start would make no socket for run below runtime. It makes nothing, so that a run can ask before anybody
// is asked for a credential.
func Check(runtime, run string) error {
	if err := checkRuntime(runtime); err != nil {
		return fmt.Errorf("the socket of a model server: %w", err)
	}
	if n := len(filepath.Join(folder(runtime, run, "01234567"), socketName)); n > longest {
		return fmt.Errorf("the socket of a model server: its path would have %d bytes, and the system takes %d: "+
			"set XDG_RUNTIME_DIR to a folder with a shorter path", n, longest)
	}
	return nil
}

func folder(runtime, run, end string) string {
	return filepath.Join(runtime, folderStart+run+"-"+end)
}

// Path is the socket on this machine. Mount it, and never its folder.
func (r *Relay) Path() string { return r.path }

// Close ends every connection, also one with an answer under way, and removes the folder. A second Close does nothing.
func (r *Relay) Close() error { return r.end() }

// Left is a folder with a socket, of a run whose ygg may be dead.
type Left struct{ Run, Name string }

// Leftovers lists the folders of all runs, those of a living ygg too: it looks at no lock, which could be in the way of a
// ygg that is making its own. In a runtime folder that Start refuses there is nothing of ours.
func Leftovers(runtime string) ([]Left, error) {
	if checkRuntime(runtime) != nil {
		return nil, nil
	}
	entries, err := os.ReadDir(runtime)
	if err != nil {
		return nil, fmt.Errorf("the folder of XDG_RUNTIME_DIR cannot be read: %w", reason(err))
	}
	var out []Left
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), folderStart)
		if !ok || !e.IsDir() || len(rest) < endLength { // a link is no folder
			continue
		}
		if run := rest[:len(rest)-endLength]; runID.MatchString(run) && ending.MatchString(rest[len(run):]) {
			out = append(out, Left{Run: run, Name: e.Name()})
		}
	}
	return out, nil
}

// endLength is that of the dash and the 8 random digits at the end of a folder's name.
const endLength = 9

var ending = regexp.MustCompile(`^-[0-9a-f]{8}$`)

// RemoveLeft removes the folders that a dead ygg left of run. Call it only with the run's lock held, which says that
// the ygg before is dead. That lock is another file in a copy of the project, so a folder that a living process holds
// stays all the same, and is an error. In a runtime folder that Start refuses there is nothing of ours.
func RemoveLeft(runtime, run string) error {
	if !runID.MatchString(run) {
		return fmt.Errorf("the sockets that a run left: %q is no run id", run)
	}
	all, err := Leftovers(runtime)
	if err != nil {
		return fmt.Errorf("the sockets that a run left: %w", err)
	}
	var errs []error
	for _, l := range all {
		if l.Run != run {
			continue
		}
		dir := filepath.Join(runtime, l.Name)
		held, err := hold(dir)
		switch {
		case errors.Is(err, syscall.ENOENT):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK):
			err = fmt.Errorf("the folder %s in that of XDG_RUNTIME_DIR is in use: another ygg may be working on this run, "+
				"such as one in a copy of the project", l.Name)
		case err != nil:
			err = fmt.Errorf("the folder %s in that of XDG_RUNTIME_DIR cannot be opened: %w", l.Name, reason(err))
		default:
			err = remove(dir)
			_ = held.Close()
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// checkRuntime refuses a runtime folder in which another user could put something in the place of ours, and one on a path
// that the gateway would refuse (checkSocket in Gleipnir's gateway/start.go), since only the message here can say what to
// change.
func checkRuntime(dir string) error {
	if !filepath.IsAbs(dir) {
		what := "is no absolute path"
		if dir == "" {
			what = "is not set"
		}
		return errors.New("XDG_RUNTIME_DIR " + what + ": set it to a private folder of yours, such as /run/user/<user id>")
	}
	dir = filepath.Clean(dir) // with a slash at its end a link would be followed
	if strings.ContainsFunc(dir, func(r rune) bool { return r == ',' || r == '"' || unicode.IsControl(r) }) {
		return errors.New("the path in XDG_RUNTIME_DIR has a comma, a quote or a control character, which the engine cannot " +
			"mount: set it to a folder without one")
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("the folder of XDG_RUNTIME_DIR: %w", reason(err))
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || !ok || int64(sys.Uid) != int64(os.Geteuid()) || st.Mode().Perm()&0o022 != 0 {
		return errors.New("XDG_RUNTIME_DIR has to be a folder of this user, no link, that no other user can write in")
	}
	for dir != filepath.Dir(dir) {
		dir = filepath.Dir(dir)
		st, err := os.Lstat(dir)
		if err != nil {
			return fmt.Errorf("a folder above that of XDG_RUNTIME_DIR: %w", reason(err))
		}
		if !st.IsDir() {
			return errors.New("a folder above that of XDG_RUNTIME_DIR is a link: set XDG_RUNTIME_DIR to the path without links")
		}
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !ok || othersCanChange(sys.Uid, os.Geteuid(), st.Mode()) {
			return errors.New("a folder above that of XDG_RUNTIME_DIR can be changed by another user: set XDG_RUNTIME_DIR to a " +
				"folder below those that only root and this user can write in, such as /run/user/<user id>")
		}
	}
	return nil
}

// othersCanChange says whether one who is neither user nor root can put another folder in the place of one that is in a
// folder with this owner and mode. Where all may write, as in /tmp, the sticky bit keeps each from the folders of others.
func othersCanChange(owner uint32, user int, mode os.FileMode) bool {
	return owner != 0 && int64(owner) != int64(user) || mode.Perm()&0o022 != 0 && mode&os.ModeSticky == 0
}

// listen makes the socket in dir, which this process then holds. What it returns with an error is to be closed.
func listen(dir string) (held *os.File, _ net.Listener, _ error) {
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a folder; the umask may have taken some of it
		return nil, nil, err
	}
	held, err := hold(dir)
	if err != nil {
		return nil, nil, err
	}
	// The mode of a new socket depends on the umask, so it gets its name once its mode is right. The container's user
	// is another one than ygg's, hence 0666; the folder keeps the other users of this machine out.
	made := filepath.Join(dir, newName)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: made, Net: "unix"})
	if err != nil {
		return held, nil, err
	}
	err = os.Chmod(made, 0o666)
	if err == nil {
		err = os.Rename(made, filepath.Join(dir, socketName))
	}
	if err != nil {
		_ = ln.Close()
		return held, nil, err
	}
	return held, ln, nil
}

// hold opens dir, which is no link, and locks it for as long as the file is open. The kernel ends the lock with the
// process, so a folder that a killed ygg left is free.
func hold(dir string) (*os.File, error) {
	f, err := os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// remove removes the folder dir and the socket in it, and no more: with anything else in it, it stays.
func remove(dir string) error {
	for _, path := range []string{filepath.Join(dir, newName), filepath.Join(dir, socketName), dir} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("the folder %s in that of XDG_RUNTIME_DIR cannot be removed: %w", filepath.Base(dir), reason(err))
		}
	}
	return nil
}

// reason is what the system said, without the path that Go's errors hold.
func reason(err error) error {
	var number syscall.Errno
	if errors.As(err, &number) {
		return number
	}
	return errors.New("the system gave no reason")
}

func newRelay(ln net.Listener, address netip.AddrPort) *Relay {
	r := &Relay{address: address.String(), ln: ln, turns: make(chan struct{}, connections), served: make(chan struct{})}
	r.ctx, r.stop = context.WithCancel(context.Background())
	return r
}

// serve takes connections until the end. Past the limit one waits in the kernel's queue.
func (r *Relay) serve() {
	defer close(r.served)
	var open sync.WaitGroup
	defer open.Wait()
	for {
		select {
		case r.turns <- struct{}{}:
		case <-r.ctx.Done():
			return
		}
		session, err := r.ln.Accept()
		if err != nil { // the end, or something that passes, such as too many open files
			<-r.turns
			select {
			case <-time.After(acceptPause):
				continue
			case <-r.ctx.Done():
				return
			}
		}
		open.Go(func() {
			defer func() { <-r.turns }()
			r.pass(session)
		})
	}
}

// pass connects session to the server. When there is none, session is closed: the gateway says what that means.
func (r *Relay) pass(session net.Conn) {
	defer session.Close()
	dialer := net.Dialer{Timeout: dialWait}
	server, err := dialer.DialContext(r.ctx, "tcp", r.address)
	if err != nil {
		return
	}
	defer context.AfterFunc(r.ctx, func() { _ = session.Close(); _ = server.Close() })()
	carry(session.(halfCloser), server) // a *net.UnixConn
}

// halfCloser is a connection that can end what it sends and still read.
type halfCloser interface {
	net.Conn
	CloseWrite() error
}

// carry passes the bytes both ways until one side ends, and then closes both. A silence has no limit here: the gateway
// and the session have theirs.
func carry(session halfCloser, server net.Conn) {
	end := func() { _ = session.Close(); _ = server.Close() }
	defer end()
	var writing sync.Mutex // of the session: a second write waits for the first
	left := func() bool {
		if !writing.TryLock() {
			return false // the write that is under way fails by itself when the session leaves
		}
		defer writing.Unlock()
		_, err := session.Write(nil)
		return err != nil
	}
	var up sync.WaitGroup
	defer up.Wait()
	up.Go(func() {
		upload(server, session, left)
		// A server that takes no more may have answered, as one does to a request without a right credential. A client
		// that is still sending would lose that answer if its write failed, so the rest is read and dropped.
		_, _ = io.Copy(io.Discard, session)
		end()
	})
	b := make([]byte, 32<<10)
	for {
		n, err := server.Read(b)
		if n > 0 {
			writing.Lock()
			_, err := session.Write(b[:n])
			writing.Unlock()
			if err != nil {
				end()
				return
			}
		}
		if err != nil {
			break
		}
	}
	_ = session.CloseWrite()
	_ = session.SetReadDeadline(time.Now().Add(lastRead))
	_ = server.Close()
}

// upload passes what the session sends to the server. It returns when the session has ended, or the server takes no more.
func upload(server, session net.Conn, left func() bool) {
	b := make([]byte, 32<<10)
	for {
		n, err := session.Read(b)
		for rest := b[:n]; len(rest) > 0; {
			_ = server.SetWriteDeadline(time.Now().Add(lookAfter))
			n, err := server.Write(rest)
			rest = rest[n:]
			if err == nil {
				continue
			}
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				return
			}
			// The server reads nothing now. Nobody reads the session's end meanwhile, but a write of no bytes fails
			// when it has left.
			if left() {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
