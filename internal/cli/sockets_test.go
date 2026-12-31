package cli

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// socketLeft makes in the user's runtime folder what a killed ygg leaves of a socket of run, or, with no socket, what one
// leaves that was killed before it made it.
func socketLeft(t *testing.T, run, end string, socket bool) string {
	t.Helper()
	dir := filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "ygg-relay-"+run+"-"+end)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if socket {
		ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: filepath.Join(dir, "socket"), Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		ln.SetUnlinkOnClose(false)
		_ = ln.Close()
	}
	return dir
}

// ownRuntime is a runtime folder of the test's own, with a path short enough for a socket's.
func ownRuntime(t *testing.T) {
	t.Helper()
	dir, err := os.MkdirTemp("", "rt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
}

// Whatever the moment between the first socket and the last gateway at which ygg was killed, ygg run clean names what it left,
// and with --apply it removes that, as ygg run rm does, and nothing of a live run.
//
// serial: sets YGG_HOME, PATH and XDG_RUNTIME_DIR.
func TestWhatAKilledYggLeftOfSeveralEndpoints(t *testing.T) {
	gate := func(end, state string) [3]string { return [3]string{"ygg-gateway-" + rmA + "-" + end, rmA, state} }
	for what, left := range map[string]struct {
		sockets  []string
		network  bool
		gateways [][3]string
	}{
		"a socket and no network":       {sockets: []string{"00000001"}},
		"two sockets and the network":   {sockets: []string{"00000001", "00000002"}, network: true},
		"the network alone":             {network: true},
		"one gateway of three":          {sockets: []string{"00000001"}, network: true, gateways: [][3]string{gate("aa", "exited")}},
		"one that never ran beside one": {network: true, gateways: [][3]string{gate("aa", "exited"), gate("bb", "created")}},
		"all three":                     {sockets: []string{"00000001"}, network: true, gateways: [][3]string{gate("aa", "exited"), gate("bb", "exited"), gate("cc", "exited")}},
	} {
		for _, by := range []string{"clean", "rm"} {
			t.Run(what+" "+by, func(t *testing.T) {
				ownRuntime(t)
				log, project, config, _, _ := cleanWorld(t)
				var names, dirs, want []string
				for _, g := range left.gateways {
					names, want = append(names, "gateway container "+g[0]), append(want, "podman rm -i "+g[0])
				}
				if left.network {
					names, want = append(names, "gateway network ygg-gw-"+rmA), append(want, "podman network rm ygg-gw-"+rmA)
					stubSays(t, log, "gateway-networks", networkJSON(rmA))
				}
				for _, end := range left.sockets {
					dir := socketLeft(t, rmA, end, end == "00000001")
					names, dirs = append(names, "socket folder "+filepath.Base(dir)), append(dirs, dir)
				}
				stubSays(t, log, "gateways", gatewayJSON(left.gateways...))
				live, others := socketLeft(t, rmB, "00000001", true), socketLeft(t, rmC, "00000001", true)
				removed := func() []string {
					return slices.Concat(called(log, "podman rm -i "), called(log, "podman network rm "))
				}

				_, out, _ := ygg(t, "run", "clean", "--project", project, "--config", config)
				for _, name := range names {
					wants(t, "the plan", out, "would remove the "+name+" of run "+rmA)
				}
				if slices.ContainsFunc(dirs, func(dir string) bool { return gone(t, dir) }) || len(removed()) != 0 {
					t.Error("the plan removed something")
				}

				args := []string{"run", "clean", "--apply"}
				if by == "rm" {
					args = []string{"run", "rm", rmA, "--discard-unpushed", "--apply"}
				}
				code, out, errOut := ygg(t, append(args, "--project", project, "--config", config)...)
				if code != ExitDone {
					t.Fatalf("exit %d:\n%s%s", code, out, errOut)
				}
				if got := removed(); !slices.Equal(got, want) {
					t.Errorf("removed %q, want %q", got, want)
				}
				for _, dir := range dirs {
					if !gone(t, dir) {
						t.Errorf("%s is left", dir)
					}
				}
				if gone(t, live) || gone(t, others) || strings.Contains(out, filepath.Base(live)) {
					t.Errorf("the socket of a live run, or of a run that is not of this project, is gone or named:\n%s", out)
				}
			})
		}
	}
}

// A gateway that runs may be fed by a ygg that no lock here shows, which is then just starting the others of the run: they
// stay with it, in whatever order the engine names them.
//
// serial: sets YGG_HOME, PATH and XDG_RUNTIME_DIR.
func TestTheOthersOfARunningGatewayStay(t *testing.T) {
	runs := [3]string{"ygg-gateway-" + rmA + "-aa", rmA, "running"}
	for _, state := range []string{"created", "exited"} {
		other := [3]string{"ygg-gateway-" + rmA + "-bb", rmA, state}
		for _, list := range [][][3]string{{runs, other}, {other, runs}} {
			ownRuntime(t)
			log, project, config, _, _ := cleanWorld(t)
			stubSays(t, log, "gateways", gatewayJSON(list...))
			stubSays(t, log, "gateway-networks", networkJSON(rmA))
			_, out, _ := ygg(t, "run", "clean", "--apply", "--project", project, "--config", config)
			if got := append(called(log, "podman rm -i "), called(log, "podman network rm ")...); len(got) != 0 {
				t.Errorf("%v: %q", list, got)
			}
			if !strings.Contains(out, runs[0]) {
				t.Errorf("%v: the running gateway is not named in\n%s", list, out)
			}
		}
	}
}

// serial: sets YGG_HOME, PATH and XDG_RUNTIME_DIR, and a package variable.
func TestASocketOfARunThatMayBeLiveStays(t *testing.T) {
	for what, c := range map[string]struct {
		held, known bool
		from        int // the look at the lock from which on it says so
		says        string
	}{
		"it cannot be told":              {from: 1, says: "cannot tell whether a ygg works on run " + rmA},
		"a ygg took it since the look":   {held: true, known: true, from: 2, says: "a ygg may be working on the run now"},
		"it cannot be told at the apply": {from: 2, says: "a ygg may be working on the run now"},
	} {
		ownRuntime(t)
		_, project, _, ended, _ := cleanWorld(t)
		dir := socketLeft(t, rmA, "00000001", true)
		cmd, looks := &command{ctx: t.Context(), out: os.Stderr, err: os.Stderr}, 0
		old := runLocked
		runLocked = func(at string) (bool, bool) {
			if at == ended {
				if looks++; looks >= c.from {
					return c.held, c.known
				}
			}
			return old(at)
		}
		var said []string
		report := func(_, _, msg string) { said = append(said, msg) }
		left := findSockets(project, nil, report)
		cmd.applyLeftovers(project, left, report)
		runLocked = old
		if gone(t, dir) || !strings.Contains(strings.Join(said, "\n"), c.says) {
			t.Errorf("%s: gone %v, said %q", what, gone(t, dir), said)
		}
	}
}
