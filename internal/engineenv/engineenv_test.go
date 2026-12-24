package engineenv

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/sandbox"
)

func lookup(env []string, key string) (string, bool) {
	v, ok := "", false
	for _, kv := range env {
		if k, val, _ := strings.Cut(kv, "="); k == key {
			v, ok = val, true
		}
	}
	return v, ok
}

func TestEnvSetsTheConfigsEngineAndEmptyAuth(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	in := []string{"CONTAINER_HOST=unix:///run/podman/podman.sock", "DOCKER_HOST=unix:///x", "CONTAINER_CONNECTION=root",
		"DOCKER_CONFIG=/home/a/.docker", "PATH=/usr/bin", "HOME=/h"}
	env, err := Env(in, "unix:///run/user/1000/podman/podman.sock", work)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := lookup(env, "CONTAINER_HOST"); v != "unix:///run/user/1000/podman/podman.sock" {
		t.Errorf("CONTAINER_HOST = %q", v)
	}
	for _, k := range []string{"DOCKER_HOST", "CONTAINER_CONNECTION"} {
		if _, ok := lookup(env, k); ok {
			t.Errorf("%s is set", k)
		}
	}
	if v, _ := lookup(env, "DOCKER_CONFIG"); v != filepath.Join(work, "empty-docker") {
		t.Errorf("DOCKER_CONFIG = %q", v)
	}
	if v, _ := lookup(env, "REGISTRY_AUTH_FILE"); v != filepath.Join(work, "empty-auth.json") {
		t.Errorf("REGISTRY_AUTH_FILE = %q", v)
	}
	if b, err := os.ReadFile(filepath.Join(work, "empty-docker", "config.json")); err != nil || string(b) != "{}" {
		t.Errorf("config.json = %q, %v", b, err)
	}
	if b, err := os.ReadFile(filepath.Join(work, "empty-auth.json")); err != nil || string(b) != "{}" {
		t.Errorf("empty-auth.json = %q, %v", b, err)
	}
	if fi, _ := os.Stat(filepath.Join(work, "empty-docker")); fi == nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("empty-docker mode = %v", fi)
	}
	if fi, _ := os.Stat(filepath.Join(work, "empty-auth.json")); fi == nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("empty-auth.json mode = %v", fi)
	}
	if v, _ := lookup(env, "HOME"); v != "/h" {
		t.Errorf("HOME = %q", v)
	}
}

func TestEnvPathStartsWithTheInstalledCLI(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	env, err := Env([]string{"PATH=/usr/bin"}, "unix:///s", work)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := lookup(env, "PATH"); v != filepath.Join(work, "dc", "node_modules", ".bin")+":/usr/bin" {
		t.Errorf("PATH = %q", v)
	}
}

func TestEnvDoesNotRewriteExistingFiles(t *testing.T) {
	t.Parallel()
	work := t.TempDir()
	if err := os.Mkdir(filepath.Join(work, "empty-docker"), 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(work, "empty-docker", "config.json")
	auth := filepath.Join(work, "empty-auth.json")
	for _, p := range []string{keep, auth} {
		if err := os.WriteFile(p, []byte(`{"x":1}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Env(nil, "unix:///s", work); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{keep, auth} {
		if b, _ := os.ReadFile(p); string(b) != `{"x":1}` {
			t.Errorf("%s rewritten: %q", p, b)
		}
	}
}

func TestEnvRefusesBadEngineAndRelativeWork(t *testing.T) {
	t.Parallel()
	if _, err := Env(nil, "tcp://h:1", t.TempDir()); err == nil {
		t.Error("tcp engine accepted")
	}
	if _, err := Env(nil, "unix:///s", "rel/work"); err == nil {
		t.Error("relative work accepted")
	}
}

func TestWorkFolderReadsConfigYaml(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	getenv := func(k string) string {
		if k == "YGG_HOME" {
			return home
		}
		return ""
	}
	h := func() (string, error) { return "/nonexistent", nil }
	if _, err := WorkFolder(getenv, h); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing config.yaml: %v", err)
	}
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("folder: "+folder+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := WorkFolder(getenv, h)
	if err != nil || got != folder {
		t.Fatalf("WorkFolder = %q, %v", got, err)
	}
}

func TestCommandRunsInTheGivenEnv(t *testing.T) {
	t.Parallel()
	cmd := Command(t.Context(), []string{"A=b"}, "true", "x")
	if len(cmd.Env) != 1 || cmd.Env[0] != "A=b" || cmd.Args[1] != "x" {
		t.Errorf("cmd = %+v", cmd)
	}
}

func TestNewDriverFindsTheInstalledCLI(t *testing.T) {
	t.Parallel()
	scratch := t.TempDir()
	d, err := NewDriver("unix:///s", sandbox.Config{}, scratch, "")
	if err != nil {
		t.Fatal(err)
	}
	if d.Devcontainer != "devcontainer" {
		t.Errorf("without work: %q", d.Devcontainer)
	}
	work := t.TempDir()
	d, err = NewDriver("unix:///s", sandbox.Config{}, scratch, work)
	if err != nil || d.Devcontainer != "devcontainer" {
		t.Fatalf("no CLI installed: %q, %v", d.Devcontainer, err)
	}
	bin := filepath.Join(work, "dc", "node_modules", ".bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "devcontainer"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	d, err = NewDriver("unix:///s", sandbox.Config{}, scratch, work)
	if err != nil || d.Devcontainer != filepath.Join(bin, "devcontainer") {
		t.Fatalf("with CLI: %q, %v", d.Devcontainer, err)
	}
}

// The sandbox driver's engine calls get the variables its allowlist names: no credential of ygg's environment.
// serial: the test sets environment variables with t.Setenv.
func TestTheDriversToolsInheritNoCredential(t *testing.T) {
	credentials := []string{"CLAUDE_CODE_OAUTH_TOKEN", "OPENROUTER_API_KEY", "YGG_TRACKER_TOKEN", "SHOP_PAT"}
	for _, name := range credentials {
		t.Setenv(name, "made-up")
	}
	d, err := NewDriver("unix:///nonexistent.sock", sandbox.Config{}, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	env := d.Env()
	for _, name := range credentials {
		if _, ok := lookup(env, name); ok {
			t.Errorf("an engine call gets %s", name)
		}
	}
}
