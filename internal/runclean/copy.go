package runclean

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

// copyOf is the folder <work>/runs/<run id> that holds the copy that the run of ref works in, "" for a run in place; or
// why ref may be a run in a copy and is not certainly one of the work folder work. Every folder from runs/ down to the
// project's copy is a real one, and copy.json is the run's own. A copy that lies anywhere but in <folder>/runs/<run id>,
// as an experiment thaws one, holds a run in place (runcopy.FindRun). That shape is never taken for a run in place: when
// the work folder is not known, or is another one, it may be a copy whose work would lose its records.
func copyOf(work string, ref runindex.Ref) (root, reason string) {
	project := runindex.ProjectOf(ref.Dir)
	root = filepath.Dir(project)
	copies := filepath.Dir(root)
	if filepath.Base(root) != ref.Run || filepath.Base(copies) != "runs" {
		return "", ""
	}
	note := filepath.Join(root, runcopy.File)
	info, err := os.Lstat(note)
	const forget = "; --level forget removes its lines alone"
	switch {
	case work == "":
		return "", fmt.Sprintf("%s has the place of a copy that a run works in, and no config.yaml names the work folder, "+
			"so ygg cannot tell whether it is one: name the folder there%s", quote(root), forget)
	case !sameDir(filepath.Dir(copies), work):
		return "", fmt.Sprintf("%s has the place of a copy that a run works in, in another work folder than %s, which config.yaml names: "+
			"ygg removes a copy of its own work folder alone%s", quote(root), quote(work), forget)
	}
	if info, err := os.Lstat(project); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return "", fmt.Sprintf("%s is a symlink, and ygg made a folder: put the folder back%s", quote(project), forget)
	}
	for _, dir := range []string{copies, root, project} {
		if reason := realDir(dir); reason != "" {
			if strings.HasSuffix(reason, "is gone") {
				reason += forget + leftCopy
			}
			return "", reason
		}
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Sprintf("%s holds no %s, so it is not certain that it is the copy of run %s: look into it first, since it can hold work that is nowhere else%s",
			quote(root), runcopy.File, ref.Run, forget)
	case err != nil:
		return "", fmt.Sprintf("cannot read %s: %s", quote(note), quote(err.Error()))
	case info.Mode()&fs.ModeSymlink != 0:
		return "", symlink(note, note)
	}
	place, err := runcopy.FindRun(work, project, true, ref.Run)
	switch {
	case err != nil:
		return "", fmt.Sprintf("it is not certain that %s is the copy of run %s: %s%s", quote(root), ref.Run, quote(err.Error()), forget)
	case !place.InCopy() || filepath.Base(place.Dir) != filepath.Base(project):
		return "", fmt.Sprintf("it is not certain that %s is the copy of run %s: %s names another folder%s", quote(root), ref.Run, quote(note), forget)
	}
	return root, ""
}

// sameDir reports whether a and b are one folder.
func sameDir(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ia, ib)
}

// copyHolds is why the copy project cannot go whole with the run id, or "": something is mounted in it, something that ygg
// did not put there lies beside the project's copy, it holds another run or a bump, or, when
// busy is set, a ygg works in it or its runs lock cannot be read. Apply, which holds that lock itself, does not ask.
func copyHolds(project, id string, probe Probe, busy bool) string {
	root := filepath.Dir(project)
	if reason := mounted(root, probe); reason != "" {
		return reason
	}
	beside, err := os.ReadDir(root)
	if err != nil {
		return fmt.Sprintf("cannot read %s: %s", quote(root), quote(err.Error()))
	}
	for _, e := range beside {
		if e.Name() != filepath.Base(project) && e.Name() != runcopy.File && (e.Name() != runcopy.Making || !e.Type().IsRegular()) {
			return fmt.Sprintf("%s holds %s beside the project's copy and %s, and it would go too: move or remove it first", quote(root), quote(e.Name()), runcopy.File)
		}
	}
	runs := filepath.Dir(run.Dir(project, id))
	entries, err := os.ReadDir(runs)
	if err != nil {
		return fmt.Sprintf("cannot read %s: %s", quote(runs), quote(err.Error()))
	}
	for _, e := range entries {
		if e.Name() != id {
			return fmt.Sprintf("the copy %s holds %s beside the run %s, and would take it along: remove that first", quote(project), quote(e.Name()), id)
		}
	}
	deps := filepath.Join(project, ".factory", "deps")
	if entries, err := os.ReadDir(deps); err == nil && len(entries) > 0 {
		return fmt.Sprintf("the copy %s holds a bump in %s: finish or remove that first", quote(project), quote(deps))
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Sprintf("cannot read %s: %s", quote(deps), quote(err.Error()))
	}
	if !busy {
		return ""
	}
	switch held, known := probe.Busy(project); {
	case !known:
		return fmt.Sprintf("the runs lock of the copy %s cannot be read, so a run of it may be advancing", quote(project))
	case held:
		return fmt.Sprintf("a ygg process works in the copy %s: wait for it", quote(project))
	}
	return ""
}

