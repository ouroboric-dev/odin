package engine

import (
	"context"
	"fmt"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/leaf"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
)

// designCopy is where a leaf of a UI realm keeps its copy of the run's design input (spec §4.1).
const designCopy = "design"

// checkDesign refuses, before anything is created, a leaves file that names a leaf of a UI realm in a run with no
// design input: such a leaf holds a copy of one (spec §4.1, §9.4).
func checkDesign(r *run.Run, set *realm.Set, spec *schema.Leaves) error {
	if r.Setup.Design != nil {
		return nil
	}
	var ui []string
	for _, p := range spec.Paths() {
		if rl := set.Realms[spec.Leaves[p].Realm]; rl.Pack.Leaf != nil && rl.Pack.Leaf.UI {
			ui = append(ui, fmt.Sprintf("%s (%s)", p, rl.Name))
		}
	}
	if len(ui) > 0 {
		return fmt.Errorf("the leaves file names %s, of a realm whose leaf has a user interface, and this run has no design input to copy into it: start a new run with --design, so nothing was created", strings.Join(ui, ", "))
	}
	return nil
}

// copyDesign gives each leaf of the run whose realm is a UI realm the run's design input at design/, in a commit
// of its own on main, which the project records: a task starts from it, and the leaf builds and releases by itself.
// A leaf whose copy is the input already gets no commit.
func copyDesign(ctx context.Context, r *run.Run, n schema.Node) error {
	in := r.Setup.Design
	if in == nil {
		return nil
	}
	for _, p := range r.Setup.Leaves() {
		rl, err := r.Setup.RealmOf(p)
		if err != nil {
			return &nodeFailure{err}
		}
		if rl.Pack.Leaf == nil || !rl.Pack.Leaf.UI {
			continue
		}
		lf, err := r.Leaf(p)
		if err != nil {
			return err
		}
		if err := lf.Guard(); err != nil {
			return &nodeFailure{err}
		}
		if err := in.Write(lf.Dir(), designCopy); err != nil {
			return &nodeFailure{fmt.Errorf("copying the design input into %s: %w", p, err)}
		}
		message := fmt.Sprintf("ygg: run %s, node %s: the design input %.12s", r.State.ID, n.ID, in.SHA256)
		if err := commitCopy(ctx, r, n, lf, p, []string{designCopy}, message, "design input"); err != nil {
			return err
		}
		head, err := lf.Head(ctx)
		if err != nil {
			return err
		}
		if why, err := r.DesignProblem(ctx, rl, p, head); err != nil {
			return err
		} else if why != "" {
			return &nodeFailure{fmt.Errorf("git does not store the design input as it is in %s (%s), so every check there would fail: a .gitattributes of the website changes what git stores. "+
				"Have it leave design/ alone (design/** -text -filter) on main, then start a new run", p, why)}
		}
		rec := r.State.Leaves[p]
		rec.DesignCopied = head
		r.State.Leaves[p] = rec
		if err := r.Save(); err != nil {
			return err
		}
	}
	return nil
}

// commitCopy commits the files init copied into leaf p, its paths in the leaf, in a commit of its own with message,
// and moves main to it and records it in the project, as what. A leaf that holds the copy already gets no commit.
func commitCopy(ctx context.Context, r *run.Run, n schema.Node, lf *leaf.Leaf, p string, paths []string, message, what string) error {
	// Added by name first: a .gitignore of the leaf's must not leave a file of the copy out.
	if _, err := lf.Git(ctx, append([]string{"add", "-f", "--"}, paths...)...); err != nil {
		return err
	}
	head, committed, err := lf.Checkpoint(ctx, message)
	if err != nil {
		return err
	}
	if !committed {
		// A stop between the checkpoint and the move of main is finished here; a leaf that has the copy
		// from before this run is left as it is.
		if subject, err := lf.Git(ctx, "log", "-1", "--format=%s"); err != nil || subject != message {
			return err
		}
	}
	rec := r.State.Leaves[p]
	rec.Checkpoint = head
	r.State.Leaves[p] = rec
	if err := r.Save(); err != nil {
		return err
	}
	return recordOnMain(ctx, r, n, lf, p, head, what)
}
