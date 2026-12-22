package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ttyReader is a reader that says it is a terminal.
type ttyReader struct{ *strings.Reader }

func (ttyReader) IsTerminal() bool { return true }

// gpuSetup is a setup fixture with its spec taken away and a fake sudo that logs its arguments and, unless it
// fails, writes the spec the way nvidia-ctk would.
func gpuSetup(t *testing.T, sudoBody string) (*setupFixture, string) {
	t.Helper()
	s := newSetupFixture(t, setupList)
	t.Setenv("YGG_MODELS_START_TIMEOUT", "5")
	t.Setenv("YGG_MODELS_TIMEOUT", "5")
	startPoll, loadPoll = 10*time.Millisecond, 10*time.Millisecond
	spec, err := os.ReadFile(s.spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.spec); err != nil {
		t.Fatal(err)
	}
	sudoLog := filepath.Join(filepath.Dir(s.spec), "sudo.log")
	script := "#!/bin/sh\necho \"$*\" >> '" + sudoLog + "'\n" + sudoBody
	script = strings.ReplaceAll(script, "SPEC", s.spec)
	sudo := filepath.Join(filepath.Dir(s.ctk), "sudo")
	if err := os.WriteFile(sudo, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(s.ctk), "spec.src"), spec, 0o644); err != nil {
		t.Fatal(err)
	}
	s.cmd.host.sudo = sudo
	return s, sudoLog
}

func (s *setupFixture) answer2(in string, tty bool, args ...string) (int, string) {
	if tty {
		s.cmd.in = ttyReader{strings.NewReader(in)}
	} else {
		s.cmd.in = strings.NewReader(in)
	}
	return s.run(append([]string{"setup"}, args...)...)
}

const writeSpec = "cp '%s' SPEC\n"

func specWriter(s *setupFixture) string {
	return strings.Replace(writeSpec, "%s", filepath.Join(filepath.Dir(s.ctk), "spec.src"), 1)
}

func sudoCalls(log string) string {
	b, _ := os.ReadFile(log)
	return string(b)
}

// serial: sets the environment.
func TestModelsSetupRepairsTheSpecAfterAYes(t *testing.T) {
	for _, ans := range []string{"y\n", "yes\n", "YES\n"} {
		s, log := gpuSetup(t, "")
		// the fake sudo needs the spec source, known after the fixture: rewrite it
		script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\n" + specWriter(s)
		script = strings.ReplaceAll(script, "SPEC", s.spec)
		if err := os.WriteFile(s.cmd.host.sudo, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		code, out := s.answer2(ans, true)
		if code != ExitDone {
			t.Fatalf("%q: exit %d:\n%s\n%s", ans, code, out, s.calls())
		}
		for _, want := range []string{
			"ygg models: the GPU's CDI spec is missing (spec); this runs, as root:\n  sudo " + s.ctk + " cdi generate --output=/etc/cdi/nvidia.yaml\n",
			"Run it? [y/N] ",
			"gpu: set up (NVIDIA RTX 4090 24564 MiB)\n",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("%q: no %q in:\n%s", ans, want, out)
			}
		}
		if got := sudoCalls(log); got != s.ctk+" cdi generate --output=/etc/cdi/nvidia.yaml\n" {
			t.Errorf("%q: sudo calls: %q", ans, got)
		}
	}
}

