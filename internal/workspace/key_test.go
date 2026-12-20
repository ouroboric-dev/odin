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

func TestLoadKeyTightensTheMode(t *testing.T) {
	t.Parallel()
	cfg := t.TempDir()
	path := filepath.Join(cfg, "dashboard.key")
	const k = "0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(path, []byte(k+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	open := os.FileMode(0o644)
	if err := os.Chmod(path, open); err != nil {
		t.Fatal(err)
	}
	got, err := LoadKey(cfg)
	if err != nil || got != k {
		t.Fatalf("%q, %v", got, err)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", st.Mode().Perm())
	}
}
