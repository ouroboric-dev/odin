package runclean

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// stuckNamed is the most folders that one refusal names.
const stuckNamed = 20

// goes is the folder that goes with d: the copy, the clone or the run's folder.
func (d Decision) goes() string {
	switch {
	case d.Copy != "":
		return d.Copy
	case d.Level == Clone:
		return d.Project
	}
	return d.Dir
}

// containersLeft lists the containers of the runs that going names, whoever holds the run.
type containersLeft func(project string, going func(id string) bool) ([]string, error)

// advice is what it takes to say how a person removes what ygg may not.
type advice struct {
	left         containersLeft // nil when ygg does not look
	work, config string
}

// again is how a refusal ends once a person did what it says.
const again = "; then run the same command again"

// stuck is why the folder that goes with d would go in part only, or "": this user may not empty a folder in it, most
// often since a user of a container owns it, or may not take it out of the folder around it.
func (a advice) stuck(d Decision) string {
	root := d.goes()
	around := filepath.Dir(root)
	if !mayTakeFrom(around, root) {
		return cannotWrite(around, root)
	}
	if d.Level == Clone {
		if _, all := workGoes(around); all && !mayTakeFrom(filepath.Dir(around), around) {
			return cannotWrite(filepath.Dir(around), around)
		}
	}
	return a.folders(d, root, again)
}

// folders names the folders at or under root that this user may not empty, or is "". It gives the command that removes them, which
// reaches the files of a container's user, and ends with then. There is no command for a folder that holds the records of
// a run, without which the next try could not find the run; for one whose path cannot be copied from a line of text; and
// for any while a container of the run may be there. A folder outside .factory/ that ygg could not look into is said to be one.
func (a advice) folders(d Decision, root, then string) string {
	found, err := stuckIn(root)
	if err != nil {
		return fmt.Sprintf("cannot read %s: %s", quote(root), quote(err.Error()))
	}
	if len(found) == 0 {
		return ""
	}
	for _, p := range found {
		if strings.HasPrefix(d.Dir+"/", p+"/") || filepath.Dir(p) == filepath.Dir(d.Dir) {
			return cannotWrite(p, "what is in it")
		}
	}
	more := ""
	if n := len(found) - stuckNamed; n > 0 {
		found, more = found[:stuckNamed], fmt.Sprintf(" (the next try names %d more)", n)
	}
	text := fmt.Sprintf("%s holds folders that ygg may not empty, as a container's user may own them%s", quote(root), more)
	if wait := a.containers(d); wait != "" {
		return fmt.Sprintf("%s: %s. %s", text, quoted(found), wait)
	}
	var commands, byHand, look, dark []string
	for _, p := range found {
		if shell.Copyable(p) {
			commands = append(commands, p)
		} else {
			byHand = append(byHand, p)
		}
		if strings.HasPrefix(p, filepath.Join(d.Project, ".factory")+"/") {
			continue
		}
		for _, u := range unlisted(p) {
			if shell.Copyable(u) {
				look = append(look, u)
			} else {
				dark = append(dark, u)
			}
		}
	}
	const hidden = "which can hold work that is nowhere else"
	dark, moreDark := first(dark)
	look, moreLook := first(look)
	if len(dark) > 0 {
		text += fmt.Sprintf(". ygg could not look into %s%s, %s: look there before you remove anything", quoted(dark), moreDark, hidden)
	}
	if len(look) > 0 {
		text += fmt.Sprintf(". ygg could not look into every folder, %s. Look there before you remove anything: %s lists them%s",
			hidden, shell.Line(append([]string{"podman", "unshare", "ls", "-la"}, look...)...), moreLook)
	}
	if len(byHand) > 0 {
		text += fmt.Sprintf(". A command cannot show the name of %s: remove it by hand", quoted(byHand))
	}
	if len(commands) > 0 {
		text += ". This removes them: " + shell.Line(append([]string{"podman", "unshare", "rm", "-rf"}, commands...)...)
	}
	return text + then
}

