// Package runindex is the run dashboard's index of runs, index.jsonl in the operator's config folder (spec
// run-dashboard-workspaces §3.3): one JSON line per event of a run, which ygg run and the commands that end a run
// append, and which the dashboard folds into the runs of each workspace.
package runindex

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

// Events of a line.
const (
	EventStart = "start"
	EventEnd   = "end"
)

// lockWait is how long Append waits for the index's lock before it gives up.
const lockWait = 2 * time.Second

// BriefMax is the most characters of the brief's first line a line keeps.
const BriefMax = 120

// Line is one line of the index. Workspace is "" for a run of no workspace; Dir is the run's absolute folder.
type Line struct {
	Event     string    `json:"event"`
	Run       string    `json:"run"`
	Workspace string    `json:"workspace"`
	Dir       string    `json:"dir"`
	Project   string    `json:"project,omitempty"` // the operator's, of a run in a copy; "" is the one that Dir lies in
	Time      time.Time `json:"time"`
	Graph     string    `json:"graph"`
	Brief     string    `json:"brief"`
	Org       string    `json:"org"` // with Umbrella and Product, read in the operator's project
	Umbrella  string    `json:"umbrella"`
	Product   string    `json:"product"`
	Leaf      string    `json:"leaf"`
	// Disposable marks a run whose project is a clone made for the run (ygg run --disposable-clone). The last line of a
	// run wins, and an end line copies the run's last line, so it keeps the marker. Reindex never writes it.
	Disposable bool `json:"disposable,omitempty"`
	// Reference, Title and Name are the run's, from its run record; a line written before they existed has none.
	Reference string `json:"reference,omitempty"`
	Title     string `json:"title,omitempty"`
	Name      string `json:"name,omitempty"`
}

// Ref is the folded view of one run folder: its last line, and whether that line is an end.
type Ref struct {
	Run, Workspace, Dir, Graph, Brief, Org, Umbrella, Product, Leaf string
	Project                                                         string // the line's: "" for a run in place
	Reference, Title, Name                                          string
	Ended, Disposable                                               bool
}

// OperatorProject is the project that the run is of. The folder that holds its records is ProjectOf(Dir), which for a run in
// a copy is the copy.
func (r Ref) OperatorProject() string { return cmp.Or(r.Project, ProjectOf(r.Dir)) }

// Index is the file index.jsonl of a config folder.
type Index struct {
	dir, path string
	// Tests only: afterScan runs after Reindex scanned the root and read its runs, before it takes the lock; chain
	// stands for Chain when it is not nil.
	afterScan func()
	chain     func(project string) (org, umbrella, product string)
}

// Open returns the index of the config folder. It reads nothing until a method is called.
func Open(configDir string) *Index {
	return &Index{dir: configDir, path: filepath.Join(configDir, "index.jsonl")}
}

// Append adds one line in a single write on the file opened O_APPEND|O_CREATE, mode 0600. It holds the file's flock
// while it writes, so two processes that append at once never tear each other's line, and so it can tell a file whose
// last byte is not a newline (a writer died in the middle of its line): the line then starts with one, and the torn
// line stays alone and is skipped. When another process holds the lock for longer than lockWait, it gives up with an
// error, which its caller only warns of.
func (i *Index) Append(l Line) error {
	if err := os.MkdirAll(i.dir, 0o700); err != nil {
		return err
	}
	f, err := openLocked(i.path)
	if err != nil {
		return err
	}
	return errors.Join(appendLocked(f, l), unlock(f))
}

// appendLocked writes one line to f, whose lock the caller holds, in a single write.
func appendLocked(f *os.File, l Line) error {
	data, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if torn(f) {
		data = append([]byte{'\n'}, data...)
	}
	_, err = f.Write(append(data, '\n'))
	return err
}