// onlyCopy is why the copy of ref does not go without DiscardUnpushed, or "": all that it holds and nothing else does. notes is
// what goes with it all the same.
func onlyCopy(work string, ref runindex.Ref, probe Probe) (reason string, notes []string) {
	place, err := runcopy.At(work, ref.Dir)
	var found []string
	switch {
	case err != nil:
		found = []string{quote(err.Error())}
	case !place.InCopy():
		found = []string{"ygg cannot tell which copy it is"}
	default:
		lines, merged := probe.Only(place, ref.Run)
		for _, line := range lines {
			found = append(found, quote(line))
		}
		for _, line := range merged {
			notes = append(notes, quote(line))
		}
	}
	if len(found) == 0 {
		return "", notes
	}
	// The page knows a refused run in a copy by the words "works in a copy" (inCopy in graphserve/runpage/clean.js).
	return fmt.Sprintf("run %s works in a copy, %s, which holds what is nowhere else: %s. Keep what you want of it, then pass --discard-unpushed, "+
		"which lets all of it go; --level forget leaves the folder", ref.Run, quote(runcopy.Root(work, ref.Run)), strings.Join(found, "; ")), nil
}

// restOf removes what a killed delivery of run id left in the operator's git folder: ygg-<id>, and nothing else there. It
// follows no link. A git folder that is gone holds no rest.
func restOf(work string, d Decision, probe Probe) error {
	place, err := runcopy.At(work, d.Dir)
	if err != nil || !place.InCopy() {
		return err
	}
	gitDir, name := place.Copy.GitDir, "ygg-"+d.Run
	if is, err := runcopy.IsGitDir(gitDir); err != nil || !is {
		return nil //nolint:nilerr // what cannot be read there is left there
	}
	rest := filepath.Join(gitDir, name)
	if _, err := os.Lstat(rest); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if reason := mounted(rest, probe); reason != "" {
		return errors.New(reason)
	}
	r, err := os.OpenRoot(gitDir)
	if err != nil {
		return err
	}
	defer r.Close()
	if err := r.RemoveAll(name); err != nil {
		return removeError(rest, err)
	}
	return nil
}

// checkCopy is why the copy d goes with is not what the plan saw, or nil.
func checkCopy(d Decision, work string, probe Probe, busy bool) error {
	root, reason := copyOf(work, runindex.Ref{Run: d.Run, Dir: d.Dir})
	if reason == "" && root != d.Copy {
		reason = fmt.Sprintf("the folder of run %s is no longer what the plan saw", d.Run)
	}
	if reason == "" && root != "" {
		reason = copyHolds(d.Project, d.Run, probe, busy)
	}
	if reason != "" {
		return fmt.Errorf("%s: nothing removed", reason)
	}
	return nil
}

// removeCopy removes the copy at root, <work>/runs/<id>, with everything in it, through an os.Root of runs/ and one of
// each folder that it goes into, each a real folder: a link in it goes and is never followed. It goes in an order that
// lets the same command end a removal that stopped halfway: from the project's copy, name, first everything but
// .factory, then .factory but for the run's run.json, by which the run is found and its engine known, then run.json, and
// copy.json last.
func removeCopy(root, name, id string) error {
	copies, err := openRoot(filepath.Dir(root))
	if err != nil {
		return err
	}
	defer copies.Close()
	sub, err := openSub(copies, filepath.Dir(root), filepath.Base(root))
	if err != nil {
		return err
	}
	defer sub.Close()
	if err := emptyBut(sub, root, name, ".factory", "runs", id, "run.json"); err != nil {
		return fmt.Errorf("%w; then run the same command again, with --discard-unpushed: what is left of the copy cannot be judged any more", err)
	}
	if err := sub.RemoveAll(name); err != nil {
		return removeError(filepath.Join(root, name), err)
	}
	if err := copies.RemoveAll(filepath.Base(root)); err != nil {
		return removeError(root, err)
	}
	return nil
}

// emptyBut removes everything in the folder name of parent, whose path is at, but what way leads to: a name in that
// folder, then one in that, and so on. What the way leads through goes last, and must be real folders.
func emptyBut(parent *os.Root, at, name string, way ...string) error {
	r, err := openSub(parent, at, name)
	if err != nil {
		return err
	}
	defer r.Close()
	at = filepath.Join(at, name)
	f, err := r.Open(".")
	if err != nil {
		return err
	}
	names, err := f.Readdirnames(-1)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	for _, n := range names {
		if n == way[0] {
			continue
		}
		if err := r.RemoveAll(n); err != nil {
			return removeError(filepath.Join(at, n), err)
		}
	}
	if len(way) == 1 || !slices.Contains(names, way[0]) {
		return nil
	}
	return emptyBut(r, at, way[0], way[1:]...)
}
