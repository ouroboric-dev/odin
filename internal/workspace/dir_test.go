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
	got, err := ConfigDir(env(map[string]string{"YGG_HOME": "/x/ygg"}), home)
	if err != nil || got != "/x/ygg" {
		t.Fatalf("absolute YGG_HOME: %q, %v", got, err)
	}
	got, err = ConfigDir(env(nil), home)
	if err != nil || got != "/home/example/.ygg" {
		t.Fatalf("no YGG_HOME: %q, %v", got, err)
	}
	// The XDG variables have no effect.
	got, err = ConfigDir(env(map[string]string{"XDG_CONFIG_HOME": "/x/cfg"}), home)
	if err != nil || got != "/home/example/.ygg" {
		t.Fatalf("XDG_CONFIG_HOME must not be read: %q, %v", got, err)
	}
	// A YGG_HOME that is set and not absolute is refused: no fallback to HOME.
	if got, err := ConfigDir(env(map[string]string{"YGG_HOME": "rel/ygg"}), home); err == nil || got != "" || !strings.Contains(err.Error(), "YGG_HOME") {
		t.Fatalf("relative YGG_HOME: %q, %v; want a refusal that names YGG_HOME", got, err)
	}
	for name, h := range map[string]func() (string, error){
		"unset":    func() (string, error) { return "", nil },
		"relative": func() (string, error) { return "home/x", nil },
		"error":    func() (string, error) { return "", errors.New("no") },
	} {
		if _, err := ConfigDir(env(nil), h); err == nil || !strings.Contains(err.Error(), "YGG_HOME") {
			t.Errorf("%s HOME: want an error naming YGG_HOME, got %v", name, err)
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
