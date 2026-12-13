package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/lock"
	"github.com/ouroboric-dev/odin/internal/run"
)

const (
	fixtures = "../../internal/fixture/testdata"
	tinyRun  = "20261201-090000-a1b2c3"
)

func clock() time.Time { return time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC) }

// captureArgs is a capture of out's run into dst, with more flags.
func captureArgs(out, dst string, more ...string) []string {
	return append([]string{"capture", "--project", filepath.Join(out, "proj"), "--run", tinyRun, "--store",
		filepath.Join(out, "store"), "--out", dst, "--id", "tiny", "--description", "a run", "--state", "stalled",
		"--since", "2h", "--last-visit", "before-design=1s"}, more...)
}

// TestCaptureConfigAndMap captures a generation of tiny whose run names another root, with --config and --map: the
// fixture's run.json names the fixture's project and factory.yaml.
func TestCaptureConfigAndMap(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	var stdout, stderr bytes.Buffer
	if code := cli([]string{"generate", fixtures, "tiny/1", "--state", "stalled", "--out", out}, &stdout, &stderr, clock); code != 0 {
		t.Fatalf("generate = %d: %s", code, stderr.String())
	}
	dir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	s, err := run.LoadState(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Root = "/srv/smoke/proj"
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "tiny", "1")
	stdout.Reset()
	stderr.Reset()
	args := captureArgs(out, dst, "--config", filepath.Join(out, "factory.yaml"), "--map", "/srv/smoke/proj=proj")
	if code := cli(args, &stdout, &stderr, clock); code != 0 {
		t.Fatalf("capture = %d: %s", code, stderr.String())
	}
	runJSON, err := os.ReadFile(filepath.Join(dst, "template", "proj", ".factory", "runs", tinyRun, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"root": "@@ROOT@@/proj"`, `"config_path": "@@ROOT@@/factory.yaml"`, `"config_sha256": "@@SHA256:factory.yaml@@"`} {
		if !strings.Contains(string(runJSON), want) {
			t.Errorf("run.json does not hold %s:\n%s", want, runJSON)
		}
	}
}

// TestCaptureMapUsage refuses a --map that is not OLD=NEW as a usage error, and a map that capture refuses as a
// failure.
func TestCaptureMapUsage(t *testing.T) {
	for v, want := range map[string]int{"/srv/smoke/proj": 2, "=proj": 2, "/srv/smoke/proj=": 2, "srv/smoke=proj": 1} {
		var stdout, stderr bytes.Buffer
		out := filepath.Join(t.TempDir(), "out")
		if code := cli([]string{"generate", fixtures, "tiny/1", "--state", "stalled", "--out", out}, &stdout, &stderr, clock); code != 0 {
			t.Fatalf("generate = %d: %s", code, stderr.String())
		}
		stderr.Reset()
		if code := cli(captureArgs(out, filepath.Join(t.TempDir(), "1"), "--map", v), &stdout, &stderr, clock); code != want {
			t.Errorf("--map %q = %d; want %d: %s", v, code, want, stderr.String())
		}
	}
}

// TestHold refuses hold with no run folder, or two, as a usage error, and a folder with no run as a failure; given a
// generated run, it holds the lock until its context ends.
func TestHold(t *testing.T) {
	for args, want := range map[string]int{"": 2, "a b": 2, "--x": 2, filepath.Join(t.TempDir(), "gone"): 1} {
		var stdout, stderr bytes.Buffer
		if code := hold(context.Background(), strings.Fields(args), &stdout, &stderr); code != want {
			t.Errorf("hold %q = %d; want %d: %s", args, code, want, stderr.String())
		}
	}
	out := filepath.Join(t.TempDir(), "out")
	var stdout, stderr bytes.Buffer
	if code := cli([]string{"generate", fixtures, "tiny/1", "--state", "stalled", "--out", out}, &stdout, &stderr, clock); code != 0 {
		t.Fatalf("generate = %d: %s", code, stderr.String())
	}
	dir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	stdout.Reset()
	if code := hold(ctx, []string{dir}, &stdout, &stderr); code != 0 || stdout.String() != "holding "+dir+"\n" {
		t.Errorf("hold = %d, %q: %s", code, stdout.String(), stderr.String())
	}
	if lock.Held(filepath.Join(dir, "lock")) {
		t.Error("the lock is still held after hold ended")
	}
}
