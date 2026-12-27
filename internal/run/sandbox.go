package run

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/engineenv"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/snapshot"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// NewSandbox builds the sandbox driver of a run. dir is where it keeps its configuration, inside
// the run's own directory. Tests replace it with a fake.
type NewSandbox func(s *SandboxSetup, dir string) (gungnir.Sandbox, error)

// defaultSandbox is the devcontainer driver on the engine factory.yaml names.
func defaultSandbox(s *SandboxSetup, dir string) (gungnir.Sandbox, error) {
	return engineenv.NewDriver(s.Engine, s.Config, dir, engineenv.OperatorWork())
}

// openSandbox gives the run its driver, when its config has a sandbox section.
func (r *Run) openSandbox(open NewSandbox) error {
	if r.Setup.Sandbox == nil {
		return nil
	}
	if open == nil {
		open = defaultSandbox
	}
	var err error
	r.Sandbox, err = open(r.Setup.Sandbox, filepath.Join(r.Dir, "sandbox"))
	return err
}

// Runner returns what runs commands in repo's sandbox, starting the sandbox the first time. It
// returns nil when the run has no sandbox, or repo is an umbrella: Odin's own generators run on the
// host. A sandbox is started once per run and leaf, and Advance stops it again when it leaves.
func (r *Run) Runner(ctx context.Context, repo string) (gungnir.Runner, error) {
	if r.Sandbox == nil || !r.Setup.isLeaf(repo) {
		return nil, nil
	}
	if env, ok := r.State.Sandboxes[repo]; ok {
		return gungnir.Bind(r.Sandbox, env), nil
	}
	nodes, err := tree.Resolve(ctx, r.Setup.Root, filepath.Join(r.Setup.ProjectPath, repo))
	if err != nil {
		return nil, err
	}
	parent, leaf := nodes[len(nodes)-2], nodes[len(nodes)-1]
	stack, egress, services, err := r.Setup.SandboxFor(repo)
	if err != nil {
		return nil, err
	}
	gw, err := r.sessionGateway(ctx, egress, services)
	if err != nil {
		return nil, err
	}
	env, err := r.Sandbox.Up(ctx, gungnir.SandboxSpec{Run: r.State.ID, Name: repo, Parent: parent.Dir, Leaf: leaf.Dir,
		GitDir: leaf.GitDir, Egress: egress, Stack: stack, Services: services, Models: r.Setup.Sandbox.Models, Gateway: gw})
	if err != nil {
		return nil, err
	}
	if r.State.Sandboxes == nil {
		r.State.Sandboxes = map[string]gungnir.Env{}
	}
	// Recorded before anything runs in it: a ygg that dies from here on leaves a container the next
	// resume, and doctor, can find and stop.
	r.State.Sandboxes[repo] = env
	if err := r.Log(gungnir.Event{Name: gungnir.EventSandboxUp, Note: fmt.Sprintf("%s: container %.12s", repo, env.Container)}); err != nil {
		return nil, err
	}
	if err := r.Save(); err != nil {
		return nil, err
	}
	return gungnir.Bind(r.Sandbox, env), nil
}

