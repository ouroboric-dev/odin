package runclean

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/ouroboric-dev/odin/internal/runindex"
)

func TestTheListOfMounts(t *testing.T) {
	t.Parallel()
	const whole = `22 1 0:21 / / rw,relatime shared:1 - btrfs /dev/sda2 rw,subvol=/@
36 22 98:0 /a /srv/a\040b\011c\134d\012e rw,noatime - ext3 /dev/root rw
37 22 0:5 / /proc rw shared:2 master:1 - proc proc rw
`
	// The kernel leaves every other byte as it is, also one that is white space elsewhere.
	const odd = "38 22 98:0 /a\u00a0b\r /srv/no\u00a0break\rreturn\vtab\u2028 rw - ext3 /dev/no\u00a0break rw\n"
	got, err := mountPoints(strings.NewReader(whole + odd))
	if want := []string{"/", "/srv/a b\tc\\d\ne", "/proc", "/srv/no\u00a0break\rreturn\vtab\u2028"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("the mounts are %q, %v, want %q", got, err, want)
	}
	// Such a mount elsewhere is no reason to refuse a removal, and one in the folder is.
	for _, odd := range []string{"\u00a0", "\r"} {
		dir := filepath.Join(t.TempDir(), "my"+odd+"work")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for line, stops := range map[string]bool{"/a" + odd + "b /mnt/no" + odd + "break": false, "/ " + dir + "/data": true} {
			probe := newProbe()
			probe.mounts = func() ([]string, error) {
				return mountPoints(strings.NewReader(whole + "39 22 98:0 " + line + " rw - ext3 /dev/root rw\n"))
			}
			if why := mounted(dir, probe); (why != "") != stops || stops && !strings.Contains(why, "is a mount in") {
				t.Errorf("a mount %q: %q", line, why)
			}
		}
	}
	for name, text := range map[string]string{
		"nothing":              "",
		"a line cut short":     whole + "38 22 0:5",
		"no separator":         "22 1 0:21 / / rw,relatime shared:1 btrfs /dev/sda2 rw\n",
		"an escape cut short":  "22 1 0:21 / /a\\04 rw - btrfs /dev/sda2 rw\n",
		"an escape of no byte": "22 1 0:21 / /a\\777 rw - btrfs /dev/sda2 rw\n",
		"two spaces":           "22 1 0:21 /  / rw - btrfs /dev/sda2 rw\n",
		"a relative path":      "22 1 0:21 / a rw - btrfs /dev/sda2 rw\n",
	} {
		if got, err := mountPoints(strings.NewReader(text)); err == nil {
			t.Errorf("%s: %q, want an error", name, got)
		}
	}
	if got, err := NewProbe().Mounts(); err != nil || !slices.Contains(got, "/") {
		t.Errorf("the mounts of this process are %q, %v", got, err)
	}
}

// A mount stops the removal of a run in place and of a clone too, in the plan and after it.
func TestAMountStopsEveryRemoval(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		level Level
		at    func(project string) string
	}{
		"in the run's folder":     {Run, func(p string) string { return filepath.Join(p, ".factory", "runs", idA, "outputs") }},
		"on the run's folder":     {Run, func(p string) string { return filepath.Join(p, ".factory", "runs", idA) }},
		"in the clone":            {Clone, func(p string) string { return filepath.Join(p, "repos", "app") }},
		"by the folder's own way": {Run, func(p string) string { return filepath.Join(p, ".factory", "runs", idA, "outputs") }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			project := work(t, "es-1")
			real := project
			if name == "by the folder's own way" { // the index names the project by a link above it; the kernel does not
				by := filepath.Join(t.TempDir(), "by")
				link(t, filepath.Dir(project), by)
				project = filepath.Join(by, "project")
			}
			a := addRun(t, project, idA, true)
			ix, probe := index(t, a), newProbe()
			mounted := func() ([]string, error) { return []string{"/", c.at(real)}, nil }
			req := Request{IDs: []string{idA}, Level: c.level}
			p, err := Make([]runindex.Ref{a}, req, probe)
			if err != nil {
				t.Fatal(err)
			}
			ok(t, p.Decisions[0])
			before := snapshot(t, filepath.Dir(real))
			for when, doctor := range map[string]Doctor{
				"before the removal": func(string) error { return nil },
				"under the locks":    func(string) error { probe.mounts = mounted; return nil },
			} {
				probe.mounts = nil
				if when == "before the removal" {
					probe.mounts = mounted
				}
				gone, err := Apply(p, ix, probe, doctor)
				if err == nil || gone != nil {
					t.Fatalf("%s: removed %q, %v", when, gone, err)
				}
				refused(t, Decision{Refused: true, Reason: err.Error()}, "mount", c.at(real))
				sameSnap(t, when, snapshot(t, filepath.Dir(real)), before)
			}
			refused(t, one(t, []runindex.Ref{a}, req, probe), "mount", c.at(real), "unmount")
		})
	}
}

