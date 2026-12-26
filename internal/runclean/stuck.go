package runclean

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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

// stuck is why the folder that goes with d would go in part only, or "": this user may not empty a folder in it, most
// often since a user of a container owns it, or may not take it out of the folder around it. It names the command that
// removes those folders, which reaches the files of a container's user, and what to do then. For a folder that holds the
// records of a run there is no command: without them the next try could not find the run.
func stuck(d Decision) string {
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
	found, err := stuckIn(root)
	if err != nil {
		return fmt.Sprintf("cannot read %s: %v", quote(root), err)
	}
	if len(found) == 0 {
		return ""
	}
	var words []string
	for _, p := range found {
		if strings.HasPrefix(d.Dir+"/", p+"/") || filepath.Dir(p) == filepath.Dir(d.Dir) {
			return cannotWrite(p, "what is in it")
		}
		if len(words) < stuckNamed {
			words = append(words, shellQuote(p))
		}
	}
	more := ""
	if n := len(found) - len(words); n > 0 {
		more = fmt.Sprintf(" (and %d more, which the next try names)", n)
	}
	return fmt.Sprintf("%s holds folders that ygg may not empty, as a container's user may own them: podman unshare rm -rf %s removes them%s; "+
		"then run the same command again", quote(root), strings.Join(words, " "), more)
}

func cannotWrite(dir, what string) string {
	return fmt.Sprintf("ygg may not write in %s, so it cannot remove %s: make that folder yours to read and write first, then run the same command again",
		quote(dir), quote(what))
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