// ReviewRunner returns what runs commands in the sandbox of reviewer, a loop's reviewer, on repo's leaf, starting the
// sandbox the first time (change reviewers-side-by-side). Each reviewer has its own, so the reviewers of an attempt
// can run side by side: a command in a sandbox empties its HOME first and kills what is left after it, which would
// end another session in the same one. The sandbox mounts the leaf read-only, starts on the factory layer with no
// stack and no service, and opens only the model APIs of the run's roles, as a scratch sandbox does. It returns nil
// when the run has no sandbox, or repo is an umbrella, as Runner does. It is recorded under review/<repo>/<reviewer>,
// so that Advance, a resume and doctor stop it like a leaf's. wait, when set, runs the sandbox's start: the engine lets
// go of the lock of the reviewers that run side by side there, and starts their sandboxes one after another (B-369).
func (r *Run) ReviewRunner(ctx context.Context, repo, reviewer string, wait func(func())) (gungnir.Runner, error) {
	if r.Sandbox == nil || !r.Setup.isLeaf(repo) {
		return nil, nil
	}
	key := ReviewSandbox(repo, reviewer)
	if env, ok := r.State.Sandboxes[key]; ok {
		return gungnir.Bind(r.Sandbox, env), nil
	}
	nodes, err := tree.Resolve(ctx, r.Setup.Root, filepath.Join(r.Setup.ProjectPath, repo))
	if err != nil {
		return nil, err
	}
	parent, leaf := nodes[len(nodes)-2], nodes[len(nodes)-1]
	spec := gungnir.SandboxSpec{Run: r.State.ID, Name: key, Parent: parent.Dir, Leaf: leaf.Dir, GitDir: leaf.GitDir,
		ReadOnly: true, Egress: r.Setup.Sandbox.Hosts, Models: r.Setup.Sandbox.Models}
	if spec.Gateway, err = r.sessionGateway(ctx, spec.Egress, nil); err != nil {
		return nil, err
	}
	var env gungnir.Env
	up := func() { env, err = r.Sandbox.Up(ctx, spec) }
	if wait == nil {
		up()
	} else {
		wait(up)
	}
	if err != nil {
		return nil, err
	}
	if r.State.Sandboxes == nil {
		r.State.Sandboxes = map[string]gungnir.Env{}
	}
	r.State.Sandboxes[key] = env
	if err := r.Log(gungnir.Event{Name: gungnir.EventSandboxUp, Note: fmt.Sprintf("%s: container %.12s", key, env.Container)}); err != nil {
		return nil, err
	}
	if err := r.Save(); err != nil {
		return nil, err
	}
	return gungnir.Bind(r.Sandbox, env), nil
}

// SandboxNotStarted begins the reason of a node whose sandbox did not start, so that no session ran in it. ygg run push reads it in the ledger.
const SandboxNotStarted = "the sandbox didn't start: "

// ReviewSandbox is the name a reviewer's sandbox on repo's leaf is recorded under (ReviewRunner).
func ReviewSandbox(repo, reviewer string) string { return "review/" + repo + "/" + reviewer }

// ScratchDir is the workspace of a scratch agent node: a folder of the run, beside the leaves and apart
// from them (spec §3.3 rule 1).
func (r *Run) ScratchDir(node string) string { return filepath.Join(r.Dir, "scratch", node) }

// ScratchRunner returns what runs commands in the sandbox of node's scratch workspace, starting it the
// first time. It returns nil when the run has no sandbox: a scripted-only run works on the host. The
// sandbox holds the workspace and nothing else: a workspace that is not there yet is made, empty. It has no stack,
// so it starts on the factory layer, and its only egress is the model APIs of the run's roles. It is recorded under
// the node's scratch name so that Advance, a resume and doctor stop it like a leaf's.
func (r *Run) ScratchRunner(ctx context.Context, node string) (gungnir.Runner, error) {
	if r.Sandbox == nil {
		return nil, nil
	}
	key := "scratch/" + node
	if env, ok := r.State.Sandboxes[key]; ok {
		return gungnir.Bind(r.Sandbox, env), nil
	}
	dir := r.ScratchDir(node)
	// The sandbox mounts it, so it is there before the sandbox. A session's is; a fanout's is not, whose sessions
	// work in the folders of their items, and whose documents are scanned in this one (the publish).
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	gw, err := r.sessionGateway(ctx, r.Setup.Sandbox.Hosts, nil)
	if err != nil {
		return nil, err
	}
	env, err := r.Sandbox.Up(ctx, gungnir.SandboxSpec{Run: r.State.ID, Name: key, Parent: r.Dir, Leaf: dir, Scratch: true,
		Egress: r.Setup.Sandbox.Hosts, Models: r.Setup.Sandbox.Models, Gateway: gw})
	if err != nil {
		return nil, err
	}
	if r.State.Sandboxes == nil {
		r.State.Sandboxes = map[string]gungnir.Env{}
	}
	r.State.Sandboxes[key] = env
	if err := r.Log(gungnir.Event{Name: gungnir.EventSandboxUp, Note: fmt.Sprintf("%s: container %.12s", key, env.Container)}); err != nil {
		return nil, err
	}
	if err := r.Save(); err != nil {
		return nil, err
	}
	return gungnir.Bind(r.Sandbox, env), nil
}

