package engine

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ouroboric-dev/gungnir"
)

// The documents of a fanout are scanned in the fanout's own scratch sandbox, on a folder no session made: the sessions
// worked in the folders of their screens (scratch/ui-screen-<id>). The folder is there before the sandbox mounts it,
// so an engine that makes no missing mount source starts it too, and the scan reads the documents Odin wrote in it.
func TestThePublishOfAFanoutScansInAFolderThatIsThereBeforeItsSandbox(t *testing.T) {
	t.Parallel()
	c := newDrawnRun(t, drawnSetup{nodes: drawnNodes() + "  - { id: ui-docs, kind: publish, from: ui-design, to: docs }\n"})
	c.sandbox.NeedLeaf = true
	var scanned []string
	c.sandbox.OnScan = func(env gungnir.Env, cmd gungnir.Cmd, files []string) {
		if env.Name != "scratch/ui-design" {
			t.Errorf("a scan ran in the sandbox %s, want scratch/ui-design", env.Name)
		}
		for _, f := range files {
			if _, err := os.Stat(filepath.Join(env.Workdir, cmd.Dir, f)); err != nil {
				t.Errorf("the scan can't read %s: %v", f, err)
			}
			scanned = append(scanned, path.Base(f))
		}
	}
	advanceDone(t, c.r)

	folder := c.r.ScratchDir("ui-design")
	if !slices.ContainsFunc(c.sandbox.Ups, func(up gungnir.SandboxSpec) bool { return up.Name == "scratch/ui-design" && up.Leaf == folder }) {
		t.Errorf("no sandbox of the fanout's documents came up on %s: %+v", folder, c.sandbox.Ups)
	}
	for _, name := range []string{"ui.json", "ui.md"} {
		if !slices.Contains(scanned, name) {
			t.Errorf("the scan read %v, want %s too", scanned, name)
		}
	}
	// The folder holds the documents Odin staged for the scan and nothing of a session.
	es, err := os.ReadDir(folder)
	if err != nil || len(es) != 1 || es[0].Name() != publishStage {
		t.Errorf("the folder of the fanout holds %v, %v; want %s alone", es, err, publishStage)
	}
}
