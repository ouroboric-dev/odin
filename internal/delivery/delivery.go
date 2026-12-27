// This file puts the result of a finished run in a copy into the operator's repositories, as the branch
// ygg/<run-id> (change run-copy-and-single-repository, R13 to R16). No other ref, no index, no working tree and no
// FETCH_HEAD there changes. Every git command names the git folder that Odin chose, never what a .git file says.

package delivery

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// The states and kinds of an entry of delivery.json.
const (
	statePending   = "pending"
	stateDelivered = "delivered"
	stateKept      = "kept"

	umbrella = "umbrella"
	leaf     = "leaf"
)

const (
	projectPath = "." // the project itself, beside the paths of its leaves
	mainRef     = "refs/heads/main"
)

// stepped is called after each step of a delivery that a kill can come after. It is nil outside tests.
var stepped func(step string)

func step(name string) {
	if stepped != nil {
		stepped(name)
	}
}

// Deliver puts the branches of a finished run into the operator's repositories and writes delivery.json in runDir. It can
// be called again after a stop at any point. The caller holds the run's lock. It returns nil, and writes nothing, for
// a run that is not done and for one in place. What cannot be delivered is pending, with its reason, and is no error.
func Deliver(ctx context.Context, p runcopy.Place, s *run.State, runDir string) (*schema.Delivery, error) {
	if !p.InCopy() || s.Status != run.StatusDone {
		return nil, nil
	}
	d, before, err := open(ctx, p, s, runDir)
	if err != nil {
		return nil, err
	}
	if err := d.collect(ctx, before); err != nil {
		return nil, err
	}
	if err := d.write(runDir); err != nil {
		return nil, err
	}
	missing := "" // a created repository that is not delivered
	for _, e := range d.entries {
		if e.State != statePending {
			continue
		}
		switch {
		case e.refused == "" && e.Kind == umbrella && missing != "":
			e.Reason = "the created repository " + missing + " is not delivered, and the branch would point at its commit"
		default:
			if err := d.put(ctx, e); err != nil {
				return nil, err // delivery.json says pending
			}
		}
		if e.Created && e.State != stateDelivered {
			missing = e.Path
		}
		if err := d.write(runDir); err != nil {
			return nil, err
		}
	}
	// Only now: a delivery that is stopped before is not one of this commit (Undelivered).
	if _, err := repo(d.own).Run(ctx, "update-ref", "--no-deref", lookedAt(d.id), d.head); err != nil {
		return nil, err
	}
	return d.file(), nil
}

// open is the delivery of the run of s in its copy p, with no entry yet, and the delivery.json of an earlier try, nil for none.
func open(ctx context.Context, p runcopy.Place, s *run.State, runDir string) (*delivery, *schema.Delivery, error) {
	if p.Copy.Run != s.ID || filepath.Base(p.Dir) != p.Copy.Name || runDir != run.Dir(p.Dir, s.ID) {
		return nil, nil, fmt.Errorf("%s is not the folder of run %s in its copy", runDir, s.ID)
	}
	before, err := read(runDir, s.ID)
	if err != nil {
		return nil, nil, err
	}
	d := &delivery{id: s.ID, copy: p.Copy, own: filepath.Join(p.Dir, ".git"), branch: "refs/heads/" + run.Branch(s.ID), parts: s.Parts}
	if info, err := os.Lstat(d.own); err != nil {
		return nil, nil, err
	} else if !info.IsDir() {
		return nil, nil, fmt.Errorf("%s is not a folder, and ygg made one", d.own)
	}
	d.head, err = commitOf(ctx, d.own, mainRef)
	return d, before, err
}

// put delivers the pending entry e and says in it what became of that. Its error is only that of a ctx that ended.
func (d *delivery) put(ctx context.Context, e *entry) error {
	if e.refused != "" {
		e.Reason = e.refused
		return nil
	}
	err := d.deliver(ctx, e)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if e.State, e.Reason = stateDelivered, e.note; err != nil {
		e.State, e.Reason = statePending, text(err)
	}
	return nil
}

