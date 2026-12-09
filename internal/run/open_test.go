package run

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

func TestOpenRefusesWhatWouldMisleadARun(t *testing.T) {
	t.Parallel()
	start := func(t *testing.T) (project, id, realm string) {
		project = treetest.Project(t, "repos/app")
		realm = t.TempDir()
		if err := os.CopyFS(realm, os.DirFS(toy(t))); err != nil {
			t.Fatal(err)
		}
		r, err := Start(ctx, Options{Project: project, Config: writeConfig(t, t.TempDir(), scriptedRoles+fullCaps), Graph: realm})
		if err != nil {
			t.Fatal(err)
		}
		r.Close()
		return project, r.State.ID, realm
	}
	t.Run("a run another process holds", func(t *testing.T) {
		project, id, _ := start(t)
		r, err := Open(ctx, project, id, "")
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		if _, err := Open(ctx, project, id, ""); !errors.Is(err, ErrInUse) {
			t.Errorf("a second Open() = %v, want ErrInUse", err)
		}
	})
	t.Run("a graph edited after the run started", func(t *testing.T) {
		project, id, realm := start(t)
		g := filepath.Join(realm, "graph.yaml")
		b, _ := os.ReadFile(g)
		os.WriteFile(g, []byte(strings.Replace(string(b), "  - { id: dor,", "  - { id: lint, kind: exec, run: [echo], repo: repos/app }\n  - { id: dor,", 1)), 0o644)
		if _, err := Open(ctx, project, id, ""); err == nil || !strings.Contains(err.Error(), "the graph toy changed") {
			t.Errorf("Open() = %v, want a refusal because the graph changed", err)
		}
	})
	t.Run("a path as the run id", func(t *testing.T) {
		project, _, _ := start(t)
		if _, err := Open(ctx, project, "../../../tmp", ""); err == nil || !strings.Contains(err.Error(), "not a run id") {
			t.Errorf("Open() = %v, want not a run id", err)
		}
	})
	t.Run("a ledger cut short", func(t *testing.T) {
		project, id, _ := start(t)
		os.WriteFile(filepath.Join(Dir(project, id), "ledger.jsonl"), nil, 0o644)
		if _, err := Open(ctx, project, id, ""); err == nil || !strings.Contains(err.Error(), "lines were removed") {
			t.Errorf("Open() = %v, want lines were removed", err)
		}
	})
	t.Run("a run of a newer ygg", func(t *testing.T) {
		project, id, _ := start(t)
		name := filepath.Join(Dir(project, id), "run.json")
		b, _ := os.ReadFile(name)
		os.WriteFile(name, []byte(strings.Replace(string(b), "{", `{"newer_note": "x",`, 1)), 0o644)
		_, err := Open(ctx, project, id, "")
		if !errors.Is(err, ErrNewerRun) || !strings.Contains(err.Error(), "written by a newer ygg (it has fields this ygg does not know: newer_note)") {
			t.Errorf("Open() = %v, want a refusal that names the field a newer ygg wrote", err)
		}
		if after, _ := os.ReadFile(name); !strings.Contains(string(after), "newer_note") {
			t.Error("the refused Open() rewrote run.json without the field it did not know")
		}
	})
	t.Run("a looser mode is logged", func(t *testing.T) {
		project, id, _ := start(t)
		r, err := Open(ctx, project, id, gungnir.ModeUnattended)
		if err != nil {
			t.Fatal(err)
		}
		// The switch is logged with the command's first write, so a refused command switches nothing.
		if err := r.Save(); err != nil {
			t.Fatal(err)
		}
		r.Close()
		b, _ := os.ReadFile(filepath.Join(Dir(project, id), "ledger.jsonl"))
		if !strings.Contains(string(b), `"event":"mode_changed"`) || !strings.Contains(string(b), `"ygg.mode.looser":true`) {
			t.Errorf("the ledger doesn't log the looser mode:\n%s", b)
		}
	})
}
