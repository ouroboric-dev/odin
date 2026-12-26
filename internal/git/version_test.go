package git

import (
	"os"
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

// A git that Odin does not run at all is refused in the words of that rule.
func TestCheckMergeTreeHandsOnTheRefusalOfAGit(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho 'git version 2.54.0'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	err := CheckMergeTree(t.Context())
	if err == nil || !strings.Contains(err.Error(), "ygg does not run git 2.54") {
		t.Fatalf("CheckMergeTree() = %v; want the refusal of git 2.54", err)
	}
	for _, not := range []string{"2.38", "not known"} {
		if strings.Contains(err.Error(), not) {
			t.Errorf("the refusal of git 2.54 says %q too: %v", not, err)
		}
	}
}
