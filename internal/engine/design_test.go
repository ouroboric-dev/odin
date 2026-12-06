package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/run"
)

// uiRealms is galleryRealms with the web realm declaring that its leaf has a user interface. The web realm leads,
// so its pack holds the graph too, and designInput says whether that graph needs a design input.
func uiRealms(designInput bool) []realmFiles {
	realms := galleryRealms()
	realms[0].pack = strings.Replace(realms[0].pack, "leaf:\n", "leaf:\n  ui: true\n", 1)
	if designInput {
		realms[0].pack += "design_input: true\n"
	}
	return realms
}

func designFixture(t *testing.T) (string, *design.Input) {
	t.Helper()
	dir, err := filepath.Abs("../../testdata/design-input")
	if err != nil {
		t.Fatal(err)
	}
	in, err := design.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return dir, in
}

func uiRun(t *testing.T, designDir string, realms []realmFiles) *run.Run {
	t.Helper()
	r := startRealms(t, realmsSetup{nodes: initNode, script: "steps: {}\n", realms: realms, design: designDir})
	if err := os.MkdirAll(filepath.Join(r.Project, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.Project, "docs", "leaves.yaml"), []byte(galleryLeaves), 0o644); err != nil {
		t.Fatal(err)
	}
	return r
}

// holdsDesign checks that leaf p holds a copy of in at design/, committed, part of main and recorded by the project.
func holdsDesign(t *testing.T, r *run.Run, p string, in *design.Input) {
	t.Helper()
	ctx := context.Background()
	l, err := r.Leaf(p)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := design.Load(filepath.Join(l.Dir(), "design")); err != nil || got.SHA256 != in.SHA256 {
		t.Errorf("%s: design/ is %v (%v), want a copy of the input", p, got, err)
	}
	if st, _ := l.Git(ctx, "status", "--porcelain", "--ignored"); st != "" {
		t.Errorf("%s: the copy is not committed whole: %q", p, st)
	}
	head, _ := l.Head(ctx)
	if main, _ := l.Rev(ctx, "main"); main != head || r.State.Leaves[p].Checkpoint != head {
		t.Errorf("%s: head %s, main %s, checkpoint %s; a task starts from main, so the copy is part of it", p, head, main, r.State.Leaves[p].Checkpoint)
	}
	if got := recordedAt(t, r, p); got != head {
		t.Errorf("%s: the project records %s, want %s", p, got, head)
	}
}

func TestInitCommitsTheDesignInputInEachLeafOfAUIRealm(t *testing.T) {
	t.Parallel()
	dir, in := designFixture(t)
	realms := uiRealms(true)
	// The template ignores a kind of file the input holds: the copy is whole all the same.
	realms[0].files["templates/leaf/.gitignore"] = "*.woff2\n"
	r := uiRun(t, dir, realms)
	ctx := context.Background()
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	holdsDesign(t, r, "repos/web", in)
	api, _ := r.Leaf("repos/api")
	if _, err := os.Stat(filepath.Join(api.Dir(), "design")); !os.IsNotExist(err) {
		t.Errorf("repos/api has no user interface, and holds design/ (%v)", err)
	}

	// A leaf the project had, whose copy is behind the run's input, gets the run's; a second pass adds nothing.
	web, _ := r.Leaf("repos/web")
	before, _ := web.Head(ctx)
	r.State.Position = 0
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("the second Advance() = %+v, %v", out, err)
	}
	if after, _ := web.Head(ctx); after != before {
		t.Errorf("a copy that is the input already got another commit")
	}
	if err := os.WriteFile(filepath.Join(web.Dir(), "design", "reference", "components.css"), []byte("older\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := web.Checkpoint(ctx, "an older copy"); err != nil {
		t.Fatal(err)
	}
	old, _ := web.Head(ctx)
	if _, err := web.Git(ctx, "update-ref", "refs/heads/main", old); err != nil {
		t.Fatal(err)
	}
	r.State.Position = 0
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("the third Advance() = %+v, %v", out, err)
	}
	holdsDesign(t, r, "repos/web", in)
}

func TestAResumedInitFinishesADesignCopyThatStoppedBeforeMainMoved(t *testing.T) {
	t.Parallel()
	dir, in := designFixture(t)
	r := uiRun(t, dir, uiRealms(true))
	ctx := context.Background()
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	web, _ := r.Leaf("repos/web")
	if _, err := web.Git(ctx, "update-ref", "refs/heads/main", "HEAD~1"); err != nil { // the copy's checkpoint is saved
		t.Fatal(err)
	}
	r.State.Position = 0
	if out, err := Advance(ctx, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("the second Advance() = %+v, %v", out, err)
	}
	holdsDesign(t, r, "repos/web", in)
}

// A graph that does not ask for a design input can still make a leaf of a UI realm; that leaf holds a copy of a
// design input, so the run needs one to make it.
func TestInitRefusesALeafOfAUIRealmInARunWithNoDesignInput(t *testing.T) {
	t.Parallel()
	r := uiRun(t, "", uiRealms(false))
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "repos/web") || !strings.Contains(out.Err.Error(), "--design") {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(r.Project, "repos", "api")); !os.IsNotExist(err) {
		t.Errorf("init refused, but made a leaf (%v)", err)
	}
}