// SnapshotRunner returns what runs commands in the sandbox that holds a snapshot of the project, for the
// acceptance checks of realm rl for node: the committed files of the project, of each umbrella below it and of each leaf, at the commits
// they are on, or at the commits revs names for a leaf (by its path), in a plain folder of the run. The
// snapshot is made again every time, since the work it holds changes between attempts; the sandbox
// is started the first time, on rl's acceptance stack with the services of every leaf's realm, and is recorded under its own name (snapshot/<node>/<realm>)
// so that Advance, a resume and doctor stop it like a leaf's (change realm-content).
func (r *Run) SnapshotRunner(ctx context.Context, node string, rl *realm.Realm, revs map[string]string) (gungnir.Runner, error) {
	return r.snapshotRunner(ctx, SnapshotKey(node, rl, ""), rl, wholeTree, revs, true)
}

// SnapshotKey is the name of the snapshot sandbox of realm rl for node, and with its slashes the path of its folder in the
// run: snapshot/<node>/<realm>, or snapshot/<node>/sites/<leaf> for the check of one website of several, beside the first and
// never in it: the scenarios check has that one. The engine's names hold the key, so it is short.
func SnapshotKey(node string, rl *realm.Realm, leaf string) string {
	if leaf == "" {
		return path.Join("snapshot", node, rl.Name)
	}
	return path.Join("snapshot", node, "sites", filepath.ToSlash(leaf))
}

// MoveRunner is SnapshotRunner for the check at the move of the leaf at repo: the snapshot holds the umbrella that lists the
// leaf, at its top, with its direct leaves alone, and the sandbox has the services of those. A project that the umbrella lists
// is an empty folder. With website, a leaf there, only the check of that one uses the snapshot and the sandbox.
func (r *Run) MoveRunner(ctx context.Context, node string, rl *realm.Realm, repo, website string, revs map[string]string) (gungnir.Runner, error) {
	return r.snapshotRunner(ctx, SnapshotKey(node, rl, website), rl, r.Setup.productOf(repo), revs, true)
}

// WebsiteRunner is SnapshotRunner with a snapshot and a sandbox that only the check of the website leaf uses.
func (r *Run) WebsiteRunner(ctx context.Context, node string, rl *realm.Realm, leaf string, revs map[string]string) (gungnir.Runner, error) {
	return r.snapshotRunner(ctx, SnapshotKey(node, rl, leaf), rl, wholeTree, revs, true)
}

// snapshotRunner is SnapshotRunner; withServices false starts the sandbox with no service, for a snapshot
// whose commands run no part of the product (the release's build).
func (r *Run) snapshotRunner(ctx context.Context, key string, rl *realm.Realm, p part, revs map[string]string, withServices bool) (gungnir.Runner, error) {
	if r.Sandbox == nil {
		return nil, nil
	}
	dir := filepath.Join(r.Dir, filepath.FromSlash(key))
	sources, err := r.snapshotSources(ctx, p, revs)
	if err != nil {
		return nil, &SnapshotError{err}
	}
	if err := snapshot.Export(ctx, dir, sources); err != nil {
		return nil, &SnapshotError{err}
	}
	if env, ok := r.State.Sandboxes[key]; ok {
		return gungnir.Bind(r.Sandbox, env), nil
	}
	stack, egress, services, err := r.Setup.snapshotSandbox(rl, p)
	if err != nil {
		return nil, err
	}
	if !withServices {
		services = nil
	}
	env, err := r.Sandbox.Up(ctx, gungnir.SandboxSpec{Run: r.State.ID, Name: key, Parent: r.Dir, Leaf: dir, Scratch: true,
		Egress: egress, Stack: stack, Services: services})
	if err != nil {
		return nil, err
	}
	if r.State.Sandboxes == nil {
		r.State.Sandboxes = map[string]gungnir.Env{}
	}
	r.State.Sandboxes[key] = env
	if err := r.Log(gungnir.Event{Name: gungnir.EventSandboxUp, Note: fmt.Sprintf("%s: container %.12s", key, env.Container)}); err != nil {
		return nil, err
	}
	if err := r.Save(); err != nil {
		return nil, err
	}
	return gungnir.Bind(r.Sandbox, env), nil
}

