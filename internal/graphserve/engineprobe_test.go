package graphserve

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestProbeEngineReturnsInfoError(t *testing.T) {
	if err := ProbeEngine(context.Background(), "not-a-socket"); err == nil {
		t.Error("ProbeEngine with a non-socket engine returned no error")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "podman"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := ProbeEngine(context.Background(), "unix:///run/ygg-made-up.sock"); err == nil {
		t.Error("ProbeEngine with a failing podman returned no error")
	}
}

func TestProbeEngineDoesNotCheckRootless(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "podman"), []byte("#!/bin/sh\necho 'false 5.0.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := ProbeEngine(context.Background(), "unix:///run/ygg-made-up.sock"); err != nil {
		t.Errorf("ProbeEngine with a rootful engine = %v, want no error", err)
	}
}
