package gateway

import (
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// The kernel can take an address as this machine's by a route alone, and then no interface has it. The test starts itself
// again in a network of its own with such a route.
func TestAnAddressThatARouteMakesLocal(t *testing.T) {
	t.Parallel()
	const inside = "YGG_TEST_INSIDE"
	if os.Getenv(inside) != "" {
		for a, want := range map[string]bool{"10.9.9.9": true, "10.9.8.9": false} {
			if got, err := ownAddress(netip.MustParseAddr(a)); err != nil || got != want {
				t.Errorf("%s: %v, %v", a, got, err)
			}
		}
		// A question that the kernel does not answer is no "not here", and what is said of it has no address.
		if got, err := ownAddress(netip.MustParseAddr("10.9.7.9")); err == nil || strings.Contains(err.Error(), "10.9.7.9") {
			t.Errorf("a prohibited route: %v, %v", got, err)
		}
		return
	}
	cmd := exec.CommandContext(t.Context(), "sh", "-c", `ip link set lo up && ip route add local 10.9.9.0/24 dev lo && ip route add prohibit 10.9.7.0/24 || exit 77; exec "$0" -test.run '^TestAnAddressThatARouteMakesLocal$'`, os.Args[0]) //nolint:gosec // the test's own binary
	cmd.Env = append(os.Environ(), inside+"=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{HostID: os.Getuid(), Size: 1}}, GidMappings: []syscall.SysProcIDMap{{HostID: os.Getgid(), Size: 1}}}
	out, err := cmd.CombinedOutput()
	if err != nil && (cmd.ProcessState == nil || cmd.ProcessState.ExitCode() == 77) {
		t.Skipf("no network of its own can be made here: %v %s", err, out)
	}
	if err != nil {
		t.Errorf("%v: %s", err, out)
	}
}
