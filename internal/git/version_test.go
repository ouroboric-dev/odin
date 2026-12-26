package git

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckMergeTree(t *testing.T) {
	t.Parallel()
	for said, ok := range map[string]bool{
		"git version 2.38.0": true, "git version 2.39.5 (Apple Git-154)": true, "git version 2.47.1.windows.1": true,
		"git version 2.56.1": true, "git version 3.0.0": true, "git version 2.38": true, "git version 2.50.0-rc1": true,
		"git version 2.37.7": false, "git version 2.9.5": false, "git version 1.99.0": false, "": false, "hub 2.40": false,
		"git version two": false,
	} {
		err := mergesTrees(said)
		if (err == nil) != ok {
			t.Errorf("mergesTrees(%q) = %v, want it accepted: %v", said, err, ok)
		}
		if err != nil && !strings.Contains(err.Error(), "2.38") {
			t.Errorf("the refusal of %q names no 2.38: %v", said, err)
		}
	}
}

// A TMPDIR that is not there says nothing of git.
func TestCheckMergeTreeNeedsNoTemporaryFolder(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "gone"))
	if err := CheckMergeTree(t.Context()); err != nil {
		t.Errorf("the git of this machine: %v", err)
	}
}