// openLocked opens path for appending, creating it with mode 0600, and takes its flock, waiting lockWait at most.
// When Forget replaced the file while this process waited for the lock, it opens the new one.
func openLocked(path string) (*os.File, error) {
	deadline := time.Now().Add(lockWait)
	for range 10 {
		f, err := os.OpenFile(filepath.Clean(path), os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			return nil, err
		}
		if err := lockBy(f, deadline); err != nil {
			return nil, errors.Join(fmt.Errorf("%s: %w", path, err), f.Close())
		}
		held, err := f.Stat()
		if err != nil {
			return nil, errors.Join(err, unlock(f))
		}
		if now, err := os.Stat(path); err == nil && os.SameFile(held, now) {
			return f, nil
		}
		if err := unlock(f); err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("%s: the file kept changing while ygg waited for its lock", path)
}

// lockBy takes f's flock, trying again until deadline while another process holds it.
func lockBy(f *os.File, deadline time.Time) error {
	for {
		err := flock(f, syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("another process held the index's lock for more than %v", lockWait)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func flock(f *os.File, how int) error {
	for {
		err := syscall.Flock(int(f.Fd()), how)
		if !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

// unlock releases the flock, then closes the file: closing alone releases it only when no copy of the file is open.
func unlock(f *os.File) error {
	return errors.Join(flock(f, syscall.LOCK_UN), f.Close())
}

// torn reports whether f holds bytes and its last one is not a newline.
func torn(f *os.File) bool {
	st, err := f.Stat()
	if err != nil || st.Size() == 0 {
		return false
	}
	b := make([]byte, 1)
	if _, err := f.ReadAt(b, st.Size()-1); err != nil {
		return false
	}
	return b[0] != '\n'
}

// ParseLines returns the lines of an index file's bytes that read as lines of the index: JSON objects with a known
// event, a run id and an absolute folder. Every other line is skipped.
func ParseLines(data []byte) []Line {
	var out []Line
	for _, b := range bytes.Split(data, []byte{'\n'}) { // no line is too long to skip alone
		if l, ok := parse(b); ok {
			out = append(out, l)
		}
	}
	return out
}

func parse(b []byte) (Line, bool) {
	var l Line
	if len(bytes.TrimSpace(b)) == 0 || json.Unmarshal(b, &l) != nil {
		return Line{}, false
	}
	if (l.Event != EventStart && l.Event != EventEnd) || !run.ValidID(l.Run) || !filepath.IsAbs(l.Dir) {
		return Line{}, false
	}
	return l, true
}

// lines reads the file's lines; a missing file has none.
func (i *Index) lines() ([]Line, error) {
	data, err := os.ReadFile(i.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseLines(data), nil
}

// fold returns the last line of each run, by its folder. A run is its folder, not its id: two projects can hold a
// run of one id, as the loop experiments copy a frozen project into each cell and resume the same run in each.
func fold(ls []Line) map[string]Line {
	last := map[string]Line{}
	for _, l := range ls {
		last[filepath.Clean(l.Dir)] = l
	}
	return last
}

// Runs returns the runs whose last line names workspace ("" for the runs of no workspace), one for each run folder,
// sorted by run id and then by folder. A line that cannot be read is skipped; a missing file is no run.
func (i *Index) Runs(workspace string) ([]Ref, error) {
	return i.refs(func(l Line) bool { return l.Workspace == workspace })
}

// All returns the runs of every workspace and of none, as Runs does: one for each run folder, sorted by run id and
// then by folder.
func (i *Index) All() ([]Ref, error) {
	return i.refs(func(Line) bool { return true })
}

// refs is the folded runs whose last line keep says to keep, sorted by run id and then by folder.
func (i *Index) refs(keep func(Line) bool) ([]Ref, error) {
	ls, err := i.lines()
	if err != nil {
		return nil, err
	}
	var out []Ref
	for _, l := range fold(ls) {
		if keep(l) {
			out = append(out, Ref{Run: l.Run, Workspace: l.Workspace, Dir: l.Dir, Project: l.Project, Graph: l.Graph, Brief: l.Brief,
				Org: l.Org, Umbrella: l.Umbrella, Product: l.Product, Leaf: l.Leaf, Ended: l.Event == EventEnd, Disposable: l.Disposable,
				Reference: l.Reference, Title: l.Title, Name: l.Name})
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Run != out[b].Run {
			return out[a].Run < out[b].Run
		}
		return out[a].Dir < out[b].Dir
	})
	return out, nil
}

// Last returns the last line of the run whose absolute folder is dir, and false when the index holds none or cannot
// be read.
func (i *Index) Last(dir string) (Line, bool) {
	ls, err := i.lines()
	if err != nil {
		return Line{}, false
	}
	l, ok := fold(ls)[filepath.Clean(dir)]
	return l, ok
}

// Forget rewrites the file without the lines of workspace (ygg dashboard workspace remove), under the file's flock and
// atomically: a temporary file in the folder, synced, renamed over it. Lines it cannot read are kept as they are. A
// missing file is nothing to do.
func (i *Index) Forget(workspace string) error {
	return i.rewrite(func(l Line) bool { return l.Workspace == workspace })
}

// RemoveDirs rewrites the file without the lines of the run folders dirs (ygg run rm), as Forget does: under the
// file's flock and atomically. A folder is compared clean, as the fold does. Lines it cannot read are kept.
func (i *Index) RemoveDirs(dirs []string) error {
	if len(dirs) == 0 {
		return nil
	}
	gone := map[string]bool{}
	for _, d := range dirs {
		gone[filepath.Clean(d)] = true
	}
	return i.rewrite(func(l Line) bool { return gone[filepath.Clean(l.Dir)] })
}

// rewrite rewrites the file without the lines that read and that drop says go, under the file's flock and
// atomically. A missing file is nothing to do.
func (i *Index) rewrite(drop func(Line) bool) error {
	if _, err := os.Stat(i.path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	f, err := openLocked(i.path)
	if err != nil {
		return err
	}
	data, err := io.ReadAll(f) // a new file reads from its start; O_APPEND moves only the writes
	if err != nil {
		return errors.Join(err, unlock(f))
	}
	var kept bytes.Buffer
	for _, b := range bytes.Split(data, []byte{'\n'}) {
		if l, ok := parse(b); ok && drop(l) {
			continue
		}
		if len(bytes.TrimSpace(b)) > 0 {
			kept.Write(b)
			kept.WriteByte('\n')
		}
	}
	return errors.Join(replace(i.dir, i.path, kept.Bytes()), unlock(f))
}

func replace(dir, path string, data []byte) error {
	tmp, err := os.CreateTemp(dir, "index.jsonl.tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if _, err := tmp.Write(data); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Sync(); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// maxDepth is how deep below the root Reindex looks for a project.
const maxDepth = 4

// Reindex scans root to a depth of 4 for <project>/.factory/runs/<valid id>/run.json, and appends a start line, with
// workspace, for each run folder the index does not hold yet (under any workspace). It writes nothing under root,
// deletes nothing and marks nothing. It returns how many lines it added.
func (i *Index) Reindex(workspace, root string) (int, error) {
	added, _, err := i.ReindexWith(workspace, root, "")
	return added, err
}

// ReindexWith is Reindex with the operator's work folder: the line of a run in a copy there names the operator's project. unread
// is why each run whose copy.json cannot be read got no line: one that named the copy as the project would stay.
func (i *Index) ReindexWith(workspace, root, work string) (added int, unread []error, err error) {
	root, err = filepath.Abs(root) // the lines hold absolute folders
	if err != nil {
		return 0, nil, err
	}
	st, err := os.Stat(root)
	if err != nil {
		return 0, nil, err
	}
	if !st.IsDir() {
		return 0, nil, fmt.Errorf("%s is not a folder", root)
	}
	var found []string // run folders
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return fs.SkipDir // a folder that cannot be read holds nothing to index
		}
		if !d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		depth := 0
		if rel != "." {
			depth = len(strings.Split(rel, string(filepath.Separator)))
		}
		if p != root && strings.HasPrefix(d.Name(), ".") {
			return fs.SkipDir
		}
		found = append(found, runsOf(p)...)
		if depth >= maxDepth {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	sort.Strings(found)
	// The scan, the reads of each run.json and the git calls of each project's chain hold no lock, as they may be
	// long and an Append gives up after lockWait; what the index holds is read, and the lines appended, under one
	// lock, so a line another process appends in between is seen and never followed by one of another workspace.
	candidates, unread := i.linesOf(workspace, work, found)
	infos := make([]os.FileInfo, len(candidates)) // the identity of each candidate's folder, nil when it cannot be read
	for n, l := range candidates {
		if st, err := os.Stat(l.Dir); err == nil {
			infos[n] = st
		}
	}
	if i.afterScan != nil {
		i.afterScan()
	}
	if err := os.MkdirAll(i.dir, 0o700); err != nil {
		return 0, unread, err
	}
	f, err := openLocked(i.path)
	if err != nil {
		return 0, unread, err
	}
	added, err = appendMissing(f, candidates, infos)
	return added, unread, errors.Join(err, unlock(f))
}

// linesOf is the start line of each run folder of found, with the chain of each project looked up once, but for those in
// unread, whose copy.json in the work folder work cannot be read.
func (i *Index) linesOf(workspace, work string, found []string) (out []Line, unread []error) {
	chain := i.chain
	if chain == nil {
		chain = Chain
	}
	type names struct{ org, umbrella, product string }
	chains := map[string]names{}
	for _, dir := range found {
		place, err := runcopy.At(work, dir)
		if err != nil {
			unread = append(unread, err)
			continue
		}
		n, ok := chains[place.Project]
		if !ok {
			n.org, n.umbrella, n.product = chain(place.Project)
			chains[place.Project] = n
		}
		l := lineOf(workspace, dir, filepath.Base(dir))
		if place.InCopy() {
			l.Project = place.Project
		}
		l.Org, l.Umbrella, l.Product = n.org, n.umbrella, n.product
		out = append(out, l)
	}
	return out, unread
}

// maxSameFileHeld is how many held folders appendMissing stats, under the lock, to find the candidates that are held
// under another path (a symlink): with more, it compares the folder strings alone, so the lock is never held for
// thousands of stats.
const maxSameFileHeld = 2000

// appendMissing appends to f, whose lock the caller holds, each line of candidates whose run folder the index does
// not hold. A folder is held when a line has the same Dir, or, when the index holds fewer than maxSameFileHeld
// folders, a folder that os.SameFile says is the same one (a workspace added through a symlinked path). infos[n] is
// the stat of candidates[n].Dir, made before the lock; the index's content is readable only under it, so the held
// folders are stat'ed here. A folder that cannot be stat'ed is compared by its string alone.
func appendMissing(f *os.File, candidates []Line, infos []os.FileInfo) (int, error) {
	data, err := io.ReadAll(f) // a new file reads from its start; O_APPEND moves only the writes
	if err != nil {
		return 0, err
	}
	held := fold(ParseLines(data))
	var heldInfos []os.FileInfo
	if len(held) < maxSameFileHeld {
		for dir := range held {
			if st, err := os.Stat(dir); err == nil {
				heldInfos = append(heldInfos, st)
			}
		}
	}
	added := 0
	for n, l := range candidates {
		if _, ok := held[l.Dir]; ok {
			continue
		}
		if infos[n] != nil && slices.ContainsFunc(heldInfos, func(h os.FileInfo) bool { return os.SameFile(h, infos[n]) }) {
			continue
		}
		if err := appendLocked(f, l); err != nil {
			return added, err
		}
		held[l.Dir] = l
		if infos[n] != nil {
			heldInfos = append(heldInfos, infos[n])
		}
		added++
	}
	return added, nil
}

// runsOf returns the folders of project/.factory/runs/<valid id> that hold a run.json.
func runsOf(project string) []string {
	runs := filepath.Join(project, ".factory", "runs")
	entries, err := os.ReadDir(runs)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() || !run.ValidID(e.Name()) {
			continue
		}
		dir := filepath.Join(runs, e.Name())
		if st, err := os.Lstat(filepath.Join(dir, "run.json")); err == nil && st.Mode().IsRegular() {
			out = append(out, dir)
		}
	}
	return out
}

// lineOf is the start line of a run found on disk, without its project's chain: what its run.json says, when it can
// be read, and the time its id gives.
func lineOf(workspace, dir, id string) Line {
	l := Line{Event: EventStart, Run: id, Workspace: workspace, Dir: dir, Time: IDTime(id)}
	if s, err := run.LoadStateToRead(dir); err == nil {
		l.Graph, l.Leaf = s.Graph, OneLeaf(s.Leaves)
		if s.Brief != "" {
			l.Brief = BriefLine(s.Brief)
		}
	}
	return l
}

// IDTime is the time a run id begins with, or the zero time.
func IDTime(id string) time.Time {
	if len(id) < 15 {
		return time.Time{}
	}
	t, err := time.Parse("20060102-150405", id[:15])
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// ProjectOf is the folder that holds the records of a run folder, three levels above it (<project>/.factory/runs/<id>): the
// project, or for a run in a copy the copy. Ref.OperatorProject is the project of both.
func ProjectOf(runDir string) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(runDir)))
}

// OneLeaf is the one leaf of a run's leaves, or "" when it has none or more than one.
func OneLeaf[V any](leaves map[string]V) string {
	if len(leaves) != 1 {
		return ""
	}
	for p := range leaves {
		return p
	}
	return ""
}

// BriefLine is the first line of the brief file, with no control character, trimmed, at most BriefMax characters;
// "" when it cannot be read.
func BriefLine(path string) string {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return ""
	}
	defer f.Close()
	head := make([]byte, 4*BriefMax*utf8.UTFMax)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return ""
	}
	first, _, _ := strings.Cut(string(head[:n]), "\n")
	first = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(first, ""))
	first = strings.TrimSpace(first)
	if utf8.RuneCountInString(first) > BriefMax {
		first = string([]rune(first)[:BriefMax])
	}
	return first
}
