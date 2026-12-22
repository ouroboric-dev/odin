package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// serial: sets the environment.
func TestGPUIsAnUnknownCommand(t *testing.T) {
	g := newGPUFixture(t)
	dir := filepath.Dir(g.config)
	cfg := filepath.Join(dir, "gone.yaml")
	if err := os.WriteFile(cfg, []byte("sandbox:\n  engine: unix://"+g.sock+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(g.spec); err != nil {
		t.Fatal(err)
	}
	sudoLog := filepath.Join(dir, "sudo.log")
	ctkLog := filepath.Join(dir, "ctk.log")
	sudo := filepath.Join(dir, "bin", "sudo")
	if err := os.WriteFile(sudo, []byte("#!/bin/sh\necho \"$*\" >> '"+sudoLog+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctk := "#!/bin/sh\necho \"$*\" >> '" + ctkLog + "'\necho 'NVIDIA Container Toolkit CLI version 1.20.1'\n"
	if err := os.WriteFile(g.ctk, []byte(ctk), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YGG_SUDO", sudo)
	t.Setenv("YGG_NVIDIA_CTK", g.ctk)
	t.Setenv("YGG_CDI_DIRS", g.cmd.host.cdi[0])
	t.Setenv("YGG_FOLDER", "")
	if err := os.WriteFile(g.log, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"gpu"}, {"gpu", "--config", cfg, "check"}, {"gpu", "--config", cfg, "setup"}, {"gpu", "--help"}} {
		code, out, errs := runYgg(args...)
		if code != 2 || out != "" {
			t.Errorf("ygg %v: exit %d, stdout %q, want 2 and nothing", args, code, out)
		}
		if !strings.HasPrefix(errs, "ygg: unknown command \"gpu\"\n") || strings.TrimPrefix(errs, "ygg: unknown command \"gpu\"\n") != usage {
			t.Errorf("ygg %v: stderr %q, want the unknown command and the usage", args, errs)
		}
	}
	for _, l := range []string{sudoLog, ctkLog, g.log} {
		if b, _ := os.ReadFile(l); len(b) > 0 {
			t.Errorf("%s: %q, want nothing", l, b)
		}
	}
	if _, out, _ := runYgg("--help"); strings.Contains(out, "ygg gpu") {
		t.Error("ygg --help names ygg gpu")
	}
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"ygg gpu", "YGG_NVIDIA_CTK", "YGG_SUDO", "YGG_CDI_DIRS"} {
		if strings.Contains(string(readme), s) {
			t.Errorf("README.md contains %q", s)
		}
	}
}
