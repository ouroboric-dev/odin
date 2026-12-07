package run

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/realm"
)

// The sandbox that draws the prototype pages of a fanout (change ui-design-quality, the measured check) runs factory
// code on a session's markup, so it is given the least there is: the UI realm's image, one folder of the run that Odin
// wrote, and no network. The run has model APIs to open, a model server and a realm with services; none of them
// reaches this sandbox.
func TestTheRenderSandboxHasNoNetworkAndMountsOnlyTheRunsRenderFolder(t *testing.T) {
	t.Parallel()
	r, fake := gallery(t, apiServices)
	r.Setup.Sandbox.Hosts = []string{"api.anthropic.com"}
	r.Setup.Sandbox.Models = &gungnir.ModelServer{Network: "ygg-models", Name: "models", Port: 8080}
	web := webRealm(t, r)
	if web.Pack.Sandbox == nil || len(web.Pack.Sandbox.Egress) == 0 || len(web.Pack.Services) == 0 {
		t.Fatalf("the test needs a realm with registries and services of its own, and has %+v, %+v", web.Pack.Sandbox, web.Pack.Services)
	}

	runner, err := r.RenderRunner(ctx, "ui-design", web)
	if err != nil || runner == nil {
		t.Fatalf("RenderRunner() = %v, %v", runner, err)
	}
	if len(fake.Ups) != 1 {
		t.Fatalf("%d sandboxes came up, want 1", len(fake.Ups))
	}
	up := fake.Ups[0]
	folder := filepath.Join(r.Dir, "render", "ui-design")
	if folder != r.RenderDir("ui-design") {
		t.Errorf("RenderDir() = %s, want %s", r.RenderDir("ui-design"), folder)
	}
	want := gungnir.SandboxSpec{Run: r.State.ID, Name: "render/ui-design/midgard-react", Parent: r.Dir, Leaf: folder, Scratch: true, Stack: web.Stack}
	if !reflect.DeepEqual(up, want) {
		t.Errorf("the spec is\n%+v\nwant exactly\n%+v", up, want)
	}
	switch {
	case !up.Scratch:
		t.Error("the render sandbox is not a scratch sandbox: it would mount a git dir")
	case up.Stack == "" || up.Stack != web.Stack:
		t.Errorf("stack = %q, want the UI realm's %q", up.Stack, web.Stack)
	case len(up.Egress) != 0:
		t.Errorf("egress = %v, want no host at all", up.Egress)
	case up.Models != nil:
		t.Errorf("models = %+v, want none", up.Models)
	case len(up.Services) != 0:
		t.Errorf("services = %+v, want none", up.Services)
	case up.GitDir != "":
		t.Errorf("git dir = %q, want none", up.GitDir)
	case up.Leaf != folder || up.Parent != r.Dir:
		t.Errorf("the mounted folder is %s under %s, want the run's own %s", up.Leaf, up.Parent, folder)
	}
	if err := up.Validate(); err != nil {
		t.Errorf("the spec is one the driver would refuse: %v", err)
	}
	// The folder is the run's, made before the sandbox mounts it, and holds nothing yet.
	if es, err := os.ReadDir(folder); err != nil || len(es) != 0 {
		t.Errorf("the render folder: %v, %v; want an empty folder of the run", es, err)
	}

	// It is recorded like a leaf's, so Advance, a resume and doctor stop it, and it starts once.
	if _, ok := r.State.Sandboxes["render/ui-design/midgard-react"]; !ok {
		t.Errorf("the render sandbox is not recorded: %v", r.State.Sandboxes)
	}
	if got := events(t, r); !slices.Contains(got, "sandbox_up") {
		t.Errorf("events = %v, want a sandbox_up", got)
	}
	if _, err := r.RenderRunner(ctx, "ui-design", web); err != nil || len(fake.Ups) != 1 {
		t.Errorf("a second RenderRunner: %v, %d sandboxes up; want the one that is up", err, len(fake.Ups))
	}
	if err := r.DownSandboxes(ctx); err != nil || len(fake.Downs) != 1 || len(r.State.Sandboxes) != 0 {
		t.Errorf("DownSandboxes: %v, %d downs, recorded %v", err, len(fake.Downs), r.State.Sandboxes)
	}
}

// A realm with no stack has no pinned browser to draw with: no sandbox starts on the factory's own image for it.
func TestTheRenderSandboxNeedsTheRealmsStack(t *testing.T) {
	t.Parallel()
	r, fake := gallery(t, "")
	web := *webRealm(t, r)
	web.Stack = ""
	runner, err := r.RenderRunner(ctx, "ui-design", &web)
	if err == nil || runner != nil || !strings.Contains(err.Error(), "midgard-react") || !strings.Contains(err.Error(), "stack") {
		t.Errorf("RenderRunner() = %v, %v; want an error that names the realm and its missing stack", runner, err)
	}
	if len(fake.Ups) != 0 || len(r.State.Sandboxes) != 0 {
		t.Errorf("a sandbox came up with no stack: %+v", fake.Ups)
	}
}

// A run with no sandbox has nowhere to draw: there is no runner, as for a scratch session.
func TestARunWithNoSandboxHasNoRenderRunner(t *testing.T) {
	t.Parallel()
	r := startToyRun(t, scriptedRoles+fullCaps)
	defer r.Close()
	runner, err := r.RenderRunner(ctx, "ui-design", &realm.Realm{Name: "midgard-react", Stack: nodeStack})
	if runner != nil || err != nil {
		t.Errorf("RenderRunner() = %v, %v; want nil and no error", runner, err)
	}
	if _, err := os.Lstat(r.RenderDir("ui-design")); err == nil {
		t.Error("a run with no sandbox made a render folder")
	}
}