// realMounts is a fakeProbe that asks the kernel for the mounts.
type realMounts struct{ *fakeProbe }

func (realMounts) Mounts() ([]string, error) { return NewProbe().Mounts() }

const inNamespace = "YGG_TEST_IN_MOUNT_NAMESPACE"

// The files behind a bind mount in a copy stay, whether the mount was there before the plan or came while the containers
// were swept. The test runs again in a user and mount namespace of its own, where it may mount.
func TestTheFilesBehindABindMountStay(t *testing.T) {
	t.Parallel()
	if os.Getenv(inNamespace) == "" {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(self, "-test.run=^TestTheFilesBehindABindMountStay$", "-test.v")
		cmd.Env = append(os.Environ(), inNamespace+"=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS,
			UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
			GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}}
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		switch {
		case err != nil && !errors.As(err, &exit):
			t.Skipf("this machine lets no user namespace be made: %v", err)
		case err != nil:
			t.Fatalf("in the namespace: %v\n%s", err, out)
		case strings.Contains(string(out), "--- SKIP"):
			t.Skipf("no mount is allowed in a user namespace here:\n%s", out)
		case !strings.Contains(string(out), "--- PASS"):
			t.Fatalf("the test did not run in the namespace:\n%s", out)
		}
		return
	}
	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		t.Skipf("mount: %v", err)
	}
	for name, late := range map[string]bool{"my data": false, "late": true, "no\u00a0break": false, "a\rreturn": false} {
		work, outside := filepath.Join(t.TempDir(), name), t.TempDir()
		write(t, filepath.Join(outside, "kept"), "kept")
		root, a := addCopy(t, work, idA)
		at := filepath.Join(root, "studio", name)
		bind := func() {
			t.Helper()
			if err := os.MkdirAll(at, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mount(outside, at, "", syscall.MS_BIND, ""); errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
				t.Skipf("mount: %v", err)
			} else if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := syscall.Unmount(at, 0); err != nil {
					t.Errorf("unmount: %v", err)
				}
			})
		}
		if !late {
			bind()
		}
		ix, probe := index(t, a), realMounts{newProbe()}
		p, err := Make([]runindex.Ref{a}, Request{Dirs: []string{a.Dir}, Level: Run, Work: work, DiscardUnpushed: true}, probe)
		if err != nil {
			t.Fatal(err)
		}
		if !late && !p.Decisions[0].Refused {
			t.Errorf("%q: the plan does not refuse a copy with a mount in it", name)
		}
		gone, err := Apply(p, ix, probe, func(string) error {
			if late {
				bind()
			}
			return nil
		})
		if err == nil || gone != nil {
			t.Errorf("%q, late %v: removed %q, %v", name, late, gone, err)
		}
		if _, err := os.Stat(filepath.Join(outside, "kept")); err != nil {
			t.Errorf("%q, late %v: the files behind the mount went: %v", name, late, err)
		}
	}
}
