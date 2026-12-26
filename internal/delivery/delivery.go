// This file puts the result of a finished run in a copy into the operator's repositories, as the branch
// ygg/<run-id> (change run-copy-and-single-repository, R13 to R16). No other ref, no index, no working tree and no
// FETCH_HEAD there changes. Every git command names the git folder that Odin chose, never what a .git file says.

package delivery

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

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
	if p.Copy.Run != s.ID || filepath.Base(p.Dir) != p.Copy.Name || runDir != run.Dir(p.Dir, s.ID) {
		return nil, fmt.Errorf("%s is not the folder of run %s in its copy", runDir, s.ID)
	}
	before, err := read(runDir, s.ID)
	if err != nil {
		return nil, err
	}
	d := &delivery{id: s.ID, copy: p.Copy, own: filepath.Join(p.Dir, ".git"), branch: "refs/heads/" + run.Branch(s.ID)}
	if info, err := os.Lstat(d.own); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder, and ygg made one", d.own)
	}
	if err := d.collect(ctx, before); err != nil {
		return nil, err
	}
	if err := d.write(runDir); err != nil {
		return nil, err
	}
	missing := "" // a created repository that is not delivered
	for _, e := range d.entries {
		if e.State == stateKept {
			continue
		}
		switch {
		case e.refused != "":
			e.Reason = e.refused
		case e.Kind == umbrella && missing != "":
			e.Reason = "the created repository " + missing + " is not delivered, and the branch would point at its commit"
		default:
			err := d.deliver(ctx, e)
			if ctx.Err() != nil {
				return nil, ctx.Err() // delivery.json says pending
			}
			if e.State, e.Reason = stateDelivered, ""; err != nil {
				e.State, e.Reason = statePending, text(err)
			}
		}
		if e.Created && e.State != stateDelivered {
			missing = e.Path
		}
		if err := d.write(runDir); err != nil {
			return nil, err
		}
	}
	return d.file(), nil
}

// Undelivered says whether a done run in a copy still has something to deliver, and why. It starts no program.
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
	// was given up after its land puts the leaf's main back, and the checkpoint with it, but not Landed.
	for _, path := range slices.Sorted(maps.Keys(s.Leaves)) {
		if l := s.Leaves[path]; l.Landed != "" && l.Checkpoint != l.Base && l.Checkpoint != at[path] {
			why = append(why, path+": the run landed more after its last delivery")
		}
	}
	return len(why) > 0, why
}

// delivery is one call of Deliver.
type delivery struct {
	id      string
	copy    *runcopy.Copy
	own     string // the git folder of the project's copy
	branch  string // the full name of the run's branch
	entries []*entry
}

// entry is one repository: what delivery.json says of it, and what the delivery needs besides.
type entry struct {
	schema.DeliveredRepo
	source  string // the git folder in the copy that holds the commit
	refused string // why it cannot be delivered at all
}

