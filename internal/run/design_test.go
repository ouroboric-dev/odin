package run

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// designGraph is the toy graph pack, declaring that its runs need a design input.
func designGraph(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(toy(t))); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "pack.yaml")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(b, "design_input: true\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func designInput(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../testdata/design-input")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestARunOfAGraphThatNeedsADesignInputIsRefusedWithoutAValidOne(t *testing.T) {
	t.Parallel()
	broken := designInput(t)
	if err := os.Rename(filepath.Join(broken, "tokens.css"), filepath.Join(t.TempDir(), "tokens.css")); err != nil {
		t.Fatal(err)
	}
	// A reference written before the layout classes: its stylesheet lists none, so no prototype can be laid out with it.
	unlaid := designInput(t)
	sheet := filepath.Join(unlaid, "reference", "components.css")
	css, err := os.ReadFile(sheet)
	if err != nil {
		t.Fatal(err)
	}
	before, rest, found := strings.Cut(string(css), "/* Layout:")
	_, after, _ := strings.Cut(rest, "\n\n")
	if !found || strings.Contains(before+after, "ds-page") {
		t.Fatal("the fixture's stylesheet does not hold its layout classes in one part, so the test proves nothing")
	}
	if err := os.WriteFile(sheet, []byte(before+after), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ design, want string }{
		"none":      {"", "--design"},
		"no file":   {broken, "tokens.css is missing"},
		"nowhere":   {filepath.Join(t.TempDir(), "absent"), "absent"},
		"no layout": {unlaid, "the reference's components.css has no ds-page, ds-stack, ds-row, ds-grid: a design input holds the layout classes ds-page, ds-stack, ds-row, ds-grid, so regenerate its reference"},
	} {
		project := treetest.Project(t, "repos/app")
		_, err := Start(ctx, Options{Project: project, Config: writeConfig(t, t.TempDir(), scriptedRoles+fullCaps), Graph: designGraph(t), Design: c.design})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: Start() = %v, want a refusal naming %q", name, err, c.want)
		}
		if _, err := os.Stat(filepath.Join(project, ".factory")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: Start() refused, but created .factory/", name)
		}
	}
}

func TestARunCopiesItsDesignInputIntoTheProjectAndRecordsItsHash(t *testing.T) {
	t.Parallel()
	input, graph := designInput(t), designGraph(t)
	in, err := design.Load(input)
	if err != nil {
		t.Fatal(err)
	}
	project := treetest.Project(t, "repos/app")
	r, err := Start(ctx, Options{Project: project, Config: writeConfig(t, t.TempDir(), scriptedRoles+fullCaps), Graph: graph, Design: input})
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	copied := filepath.Join(project, ".factory", "design")
	if got, err := design.Load(copied); err != nil || got.SHA256 != in.SHA256 {
		t.Errorf(".factory/design holds %v (%v), want a copy of the input", got, err)
	}
	ledger, err := os.ReadFile(filepath.Join(Dir(project, r.State.ID), "ledger.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if first, _, _ := strings.Cut(string(ledger), "\n"); !strings.Contains(first, "design: sha256:"+in.SHA256) {
		t.Errorf("the ledger's first line does not hold the design input's hash:\n%s", first)
	}

	// A resume reads the project's copy, not the folder the operator named, which may have moved on.
	if err := os.WriteFile(filepath.Join(input, "reference", "components.css"), []byte("newer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	again, err := Open(ctx, project, r.State.ID, "")
	if err != nil {
		t.Fatalf("Open() = %v", err)
	}
	if again.Setup.Design == nil || again.Setup.Design.SHA256 != in.SHA256 {
		t.Errorf("the resumed run's design input is %+v", again.Setup.Design)
	}
	again.Close()
	// The copy is still a design input, with its layout classes: it is its hash that refuses it.
	edited, err := os.ReadFile(filepath.Join(copied, "reference", "components.css"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copied, "reference", "components.css"), append(edited, "/* edited */\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := design.Load(copied); err != nil {
		t.Fatalf("the edited copy is not a design input, so the test proves nothing about its hash: %v", err)
	}
	if _, err := Open(ctx, project, r.State.ID, ""); err == nil || !strings.Contains(err.Error(), "the design input changed") {
		t.Errorf("Open() = %v, want a refusal because the project's copy changed", err)
	}
}
