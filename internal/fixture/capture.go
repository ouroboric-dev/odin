package fixture

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
	"go.yaml.in/yaml/v3"
)

// Options is what a fixture says that its run cannot: its name, what it is, and the state the captured run is in.
type Options struct {
	ID          string // the fixture's id
	Version     int    // its version, from 1
	Description string // what the run is, in a line
	Comment     string // lines written above fixture.yaml as comments, or ""
	State       string // the name of the state the captured run is in
	// Since is the state's default time from the run's last event to now. Below 0, it is Now minus the last event, to
	// the second: the run as it stands when it is captured.
	Since time.Duration
	Now   time.Time // the clock of a Since below 0
	// LastVisit names the operator's last look at the run, and LastVisitAt is its time from the run's start. With no
	// name, the last look is "last-event", at the run's last event: the page is not part of the run, so the caller
	// says when the operator looked, or edits fixture.yaml.
	LastVisit   string
	LastVisitAt time.Duration
	Warn        io.Writer // where the warnings go, or nil
	Include     []Include // folders outside the project and the store that the run reads
	Exclude     []string  // paths from the run's folder, files or folders, that the fixture leaves out
	// Config is the factory.yaml the fixture carries, or "" for the run's own (config_path).
	Config string
	Map    []Map // folders outside the project and the store that the run names, and their places in the fixture
}

// defaultVisit is the last visit's name when the caller names none.
const defaultVisit = "last-event"

// gitHeader is the comment above the commits in git.yaml.
const gitHeader = `# The project's commits, oldest first. The generator commits each one's files, as they are in proj/, with a fixed
# author and date.
`

var (
	// rfc3339Time finds every RFC 3339 time in a text.
	rfc3339Time = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`)
	// sha256Hex finds every 64 hex digits in a row, as a SHA-256 is written in hex. Only one that is the hash of a
	// file the rewrite changed is replaced, so a longer run of digits is left alone unless 64 of them are such a hash.
	sha256Hex = regexp.MustCompile(`[0-9a-f]{64}`)
	// homeFolder is a home folder on Linux or macOS, /home/<name> or /Users/<name>, where a path starts: not after a
	// character of a name, a slash or the @ of a placeholder, so the run's own .factory/runs/<run>/home is none; or
	// after file://, as in file:///home/<name>.
	homeFolder = regexp.MustCompile(`(?:^|[^A-Za-z0-9._+\-/@]|(?i:file)://)(/(?:home|Users)/[^/\s"'<>]+)`)
	// webApp and sessionTrailer are a link to a session and a commit's session trailer, which no fixture holds.
	webApp         = regexp.MustCompile(`(?i)claude\.ai`)
	sessionTrailer = regexp.MustCompile(`(?i)claude-session:`)
	// sessionID is a session's id, which no fixture holds.
	sessionID = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	// nameWord is the name of a state or a last visit.
	nameWord = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
)

// scratchpad is the start of a session's scratchpad path, which no fixture holds. It is written in two parts so this
// file does not hold it.
const scratchpad = "/tmp/" + "claude-"

// Capture turns a run into a fixture, the reverse of Generate: the run runID of the project, with the store its
// factory.yaml and packs are in, becomes the fixture folder out (<fixtures dir>/<id>/<version>), which must not exist
// or be empty.
//
// It copies the run's factory.yaml (its config_path, or Options.Config), the store, the packs and realms the run
// pinned (byte for byte, into the fixture's own store when they are outside it; a realm outside the store must be
// under one of Options.Map, and is not copied), the project's committed files (from its HEAD, as they are) with its
// commits as git.yaml, and the project's .factory/ (the run's folder, and none of another run's). In every file but
// the committed ones and the packs, it writes:
//
//   - @@ROOT@@ for the output folder: a path under the project is @@ROOT@@/proj/..., under the store
//     @@ROOT@@/store/..., the config @@ROOT@@/factory.yaml, a pack outside the store @@ROOT@@/store/graphs/<name>,
//     and a path under a map's Old @@ROOT@@/<its New>/...;
//   - @@T+<ms>@@ for every RFC 3339 time inside the run's span, from the earliest of its first ledger event and
//     run.json's created to the latest of its last ledger event and run.json's updated: the time from the span's
//     start. A time outside the span stays as it is, and is warned of, with its file and line: it will age;
//   - @@SHA256:<path>@@ for a SHA-256 of a file the rewrite changed, as it was before: config_sha256 of factory.yaml.
//     With Options.Config, a SHA-256 of the run's own config_path, when it is there, is @@SHA256:factory.yaml@@ too.
//
// The ledger loses schema, seq and prev, and run.json the ledger's anchor: the generator writes them again.
//
// Capture refuses, and writes nothing, when a file of the fixture still names a home folder (/home/<name>/,
// /Users/<name>/, file:///home/<name>/ or $HOME), a session id, a scratchpad path, the web app's address or a session
// trailer: the error names each file and line. It also refuses a project whose committed files differ from its
// HEAD, that holds files outside .factory/ that are not committed, or whose commits the format cannot hold, and a
// fixture that Load refuses. It builds the fixture in a new folder beside out (or the nearest folder above it that
// exists) and renames it to out at the end. It runs git to read the project, and writes nothing into the run.
func Capture(project, runID, store, out string, o Options) error {
	if err := o.check(); err != nil {
		return err
	}
	if !run.ValidID(runID) {
		return fmt.Errorf("--run %q is not a run id", runID)
	}
	c := &capturer{runID: runID, warn: o.Warn, files: map[string]*capFile{}}
	if c.warn == nil {
		c.warn = io.Discard
	}
	var err error
	if c.project, err = folder("--project", project); err != nil {
		return err
	}
	if c.store, err = folder("--store", store); err != nil {
		return err
	}
	if _, in := under(c.store, c.project); in {
		return fmt.Errorf("the project %s is in the store %s; a fixture keeps them apart", c.project, c.store)
	}
	if _, in := under(c.project, c.store); in {
		return fmt.Errorf("the store %s is in the project %s; a fixture keeps them apart", c.store, c.project)
	}
	if err := c.readRun(); err != nil {
		return err
	}
	if err := c.checkExcludes(o.Exclude); err != nil {
		return err
	}
	o.settle(c)
	root, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	if entries, err := os.ReadDir(root); err == nil && len(entries) > 0 {
		return fmt.Errorf("%s is not empty; capture writes a new fixture, and deletes nothing", root)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// The fixture is built beside out, or beside the nearest folder above it that exists, so a refusal leaves no
	// folder behind.
	near := filepath.Dir(root)
	for {
		if _, err := os.Stat(near); err == nil || near == filepath.Dir(near) {
			break
		}
		near = filepath.Dir(near)
	}
	tmp, err := os.MkdirTemp(near, "."+filepath.Base(root)+".capture-")
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			os.RemoveAll(tmp) // the folder Capture made, and only it
		}
	}()
	if err := c.build(tmp, o); err != nil {
		return err
	}
	if _, err := Load(tmp); err != nil {
		return fmt.Errorf("the captured fixture is not one the generator loads: %w", err)
	}
	if err := os.Chmod(tmp, 0o755); err != nil { // MkdirTemp makes it 0700
		return err
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
		return err
	}
	if err := os.Rename(tmp, root); err != nil {
		return err
	}
	done = true
	return nil
}

