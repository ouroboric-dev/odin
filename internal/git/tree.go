package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os/exec"
	"strconv"
	"strings"
)

// A repo Odin reads but does not write the .git/config of (a realm, a process library) may make itself a partial
// clone, and git then fetches an object it lacks by running the config's remote command: remote.<name>.uploadpack,
// core.sshCommand, an ext:: or fd:: URL. A reading never fetches. Three layers enforce it on every call of a Foreign:
//
//  1. OpenForeign refuses a repo whose config sets extensions.partialClone, a promisor remote or a remote with a
//     partialclonefilter (which makes it one), naming the key, before anything else is asked of it;
//  2. every call runs with NoFetchEnv: GIT_ALLOW_PROTOCOL=_, an allow-list that overrides every protocol.<name>.allow
//     of the config (so no helper the repo names can be re-enabled), and GIT_NO_LAZY_FETCH=1 (upstream from git 2.45;
//     some distributions backport it);
//  3. NoFetchArgs' -c flags, which cover a git that ignores the variable and name the common transports; the last -c
//     wins over safe's.
//
// A missing object is then an error, or "missing" from cat-file --batch-check.

// NoTransport is an allow-list that names no transport: a URL scheme cannot be made of it, whereas a value such
// as none would allow a helper named none (git-remote-none).
const NoTransport = "_"

// NoFetchEnv is the environment of every call of a Foreign, after Odin's own (layer 2).
var NoFetchEnv = []string{"GIT_ALLOW_PROTOCOL=" + NoTransport, "GIT_NO_LAZY_FETCH=1"}

var noFetch = []string{
	"--no-optional-locks", // a read must not take index.lock: a person may be running git add in the repo
	"-c", "protocol.allow=never",
	"-c", "protocol.file.allow=never",
	"-c", "protocol.ssh.allow=never",
	"-c", "protocol.https.allow=never",
	"-c", "protocol.http.allow=never",
	"-c", "protocol.git.allow=never",
}

// NoFetchArgs puts layer 3, with --no-optional-locks, in front of a git command's args.
func NoFetchArgs(args ...string) []string {
	return append(append([]string{}, noFetch...), args...)
}

// ForeignOutput runs git with args in dir under layers 2 and 3, for the call that finds a foreign repo before its
// git dir is known (rev-parse). An error names args only.
func ForeignOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	return output(ctx, dir, noFetch, NoFetchEnv, args...)
}

// A Foreign is a repo whose .git/config Odin does not write, opened for reading: every call has the three layers.
type Foreign struct{ r Repo }

// A PartialCloneError refuses a repo whose config makes it a partial clone; Key is the setting, as git names it.
type PartialCloneError struct{ Key string }

func (e *PartialCloneError) Error() string {
	return fmt.Sprintf("the repo is a partial clone (its config sets %s), and git would fetch what it lacks by running the repo's own transport", e.Key)
}

// OpenForeign opens the repo of gitDir and workTree for reading. It asks git for the config, so includes count, and
// refuses (a *PartialCloneError) extensions.partialClone, any remote.<name>.promisor that is true and any
// remote.<name>.partialclonefilter. An error of git's is returned as it is.
func OpenForeign(ctx context.Context, gitDir, workTree string) (Foreign, error) {
	f := Foreign{Repo{GitDir: gitDir, WorkTree: workTree, Env: NoFetchEnv}}
	out, err := f.Output(ctx, "config", "--null", "--get-regexp", `^(extensions\.partialclone|remote\..*\.promisor|remote\..*\.partialclonefilter)$`)
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return f, nil // no such key
	}
	if err != nil {
		return Foreign{}, err
	}
	for _, rec := range bytes.Split(out, []byte{0}) {
		key, val, _ := strings.Cut(string(rec), "\n")
		if key == "" {
			continue
		}
		if strings.HasSuffix(key, ".promisor") {
			switch strings.ToLower(val) {
			case "false", "no", "off", "0":
				continue
			}
		}
		return Foreign{}, &PartialCloneError{Key: key}
	}
	return f, nil
}

// Output runs git with args against f, as Repo.Output does, with the three layers.
func (f Foreign) Output(ctx context.Context, args ...string) ([]byte, error) {
	return output(ctx, f.r.WorkTree, noFetch, f.r.Env, append([]string{"--git-dir=" + f.r.GitDir, "--work-tree=" + f.r.WorkTree}, args...)...)
}