// SnapshotError is a snapshot that could not be made: a failure of the node, not of the sandbox.
type SnapshotError struct{ Err error }

func (e *SnapshotError) Error() string {
	return "the snapshot of the project could not be made: " + e.Err.Error()
}
func (e *SnapshotError) Unwrap() error { return e.Err }

// snapshotSources are the repos a snapshot of the part p is made of: its umbrellas, the outer one first, then each of its leaves.
// An umbrella is taken at the commit revs names for its path, and otherwise at its HEAD, where the run moves its pointers.
// A leaf is taken at the commit revs names for its path, and otherwise at the commit its parent umbrella
// records for it (the gitlink at the umbrella's HEAD), never at whatever its working copy is on. A leaf that
// is not checked out, with no record of it in its umbrella, or without the recorded commit, is an error
// that names it: a snapshot that lacks a leaf, or holds another commit of it, would pass checks that
// should fail (B-048 M-1).
func (r *Run) snapshotSources(ctx context.Context, p part, revs map[string]string) ([]snapshot.Source, error) {
	var sources []snapshot.Source
	for _, u := range r.Setup.umbrellas() {
		if p.in(u.at) {
			rel := "."
			if p.whole && u.at != "" {
				rel = u.at
			}
			sources = append(sources, snapshot.Source{Rel: rel, Repo: git.Repo{GitDir: u.node.GitDir, WorkTree: u.node.Dir}, Rev: revs[u.at], Umbrella: true})
		}
	}
	byPath := map[string]tree.Node{}
	if err := tree.Walk(ctx, r.Setup.Root, func(n tree.Node) error { byPath[n.Path] = n; return nil }); err != nil {
		return nil, err
	}
	for _, path := range r.Setup.leavesOf(p) {
		repo, rev, err := r.leafAt(ctx, byPath, path, revs[path])
		if err != nil {
			return nil, err
		}
		sources = append(sources, snapshot.Source{Rel: p.from(path), Repo: repo, Rev: rev})
	}
	return sources, nil
}

// leafAt is the repo of the leaf at path, a path from the project, and the commit rev, or, when rev is empty, the
// commit its parent umbrella records for it. byPath holds the nodes of the tree by their path from the root.
func (r *Run) leafAt(ctx context.Context, byPath map[string]tree.Node, path, rev string) (git.Repo, string, error) {
	full := filepath.Join(r.Setup.ProjectPath, path)
	n, ok := byPath[full]
	if !ok || !n.Present {
		return git.Repo{}, "", fmt.Errorf("the leaf %s is not checked out", path)
	}
	parent := byPath[""]
	for d := filepath.Dir(full); d != "."; d = filepath.Dir(d) {
		if u, ok := byPath[d]; ok {
			parent = u
			break
		}
	}
	repo := git.Repo{GitDir: n.GitDir, WorkTree: n.Dir}
	if rev == "" {
		rel, err := filepath.Rel(parent.Path, full)
		if err != nil {
			return git.Repo{}, "", err
		}
		if rev, err = recordedCommit(ctx, git.Repo{GitDir: parent.GitDir, WorkTree: parent.Dir}, filepath.ToSlash(rel)); err != nil {
			return git.Repo{}, "", fmt.Errorf("the leaf %s: %w", path, err)
		}
	}
	if _, err := repo.Run(ctx, "cat-file", "-e", rev+"^{commit}"); err != nil {
		return git.Repo{}, "", fmt.Errorf("the leaf %s does not have the commit %s", path, rev)
	}
	return repo, rev, nil
}

