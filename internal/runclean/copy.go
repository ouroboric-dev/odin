package runclean

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

// copyOf is the folder <work>/runs/<run id> that holds the copy that the run of ref works in, "" for a run in place; or
// why ref may be a run in a copy and is not certainly one of the work folder work. Every folder from runs/ down to the
// project's copy is a real one, and copy.json is the run's own. A copy that lies anywhere but in <folder>/runs/<run id>,
// as an experiment thaws one, holds a run in place (runcopy.FindRun).
func copyOf(work string, ref runindex.Ref) (root, reason string) {
	project := runindex.ProjectOf(ref.Dir)
	root = filepath.Dir(project)
	copies := filepath.Dir(root)
	if filepath.Base(root) != ref.Run || filepath.Base(copies) != "runs" {
		return "", ""
	}
	note := filepath.Join(root, runcopy.File)
	info, err := os.Lstat(note)
	here := work != "" && sameDir(filepath.Dir(copies), work)
	if !here && errors.Is(err, fs.ErrNotExist) {
		return "", ""
	}
	const forget = "; --level forget removes its lines alone"
	if !here {
		return "", fmt.Sprintf("%s is a copy that a run works in, and not one of the work folder that config.yaml names: "+
			"ygg removes a copy of its own work folder alone%s", quote(root), forget)
	}
	for _, dir := range []string{copies, root, project} {
		if reason := realDir(dir); reason != "" {
			return "", reason
		}
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Sprintf("%s holds no %s, so it is not certain that it is the copy of run %s: look into it, and remove it by hand%s",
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

// copyHolds is why the copy project cannot go whole with the run id, or "": it holds another run or a bump, or, when
// busy is set, a ygg works in it or its runs lock cannot be read. Apply, which holds that lock itself, does not ask.
func copyHolds(project, id string, probe Probe, busy bool) string {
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

// onlyCopy is why the copy at root does not go without DiscardUnpushed: what it holds may be nowhere else, and ygg does
// not look yet (change run-copy-and-single-repository, T013).
func onlyCopy(id, root string) string {
	return fmt.Sprintf("run %s works in a copy, and all of %s goes with it: commits and files that are nowhere else too, which ygg cannot tell yet. "+
		"Push or copy what you want to keep, then pass --discard-unpushed; --level forget leaves the folder", id, quote(root))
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
// root, each a real folder: a link in it goes and is never followed. The project's copy, name, goes first and copy.json
// last, so that what a failure leaves still says what it is.
func removeCopy(root, name string) error {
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
	if err := isRealDir(sub, filepath.Join(root, name), name); err != nil {
		return err
	}
	if err := sub.RemoveAll(name); err != nil {
		return removeError(filepath.Join(root, name), err)
	}
	if err := copies.RemoveAll(filepath.Base(root)); err != nil {
		return removeError(root, err)
	}
	return nil
}