// check checks the options that do not depend on the run.
func (o *Options) check() error {
	switch {
	case !idPattern.MatchString(o.ID):
		return fmt.Errorf("--id %q: want lower-case letters, digits and dashes", o.ID)
	case o.Version < 1:
		return fmt.Errorf("--version %d: want a whole number from 1", o.Version)
	case o.Description == "" || strings.ContainsAny(o.Description, "\r\n"):
		return errors.New("--description: want what the run is, in one line")
	case !nameWord.MatchString(o.State):
		return fmt.Errorf("--state %q: want lower-case letters, digits and dashes", o.State)
	case o.LastVisit != "" && !nameWord.MatchString(o.LastVisit):
		return fmt.Errorf("--last-visit %q: want a name of lower-case letters, digits and dashes", o.LastVisit)
	case o.LastVisit != "" && (o.LastVisitAt < 0 || o.LastVisitAt%time.Millisecond != 0):
		return fmt.Errorf("--last-visit %s: want a time from the run's start in whole milliseconds", o.LastVisit)
	case o.Since >= 0 && o.Since%time.Millisecond != 0:
		return fmt.Errorf("--since %s: want whole milliseconds", o.Since)
	case o.Since < 0 && o.Now.IsZero():
		return errors.New("no since and no clock: want one")
	}
	return nil
}

// settle fills in the since and the last visit the caller left to the run.
func (o *Options) settle(c *capturer) {
	last := c.offset(c.last)
	if o.Since < 0 {
		o.Since = max(o.Now.Sub(c.last).Truncate(time.Second), 0)
	}
	if o.LastVisit == "" {
		o.LastVisit, o.LastVisitAt = defaultVisit, last
		fmt.Fprintf(c.warn, "warning: the operator's last look is %s, at the run's last event (%s from its start); edit fixture.yaml if it was another\n",
			defaultVisit, formatDuration(last))
	}
}

// folder is the absolute path of an existing folder, named by its flag.
func folder(flag, p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	switch {
	case err != nil:
		return "", fmt.Errorf("%s: %w", flag, err)
	case !info.IsDir():
		return "", fmt.Errorf("%s %s is not a folder", flag, abs)
	case abs == "/":
		return "", fmt.Errorf("%s is /; want the folder itself", flag)
	}
	return abs, nil
}

// capturer is a capture under way: the run, and the fixture's files by their path from template/.
type capturer struct {
	project, store, runID string
	state                 *run.State
	ledger                []byte // the run's ledger as it is
	// The run's span is start to end: from the earliest of its first event and run.json's created to the latest of
	// its last event and run.json's updated. Odin writes created just before the first event and updated just after
	// the last. start is the template's @@T+0@@; last is the last event, which since counts from.
	start, last, end time.Time
	maps             []pathMap
	files            map[string]*capFile
	warn             io.Writer
	exclude          []string // paths from the run's folder that the fixture leaves out
	given            []Map    // the caller's maps (--map), checked; their places are checked once the files are read
	// configHash is the SHA-256 of the run's own factory.yaml (config_path) when the fixture carries another
	// (--config) and the run's is there: a hash equal to it is the hash of the fixture's factory.yaml.
	configHash string
}

// capFile is a file of the template.
type capFile struct {
	data    []byte // as the fixture holds it
	orig    []byte // as the run had it
	exec    bool
	rewrite bool // the paths, times and hashes in it are written as placeholders
}

// pathMap is a folder or file of the run, old, and what the template writes for it, new.
type pathMap struct{ old, new string }