// collect fills in the entries, each pending or kept, in the order in which they are delivered: created repositories, leaves, the
// umbrella. before is the delivery.json of an earlier try, nil for none. It makes the umbrella's commit.
func (d *delivery) collect(ctx context.Context, before *schema.Delivery) error {
	earlier := map[string]schema.DeliveredRepo{}
	if before != nil {
		for _, r := range before.Repositories {
			earlier[r.Path] = r
		}
	}
	start, err := pins(ctx, d.own, d.copy.Start)
	if err != nil {
		return err
	}
	now, err := pins(ctx, d.own, mainRef)
	if err != nil {
		return err
	}
	names, badNames := runcopy.SubmoduleNames(ctx, d.own, mainRef)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var created []*entry
	for _, path := range slices.Sorted(maps.Keys(now)) {
		if start[path] != "" {
			continue
		}
		e, err := d.created(ctx, path, names[path], badNames, now[path], earlier[path])
		if err != nil {
			return err
		}
		created = append(created, e)
	}
	d.entries = slices.Clone(created)
	for _, path := range slices.Sorted(maps.Keys(d.copy.Leaves)) {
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
	return err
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

// leaf is the entry of a leaf of the start commit, nil when nothing landed in it.
func (d *delivery) leaf(ctx context.Context, path string, was schema.DeliveredRepo) (*entry, error) {
	l := d.copy.Leaves[path]
	source, err := runcopy.GitDirOf(d.own, l.Name)
	if err != nil {
		return nil, err
	}
	landed, err := commitOf(ctx, source, mainRef)
	if err != nil {
		return nil, err
	}
	if l.GitDir == "" {
		if landed == l.Start {
			return nil, nil
		}
		e := &entry{source: source, DeliveredRepo: schema.DeliveredRepo{Path: path, Kind: leaf, State: stateKept,
			Reason: "it is not checked out in the project, so its commit stays in the run's copy until it is pushed",
			Branch: run.Branch(d.id), Base: l.Start, Landed: landed, GitDir: source, Pushed: was.Pushed, PushedAt: was.PushedAt}}
		e.Address, err = runcopy.SubmoduleAddress(ctx, d.own, l.Name)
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
			Branch: run.Branch(d.id), Base: pin, Landed: pin, GitDir: d.copy.GitDir, Previous: was.Previous}}, nil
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
	e, err := d.entry(ctx, path, leaf, target, was)
	if err != nil {
		return nil, err
	}
	e.Created, e.source = true, source
	if e.Landed, err = commitOf(ctx, source, mainRef); err != nil {
		return nil, fmt.Errorf("the created repository %s: %w", path, err)
	}
	if e.Base, err = repo(source).Run(ctx, "rev-list", "--max-parents=0", "--first-parent", e.Landed); err != nil {
		return nil, err
	}
	if ours, err := d.isOurs(ctx, e); err != nil {
		return nil, err
	} else if ours {
		e.Address = addressIn(ctx, target)
	}
	return e, nil
}

// isOurs reports whether the git folder of the created repository e in the operator's project is one that this run made: its
// branch is at the commit to deliver, or where an earlier delivery left it.
func (d *delivery) isOurs(ctx context.Context, e *entry) (bool, error) {
	if ok, err := runcopy.IsGitDir(e.GitDir); !ok || err != nil {
		return false, nil //nolint:nilerr // what cannot be read is not known to be ours
	}
	at, err := resolve(ctx, e.GitDir, d.branch)
	return at != "" && (at == e.Landed || at == e.Previous), err
}

// deliver brings e's commit into the operator's repository and puts the run's branch there. An error leaves it pending.
func (d *delivery) deliver(ctx context.Context, e *entry) error {
	if ok, err := runcopy.IsGitDir(d.copy.GitDir); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("the project's git folder %s is not there any more", d.copy.GitDir)
	}
	if e.Created {
		if _, err := os.Lstat(e.GitDir); errors.Is(err, fs.ErrNotExist) {
			return d.make(ctx, e)
		} else if err != nil {
			return err
		}
		if ours, err := d.isOurs(ctx, e); err != nil {
			return err
		} else if !ours {
			return fmt.Errorf("%s is there already and is not of this run, or its branch %s was moved: it is left as it is", e.GitDir, e.Branch)
		}
	}
	if ok, err := runcopy.IsGitDir(e.GitDir); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("its repository %s is not there any more", e.GitDir)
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
	trees, err := to.Run(ctx, "worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	if slices.Contains(strings.Split(trees, "\n"), "branch "+d.branch) {
		return fmt.Errorf("the branch %s is checked out in a working tree of %s, so it is not moved: switch to another branch there", e.Branch, e.GitDir)
	}
	if err := runcopy.Fetch(ctx, e.source, e.Landed, e.GitDir); err != nil {
		return err
	}
	step("fetched " + e.Path)
	if err := d.setBranch(ctx, to, e.Landed, at); err != nil {
		return err
	}
	step("branch of " + e.Path)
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
	if err := runcopy.Fetch(ctx, e.source, e.Landed, aside); err != nil {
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

// write replaces delivery.json as a whole, on the disk when it returns.
func (d *delivery) write(runDir string) error {
	data, err := d.file().Encode()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(runDir, schema.DeliveryFile+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(runDir, schema.DeliveryFile)); err != nil {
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
	step("wrote " + schema.DeliveryFile)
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
	d, err := schema.ParseDelivery(file, data)
	if err == nil && d.Run != id {
		return nil, fmt.Errorf("%s is of run %s", file, d.Run)
	}
	return d, err
}

// text is err as a reason of delivery.json, which holds only UTF-8.
func text(err error) string { return strings.ToValidUTF8(err.Error(), "\uFFFD") }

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
