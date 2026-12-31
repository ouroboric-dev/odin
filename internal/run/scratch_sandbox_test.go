package run

import (
	"os"
	"path/filepath"
	"testing"
)

// A scratch sandbox mounts its node's workspace, so the folder is there before the sandbox. A session's is, made when
// its workspace was. A node no session worked in has none: the documents of a fanout are scanned in the fanout's own
// sandbox, and its sessions worked in the folders of their screens. An engine that makes no missing mount source, one
// behind a path map for one, would not start it.
func TestTheScratchSandboxMountsAFolderThatIsThereBeforeIt(t *testing.T) {
	t.Parallel()
	r, fake := gallery(t, "")
	fake.NeedLeaf = true
	folder := r.ScratchDir("ui-design")
	if _, err := os.Lstat(folder); !os.IsNotExist(err) {
		t.Fatalf("the test needs a node with no workspace yet, and %s: %v", folder, err)
	}
	runner, err := r.ScratchRunner(ctx, "ui-design", "ui-design")
	if err != nil || runner == nil {
		t.Fatalf("ScratchRunner() = %v, %v; want the sandbox of a folder made before it", runner, err)
	}
	if len(fake.Ups) != 1 || fake.Ups[0].Name != "scratch/ui-design" || fake.Ups[0].Leaf != folder {
		t.Fatalf("the sandboxes that came up: %+v; want scratch/ui-design on %s", fake.Ups, folder)
	}
	// The folder holds nothing: what a session keeps is in outputs/, and nothing reads a workspace back.
	if es, err := os.ReadDir(folder); err != nil || len(es) != 0 {
		t.Errorf("the workspace: %v, %v; want an empty folder of the run", es, err)
	}

	// A workspace that is there is mounted as it is: nothing in it is removed.
	kept := r.ScratchDir("design")
	note := filepath.Join(kept, "note.md")
	if err := os.MkdirAll(kept, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note, []byte("kept\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ScratchRunner(ctx, "design", "design"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(note); err != nil || string(b) != "kept\n" {
		t.Errorf("the file of a workspace that was there: %q, %v", b, err)
	}
}