// readRun reads run.json and the ledger, and the run's span: from the earliest of its first event and run.json's
// created to the latest of its last event and run.json's updated.
func (c *capturer) readRun() error {
	dir := run.Dir(c.project, c.runID)
	s, err := run.LoadState(dir)
	if err != nil {
		return err
	}
	c.state = s
	p := filepath.Join(dir, "ledger.jsonl")
	if c.ledger, err = os.ReadFile(p); err != nil {
		return err
	}
	if _, err := ledger.Verify(p, s.Ledger); err != nil {
		fmt.Fprintf(c.warn, "warning: %s does not verify against run.json (%v); the generator writes its chain again\n", p, err)
	}
	for i, line := range ledgerLines(c.ledger) {
		var e struct {
			Time time.Time `json:"time"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil || e.Time.IsZero() {
			return fmt.Errorf("%s:%d: want an event with a time: %v", p, i+1, err)
		}
		if i == 0 {
			c.start = e.Time
		}
		c.last = e.Time
	}
	if c.start.IsZero() {
		return fmt.Errorf("%s: no events; a run has at least one", p)
	}
	c.end = c.last
	if !s.Created.IsZero() && s.Created.Before(c.start) {
		c.start = s.Created
	}
	if s.Updated.After(c.end) {
		c.end = s.Updated
	}
	return nil
}

// ledgerLines is the lines of a ledger.
func ledgerLines(data []byte) []string {
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// offset is the time of tm from the run's start, in whole milliseconds.
func (c *capturer) offset(tm time.Time) time.Duration {
	return tm.Sub(c.start).Truncate(time.Millisecond)
}

// build writes the fixture into dir: template/, git.yaml and fixture.yaml.
func (c *capturer) build(dir string, o Options) error {
	if err := c.checkMaps(o); err != nil {
		return err
	}
	if err := c.readConfig(o.Config); err != nil {
		return err
	}
	packs, err := c.readPacks()
	if err != nil {
		return err
	}
	if err := c.readStore(packs); err != nil {
		return err
	}
	if err := c.readIncludes(o.Include); err != nil {
		return err
	}
	commits, err := c.readProject()
	if err != nil {
		return err
	}
	if err := c.readFactory(); err != nil {
		return err
	}
	tmpl := filepath.Join(dir, "template")
	if err := c.readRunState(tmpl); err != nil {
		return err
	}
	c.addLedger()
	if err := c.placeMaps(); err != nil {
		return err
	}
	slices.SortFunc(c.maps, func(a, b pathMap) int { return len(b.old) - len(a.old) })
	c.rewrite()
	for _, rel := range c.paths() {
		f := c.files[rel]
		p := filepath.Join(tmpl, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := writeFile(p, f.data, f.exec); err != nil {
			return err
		}
	}
	if err := writeGit(filepath.Join(tmpl, gitFile), commits); err != nil {
		return err
	}
	if err := writeFixtureYAML(filepath.Join(dir, "fixture.yaml"), c.runID, o); err != nil {
		return err
	}
	return c.refuse(dir)
}

// paths is the template's paths, sorted.
func (c *capturer) paths() []string {
	ps := make([]string, 0, len(c.files))
	for p := range c.files {
		ps = append(ps, p)
	}
	slices.Sort(ps)
	return ps
}

// readConfig takes the run's factory.yaml as the template's, or file when it is not "" (--config). With file, the run's
// config_path is still written as the fixture's factory.yaml, and, when the run's file is there, a hash of it is the
// hash of the fixture's: the generated run's config hash is then its own factory.yaml's.
func (c *capturer) readConfig(file string) error {
	if file == "" {
		data, err := os.ReadFile(c.state.ConfigPath)
		if err != nil {
			return fmt.Errorf("the run's config: %w", err)
		}
		c.files["factory.yaml"] = &capFile{data: data, orig: data, rewrite: true}
		c.addMap(c.state.ConfigPath, "@@ROOT@@/factory.yaml")
		return nil
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return fmt.Errorf("--config: %w", err)
	}
	c.files["factory.yaml"] = &capFile{data: data, orig: data, rewrite: true}
	c.addMap(abs, "@@ROOT@@/factory.yaml")
	if c.state.ConfigPath != "" && c.state.ConfigPath != abs {
		c.addMap(c.state.ConfigPath, "@@ROOT@@/factory.yaml")
		switch orig, err := os.ReadFile(c.state.ConfigPath); {
		case err == nil:
			sum := sha256.Sum256(orig)
			c.configHash = hex.EncodeToString(sum[:])
		case !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("the run's config: %w", err)
		}
	}
	return nil
}

// checkMaps checks the caller's maps: each folder is absolute, given once, and none that capture writes already (the
// project, the store, the config, the pinned pack, an include) nor in one; each place is a clean slash path from the
// fixture's root. Whether the fixture holds the place is checked once its files are read (placeMaps).
func (c *capturer) checkMaps(o Options) error {
	written := []string{c.project, c.store}
	for _, p := range []string{c.state.ConfigPath, c.state.GraphDir, o.Config} {
		if p != "" {
			if abs, err := filepath.Abs(p); err == nil {
				written = append(written, abs)
			}
		}
	}
	for _, in := range o.Include {
		if abs, err := filepath.Abs(in.Dir); err == nil {
			written = append(written, abs)
		}
	}
	seen := map[string]bool{}
	for _, m := range o.Map {
		old, place := filepath.Clean(m.Old), m.New
		switch {
		case !filepath.IsAbs(m.Old) || old == "/":
			return fmt.Errorf("--map %s=%s: want an absolute folder or file the run names, such as /srv/umbrella/helheim-go", m.Old, m.New)
		case place == "" || path.Clean(place) != place || path.IsAbs(place) || place == ".." || strings.HasPrefix(place, "../") ||
			strings.Contains(place, "@@"):
			return fmt.Errorf("--map %s=%s: want a place in the fixture, such as proj, store/realms or .", m.Old, m.New)
		case seen[old]:
			return fmt.Errorf("--map %s is given twice", old)
		}
		for _, w := range written {
			if _, in := under(w, old); in {
				return fmt.Errorf("--map %s: it is %s or in it, which capture writes already", old, w)
			}
		}
		seen[old] = true
		c.given = append(c.given, Map{Old: old, New: place})
	}
	return nil
}

// mapped is whether the caller mapped dir: it is a folder of a map, or in one.
func (c *capturer) mapped(dir string) bool {
	for _, m := range c.given {
		if _, in := under(m.Old, dir); in {
			return true
		}
	}
	return false
}

// placeMaps writes each of the caller's maps, once the fixture's files are read: its place must be a file or a folder
// of the fixture (. is its root).
func (c *capturer) placeMaps() error {
	for _, m := range c.given {
		if m.New == "." {
			c.addMap(m.Old, "@@ROOT@@")
			continue
		}
		found := false
		for p := range c.files {
			if p == m.New || strings.HasPrefix(p, m.New+"/") {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("--map %s=%s: the fixture holds no %s", m.Old, m.New, m.New)
		}
		c.addMap(m.Old, "@@ROOT@@/"+m.New)
	}
	return nil
}

// addMap writes new for the path old, and for old with its links resolved.
func (c *capturer) addMap(old, new string) {
	c.maps = append(c.maps, pathMap{old, new})
	if real, err := filepath.EvalSymlinks(old); err == nil && real != old {
		c.maps = append(c.maps, pathMap{real, new})
	}
}

// readPacks reads the packs the run pinned that are outside the store into store/graphs/<name>, and returns the
// pinned packs' folders in the template, which are copied byte for byte. It warns when the graph pack does not hash
// to the run's pin; a realm's hash it leaves alone.
func (c *capturer) readPacks() (map[string]bool, error) {
	pinned := map[string]string{c.state.GraphDir: c.state.Graph} // folder: name
	hashes := map[string]string{c.state.GraphDir: c.state.GraphPackSHA256}
	for _, name := range names(c.state.Realms) {
		r := c.state.Realms[name]
		if _, ok := pinned[r.Dir]; !ok {
			pinned[r.Dir], hashes[r.Dir] = name, r.SHA256
		}
	}
	packs := map[string]bool{}
	taken := map[string]string{}
	for _, dir := range names(pinned) {
		if dir == "" {
			continue
		}
		if _, ok := under(c.store, dir); !ok && dir != c.state.GraphDir {
			// A run's realm folders are a resume's to read: neither ygg graph nor ygg doctor reads them, so a mapped
			// one is written as its place and nothing is copied from it. An unmapped one is refused: a realm is no
			// graph pack, and a copy in the store's graphs would make ygg doctor report an error the run never had.
			if c.mapped(dir) {
				continue
			}
			return nil, fmt.Errorf("the realm %s's folder %s is outside the store; %s writes its path there",
				pinned[dir], dir, shell.Line("--map", dir+"=<a place in the fixture>"))
		}
		// The viewer reads the graph pack, and never a realm: only the graph pack's hash is worth a warning. A realm
		// in the store that is not there, as a generated fixture's realms are, is written as its place, as a mapped
		// one is.
		if dir == c.state.GraphDir {
			switch h, err := realm.Hash(dir); {
			case err != nil:
				fmt.Fprintf(c.warn, "warning: the pack in %s does not hash (%v); the run pinned %s, so the viewer will not read it as the same\n",
					dir, err, hashes[dir])
			case h != hashes[dir]:
				fmt.Fprintf(c.warn, "warning: the pack in %s hashes to %s; the run pinned %s, so the viewer will not read it as the same\n",
					dir, h, hashes[dir])
			}
		}
		if rel, ok := under(c.store, dir); ok {
			packs["store/"+rel] = true
			continue
		}
		if !idPattern.MatchString(pinned[dir]) {
			return nil, fmt.Errorf("the pack in %s, outside the store, is named %q; capture names its folder in the store after it, so want lower-case letters, digits and dashes", dir, pinned[dir])
		}
		rel := "store/graphs/" + pinned[dir]
		if other, ok := taken[rel]; ok {
			return nil, fmt.Errorf("the packs in %s and %s would both be %s", other, dir, rel)
		}
		taken[rel] = dir
		packs[rel] = true
		c.addMap(dir, "@@ROOT@@/"+rel)
		inStore := filepath.Join(c.store, filepath.FromSlash(strings.TrimPrefix(rel, "store/")))
		if _, err := os.Lstat(inStore); err == nil {
			// The store holds a pack there already: the same pack is the one the fixture keeps.
			if err := samePack(dir, inStore); err != nil {
				return nil, err
			}
			continue
		}
		if err := c.readTree(dir, rel, false, nil); err != nil {
			return nil, err
		}
	}
	return packs, nil
}

// samePack checks that the pack in the store, store, is the pinned pack outside it, dir: the same files, byte for
// byte, but a .git.
func samePack(dir, store string) error {
	a, err := packFiles(dir)
	if err != nil {
		return err
	}
	b, err := packFiles(store)
	if err != nil {
		return err
	}
	var differ []string
	for _, p := range names(a) {
		if bb, ok := b[p]; !ok {
			differ = append(differ, p+" (only in the pinned pack)")
		} else if !bytes.Equal(a[p], bb) {
			differ = append(differ, p+" (differs)")
		}
	}
	for _, p := range names(b) {
		if _, ok := a[p]; !ok {
			differ = append(differ, p+" (only in the store)")
		}
	}
	if len(differ) > 0 {
		return fmt.Errorf("the store holds %s, where capture puts the pack the run pinned in %s, and they differ: %s",
			store, dir, strings.Join(differ, ", "))
	}
	return nil
}

// packFiles is every file of a pack by its slash path, but a .git. A pack holds files and folders only.
func packFiles(dir string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == ".git" && p != dir {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a file or a folder; a pack holds only those", p)
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)], err = os.ReadFile(p)
		return err
	})
	return files, err
}

// under is the slash path of p from dir, when p is dir or under it.
func under(dir, p string) (string, bool) {
	rel, err := filepath.Rel(dir, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// readStore reads the store into store/: the pinned packs in it byte for byte, the rest rewritten.
func (c *capturer) readStore(packs map[string]bool) error {
	c.addMap(c.store, "@@ROOT@@/store")
	return c.readTree(c.store, "store", true, func(rel string) (skip, rewrite bool, err error) {
		for p := range packs {
			if rel == p || strings.HasPrefix(rel, p+"/") {
				return false, false, nil
			}
		}
		return false, true, nil
	})
}

// readIncludes reads each folder the caller included into store/<sub>, rewritten, with its paths written as there.
// An include lands on no file or folder of the store.
func (c *capturer) readIncludes(includes []Include) error {
	for _, in := range includes {
		dir, err := folder("--include", in.Dir)
		if err != nil {
			return err
		}
		sub := in.Sub
		if sub == "" || path.Clean(sub) != sub || path.IsAbs(sub) || sub == ".." || strings.HasPrefix(sub, "../") || strings.Contains(sub, "@@") {
			return fmt.Errorf("--include %s=%s: want a folder of the store, such as scripts", in.Dir, sub)
		}
		for _, other := range []string{c.project, c.store} {
			if _, in := under(other, dir); in {
				return fmt.Errorf("--include %s is in %s, which capture reads already", dir, other)
			}
			if _, in := under(dir, other); in {
				return fmt.Errorf("--include %s holds %s; include a folder beside it", dir, other)
			}
		}
		rel := "store/" + sub
		for p := range c.files {
			if p == rel || strings.HasPrefix(p, rel+"/") || strings.HasPrefix(rel, p+"/") {
				return fmt.Errorf("--include %s=%s: the store holds %s already", in.Dir, sub, p)
			}
		}
		c.addMap(dir, "@@ROOT@@/"+rel)
		if err := c.readTree(dir, rel, true, nil); err != nil {
			return err
		}
	}
	return nil
}

// readTree reads every file under dir into the template under rel, but a .git, folder or file. With pick, each file
// and folder is first given to it: it may skip it (a folder with all it holds), and says whether it is rewritten;
// without, every file is taken with rewrite.
func (c *capturer) readTree(dir, rel string, rewrite bool, pick func(rel string) (skip, rewrite bool, err error)) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		r, err := filepath.Rel(dir, p)
		if err != nil || r == "." {
			return err
		}
		r = rel + "/" + filepath.ToSlash(r)
		if d.Name() == ".git" { // a repository's history, never a fixture's: a pack is its files
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		re := rewrite
		if pick != nil {
			skip, w, err := pick(r)
			switch {
			case err != nil:
				return err
			case skip && d.IsDir():
				return filepath.SkipDir
			case skip:
				return nil
			}
			re = w
		}
		info, err := d.Info()
		switch {
		case err != nil:
			return err
		case info.IsDir():
			return nil
		case !info.Mode().IsRegular():
			return fmt.Errorf("%s is not a file or a folder; a fixture holds only those", p)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		c.files[r] = &capFile{data: data, orig: data, exec: info.Mode()&0o111 != 0, rewrite: re}
		return nil
	})
}

// readProject reads the project's committed files from its HEAD, as they are, and its commits as git.yaml holds
// them. It refuses a committed file that differs from HEAD, a file outside .factory/ that is not committed, a
// submodule, a link, and a committed .factory/.
func (c *capturer) readProject() ([]commit, error) {
	// git diff would refresh the project's index, and write it: the files are compared with HEAD's here instead.
	out, err := c.gitOut("ls-files", "-z", "--others", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	var loose []string
	for _, p := range nulList(out) {
		if p != ".factory/" && !strings.HasPrefix(p, ".factory/") {
			loose = append(loose, p)
		}
	}
	if len(loose) > 0 {
		return nil, fmt.Errorf("the project holds %s, not committed and outside .factory/; a fixture holds only the project's commits and .factory/",
			strings.Join(loose, ", "))
	}
	if ok, err := c.hasCommit(); err != nil || !ok {
		return []commit{}, err // a repository with no commit: git.yaml has none
	}
	if out, err = c.gitOut("ls-tree", "-r", "-z", "--full-tree", "HEAD"); err != nil {
		return nil, err
	}
	committed := map[string]bool{}
	var changed []string
	for _, entry := range nulList(out) {
		meta, name, _ := strings.Cut(entry, "\t")
		fields := strings.Fields(meta) // mode, type, object
		switch {
		case len(fields) != 3:
			return nil, fmt.Errorf("git ls-tree: %q", entry)
		case fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755"):
			return nil, fmt.Errorf("the project commits %s as a %s %s; a fixture's project holds files only", name, fields[0], fields[1])
		case name == ".factory" || strings.HasPrefix(name, ".factory/"):
			return nil, fmt.Errorf("the project commits %s; a fixture keeps .factory/ out of the project's commits", name)
		}
		data, err := c.gitOut("cat-file", "blob", fields[2])
		if err != nil {
			return nil, err
		}
		if now, err := os.ReadFile(filepath.Join(c.project, filepath.FromSlash(name))); err != nil || !bytes.Equal(now, data) {
			changed = append(changed, name)
		}
		c.files["proj/"+name] = &capFile{data: data, orig: data, exec: fields[0] == "100755"}
		committed[name] = true
	}
	if len(changed) > 0 {
		return nil, fmt.Errorf("the project's %s differ from its HEAD; commit them, or put them back, before capture",
			strings.Join(changed, ", "))
	}
	return c.readCommits(committed)
}

// readCommits reads the commits that lead to HEAD, oldest first, each with the files it changed that HEAD holds. A
// file is committed in the last commit that changed it, since the generator commits each file as HEAD has it; a commit
// left with no file is dropped, with a warning.
func (c *capturer) readCommits(committed map[string]bool) ([]commit, error) {
	out, err := c.gitOut("rev-list", "--reverse", "--first-parent", "HEAD")
	if err != nil {
		return nil, err
	}
	var commits []commit
	lastOf := map[string]int{}
	for _, id := range strings.Fields(string(out)) {
		msg, err := c.gitOut("log", "-1", "--format=%B", id)
		if err != nil {
			return nil, err
		}
		files, err := c.gitOut("log", "-1", "--format=", "--name-only", "-z", "--diff-merges=first-parent", id)
		if err != nil {
			return nil, err
		}
		commits = append(commits, commit{Message: strings.TrimRight(string(msg), "\n")})
		for _, f := range nulList(files) {
			if committed[f] {
				lastOf[f] = len(commits) - 1
			}
		}
	}
	for _, f := range names(lastOf) {
		commits[lastOf[f]].Files = append(commits[lastOf[f]].Files, f)
	}
	var kept []commit
	for _, cm := range commits {
		if len(cm.Files) == 0 {
			fmt.Fprintf(c.warn, "warning: the commit %q changes no file that HEAD holds as it is; the fixture leaves it out\n", firstLine(cm.Message))
			continue
		}
		kept = append(kept, cm)
	}
	return kept, nil
}

func firstLine(s string) string { line, _, _ := strings.Cut(s, "\n"); return line }

// hasCommit is whether the project's HEAD is a commit: a repository made with git init has none until its first.
func (c *capturer) hasCommit() (bool, error) {
	cmd := gitCommand(c.project, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return false, nil
	}
	return false, fmt.Errorf("git rev-parse HEAD in %s: %w\n%s", c.project, err, stderr.Bytes())
}

// gitOut runs git in the project and returns what it wrote.
func (c *capturer) gitOut(args ...string) ([]byte, error) {
	cmd := gitCommand(c.project, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s in %s: %w\n%s", strings.Join(args, " "), c.project, err, stderr.Bytes())
	}
	return out, nil
}

// nulList is the entries of git's -z output.
func nulList(out []byte) []string {
	var list []string
	for _, s := range strings.Split(string(out), "\x00") {
		if s != "" {
			list = append(list, s)
		}
	}
	return list
}

// readFactory reads the project's .factory/, rewritten, but for another run's folder; the run's own ledger and
// run.json are read on their own.
func (c *capturer) readFactory() error {
	c.addMap(c.project, "@@ROOT@@/proj")
	runRel := "proj/.factory/runs/" + c.runID
	return c.readTree(filepath.Join(c.project, ".factory"), "proj/.factory", true, func(rel string) (bool, bool, error) {
		if dir, name := path.Split(rel); dir == "proj/.factory/runs/" && name != c.runID {
			return true, false, nil
		}
		if slices.Contains(run.KeptFolders, strings.TrimPrefix(rel, runRel+"/")) { // it can have skills of a private folder
			return true, false, nil
		}
		for _, ex := range c.exclude {
			if rel == runRel+"/"+ex || strings.HasPrefix(rel, runRel+"/"+ex+"/") {
				return true, false, nil
			}
		}
		return rel == runRel+"/ledger.jsonl" || rel == runRel+"/run.json", true, nil
	})
}

// checkExcludes checks the paths the caller leaves out of the run's folder: each names a file or folder in it, and
// neither run.json nor the ledger.
func (c *capturer) checkExcludes(excludes []string) error {
	dir := run.Dir(c.project, c.runID)
	for _, ex := range excludes {
		switch {
		case ex == "" || ex == "." || path.IsAbs(ex) || path.Clean(ex) != ex || ex == ".." || strings.HasPrefix(ex, "../"):
			return fmt.Errorf("--exclude %q: want a path in the run's folder, such as transcripts", ex)
		case ex == "run.json" || ex == "ledger.jsonl":
			return fmt.Errorf("--exclude %s: a fixture's run holds its run.json and its ledger", ex)
		}
		if _, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(ex))); err != nil {
			return fmt.Errorf("--exclude %s names nothing in %s: %w", ex, dir, err)
		}
	}
	c.exclude = excludes
	return nil
}

// readRunState writes run.json through internal/run with no ledger anchor, which the generator sets, into the
// template folder tmpl, and reads it back to rewrite.
func (c *capturer) readRunState(tmpl string) error {
	rel := "proj/.factory/runs/" + c.runID + "/run.json"
	dir := filepath.Join(tmpl, filepath.FromSlash(path.Dir(rel)))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	s := *c.state
	s.Ledger = ledger.Anchor{}
	if err := s.Save(dir); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil {
		return err
	}
	c.files[rel] = &capFile{data: data, orig: data, rewrite: true}
	return nil
}

// addLedger adds the ledger, each line as ledgerLine writes it.
func (c *capturer) addLedger() {
	var b strings.Builder
	for _, line := range ledgerLines(c.ledger) {
		b.WriteString(c.ledgerLine(line))
		b.WriteByte('\n')
	}
	c.files["proj/.factory/runs/"+c.runID+"/ledger.jsonl"] = &capFile{data: []byte(b.String()), orig: c.ledger, rewrite: true}
}

// ledgerLine is a line of the ledger as the template holds it: its fields in their order, but schema, seq, prev
// and the login name of a person who answered (a fixture is public), and its time from the run's start. readRun read
// every line.
func (c *capturer) ledgerLine(line string) string {
	dec := json.NewDecoder(strings.NewReader(line))
	var b strings.Builder
	b.WriteByte('{')
	if _, err := dec.Token(); err != nil {
		return line
	}
	n := 0
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		var raw json.RawMessage
		if err != nil || !ok || dec.Decode(&raw) != nil {
			return line
		}
		switch key {
		case "schema", "seq", "prev", "ygg.person.login":
			continue
		case "time":
			var tm time.Time
			if json.Unmarshal(raw, &tm) == nil {
				raw = json.RawMessage(`"` + timeMarkOf(c.offset(tm)) + `"`)
			}
		}
		if n > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(raw)
		n++
	}
	b.WriteByte('}')
	return b.String()
}

// timeMarkOf is the time placeholder of an offset from the run's start.
func timeMarkOf(d time.Duration) string {
	return "@@T+" + strconv.FormatInt(d.Milliseconds(), 10) + "@@"
}

// rewrite writes the placeholders in every text file that is rewritten: first the paths and the times, then the hash
// of each file those changed, as it was before.
func (c *capturer) rewrite() {
	for _, rel := range c.paths() {
		f := c.files[rel]
		if f.rewrite && isText(f.data) {
			f.data = []byte(c.writeTimes(rel, c.writePaths(string(f.data))))
		}
	}
	hashes := map[string]string{} // sha256 of a changed file as it was: its path
	runRel := "proj/.factory/runs/" + c.runID + "/"
	for _, rel := range c.paths() {
		f := c.files[rel]
		// The generator writes the ledger and run.json after the hashes, so neither is a hash's file (Load).
		if !f.rewrite || bytes.Equal(f.data, f.orig) || rel == runRel+"ledger.jsonl" || rel == runRel+"run.json" {
			continue
		}
		sum := sha256.Sum256(f.orig)
		if h := hex.EncodeToString(sum[:]); hashes[h] == "" {
			hashes[h] = rel
		}
	}
	if c.configHash != "" {
		hashes[c.configHash] = "factory.yaml"
	}
	c.checkConfigHash(hashes)
	for _, rel := range c.paths() {
		f := c.files[rel]
		if f.rewrite && isText(f.data) {
			f.data = []byte(sha256Hex.ReplaceAllStringFunc(string(f.data), func(h string) string {
				if target := hashes[h]; target != "" && target != rel {
					return "@@SHA256:" + target + "@@"
				}
				return h
			}))
		}
	}
}

// checkConfigHash warns when run.json's config_sha256 will not be the hash of the generated factory.yaml: it is
// neither a hash that becomes the fixture's factory.yaml's, nor the hash of a factory.yaml the rewrite left as it was.
func (c *capturer) checkConfigHash(hashes map[string]string) {
	h, f := c.state.ConfigSHA256, c.files["factory.yaml"]
	if h == "" || f == nil || hashes[h] == "factory.yaml" {
		return
	}
	if sum := sha256.Sum256(f.orig); bytes.Equal(f.data, f.orig) && hex.EncodeToString(sum[:]) == h {
		return
	}
	fmt.Fprintf(c.warn, "warning: run.json's config_sha256 %s is the hash of neither the run's config nor the fixture's factory.yaml; it stays as it is, so the generated run's config hash will not match its factory.yaml\n", h)
}

// isText is whether data is text the placeholders are written in: valid UTF-8 with no NUL.
func isText(data []byte) bool { return utf8.Valid(data) && !bytes.Contains(data, []byte{0}) }

// writePaths writes @@ROOT@@/... for every path of the run's folders in text: a path starts where no path character
// and no slash comes before it, or after file://, and ends where a slash or no path character follows.
func (c *capturer) writePaths(text string) string {
	var b strings.Builder
	for i := 0; i < len(text); {
		if text[i] == '/' && (i == 0 || !pathChar(text[i-1]) && text[i-1] != '/' || afterFileURL(text, i)) {
			if m, ok := c.pathAt(text[i:]); ok {
				b.WriteString(m.new)
				i += len(m.old)
				continue
			}
		}
		b.WriteByte(text[i])
		i++
	}
	return b.String()
}

// pathAt is the longest map whose old path text starts with.
func (c *capturer) pathAt(text string) (pathMap, bool) {
	for _, m := range c.maps {
		if strings.HasPrefix(text, m.old) && (len(text) == len(m.old) || !pathChar(text[len(m.old)]) || text[len(m.old)] == '/') {
			return m, true
		}
	}
	return pathMap{}, false
}

// afterFileURL is whether the path at i in text is a file URL's, after file://, as in file:///srv/x.
func afterFileURL(text string, i int) bool {
	return i >= 7 && strings.EqualFold(text[i-7:i], "file://")
}

// pathChar is a character of a file's name.
func pathChar(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '.' || b == '_' || b == '-' || b == '+'
}

// writeTimes writes @@T+<ms>@@ for every RFC 3339 time in text inside the run's span, and warns of every other time,
// with the file, rel, and its line.
func (c *capturer) writeTimes(rel, text string) string {
	var b strings.Builder
	at := 0
	for _, m := range rfc3339Time.FindAllStringIndex(text, -1) {
		b.WriteString(text[at:m[0]])
		at = m[1]
		s := text[m[0]:m[1]]
		tm, err := time.Parse(time.RFC3339Nano, s)
		if err == nil && !tm.Before(c.start) && !tm.After(c.end) {
			b.WriteString(timeMarkOf(c.offset(tm)))
			continue
		}
		b.WriteString(s)
		fmt.Fprintf(c.warn, "warning: %s:%d: %s is outside the run's span, %s to %s; it stays as it is, so it will age\n",
			rel, lineAt(text, m[0]), s, c.start.Format(time.RFC3339Nano), c.end.Format(time.RFC3339Nano))
	}
	b.WriteString(text[at:])
	return b.String()
}

// lineAt is the line, from 1, of the byte at i in text.
func lineAt(text string, i int) int { return strings.Count(text[:i], "\n") + 1 }

// refuse refuses the fixture in dir when a file of it, or its path, names a home folder (/home/<name>, /Users/<name>
// or $HOME), a session id, a scratchpad path, the web app's address or a session trailer: the error names each file
// and line, line 0 for its path.
func (c *capturer) refuse(dir string) error { return refuseIn(dir, os.Getenv("HOME")) }

// refuseIn is refuse with the capturing user's home folder given: home, or "" for none. A test of the committed
// fixtures, which were captured on another machine, scans with none: the patterns are what count there. A file under
// dir/template is named by its path from there, any other by its path from dir.
func refuseIn(dir, home string) error {
	var found []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(filepath.Join(dir, "template"), p)
		if err != nil || strings.HasPrefix(rel, "..") {
			rel, _ = filepath.Rel(dir, p)
		}
		rel = filepath.ToSlash(rel)
		// The file's path is scanned as its line 0, then its text.
		text := rel + "\n" + string(data)
		report := func(i int, what string) {
			found = append(found, fmt.Sprintf("%s:%d: %s", rel, lineAt(text, i)-1, what))
		}
		homes := map[int]bool{}
		for _, m := range homeFolder.FindAllStringSubmatchIndex(text, -1) {
			homes[m[2]] = true
			report(m[2], "a home folder, "+text[m[2]:m[3]])
		}
		// The capturing user's home, wherever it is, alone or with more after a slash.
		if home != "" && home != "/" {
			for i := 0; ; {
				j := strings.Index(text[i:], home)
				if j < 0 {
					break
				}
				at, end := i+j, i+j+len(home)
				i = at + 1
				if (at == 0 || !pathChar(text[at-1]) && text[at-1] != '/' && text[at-1] != '@' || afterFileURL(text, at)) &&
					(end == len(text) || !pathChar(text[end])) && !homes[at] {
					report(at, "the home folder, "+home)
				}
			}
		}
		for _, m := range webApp.FindAllStringIndex(text, -1) {
			report(m[0], "a link to the web app, "+text[m[0]:m[1]])
		}
		for _, m := range sessionTrailer.FindAllStringIndex(text, -1) {
			report(m[0], "a session trailer")
		}
		for _, m := range sessionID.FindAllStringIndex(text, -1) {
			report(m[0], "a session id")
		}
		for i := 0; ; {
			j := strings.Index(text[i:], scratchpad)
			if j < 0 {
				break
			}
			report(i+j, "a scratchpad path")
			i += j + len(scratchpad)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(found) > 0 {
		return fmt.Errorf("the fixture would hold what no fixture may, so nothing is written:\n  %s", strings.Join(found, "\n  "))
	}
	return nil
}

// writeGit writes git.yaml: the comment, then the commits.
func writeGit(p string, commits []commit) error {
	type flowCommit struct {
		Message string   `yaml:"message"`
		Files   []string `yaml:"files,flow"`
	}
	var g struct {
		Commits []flowCommit `yaml:"commits"`
	}
	for _, cm := range commits {
		g.Commits = append(g.Commits, flowCommit(cm))
	}
	body, err := encodeYAML(g)
	if err != nil {
		return err
	}
	return writeFile(p, append([]byte(gitHeader), body...), false)
}

// writeFixtureYAML writes fixture.yaml: the comment, then the fixture with the one state captured and no golden digest.
func writeFixtureYAML(p, runID string, o Options) error {
	type state struct {
		Since     string `yaml:"since"`
		LastVisit string `yaml:"last_visit"`
		Adds      string `yaml:"adds"`
	}
	f := struct {
		ID          string            `yaml:"id"`
		Version     int               `yaml:"version"`
		Run         string            `yaml:"run"`
		Description string            `yaml:"description"`
		States      map[string]state  `yaml:"states"`
		LastVisits  map[string]string `yaml:"last_visits"`
		Golden      map[string]string `yaml:"golden"`
	}{o.ID, o.Version, runID, o.Description,
		map[string]state{o.State: {Since: formatDuration(o.Since), LastVisit: o.LastVisit}},
		map[string]string{o.LastVisit: formatDuration(o.LastVisitAt)}, map[string]string{}}
	body, err := encodeYAML(f)
	if err != nil {
		return err
	}
	var head strings.Builder
	if o.Comment != "" {
		for _, line := range strings.Split(strings.TrimRight(o.Comment, "\n"), "\n") {
			head.WriteString(strings.TrimRight("# "+line, " ") + "\n")
		}
	}
	return writeFile(p, append([]byte(head.String()), body...), false)
}

// encodeYAML writes v as YAML, indented by two spaces.
func encodeYAML(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// formatDuration writes a duration as ParseDuration reads it, with days: 1d15h, 2h, 1s500ms, 0.
func formatDuration(d time.Duration) string {
	if d == 0 {
		return "0"
	}
	var b strings.Builder
	for _, u := range []struct {
		name string
		unit time.Duration
	}{{"d", 24 * time.Hour}, {"h", time.Hour}, {"m", time.Minute}, {"s", time.Second}, {"ms", time.Millisecond}} {
		if n := d / u.unit; n > 0 {
			b.WriteString(strconv.FormatInt(int64(n), 10) + u.name)
			d -= n * u.unit
		}
	}
	return b.String()
}

// Map is a folder or file outside the project and the store that the run names, Old, and the place of the fixture,
// New, that the template writes for it: a slash path from the fixture's root, such as proj or store/realms. Nothing
// is copied from Old.
type Map struct{ Old, New string }

// Include is a folder outside the project and the store that the run reads, copied into the fixture's store/<Sub>.
type Include struct{ Dir, Sub string }
