package workspace

import (
	"errors"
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