// lookedAt is the ref in the project's copy that names the commit of its main which the last whole delivery was made from.
func lookedAt(id string) string { return "refs/ygg/" + id + "/delivered" }

// Undelivered says whether a done run in a copy still has something to deliver, and why. It starts no program.
//
// An entry that is delivered was delivered once: the person may have removed the branch since, and the commit with it. One that is
// kept was never in the operator's repositories. So a run with nothing left to deliver is no permission to remove its copy: ygg run
// rm looks for the commits themselves (R24).
func Undelivered(p runcopy.Place, s *run.State, runDir string) (bool, []string) {
	if !p.InCopy() || s.Status != run.StatusDone {
		return false, nil
	}
	d, err := read(runDir, s.ID)
	if err != nil {
		return true, []string{text(err)}
	}
	if d == nil {
		return true, []string{"nothing was delivered yet"}
	}
	var why []string
	at := map[string]string{}
	for _, r := range d.Repositories {
		at[r.Path] = r.Landed
		if r.State != statePending {
			continue
		}
		reason := r.Reason
		if reason == "" {
			reason = "the delivery was stopped"
		}
		why = append(why, r.Path+": "+reason)
	}
	// A retry that landed more, and was killed before its delivery, leaves the delivery.json of the time before. A task that
	// was given up after its land puts the leaf's main back, and the checkpoint and Landed with it.
	for _, path := range slices.Sorted(maps.Keys(s.Leaves)) {
		if l := s.Leaves[path]; l.Landed != "" && l.Checkpoint != l.Base && l.Checkpoint != at[path] {
			why = append(why, path+": the run landed more after its last delivery")
		}
	}
	own := filepath.Join(p.Dir, ".git")
	head, err := readRef(own, mainRef)
	if err != nil {
		return true, append(why, projectPath+": "+text(err))
	}
	switch last, err := readRef(own, lookedAt(s.ID)); {
	case errors.Is(err, fs.ErrNotExist): // stopped before its end: an entry says so, unless all of them were delivered
		if len(why) == 0 {
			why = append(why, projectPath+": the last delivery was stopped before its end")
		}
	case err != nil:
		why = append(why, projectPath+": "+text(err))
	case last != head && len(why) == 0: // a moved pointer alone is no more than what a leaf's line says
		why = append(why, projectPath+": the run changed the project after its last delivery")
	}
	return len(why) > 0, why
}

// delivery is one call of Deliver.
type delivery struct {
	id      string
	copy    *runcopy.Copy
	own     string // the git folder of the project's copy
	head    string // the commit of its main
	branch  string // the full name of the run's branch
	entries []*entry
	parts   []run.PartRecord // of a run of several
	// scratch is a folder that gets the objects and the index in place of the copy's git folder, which is then only read. It
	// is "" for a delivery.
	scratch string
}

// mine is the copy's repository, for a command that may write an object.
func (d *delivery) mine() git.Repo {
	r := repo(d.own)
	if d.scratch != "" {
		r.Env = append(r.Env, "GIT_OBJECT_DIRECTORY="+filepath.Join(d.scratch, "objects"),
			git.BorrowFrom(filepath.Join(d.own, "objects")))
	}
	return r
}

// entry is one repository: what delivery.json says of it, and what the delivery needs besides.
type entry struct {
	schema.DeliveredRepo
	source  string // the git folder in the copy that holds the commit
	refused string // why it cannot be delivered at all
	note    string // what the person is told of it once it is delivered
}