// PipeIn is Repo.PipeIn against f, with the three layers.
func (f Foreign) PipeIn(ctx context.Context, stdin io.Reader, read func(io.Reader) error, args ...string) error {
	return f.r.pipe(ctx, noFetch, stdin, read, args...)
}

// An Entry is a regular file of a committed tree: its git mode (100644 or 100755), blob id, path from the repo's
// top, and size.
type Entry struct {
	Mode, SHA, Name string
	Size            int64
}

// Limits bound a tree: at most Files files and Bytes bytes in all.
type Limits struct{ Files, Bytes int64 }

// A ModeError refuses an entry that is not a regular file: a link (120000), a submodule (160000) or another mode.
type ModeError struct{ Name, Mode string }

func (e *ModeError) Error() string {
	return fmt.Sprintf("%s is a git entry of mode %s, not a regular file", e.Name, e.Mode)
}

// A PathError refuses an entry whose path is not a valid fs path (fs.ValidPath), such as one with a .. element.
type PathError struct{ Name string }

func (e *PathError) Error() string { return fmt.Sprintf("%q is not a path a tree may hold", e.Name) }

// A LimitError refuses a tree over its Limits: over Limit files, or over Limit bytes when Bytes is set.
type LimitError struct {
	Bytes bool
	Limit int64
}

func (e *LimitError) Error() string {
	if e.Bytes {
		return fmt.Sprintf("the tree holds more than %d bytes", e.Limit)
	}
	return fmt.Sprintf("the tree holds more than %d files", e.Limit)
}

// Tree lists the files of rev's tree (ls-tree -r -l -z), only those under pathspec when it is not "", in git's
// order. Each must be a regular file (100644 or 100755) with a valid path, else a *ModeError or *PathError; the
// count and the sizes git gives are held to lim before any blob is read, else a *LimitError. rev must not start
// with a dash.
func (f Foreign) Tree(ctx context.Context, rev, pathspec string, lim Limits) ([]Entry, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return nil, fmt.Errorf("%q is not a revision", rev)
	}
	args := []string{"ls-tree", "-r", "-l", "-z", rev}
	if pathspec != "" {
		args = append(args, "--", pathspec)
	}
	out, err := f.Output(ctx, args...)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	var total int64
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, name, ok := strings.Cut(string(rec), "\t")
		fields := strings.Fields(meta)
		if !ok || len(fields) != 4 {
			return nil, fmt.Errorf("git ls-tree gave an entry that is not understood: %q", rec)
		}
		e := Entry{Mode: fields[0], SHA: fields[2], Name: name}
		if e.Mode != "100644" && e.Mode != "100755" {
			return nil, &ModeError{Name: name, Mode: e.Mode}
		}
		if !fs.ValidPath(name) {
			return nil, &PathError{Name: name}
		}
		if e.Size, err = strconv.ParseInt(fields[3], 10, 64); err != nil {
			return nil, fmt.Errorf("git ls-tree gave a size that is not understood: %q", rec)
		}
		if int64(len(entries)+1) > lim.Files {
			return nil, &LimitError{Limit: lim.Files}
		}
		if total += e.Size; total > lim.Bytes {
			return nil, &LimitError{Bytes: true, Limit: lim.Bytes}
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// ReadBlobs reads the blob of each entry, in the order given, with one cat-file --batch, and hands each to each
// with its bytes. A header that is not "<sha> blob <size>" as the entry says is an error naming the entry.
func (f Foreign) ReadBlobs(ctx context.Context, entries []Entry, each func(Entry, []byte) error) error {
	var want strings.Builder
	for _, e := range entries {
		want.WriteString(e.SHA + "\n")
	}
	return f.PipeIn(ctx, strings.NewReader(want.String()), func(r io.Reader) error {
		br := bufio.NewReader(r)
		for _, e := range entries {
			head, err := br.ReadString('\n')
			if err != nil {
				return err
			}
			fields := strings.Fields(head)
			if len(fields) != 3 || fields[0] != e.SHA || fields[1] != "blob" || fields[2] != strconv.FormatInt(e.Size, 10) {
				return fmt.Errorf("git cat-file gave %q for %s", strings.TrimSpace(head), e.Name)
			}
			data := make([]byte, e.Size)
			if _, err := io.ReadFull(br, data); err != nil {
				return err
			}
			if _, err := br.Discard(1); err != nil {
				return err
			}
			if err := each(e, data); err != nil {
				return err
			}
		}
		return nil
	}, "cat-file", "--batch")
}
