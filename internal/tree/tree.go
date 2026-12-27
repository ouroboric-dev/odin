// Package tree walks the instance tree (spec §3.1): umbrellas, which list their child nodes in
// umbrella.yaml, and leaves. It walks any depth, and checks out only the submodules on the path to
// the node it is asked for (spec §3.3 rule 6). Submodules an umbrella doesn't list as children
// are not nodes, and are never touched. A tree's root is the umbrella with root: true: a project,
// or a company umbrella holding projects. A run's copy of a project is a root too (isCopy).
package tree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
)

// Node is a node of the instance tree.
type Node struct {
	Path       string             // relative to the root; "" is the root
	Dir        string             // its working copy
	GitDir     string             // the root's .git, or <parent's git dir>/modules/<name>; an umbrella's in a run's copy is its own .git
	Kind       schema.ChildKind   // the root is an umbrella
	Owner      string             // as its parent records it; the root's own
	Visibility gungnir.Visibility // likewise
	Umbrella   *schema.Umbrella   // an umbrella's umbrella.yaml; nil for a leaf, or one not checked out
	Present    bool               // checked out
	inCopy     bool               // in a run's copy
}

// FindRoot walks up from dir, a node of the tree, to the root: every umbrella on the way must list
// the node below it, and the top one sets root: true or is a run's copy. It returns the root and dir's path from it.
func FindRoot(ctx context.Context, dir string) (root, rel string, err error) {
	child, err := filepath.Abs(dir)
	if err != nil {
		return "", "", err
	}
	if u, err := schema.LoadUmbrella(child); err == nil && isRoot(u, child) {
		return child, "", nil
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", "", err
	}
	for cur := child; ; {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", "", fmt.Errorf("%s is not inside an instance tree: no umbrella.yaml with root: true above it", dir)
		}
		cur = parent
		u, err := schema.LoadUmbrella(parent)
		if errors.Is(err, fs.ErrNotExist) {
			continue // a plain directory, such as repos/
		}
		if err != nil {
			return "", "", err
		}
		p, err := filepath.Rel(parent, child)
		if err != nil {
			return "", "", err
		}
		if _, ok := u.Children[p]; !ok {
			return "", "", fmt.Errorf("the umbrella %s lists no child %s", parent, p)
		}
		rel = filepath.Join(p, rel)
		if isRoot(u, parent) {
			return parent, rel, nil
		}
		child = parent
	}
}

// Resolve returns the nodes from root down to the node at rel, checking out any that aren't,
// and nothing else.
func Resolve(ctx context.Context, root, rel string) ([]Node, error) {
	return resolve(ctx, root, rel, true)
}

// Locate is the node at rel, or the first one on the way to it that isn't checked out (Present false). It checks out
// nothing.
func Locate(ctx context.Context, root, rel string) (Node, error) {
	nodes, err := resolve(ctx, root, rel, false)
	if err != nil {
		return Node{}, err
	}
	return nodes[len(nodes)-1], nil
}

func resolve(ctx context.Context, root, rel string, checkout bool) ([]Node, error) {
	if rel != "" && (!filepath.IsLocal(rel) || filepath.Clean(rel) != rel) {
		return nil, fmt.Errorf("%q is not a clean path inside the tree", rel)
	}
	top, err := rootNode(ctx, root)
	if err != nil {
		return nil, err
	}
	nodes := []Node{top}
	for rest := rel; rest != ""; {
		cur := nodes[len(nodes)-1]
		if cur.Kind == schema.ChildLeaf {
			return nil, fmt.Errorf("%s is a leaf; the tree has nothing below it", cur.Path)
		}
		var next string
		for _, p := range cur.Umbrella.Paths() {
			if rest == p || strings.HasPrefix(rest, p+"/") {
				next = p
			}
		}
		if next == "" {
			return nil, fmt.Errorf("the umbrella %q lists no child for %s", cur.Path, rest)
		}
		c, err := child(ctx, cur, next, checkout)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, c)
		if !c.Present {
			break
		}
		rest = strings.TrimPrefix(strings.TrimPrefix(rest, next), "/")
	}
	return nodes, nil
}

// Walk calls fn for every node of the tree, depth first, children in path order. It checks out
// nothing: a child that isn't checked out is visited with Present false, and not entered.
func Walk(ctx context.Context, root string, fn func(Node) error) error {
	top, err := rootNode(ctx, root)
	if err != nil {
		return err
	}
	return walk(ctx, top, fn)
}

func walk(ctx context.Context, n Node, fn func(Node) error) error {
	if err := fn(n); err != nil {
		return err
	}
	if n.Umbrella == nil {
		return nil
	}
	for _, p := range n.Umbrella.Paths() {
		c, err := child(ctx, n, p, false)
		if err != nil {
			return err
		}
		if err := walk(ctx, c, fn); err != nil {
			return err
		}
	}
	return nil
}