// collect fills in the entries, each pending or kept, in the order in which they are delivered: created repositories, leaves, the
// umbrella. before is the delivery.json of an earlier try, nil for none. It makes the umbrella's commit.
func (d *delivery) collect(ctx context.Context, before *schema.Delivery) error {
	earlier := byPath(before)
	start, now, created, err := d.pointers(ctx, earlier)
	if err != nil {
		return err
	}
	d.entries = slices.Clone(created)
	for _, path := range slices.Sorted(maps.Keys(d.copy.Leaves)) {
		if d.copy.Leaves[path].Kind == schema.ChildUmbrella {
			continue // a run changes no more of it than pointers, which a person moves once the leaves are merged
		}
		e, err := d.leaf(ctx, path, earlier[path])
		if err != nil {
			return fmt.Errorf("the leaf %s: %w", path, err)
		}
		if e != nil {
			d.entries = append(d.entries, e)
		}
	}
	e, err := d.umbrella(ctx, start, now, created, earlier[projectPath])
	if e != nil {
		d.entries = append(d.entries, e)
	}
	for _, e := range d.entries {
		e.keep(earlier[e.Path])
	}
	return err
}

// keep takes over was, what an earlier try recorded of e, when nothing landed there since it was delivered: a branch that the person
// removed or built on stays as it is.
func (e *entry) keep(was schema.DeliveredRepo) {
	if e.refused == "" && e.State == statePending && was.State == stateDelivered && was.Landed == e.Landed {
		e.State, e.Previous, e.Reason = stateDelivered, was.Previous, was.Reason
	}
}

// byPath is the entries of f by their path, none when f is nil.
func byPath(f *schema.Delivery) map[string]schema.DeliveredRepo {
	all := map[string]schema.DeliveredRepo{}
	if f != nil {
		for _, r := range f.Repositories {
			all[r.Path] = r
		}
	}
	return all
}

// pointers is the pins of the start commit and of the copy's main, and an entry for each repository that the run created.
func (d *delivery) pointers(ctx context.Context, earlier map[string]schema.DeliveredRepo) (start, now map[string]string, created []*entry, err error) {
	if start, err = pins(ctx, d.own, d.copy.Start); err != nil {
		return nil, nil, nil, err
	}
	if now, err = pins(ctx, d.own, d.head); err != nil {
		return nil, nil, nil, err
	}
	names, badNames := runcopy.SubmoduleNames(ctx, d.own, mainRef)
	if ctx.Err() != nil {
		return nil, nil, nil, ctx.Err()
	}
	for _, path := range slices.Sorted(maps.Keys(now)) {
		if start[path] != "" {
			continue
		}
		e, err := d.created(ctx, path, names[path], badNames, now[path], earlier[path])
		if err != nil {
			return nil, nil, nil, err
		}
		created = append(created, e)
	}
	return start, now, created, nil
}

// entry is the pending entry of path, with what an earlier try recorded of it that still holds. git_dir must be the
// operator's.
func (d *delivery) entry(ctx context.Context, path, kind, gitDir string, was schema.DeliveredRepo) (*entry, error) {
	e := &entry{DeliveredRepo: schema.DeliveredRepo{Path: path, Kind: kind, State: statePending, Branch: run.Branch(d.id), GitDir: gitDir,
		Pushed: was.Pushed, PushedAt: was.PushedAt}}
	var err error
	e.Previous, err = d.previous(ctx, gitDir, was)
	return e, err
}

// previous is the commit where this run left the branch in the repository of gitDir, "" when it left none. was is what the
// last try recorded. A pending commit counts only when the branch stands at it: the try was then stopped after it moved
// the branch. So the commit of a person never counts.
func (d *delivery) previous(ctx context.Context, gitDir string, was schema.DeliveredRepo) (string, error) {
	switch was.State {
	case stateDelivered:
		return was.Landed, nil
	case statePending:
		if ok, err := runcopy.IsGitDir(gitDir); !ok || err != nil {
			return was.Previous, nil //nolint:nilerr // the delivery itself says what is wrong there
		}
		at, err := resolve(ctx, gitDir, d.branch)
		if err != nil {
			return "", err
		}
		if at == was.Landed {
			return at, nil
		}
		return was.Previous, nil
	}
	return "", nil
}

// deliveredAt is the commit that was says was delivered, "" when it says none was.
func deliveredAt(was schema.DeliveredRepo) string {
	if was.State == stateDelivered {
		return was.Landed
	}
	return ""
}

