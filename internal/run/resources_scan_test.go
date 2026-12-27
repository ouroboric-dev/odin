package run

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

func startWithResources(t *testing.T, fake *sandboxfake.Sandbox, project string) (*Run, error) {
	t.Helper()
	h := Hooks{NewSandbox: func(*SandboxSetup, string) (gungnir.Sandbox, error) { return fake, nil }}
	script := "{ agent: scripted, model: none, options: { script: " + filepath.Join(toySandbox(t), "script.yaml") + " } }"
	return Start(ctx, Options{Project: project, Config: sandboxConfig(t, script, ""), Graph: toySandbox(t), Hooks: h, Resources: resourceFolder(t)})
}

func TestASecretInAResourceFileRefusesTheRunAndNamesRuleAndPlace(t *testing.T) {
	t.Parallel()
	fake := &sandboxfake.Sandbox{}
	fake.Scan.Exit = 7
	fake.Scan.Report = `[{"RuleID":"generic-api-key","File":"t/briefs/home.md","StartLine":12,"Match":"REDACTED","Secret":"REDACTED"}]`
	project := treetest.Project(t, "repos/app")
	r, err := startWithResources(t, fake, project)
	if err == nil {
		r.Close()
		t.Fatal("Start() = nil, want a refusal")
	}
	if want := "resources: a secret (rule generic-api-key) in briefs/home.md:12"; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
	if strings.Contains(err.Error(), "REDACTED") {
		t.Errorf("the message holds matched text: %q", err)
	}
	if len(fake.ScanFiles) != 1 || len(fake.ScanFiles[0]) != 1 || fake.ScanFiles[0][0] != "briefs/home.md" {
		t.Errorf("scanned files = %q, want only briefs/home.md", fake.ScanFiles)
	}
	assertScanGone(t, fake, project)
}

func TestAResourceScanThatCannotRunRefusesTheRun(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*sandboxfake.Sandbox){
		"the sandbox does not start": func(f *sandboxfake.Sandbox) { f.UpErr = os.ErrPermission },
		"the scanner fails":          func(f *sandboxfake.Sandbox) { f.Scan.Exit = 2 },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &sandboxfake.Sandbox{}
			set(fake)
			project := treetest.Project(t, "repos/app")
			r, err := startWithResources(t, fake, project)
			if err == nil {
				r.Close()
				t.Fatal("Start() = nil, want a refusal")
			}
			if !strings.Contains(err.Error(), "resources: the secret scan of the resource files could not run") {
				t.Errorf("error = %q", err)
			}
			assertScanGone(t, fake, project)
		})
	}
}

func TestACleanResourceScanStartsTheRunAndLeavesNothingBehind(t *testing.T) {
	t.Parallel()
	fake := &sandboxfake.Sandbox{}
	project := treetest.Project(t, "repos/app")
	r, err := startWithResources(t, fake, project)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if fake.Scans != 1 {
		t.Errorf("scans = %d, want 1", fake.Scans)
	}
	if _, err := os.Stat(r.ScratchDir("resources-scan")); !os.IsNotExist(err) {
		t.Errorf("scratch/resources-scan: %v, want gone", err)
	}
	if _, ok := r.State.Sandboxes["scratch/resources-scan"]; ok || len(fake.Downs) != len(fake.Ups) {
		t.Errorf("sandbox still up: %v, ups %d downs %d", r.State.Sandboxes, len(fake.Ups), len(fake.Downs))
	}
}

func TestARunWithNoSandboxStartsWithResourcesUnscanned(t *testing.T) {
	t.Parallel()
	project := treetest.Project(t, "repos/app")
	r, err := Start(ctx, Options{Project: project, Config: writeConfig(t, t.TempDir(), scriptedRoles+fullCaps), Graph: toy(t), Resources: resourceFolder(t)})
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
}

// assertScanGone checks that the refused run left no sandbox up and no copy of the files.
func assertScanGone(t *testing.T, fake *sandboxfake.Sandbox, project string) {
	t.Helper()
	if len(fake.Downs) != len(fake.Ups) {
		t.Errorf("ups %d, downs %d: a sandbox is still up", len(fake.Ups), len(fake.Downs))
	}
	if _, err := os.Stat(ResourcesDir(project)); !os.IsNotExist(err) {
		t.Errorf(".factory/resources: %v, want gone", err)
	}
	if m, _ := filepath.Glob(filepath.Join(project, ".factory", "runs", "*", "scratch", "resources-scan")); len(m) != 0 {
		t.Errorf("scratch folders left: %v", m)
	}
}

// The run starts although a volume of the scan's sandbox stays, and has the warning for the command to say.
func TestAVolumeThatTheResourceScanLeavesIsAWarningOfTheRun(t *testing.T) {
	t.Parallel()
	fake := &sandboxfake.Sandbox{DownErr: func(gungnir.Env) error { return &sandbox.VolumeLeftError{Err: errors.New("volume rm aaa")} }}
	r, err := startWithResources(t, fake, treetest.Project(t, "repos/app"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if len(r.Warn) != 1 || !strings.Contains(r.Warn[0], "scratch/resources-scan") || len(r.State.Sandboxes) != 0 {
		t.Errorf("warnings %q, recorded %v", r.Warn, r.State.Sandboxes)
	}
}

// A start that is refused after the scan of its resources hands on the volume that the scan left.
func TestARefusedStartHandsOnTheVolumeThatTheScanLeft(t *testing.T) {
	t.Parallel()
	fake := &sandboxfake.Sandbox{DownErr: func(gungnir.Env) error { return &sandbox.VolumeLeftError{Err: errors.New("volume rm aaa")} }}
	fake.Scan.Exit = 2
	r, err := startWithResources(t, fake, treetest.Project(t, "repos/app"))
	if err == nil {
		r.Close()
		t.Fatal("the run started")
	}
	var w *Warned
	if !errors.As(err, &w) || len(w.Warn) != 1 || !strings.Contains(w.Warn[0], "volume rm aaa") {
		t.Errorf("the refusal %v hands on %v", err, w)
	}
}
