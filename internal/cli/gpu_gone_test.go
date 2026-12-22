package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// serial: sets the environment.
func TestGPUSetupIsGone(t *testing.T) {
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
	code, _, _ := runYgg("gpu", "--config", cfg, "setup")
	if code != 2 {
		t.Errorf("ygg gpu setup: exit %d, want 2", code)
	}
	for _, l := range []string{sudoLog, ctkLog} {
		if b, _ := os.ReadFile(l); len(b) > 0 {
			t.Errorf("%s: %q, want nothing", l, b)
		}
	}
}
