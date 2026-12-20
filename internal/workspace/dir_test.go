package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestConfigDir(t *testing.T) {
	t.Parallel()
	home := func() (string, error) { return "/home/example", nil }
	got, err := ConfigDir(env(map[string]string{"XDG_CONFIG_HOME": "/x/cfg"}), home)
	if err != nil || got != "/x/cfg/ygg" {
		t.Fatalf("absolute XDG: %q, %v", got, err)
	}
	got, err = ConfigDir(env(map[string]string{"XDG_CONFIG_HOME": "rel/cfg"}), home)
	if err != nil || got != "/home/example/.config/ygg" {
		t.Fatalf("relative XDG must be ignored: %q, %v", got, err)
	}
	for name, h := range map[string]func() (string, error){
		"unset":    func() (string, error) { return "", nil },
		"relative": func() (string, error) { return "home/x", nil },
		"error":    func() (string, error) { return "", errors.New("no") },
	} {
		if _, err := ConfigDir(env(nil), h); err == nil || !strings.Contains(err.Error(), "HOME") {
			t.Errorf("%s HOME: want an error naming HOME, got %v", name, err)
		}
	}
}

// The config folder holds the dashboard's key and the run index: writeAtomic makes it for its owner alone, as the
// index does (0700).
func TestWriteAtomicMakesThePrivateFolder(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "made", "ygg")
	if err := writeAtomic(dir, "key", []byte("k\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o700 {
		t.Errorf("the config folder's mode is %v, want 0700", st.Mode().Perm())
	}
}
