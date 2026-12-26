package git

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// CheckMergeTree refuses a host git with no `git merge-tree --write-tree`, which came with 2.38. The error names the
// version found and the one needed.
func CheckMergeTree(ctx context.Context) error {
	said, err := Run(ctx, "/", "version") // in a folder that is always there
	if err != nil {
		return err // it says what is wrong: there is no git, or one that Odin does not run (checkGit)
	}
	return mergesTrees(said)
}

func mergesTrees(said string) error {
	version, ok := strings.CutPrefix(said, "git version ")
	version, _, _ = strings.Cut(version, " ")
	major, rest, _ := strings.Cut(version, ".")
	minor, _, _ := strings.Cut(rest, ".")
	x, errX := strconv.Atoi(major)
	y, errY := strconv.Atoi(minor)
	if !ok || errX != nil || errY != nil {
		return fmt.Errorf("git says %q, which is no version that is known, and Odin needs 2.38 or later", said)
	}
	if x < 2 || x == 2 && y < 38 {
		return fmt.Errorf("git is %s, and Odin needs 2.38 or later, which can merge without a working tree", version)
	}
	return nil
}
