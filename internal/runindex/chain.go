package runindex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
)

// gitWait bounds each git call of Chain: the index never holds a run up.
const gitWait = 5 * time.Second

// Chain names where a project sits: org is the owner in its umbrella.yaml, product the base name of its git origin
// without .git, and umbrella the same for the parent umbrella, the first folder above the project that holds an
// umbrella.yaml. Each is "" when it cannot be read; Chain never fails.
func Chain(project string) (org, umbrella, product string) {
	if u, err := schema.LoadUmbrella(project); err == nil {
		org = u.Owner
	}
	product = originName(project)
	for cur := project; ; {
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
		if st, err := os.Stat(filepath.Join(parent, schema.UmbrellaFile)); err == nil && st.Mode().IsRegular() {
			umbrella = originName(parent)
			break
		}
	}
	return org, umbrella, product
}

// originName is the base name of the origin URL of the repo at dir, or "" when dir is not the top of a repo of its
// own (a folder inside another repo takes no origin from it) or has no origin.
func originName(dir string) string {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitWait)
	defer cancel()
	url, err := git.Run(ctx, dir, "config", "--get", "remote.origin.url")
	if err != nil {
		return ""
	}
	return baseName(url)
}

// baseName is the last segment of a repo URL, without a trailing / or .git: example-studio for
// git@example.com:example-org/example-studio.git.
func baseName(url string) string {
	url = strings.TrimRight(strings.TrimSpace(url), "/")
	if i := strings.LastIndexAny(url, "/:"); i >= 0 {
		url = url[i+1:]
	}
	return strings.TrimSuffix(url, ".git")
}