// leaf is the entry of a leaf of the start commit, nil when nothing landed in it. What came to the leaf with the start of its part is
// the work of others: a part delivers what landed after its start, and one that has not started delivers nothing.
func (d *delivery) leaf(ctx context.Context, path string, was schema.DeliveredRepo) (*entry, error) {
	l := d.copy.Leaves[path]
	if i := slices.IndexFunc(d.parts, func(p run.PartRecord) bool { return p.Repository == path }); i >= 0 {
		if d.parts[i].Start == "" {
			return nil, nil
		}
		l.Start = d.parts[i].Start
	}
	source, err := d.copy.GitDirIn(filepath.Dir(d.own), path)
	landed := ""
	if err == nil {
		landed, err = commitOf(ctx, source, mainRef)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil { // it stops no other
		return &entry{refused: text(err), DeliveredRepo: schema.DeliveredRepo{Path: path, Kind: leaf, State: statePending, Branch: run.Branch(d.id),
			Base: l.Start, Landed: cmp.Or(was.Landed, l.Start), Previous: cmp.Or(deliveredAt(was), was.Previous),
			GitDir: cmp.Or(l.GitDir, d.copy.GitDir), Pushed: was.Pushed, PushedAt: was.PushedAt}}, nil
	}
	if l.GitDir == "" {
		if landed == l.Start {
			return nil, nil
		}
		e := &entry{source: source, DeliveredRepo: schema.DeliveredRepo{Path: path, Kind: leaf, State: stateKept,
			Reason: "it is not checked out in the project, so its commit stays in the run's copy until it is pushed",
			Branch: run.Branch(d.id), Base: l.Start, Landed: landed, GitDir: source, Pushed: was.Pushed, PushedAt: was.PushedAt}}
		e.Address, err = d.copy.AddressIn(ctx, filepath.Dir(d.own), path)
		return e, err
	}
	e, err := d.entry(ctx, path, leaf, l.GitDir, was)
	if err != nil || landed == l.Start && e.Previous == "" {
		return nil, err
	}
	e.source, e.Base, e.Landed = source, l.Start, landed
	e.Address = addressIn(ctx, l.GitDir)
	return e, nil
}

// created is the entry of a repository that the run made at path. pin is what the copy's main has for it.
func (d *delivery) created(ctx context.Context, path, name string, badNames error, pin string, was schema.DeliveredRepo) (*entry, error) {
	refuse := func(why string) (*entry, error) {
		return &entry{refused: why, DeliveredRepo: schema.DeliveredRepo{Path: path, Kind: leaf, State: statePending, Created: true,
			Branch: run.Branch(d.id), Base: pin, Landed: pin, GitDir: d.copy.GitDir, Previous: cmp.Or(deliveredAt(was), was.Previous)}}, nil
	}
	if badNames != nil {
		return refuse(text(badNames))
	}
	if name == "" {
		return refuse(".gitmodules has no submodule at " + path)
	}
	source, err := runcopy.GitDirOf(d.own, name)
	if err != nil {
		return refuse(text(err))
	}
	target, err := runcopy.GitDirOf(d.copy.GitDir, name)
	if err != nil {
		return refuse(text(err))
	}
	for above := filepath.Dir(target); len(above) > len(filepath.Join(d.copy.GitDir, "modules")); above = filepath.Dir(above) {
		if inside, err := runcopy.IsGitDir(above); err != nil {
			return refuse(text(err))
		} else if inside {
			return refuse(fmt.Sprintf("its place %s is inside another repository, %s", target, above))
		}
	}
	e, err := d.entry(ctx, path, leaf, target, was)
	if err != nil {
		return nil, err
	}
	e.Created, e.source = true, source
	if e.Landed, err = commitOf(ctx, source, mainRef); err == nil {
		e.Base, err = repo(source).Run(ctx, "rev-list", "--max-parents=0", "--first-parent", e.Landed)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	} else if err != nil { // it stops no other but the umbrella
		return refuse(text(err))
	}
	if ours, err := d.isOurs(ctx, e); err != nil {
		return nil, err
	} else if ours {
		e.Address = addressIn(ctx, target)
	}
	return e, nil
}

// isOurs reports whether the git folder of the created repository e in the operator's project is one that this run made: its
// branch is at the commit to deliver, or where an earlier delivery left it. A person may remove the branch once it is merged:
// the repository then still has the commit of the earlier delivery.
func (d *delivery) isOurs(ctx context.Context, e *entry) (bool, error) {
	if ok, err := runcopy.IsGitDir(e.GitDir); !ok || err != nil {
		return false, nil //nolint:nilerr // what cannot be read is not known to be ours
	}
	at, err := resolve(ctx, e.GitDir, d.branch)
	if err == nil && at == "" && e.Previous != "" {
		at, err = resolve(ctx, e.GitDir, e.Previous)
	}
	return at != "" && (at == e.Landed || at == e.Previous), err
}

// deliver brings e's commit into the operator's repository and puts the run's branch there. An error leaves it pending.
func (d *delivery) deliver(ctx context.Context, e *entry) error {
	if ok, err := runcopy.IsGitDir(d.copy.GitDir); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("the project's git folder %s is not there any more. If the project was moved, put it back there", d.copy.GitDir)
	}
	if e.Created {
		if _, err := os.Lstat(e.GitDir); errors.Is(err, fs.ErrNotExist) {
			return d.make(ctx, e)
		} else if err != nil {
			return err
		}
		if ours, err := d.isOurs(ctx, e); err != nil {
			return err
		} else if at, err := resolve(ctx, e.GitDir, d.branch); err != nil {
			return err
		} else if !ours && at == "" && e.Previous != "" {
			return fmt.Errorf("%s has neither the branch %s nor the commit %s that this run left there, so ygg cannot tell that it is the run's repository: it is left as it is. "+
				"The commit to deliver, %s, is in the run's copy, %s. Fetch it from there and put the branch %s at it",
				e.GitDir, e.Branch, e.Previous, e.Landed, e.source, e.Branch)
		} else if !ours {
			return fmt.Errorf("%s is there already and is not of this run, or its branch %s was moved: it is left as it is", e.GitDir, e.Branch)
		}
	}
	if ok, err := runcopy.IsGitDir(e.GitDir); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("its repository %s is not there any more. If it was moved, put it back there", e.GitDir)
	}
	to := repo(e.GitDir)
	at, err := resolve(ctx, e.GitDir, d.branch)
	if err != nil {
		return err
	}
	if at == e.Landed {
		return nil
	}
	if at != "" && at != e.Previous {
		return fmt.Errorf("the branch %s in %s is at %s, where this run did not put it: it is left there. Once it is removed or renamed, the delivery makes it", e.Branch, e.GitDir, at)
	}
	// update-ref would write through a symbolic ref, and would move a branch under a working tree that has it.
	if to, err := ask(ctx, e.GitDir, "symbolic-ref", "--quiet", d.branch); err != nil {
		return err
	} else if to != "" {
		return fmt.Errorf("the branch %s in %s is a symbolic ref to %s, and this run made none: it is left as it is", e.Branch, e.GitDir, to)
	}
	if trees, err := d.checkedOut(ctx, e.GitDir); err != nil {
		return err
	} else if len(trees) > 0 {
		return fmt.Errorf("the branch %s is checked out in %s, so it was not moved. Switch to another branch there", e.Branch, strings.Join(trees, " and "))
	}
	if busy, err := d.inUse(e.GitDir); err != nil {
		return err
	} else if busy != "" {
		return fmt.Errorf("a rebase or a bisect of the branch %s goes on (%s), so it is not moved: end it first", e.Branch, busy)
	}
	if err := bring(ctx, e, e.GitDir); err != nil {
		return err
	}
	step("fetched " + e.Path)
	if err := d.setBranch(ctx, to, e.Landed, at); err != nil {
		return err
	}
	step("branch of " + e.Path)
	if at == "" {
		return nil // nobody had it checked out before there was one
	}
	// A person can check the branch out between the look and the move. Git has no lock for that. The branch did move, so what this
	// look finds, or that it fails, is for the person to know and no error.
	const look = "Do not commit there before you have looked: the run's work is whole in the commit "
	if trees, err := d.checkedOut(ctx, e.GitDir); err != nil {
		e.tell(fmt.Sprintf("The branch %s moved from the commit %s, and then ygg could not look whether a working tree had it checked out meanwhile (%v). "+
			"In such a tree the files may still be those of the old commit. %s%s", e.Branch, at, err, look, e.Landed))
	} else if len(trees) > 0 {
		e.tell(fmt.Sprintf("The branch %s was checked out in the working tree %s while it moved. The files there may still be those of the commit %s, "+
			"and git status then shows the run's work as taken back. %s%s", e.Branch, strings.Join(trees, " and "), at, look, e.Landed))
	}
	return nil
}