// NoRecordedFile is why RecordedFile has no file to give: the leaf is not checked out or its umbrella records no
// commit of it, or the file is not a regular file of that commit, or it is over the bound.
type NoRecordedFile struct{ Reason string }

func (e *NoRecordedFile) Error() string { return e.Reason }

// RecordedFile reads file, a path in the leaf at leaf (a path from the project), at the commit the leaf's umbrella
// records for it: the commit a snapshot of the project, and so the acceptance run of a pointer move, takes it at
// (snapshotSources), never its working copy or the run's branch. It returns the bytes and the commit. A file it cannot
// give is a *NoRecordedFile that says why: a link, a folder or a file over limit bytes is not given.
func (r *Run) RecordedFile(ctx context.Context, leaf, file string, limit int64) ([]byte, string, error) {
	byPath := map[string]tree.Node{}
	if err := tree.Walk(ctx, r.Setup.Root, func(n tree.Node) error { byPath[n.Path] = n; return nil }); err != nil {
		return nil, "", err
	}
	repo, rev, err := r.leafAt(ctx, byPath, leaf, "")
	if err != nil {
		return nil, "", &NoRecordedFile{err.Error()}
	}
	out, err := repo.Run(ctx, "ls-tree", "--full-tree", rev, "--", file)
	if err != nil {
		return nil, "", err
	}
	f := strings.Fields(strings.SplitN(out, "\t", 2)[0])
	switch {
	case out == "":
		return nil, rev, &NoRecordedFile{fmt.Sprintf("the leaf %s has no %s at the commit %.12s that the project records for it", leaf, file, rev)}
	case len(f) != 3 || f[1] != "blob" || (f[0] != "100644" && f[0] != "100755"):
		return nil, rev, &NoRecordedFile{fmt.Sprintf("%s of the leaf %s is not a regular file at the commit %.12s that the project records for it", file, leaf, rev)}
	}
	size, err := repo.Run(ctx, "cat-file", "-s", f[2])
	if err != nil {
		return nil, "", err
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(size), 10, 64); err != nil || n > limit {
		return nil, rev, &NoRecordedFile{fmt.Sprintf("%s of the leaf %s is over %d bytes at the commit %.12s", file, leaf, limit, rev)}
	}
	data, err := repo.Output(ctx, "cat-file", "blob", f[2])
	if err != nil {
		return nil, "", err
	}
	return data, rev, nil
}

// recordedCommit is the commit the umbrella repo records for its child at rel: the gitlink in its HEAD.
func recordedCommit(ctx context.Context, umbrella git.Repo, rel string) (string, error) {
	out, err := umbrella.Run(ctx, "ls-tree", "HEAD", "--", rel)
	if err != nil {
		return "", err
	}
	f := strings.Fields(strings.SplitN(out, "\t", 2)[0])
	if len(f) != 3 || f[0] != "160000" {
		return "", fmt.Errorf("its umbrella records no commit for %s", rel)
	}
	return f[2], nil
}