// serial: sets the environment.
func TestModelsSetupRepairsAStaleSpecWhereItIs(t *testing.T) {
	s, log := gpuSetup(t, "")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\n" + specWriter(s)
	script = strings.ReplaceAll(script, "SPEC", s.spec)
	if err := os.WriteFile(s.cmd.host.sudo, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	stale := "cdiVersion: 0.5.0\nkind: nvidia.com/gpu\ncontainerEdits:\n  mounts:\n    - hostPath: /nonexistent/libcuda.so\n      containerPath: /x\n"
	if err := os.WriteFile(s.spec, []byte(stale), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := s.answer2("", false, "--yes")
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if !strings.Contains(out, "(stale spec); this runs, as root:\n  sudo "+s.ctk+" cdi generate --output="+s.spec+"\n") ||
		strings.Contains(out, "Run it?") {
		t.Errorf("output:\n%s", out)
	}
	if got := sudoCalls(log); got != s.ctk+" cdi generate --output="+s.spec+"\n" {
		t.Errorf("sudo calls: %q", got)
	}
}

// serial: sets the environment.
func TestModelsSetupWithYesDoesNotAsk(t *testing.T) {
	s, log := gpuSetup(t, "")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\n" + specWriter(s)
	script = strings.ReplaceAll(script, "SPEC", s.spec)
	if err := os.WriteFile(s.cmd.host.sudo, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	code, out := s.answer2("n\n", false, "--yes")
	if code != ExitDone || strings.Contains(out, "Run it?") || !strings.Contains(out, "gpu: set up (") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if got := sudoCalls(log); !strings.Contains(got, "cdi generate") {
		t.Errorf("sudo calls: %q", got)
	}
}

// serial: sets the environment.
func TestModelsSetupRunsNothingWithoutAYes(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		tty      bool
	}{{"no", "n\n", true}, {"empty", "\n", true}, {"eof", "", true}, {"other", "sure\n", true}, {"no terminal", "y\n", false}} {
		t.Run(tc.name, func(t *testing.T) {
			s, log := gpuSetup(t, "")
			code, out := s.answer2(tc.in, tc.tty)
			if code != ExitFailed {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			if !strings.Contains(out, "ygg models: nothing was run; run this as root, then run ygg models setup again:\n  "+s.ctk+" cdi generate --output=/etc/cdi/nvidia.yaml\n") {
				t.Errorf("output:\n%s", out)
			}
			if tc.tty != strings.Contains(out, "Run it? [y/N] ") {
				t.Errorf("the question, with tty %v:\n%s", tc.tty, out)
			}
			if got := sudoCalls(log); got != "" {
				t.Errorf("sudo ran: %q", got)
			}
			if strings.Contains(s.calls(), "run -d") {
				t.Errorf("setup went on:\n%s", s.calls())
			}
		})
	}
}

// serial: sets the environment.
func TestModelsSetupSaysWhenSudoFails(t *testing.T) {
	want := "ygg models: could not generate the spec; run this as root, then run ygg models setup again:\n  "
	t.Run("a failing sudo", func(t *testing.T) {
		s, log := gpuSetup(t, "exit 1\n")
		code, out := s.answer2("y\n", true)
		if code != ExitFailed || !strings.Contains(out, want) || !strings.Contains(sudoCalls(log), "cdi generate") {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
	t.Run("no sudo", func(t *testing.T) {
		s, _ := gpuSetup(t, "")
		s.cmd.host.sudo = filepath.Join(t.TempDir(), "no-such-sudo")
		code, out := s.answer2("", false, "--yes")
		if code != ExitFailed || !strings.Contains(out, want+s.ctk+" cdi generate --output=/etc/cdi/nvidia.yaml\n") {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
	t.Run("a sudo that leaves the spec missing", func(t *testing.T) {
		s, _ := gpuSetup(t, "exit 0\n")
		code, out := s.answer2("", false, "--yes")
		if code != ExitFailed || strings.Contains(out, "gpu: set up") || strings.Contains(s.calls(), "run -d") {
			t.Errorf("exit %d:\n%s", code, out)
		}
	})
}

// serial: sets the environment.
func TestModelsSetupGPUWithoutARepair(t *testing.T) {
	t.Run("toolkit", func(t *testing.T) {
		s, log := gpuSetup(t, "")
		if err := os.WriteFile(s.ctk, []byte("#!/bin/sh\necho 'version 1.19.0'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		code, out := s.answer2("y\n", true, "--yes")
		if code != ExitStopped || !strings.Contains(out, "gpu: missing: toolkit\n") ||
			!strings.Contains(out, "fix: install the NVIDIA container toolkit 1.20.1 or later with your package manager (https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html), then run: ygg models setup\n") {
			t.Errorf("exit %d:\n%s", code, out)
		}
		if got := sudoCalls(log); got != "" {
			t.Errorf("sudo ran: %q", got)
		}
	})
	t.Run("spec in place", func(t *testing.T) {
		s, log := gpuSetup(t, "")
		if err := os.Rename(filepath.Join(filepath.Dir(s.ctk), "spec.src"), s.spec); err != nil {
			t.Fatal(err)
		}
		code, out := s.answer2("", false, "--yes")
		if code != ExitDone || !strings.Contains(out, "gpu: already in place (NVIDIA RTX 4090 24564 MiB)\n") {
			t.Errorf("exit %d:\n%s", code, out)
		}
		if got := sudoCalls(log); got != "" {
			t.Errorf("sudo ran: %q", got)
		}
	})
	t.Run("engine down", func(t *testing.T) {
		s, log := gpuSetup(t, "")
		s.touch(t, "down", "")
		code, out := s.answer2("y\n", true, "--yes")
		if code != ExitRefused || !strings.Contains(out, "ygg models: the engine does not answer") {
			t.Errorf("exit %d:\n%s", code, out)
		}
		if got := sudoCalls(log); got != "" {
			t.Errorf("sudo ran: %q", got)
		}
	})
}