// UmbrellasBelow are the umbrellas below the umbrella n, a parent before its own, in path order. One that is not checked out has Present
// false, and nobody knows what is below it. It checks out nothing, and does not look at a leaf.
func UmbrellasBelow(ctx context.Context, n Node) ([]Node, error) {
	if n.Umbrella == nil {
		return nil, nil
	}
	var below []Node
	for _, p := range n.Umbrella.Paths() {
		if n.Umbrella.Children[p].Kind != schema.ChildUmbrella {
			continue
		}
		c, err := child(ctx, n, p, false)
		if err != nil {
			return nil, err
		}
		more, err := UmbrellasBelow(ctx, c) // none of one that is not checked out
		if err != nil {
			return nil, err
		}
		below = append(append(below, c), more...)
	}
	return below, nil
}

func rootNode(ctx context.Context, root string) (Node, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return Node{}, err
	}
	u, err := schema.LoadUmbrella(root)
	if err != nil {
		return Node{}, err
	}
	if !isRoot(u, root) {
		return Node{}, fmt.Errorf("%s is not an instance root: its umbrella.yaml doesn't set root: true", root)
	}
	gitDir, err := git.Run(ctx, root, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return Node{}, err
	}
	return Node{Dir: root, GitDir: gitDir, Kind: schema.ChildUmbrella, Owner: u.Owner, Visibility: u.Visibility,
		Umbrella: u, Present: true, inCopy: isCopy(root)}, nil
}

// child returns parent's child at path p, checking it out first if checkout is set.
func child(ctx context.Context, parent Node, p string, checkout bool) (Node, error) {
	rec := parent.Umbrella.Children[p]
	name, url, err := submodule(ctx, parent.Dir, p)
	if err != nil {
		return Node{}, err
	}
	if err := git.CheckURL(url); err != nil {
		return Node{}, fmt.Errorf("%s: submodule %s: %w", filepath.Join(parent.Dir, ".gitmodules"), p, err)
	}
	gitDir := filepath.Join(parent.GitDir, "modules", name)
	if parent.inCopy && rec.Kind == schema.ChildUmbrella {
		if gitDir, err = ownGitDir(parent.Dir, p); err != nil {
			return Node{}, err
		}
	}
	// "present" is Odin's own fact: the submodule's git dir, which the parent holds, exists. Never
	// `git submodule status`, which runs git inside the leaf and so reads the leaf's own .git file,
	// which the leaf's code can rewrite (decision 3).
	present := true
	if _, err := os.Stat(filepath.Join(gitDir, "HEAD")); errors.Is(err, fs.ErrNotExist) {
		present = false
	} else if err != nil {
		return Node{}, err
	}
	if !present && checkout && parent.inCopy { // the copy got all that it has when it was made
		return Node{}, fmt.Errorf("the run's copy has no repository %s any more", gitDir)
	}
	if !present && checkout {
		// Only this submodule, and not recursively (spec §3.3 rules 5 and 6).
		if _, err := git.Run(ctx, parent.Dir, "submodule", "update", "--init", "--", p); err != nil {
			return Node{}, err
		}
		present = true
	}
	n := Node{Path: filepath.Join(parent.Path, p), Dir: filepath.Join(parent.Dir, p),
		GitDir: gitDir, Kind: rec.Kind, Owner: rec.Owner,
		Visibility: rec.Visibility, Present: present, inCopy: parent.inCopy}
	if present && rec.Kind == schema.ChildUmbrella {
		if n.Umbrella, err = schema.LoadUmbrella(n.Dir); err != nil {
			return Node{}, fmt.Errorf("%s is listed as an umbrella: %w", n.Path, err)
		}
	}
	return n, nil
}

// noSubmodule says that the umbrella in dir lists the child p, and that its .gitmodules does not.
type noSubmodule struct{ dir, p string }

func (e noSubmodule) Error() string {
	return fmt.Sprintf("the umbrella %s lists %s as a child, but has no submodule there", e.dir, e.p)
}

// submodule returns the name and URL that dir's .gitmodules records for path p.
func submodule(ctx context.Context, dir, p string) (name, url string, err error) {
	out, err := git.Run(ctx, dir, "config", "-f", ".gitmodules", "--get-regexp", `^submodule\..*\.path$`)
	if err != nil && !strings.Contains(err.Error(), "exit status 1") { // exit 1: no submodules at all
		return "", "", err
	}
	for _, line := range strings.Split(out, "\n") {
		key, value, _ := strings.Cut(line, " ")
		if value == p {
			name = strings.TrimSuffix(strings.TrimPrefix(key, "submodule."), ".path")
		}
	}
	if name == "" {
		return "", "", noSubmodule{dir, p}
	}
	url, err = git.Run(ctx, dir, "config", "-f", ".gitmodules", "--get", "submodule."+name+".url")
	return name, url, err
}