// containers says what to do before a person removes a folder of d, or is "" when no container of its runs is there: one
// that is there can still write in the folder.
func (a advice) containers(d Decision) string {
	what := "ygg did not look whether a container of the run is still there"
	if a.left != nil {
		names, err := a.left(d.Project, func(id string) bool {
			if id == d.Run || d.Level != Clone {
				return id == d.Run
			}
			_, err := os.Lstat(run.Dir(d.Project, id))
			return run.ValidID(id) && err == nil
		})
		switch {
		case err != nil:
			what = "ygg cannot tell whether a container of the run is still there: " + quote(err.Error())
		case len(names) == 0:
			return ""
		default:
			what = "Containers of the run are still there: " + quoted(names)
		}
	}
	project, config := d.Project, cmp.Or(a.config, "<factory.yaml>")
	if d.Copy != "" {
		if place, err := runcopy.At(a.work, d.Dir); err == nil {
			project = place.Project
		}
	}
	first, level := "stop them first with ygg run clean", []string(nil)
	if shell.Copyable(project) && shell.Copyable(config) {
		first = "stop them first: " + shell.Line("ygg", "run", "clean", "--project", project, "--config", config, "--apply")
	}
	if d.Level == Clone {
		level = []string{"--level", "clone"}
	}
	return fmt.Sprintf("%s. Before you remove a folder, %s; then %s says how to remove the folders", what, first, run.Command("", "run rm", d.Run, level...))
}

// first is the paths that a message names, and what it says of the others.
func first(paths []string) (named []string, more string) {
	if n := len(paths) - stuckNamed; n > 0 {
		return paths[:stuckNamed], fmt.Sprintf(" (and %d more)", n)
	}
	return paths, ""
}

// quoted is the paths as a list for a person.
func quoted(paths []string) string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, quote(p))
	}
	return strings.Join(out, ", ")
}

// unlisted is the topmost folders at or under dir that this user may not list.
func unlisted(dir string) (out []string) {
	_ = filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
		if err == nil || errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		out = append(out, p)
		return filepath.SkipDir
	})
	return out
}

func cannotWrite(dir, what string) string {
	return fmt.Sprintf("ygg may not write in %s, so it cannot remove %s: make that folder yours to read and write first, then run the same command again",
		quote(dir), quote(what))
}

// notRemoved is the error of a path that did not go.
type notRemoved struct {
	path string
	err  error
}

func (e *notRemoved) Error() string {
	return fmt.Sprintf("remove %s: %s", quote(e.path), quote(e.err.Error()))
}
func (e *notRemoved) Unwrap() error { return e.err }

// halfway is err, which stopped the removal of d, with what a person can do.
func (a advice) halfway(d Decision, err error) error {
	then := again
	if d.Copy != "" {
		then += ", with --discard-unpushed: what is left of the copy cannot be judged any more"
	}
	var at *notRemoved
	if errors.As(err, &at) && errors.Is(err, fs.ErrPermission) {
		if way := a.folders(d, at.path, then); way != "" {
			return fmt.Errorf("%w. %s", err, way)
		}
	}
	if d.Copy != "" {
		return fmt.Errorf("%w%s", err, then)
	}
	return err
}

// stuckIn is the topmost folders at or under root that this user may not empty. It follows no link. A folder with
// nothing in it goes whoever owns it; one that cannot be listed may hold something.
func stuckIn(root string) (found []string, err error) {
	err = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
		switch {
		case errors.Is(err, fs.ErrNotExist): // it went meanwhile
			return nil
		case e == nil:
			return err
		case !e.IsDir():
			return err
		}
		if err == nil && mayEmpty(p) {
			return nil
		}
		if err != nil && !errors.Is(err, fs.ErrPermission) {
			return err
		}
		found = append(found, p)
		return filepath.SkipDir
	})
	return found, err
}

// mayEmpty reports whether this user may remove each name in dir.
func mayEmpty(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	if len(entries) == 0 {
		return true
	}
	if !mayWrite(dir) {
		return false
	}
	if !heldByOwners(dir) {
		return true
	}
	for _, e := range entries {
		if !mine(filepath.Join(dir, e.Name())) {
			return false
		}
	}
	return true
}

// mayTakeFrom reports whether this user may remove the name path from its folder dir.
func mayTakeFrom(dir, path string) bool {
	return mayWrite(dir) && (!heldByOwners(dir) || mine(path))
}

// mayWrite reports whether the kernel lets this user list, enter and change dir.
func mayWrite(dir string) bool {
	const read, write, enter = 4, 2, 1 // R_OK, W_OK and X_OK of access(2)
	return syscall.Access(dir, read|write|enter) == nil
}

// heldByOwners reports whether dir has the sticky bit and is another user's: then each name in it goes only for its owner.
func heldByOwners(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && info.Mode()&fs.ModeSticky != 0 && !mine(dir)
}

// mine reports whether this user owns path itself, not what a link there leads to, or is root.
func mine(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && (os.Geteuid() == 0 || int64(st.Uid) == int64(os.Geteuid()))
}