// DownSandboxes stops every sandbox this process or an earlier one started for the run, and clears
// the record of each one it stopped. A sandbox that won't stop stays recorded, for doctor. One that left only a volume
// is stopped: that is a warning (Warn).
func (r *Run) DownSandboxes(ctx context.Context) error {
	if r.Sandbox == nil || len(r.State.Sandboxes) == 0 {
		return nil
	}
	var errs []error
	for _, repo := range slices.Sorted(maps.Keys(r.State.Sandboxes)) {
		errs = append(errs, r.downSandbox(ctx, repo))
	}
	if err := r.Save(); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// DownSandbox stops the sandbox recorded under key, such as a loop's snapshot (snapshot/<node>/<realm>), and clears
// its record, as DownSandboxes does for each. A key with no sandbox recorded is nothing to do.
func (r *Run) DownSandbox(ctx context.Context, key string) error {
	if _, ok := r.State.Sandboxes[key]; r.Sandbox == nil || !ok {
		return nil
	}
	return errors.Join(r.downSandbox(ctx, key), r.Save())
}

// RemoveSnapshot removes the folder of the snapshot sandbox key (SnapshotKey), which must be stopped. The next one of that
// key is made anew. A folder that can't be removed is an error, since the next snapshot would not fit in it either.
func (r *Run) RemoveSnapshot(key string) error {
	if err := os.RemoveAll(filepath.Join(r.Dir, filepath.FromSlash(key))); err != nil {
		return fmt.Errorf("removing %s, whose check passed: %w", key, err)
	}
	return nil
}

// downSandbox stops the sandbox recorded under key and logs it; one that won't stop stays recorded, for doctor.
func (r *Run) downSandbox(ctx context.Context, key string) error {
	if err := r.Sandbox.Down(ctx, r.State.Sandboxes[key]); sandbox.OnlyVolumesLeft(err) {
		r.Warn = append(r.Warn, VolumeWarning(key, err))
	} else if err != nil {
		return fmt.Errorf("stopping the sandbox of %s: %w", key, err)
	}
	delete(r.State.Sandboxes, key)
	return r.Log(gungnir.Event{Name: gungnir.EventSandboxDown, Note: key})
}

// VolumeWarning says, on one line and with the next step, that the sandbox of name is stopped and that err, for which
// sandbox.OnlyVolumesLeft is true, is all that is left of it.
func VolumeWarning(name string, err error) string {
	return fmt.Sprintf("the sandbox of %s is stopped, but it may have left a volume, which nothing uses: %s; podman volume rm removes one by its name", name, oneLine(err))
}

// RenderDir is the folder the render sandbox of fanout node fanout holds: a folder of the run, which only Odin
// writes (the prototype pages of one screen and the rules), made new for each drawing.
func (r *Run) RenderDir(fanout string) string { return filepath.Join(r.Dir, "render", fanout) }

// RenderRunner returns what runs commands in the sandbox that draws the prototype pages of fanout node fanout, on
// the stack of the UI realm rl, starting it the first time (change ui-design-quality, the measured check). It
// returns nil when the run has no sandbox. The command it runs is the realm's, and the pages it opens are a
// session's markup, so the sandbox is given the least there is: the run's render folder and nothing else of the
// run, no git dir, no host to reach, no model API, no model server and no service. A realm with no stack has no
// pinned browser, and no sandbox starts for it. It is recorded under its own name (render/<fanout>/<realm>) so that
// Advance, a resume and doctor stop it like a leaf's.
func (r *Run) RenderRunner(ctx context.Context, fanout string, rl *realm.Realm) (gungnir.Runner, error) {
	if r.Sandbox == nil {
		return nil, nil
	}
	key, dir := "render/"+fanout+"/"+rl.Name, r.RenderDir(fanout)
	if env, ok := r.State.Sandboxes[key]; ok {
		return gungnir.Bind(r.Sandbox, env), nil
	}
	if rl.Stack == "" {
		return nil, fmt.Errorf("the realm %s names no sandbox stack in its pack.yaml, so there is no image to draw prototype pages on", rl.Name)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil { // the sandbox mounts it, so it is there before the sandbox
		return nil, err
	}
	env, err := r.Sandbox.Up(ctx, gungnir.SandboxSpec{Run: r.State.ID, Name: key, Parent: r.Dir, Leaf: dir, Scratch: true, Stack: rl.Stack})
	if err != nil {
		return nil, err
	}
	if r.State.Sandboxes == nil {
		r.State.Sandboxes = map[string]gungnir.Env{}
	}
	r.State.Sandboxes[key] = env
	if err := r.Log(gungnir.Event{Name: gungnir.EventSandboxUp, Note: fmt.Sprintf("%s: container %.12s", key, env.Container)}); err != nil {
		return nil, err
	}
	if err := r.Save(); err != nil {
		return nil, err
	}
	return gungnir.Bind(r.Sandbox, env), nil
}