// tell adds a sentence to what the person is told of e once it is delivered.
func (e *entry) tell(what string) {
	if e.note != "" {
		e.note += ". "
	}
	e.note += strings.ToValidUTF8(what, "\uFFFD")
}

// checkedOut is the working trees of the repository of gitDir that have the run's branch checked out.
func (d *delivery) checkedOut(ctx context.Context, gitDir string) ([]string, error) {
	out, err := repo(gitDir).Run(ctx, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	var all []string
	for tree := range strings.SplitSeq(out, "\x00\x00") {
		lines := strings.Split(tree, "\x00")
		if !slices.Contains(lines, "branch "+d.branch) {
			continue
		}
		path := strings.TrimPrefix(lines[0], "worktree ")
		if is, _ := runcopy.IsGitDir(path); is { // git names the git folder of a submodule in place of its working tree
			if set, err := ask(ctx, gitDir, "config", "--get", "core.worktree"); err != nil {
				return nil, err
			} else if set != "" {
				path = set
				if !filepath.IsAbs(set) {
					path = filepath.Join(gitDir, set)
				}
			}
		}
		all = append(all, path)
	}
	return all, nil
}

// inUse is the file by which git knows that a rebase or a bisect works on the run's branch in the repository of gitDir or in a
// linked working tree of it, "" for none. git worktree list does not say it: the HEAD is detached meanwhile.
func (d *delivery) inUse(gitDir string) (string, error) {
	dirs := []string{gitDir}
	linked, err := os.ReadDir(filepath.Join(gitDir, "worktrees"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	for _, l := range linked {
		dirs = append(dirs, filepath.Join(gitDir, "worktrees", l.Name()))
	}
	for _, dir := range dirs {
		for _, name := range []string{"rebase-merge/head-name", "rebase-merge/update-refs", "rebase-apply/head-name", "BISECT_START"} {
			file := filepath.Join(dir, name)
			data, err := os.ReadFile(file)
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				continue
			} else if err != nil {
				return "", err
			}
			for line := range strings.Lines(string(data)) {
				if line = strings.TrimSpace(line); line == d.branch || line == run.Branch(d.id) {
					return file, nil
				}
			}
		}
	}
	return "", nil
}

// bring fetches e's commit into the repository of the git folder to, and fails unless its whole history is there. What lies
// before the edge of a repository that was shallow is not missed.
func bring(ctx context.Context, e *entry, to string) error {
	if err := runcopy.Fetch(ctx, e.source, e.Landed, to); err != nil {
		return err
	}
	// What the refs there name is whole, as git itself takes it. No case is known in which the fetch succeeds and a file of a commit
	// is missing, so no test needs --objects: the server refuses to send a commit whose files it lacks. It is one more look.
	if _, err := repo(to).Run(ctx, "rev-list", "--objects", "--quiet", e.Landed, "--not", "--all"); err != nil {
		return fmt.Errorf("the history of %s did not arrive whole from the run's copy: %w", e.Landed, err)
	}
	return nil
}

// setBranch moves the run's branch from at to commit, in one step that fails when it is not at at any more. With at "" it
// must not exist.
func (d *delivery) setBranch(ctx context.Context, r git.Repo, commit, at string) error {
	if at == "" {
		at = strings.Repeat("0", len(commit))
	}
	_, err := r.Run(ctx, "update-ref", "--no-deref", "-m", "ygg: run "+d.id, d.branch, commit, at)
	return err
}

// make puts the created repository e into the operator's project: whole in a folder of the run's own, then moved to its
// place in one step that replaces nothing.
func (d *delivery) make(ctx context.Context, e *entry) error {
	aside := filepath.Join(d.copy.GitDir, "ygg-"+d.id)
	if err := os.RemoveAll(aside); err != nil {
		return err
	}
	if _, err := git.Run(ctx, d.copy.GitDir, "init", "-q", "--bare", "--template=", "--", aside); err != nil {
		return err
	}
	step("began " + e.Path)
	if err := bring(ctx, e, aside); err != nil {
		return err
	}
	made := repo(aside)
	if _, err := made.Run(ctx, "update-ref", mainRef, e.Base); err != nil {
		return err
	}
	if err := d.setBranch(ctx, made, e.Landed, ""); err != nil {
		return err
	}
	if _, err := made.Run(ctx, "config", "core.bare", "false"); err != nil {
		return err
	}
	step("made " + e.Path)
	if err := os.MkdirAll(filepath.Dir(e.GitDir), 0o755); err != nil { //nolint:gosec // as git makes it
		return err
	}
	if err := os.Rename(aside, e.GitDir); err != nil { // a folder there that holds anything, a file and a link are errors
		return err
	}
	step("moved " + e.Path)
	return nil
}

func (d *delivery) file() *schema.Delivery {
	f := &schema.Delivery{Version: 1, Run: d.id, Repositories: []schema.DeliveredRepo{}}
	for _, e := range d.entries {
		f.Repositories = append(f.Repositories, e.DeliveredRepo)
	}
	return f
}

// write replaces delivery.json.
func (d *delivery) write(runDir string) error {
	data, err := d.file().Encode()
	if err != nil {
		return err
	}
	return replace(runDir, schema.DeliveryFile, data)
}

// replace makes data the file name in runDir as a whole, on the disk when it returns.
func replace(runDir, name string, data []byte) error {
	f, err := os.CreateTemp(runDir, name+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(runDir, name)); err != nil {
		return err
	}
	dir, err := os.Open(runDir) //nolint:gosec // the run's own folder
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return err
	}
	step("wrote " + name)
	return nil
}

// read is the delivery.json in runDir, nil when there is none. A link in its place is refused.
func read(runDir, id string) (*schema.Delivery, error) {
	file := filepath.Join(runDir, schema.DeliveryFile)
	data, err := tree.ReadNote(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	var form struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(data, &form) == nil && form.Version > 1 {
		return nil, fmt.Errorf("%s has version %d, and this ygg reads version 1: a newer ygg wrote it", file, form.Version)
	}
	d, err := schema.ParseDelivery(file, data)
	if err == nil && d.Run != id {
		return nil, fmt.Errorf("%s is of run %s", file, d.Run)
	}
	return d, err
}

// commitID is a full commit id, of SHA-1 or SHA-256, as git writes one in a file.
var commitID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// readRef is the commit of ref in the repository of gitDir, read from its files so that no program starts. Anything else than a
// full commit id is an error. The repository is the project's copy, which ygg made.
func readRef(gitDir, ref string) (string, error) {
	dir, err := os.OpenRoot(gitDir)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	commit, found := "", true
	data, err := dir.ReadFile(ref)
	if errors.Is(err, fs.ErrNotExist) {
		found = false
		if data, err = dir.ReadFile("packed-refs"); errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		for line := range strings.Lines(string(data)) {
			if id, name, _ := strings.Cut(strings.TrimSpace(line), " "); name == ref {
				commit, found = id, true
				break
			}
		}
	} else {
		commit = strings.TrimSpace(string(data))
	}
	switch {
	case err != nil:
		return "", err
	case !found:
		return "", fmt.Errorf("%s has no %s: %w", gitDir, ref, fs.ErrNotExist)
	case !commitID.MatchString(commit):
		return "", fmt.Errorf("%s in %s holds no commit id", ref, gitDir)
	}
	return commit, nil
}

// text is err as a reason of delivery.json, which holds only UTF-8.
func text(err error) string { return strings.ToValidUTF8(err.Error(), "\uFFFD") }

// Recorded is the entries of the delivery.json of run id in runDir by their path, none when there is no file.
func Recorded(runDir, id string) (map[string]schema.DeliveredRepo, error) {
	f, err := read(runDir, id)
	return byPath(f), err
}

// OnBranch reports whether the run's branch still stands where r, a delivered entry, was delivered. It does not when the person removed
// the branch or built on it since, or when the repository is gone. It starts no program; what cannot be read says nothing against it.
func OnBranch(r schema.DeliveredRepo, id string) bool {
	at, err := readRef(r.GitDir, "refs/heads/"+run.Branch(id))
	return at == r.Landed || err != nil && !errors.Is(err, fs.ErrNotExist)
}

// BranchGone reports whether the run's branch, which was there when r was delivered, is there no more. It starts no program; what
// cannot be read says nothing against the branch.
func BranchGone(r schema.DeliveredRepo, id string) bool {
	_, err := readRef(r.GitDir, "refs/heads/"+run.Branch(id))
	return errors.Is(err, fs.ErrNotExist)
}

// CheckCopy reads all that the run added to the copy of p, in the project and in each repository below it that the run landed in or
// made, and returns what cannot be read.
func CheckCopy(ctx context.Context, p runcopy.Place) error {
	own := filepath.Join(p.Dir, ".git")
	added := func(gitDir, start string) error {
		args := []string{"rev-list", "--quiet", "--objects", "--verify-objects", mainRef}
		if start != "" {
			args = append(args, "^"+start)
		}
		_, err := repo(gitDir).Run(ctx, args...)
		return err
	}
	if err := added(own, p.Copy.Start); err != nil {
		return err
	}
	names, err := runcopy.SubmoduleNames(ctx, own, mainRef)
	if err != nil {
		return err
	}
	for _, path := range slices.Sorted(maps.Keys(p.Copy.Leaves)) {
		gitDir, err := p.Copy.GitDirIn(p.Dir, path)
		if err == nil {
			err = added(gitDir, p.Copy.Leaves[path].Start)
		}
		if err != nil {
			return err
		}
	}
	for _, path := range slices.Sorted(maps.Keys(names)) {
		if _, ok := p.Copy.Leaves[path]; ok {
			continue
		}
		gitDir, err := runcopy.GitDirOf(own, names[path]) // of a repository that the run made
		if err == nil {
			err = added(gitDir, "")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// repo is the repository of gitDir with no working tree named.
func repo(gitDir string) git.Repo {
	return git.Repo{GitDir: gitDir, WorkTree: gitDir, Env: []string{"GIT_NO_LAZY_FETCH=1"}}
}

// ask is the output of a git command for which "no" is an exit code of its own: "" then.
func ask(ctx context.Context, gitDir string, args ...string) (string, error) {
	out, err := repo(gitDir).Run(ctx, args...)
	var exit *exec.ExitError
	if ctx.Err() == nil && errors.As(err, &exit) && exit.ExitCode() > 0 {
		return "", nil
	}
	return out, err
}

// resolve is the commit that ref names in the repository of gitDir, "" when it is not there.
func resolve(ctx context.Context, gitDir, ref string) (string, error) {
	return ask(ctx, gitDir, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
}

// commitOf is resolve for a ref that must be there.
func commitOf(ctx context.Context, gitDir, ref string) (string, error) {
	commit, err := resolve(ctx, gitDir, ref)
	if err == nil && commit == "" {
		err = fmt.Errorf("%s has no %s", gitDir, ref)
	}
	return commit, err
}

// addressIn is the address of the origin of the operator's repository of gitDir, "" when it has none or it cannot be
// read: no delivery fails for an address.
func addressIn(ctx context.Context, gitDir string) string {
	address, err := runcopy.OriginAddress(ctx, gitDir)
	if err != nil {
		return ""
	}
	return address
}
