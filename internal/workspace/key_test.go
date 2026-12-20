package workspace

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestLoadKey(t *testing.T) {
	t.Parallel()
	cfg := filepath.Join(t.TempDir(), "ygg")
	k, err := LoadKey(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(k) {
		t.Errorf("key %q is not 32 hex", k)
	}
	st, err := os.Stat(filepath.Join(cfg, "dashboard.key"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v, %v", st, err)
	}
	k2, err := LoadKey(cfg)
	if err != nil || k2 != k {
		t.Errorf("second call: %q, %v", k2, err)
	}
	k3, err := RotateKey(cfg)
	if err != nil || k3 == k || len(k3) != 32 {
		t.Errorf("rotate: %q, %v", k3, err)
	}
	if k4, _ := LoadKey(cfg); k4 != k3 {
		t.Error("the rotated key is not the stored one")
	}
}

func TestLoadKeyRefusesABadFile(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, "dashboard.key"), []byte("short\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadKey(cfg); err == nil {
		t.Error("a malformed key file should be refused")
	}
}
