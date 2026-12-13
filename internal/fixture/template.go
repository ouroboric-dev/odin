// Package fixture keeps the runs that Impeccable's judges of the graph viewer are served (impeccable records with
// their context, design §9). A fixture is a template: a run, its project and its store, with every time a duration
// from the run's start and every path of the output folder a placeholder. Generate turns it into a real run from its
// own clock, so judges who generate it on any machine, on any day, see the same ages.
//
// A fixture is a folder, <id>/<version>, that holds:
//
//   - fixture.yaml: id, version, run (the run id), description, states (by name: since, the default time from the
//     last event to now; last_visit, a name of last_visits; adds, a ledger file under states/, or empty),
//     last_visits (by name: a duration from the run's start), and golden (by state name: a SHA-256 of the output,
//     see Digest; empty before there is one). A name of a state or a last visit is lower-case letters, digits and
//     dashes.
//   - template/: factory.yaml, store/ and proj/, copied into the output folder; and git.yaml, the project's commits
//     (message, files) in order. proj/ holds no .git: the generator builds it, and no visit.json: the generator
//     writes it.
//   - states/: what the states add to the template's run. A state's adds file, states/<adds>, holds ledger lines in
//     the template's form, appended after the template's ledger, every one at or after its last line; its first line
//     may be {"run": {...}}, a JSON merge patch (RFC 7386) of run.json, for the fields the state changes. The folder
//     states/<state>/files/, when there is one, holds files laid out as in template/, which the state adds to the
//     output, placeholders written: a file the template has, git.yaml, the ledger, run.json and visit.json are
//     refused.
//
// In every text file of template/, three placeholders stand for what only the generation knows:
//
//   - @@ROOT@@ is the output folder's absolute path.
//   - @@T+<ms>@@ is the run's start plus <ms> milliseconds, written in UTC, as 2026-12-12T10:00:00.000Z.
//   - @@SHA256:<path>@@ is the SHA-256, in hex, of the output file at <path> from the output folder, after its own
//     placeholders are written: a hash of a file that holds a path, such as config_sha256 of factory.yaml.
//
// The run's ledger, proj/.factory/runs/<run>/ledger.jsonl, holds one event per line without schema, seq or prev,
// each with "time":"@@T+<ms>@@". The generator writes it through internal/ledger, which sets the three.
package fixture

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/run"
	"go.yaml.in/yaml/v3"
)

// Template is a fixture as Load read it, every file of its template in memory.
type Template struct {
	Dir         string                   // the fixture's folder
	ID          string                   // the fixture's id: waiting-contract-gate in waiting-contract-gate/1
	Version     int                      // its version, from 1
	Run         string                   // the run's id
	Description string                   // what the run is, in a line
	States      map[string]State         // by name
	LastVisits  map[string]time.Duration // by name: a duration from the run's start
	// Golden is by state name: the Digest of a generation with a fixed clock, or none before the version is merged.
	// A merged version's golden never changes.
	Golden map[string]string

	files   []file   // template/ but git.yaml and the ledger, in path order
	events  []event  // the ledger's lines, in order
	commits []commit // git.yaml's commits, in order
}

// State is one state of a fixture's run.
type State struct {
	Since     time.Duration // the default time from the last event to now
	LastVisit string        // a name of Template.LastVisits: when the operator last looked at the run
	Adds      string        // a ledger file under states/ whose events the state adds to the run's, or ""

	runData []byte  // run.json's template with the adds file's merge, or nil: the template's
	events  []event // the adds file's lines, after the template's
	files   []file  // states/<state>/files/, by their slash path from the output folder, in path order
}

// file is a file or folder of template/, by its slash path from template/.
type file struct {
	rel  string
	dir  bool
	exec bool
	text bool // valid UTF-8 with no NUL: placeholders are written in it
	data []byte
}

// event is a line of the template's ledger and its time, as an offset from the run's start.
type event struct {
	line   string
	name   gungnir.EventName
	offset time.Duration
}

// commit is one commit of git.yaml.
type commit struct {
	Message string   `yaml:"message"`
	Files   []string `yaml:"files"`
}

const (
	gitFile     = "git.yaml"
	visitFile   = "visit.json"               // the output's record of the operator's last look, which Generate writes
	maxDuration = 100 * 365 * 24 * time.Hour // no duration of a fixture is longer
)

var (
	idPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// placeholder finds every placeholder, known or not: @@, a capital letter, then no @ or space up to @@. A diff's
	// hunk header (@@ -1,3 +1,3 @@) is none.
	placeholder = regexp.MustCompile(`@@([A-Z][^@\s]*)@@`)
	timeMark    = regexp.MustCompile(`^T\+([0-9]+)$`)
	dayPattern  = regexp.MustCompile(`^([0-9]+)d(.*)$`)
)

// ParseDuration parses a Go duration, such as 2h or 1500ms, with one more unit in front: d, 24 hours, as in 1d15h. A
// duration is never negative.
func ParseDuration(s string) (time.Duration, error) {
	bad := fmt.Errorf("duration %q: want a Go duration, with d for days, such as 1d15h, 2h or 0", s)
	var days, d time.Duration
	rest := s
	if m := dayPattern.FindStringSubmatch(s); m != nil {
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || n > int64(maxDuration/(24*time.Hour)) {
			return 0, bad
		}
		days, rest = time.Duration(n)*24*time.Hour, m[2]
		if rest == "" {
			return days, nil
		}
	}
	if strings.HasPrefix(rest, "-") || strings.HasPrefix(rest, "+") {
		return 0, fmt.Errorf("duration %q: a duration has no sign", s)
	}
	d, err := time.ParseDuration(rest)
	if err != nil || d > maxDuration-days { // not days+d, which a long d wraps round
		return 0, bad
	}
	return days + d, nil
}

// wholeMS parses s with ParseDuration and refuses a part of a millisecond: every time a fixture writes is a whole
// millisecond.
func wholeMS(what, s string) (time.Duration, error) {
	d, err := ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", what, err)
	}
	if d%time.Millisecond != 0 {
		return 0, fmt.Errorf("%s: %s is not a whole number of milliseconds", what, s)
	}
	return d, nil
}

// Load reads the fixture in dir and checks it: fixture.yaml, every placeholder of template/, the ledger's lines,
// run.json against this build's run format, and git.yaml. A fixture that Load accepts generates.
func Load(dir string) (*Template, error) {
	t, err := loadFixture(dir)
	if err != nil {
		return nil, err
	}
	if err := t.readTemplate(); err != nil {
		return nil, err
	}
	if err := t.checkPlaceholders(); err != nil {
		return nil, err
	}
	if err := t.readLedger(); err != nil {
		return nil, err
	}
	if err := t.checkRunState(); err != nil {
		return nil, err
	}
	if err := t.readCommits(); err != nil {
		return nil, err
	}
	if err := t.readStates(); err != nil {
		return nil, err
	}
	return t, nil
}

// loadFixture reads and checks fixture.yaml.
func loadFixture(dir string) (*Template, error) {
	p := filepath.Join(dir, "fixture.yaml")
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var f struct {
		ID          string `yaml:"id"`
		Version     int    `yaml:"version"`
		Run         string `yaml:"run"`
		Description string `yaml:"description"`
		States      map[string]struct {
			Since     string `yaml:"since"`
			LastVisit string `yaml:"last_visit"`
			Adds      string `yaml:"adds"`
		} `yaml:"states"`
		LastVisits map[string]string `yaml:"last_visits"`
		Golden     map[string]string `yaml:"golden"`
	}
	if err := strictYAML(data, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	t := &Template{Dir: dir, ID: f.ID, Version: f.Version, Run: f.Run, Description: f.Description, Golden: f.Golden,
		States: map[string]State{}, LastVisits: map[string]time.Duration{}}
	switch {
	case !idPattern.MatchString(f.ID):
		return nil, fmt.Errorf("%s: id %q: want lower-case letters, digits and dashes", p, f.ID)
	case f.Version < 1:
		return nil, fmt.Errorf("%s: version %d: want a whole number from 1", p, f.Version)
	case !run.ValidID(f.Run):
		return nil, fmt.Errorf("%s: run %q is not a run id", p, f.Run)
	case len(f.States) == 0:
		return nil, fmt.Errorf("%s: no states; a fixture has at least one", p)
	}
	for name, d := range f.Golden {
		if _, ok := f.States[name]; !ok {
			return nil, fmt.Errorf("%s: golden %s is not a state", p, name)
		}
		if !digestPattern.MatchString(d) {
			return nil, fmt.Errorf("%s: golden %s: %q: want a SHA-256 in 64 lower-case hex digits", p, name, d)
		}
	}
	// A state's name is a folder of states/, so every name is checked before a path is made of it.
	for name := range f.States {
		if !nameWord.MatchString(name) {
			return nil, fmt.Errorf("%s: state %q: want lower-case letters, digits and dashes", p, name)
		}
	}
	for name, s := range f.LastVisits {
		if !nameWord.MatchString(name) {
			return nil, fmt.Errorf("%s: last visit %q: want lower-case letters, digits and dashes", p, name)
		}
		if t.LastVisits[name], err = wholeMS(fmt.Sprintf("%s: last visit %s", p, name), s); err != nil {
			return nil, err
		}
	}
	for name, s := range f.States {
		since, err := wholeMS(fmt.Sprintf("%s: state %s: since", p, name), s.Since)
		if err != nil {
			return nil, err
		}
		if _, ok := t.LastVisits[s.LastVisit]; !ok {
			return nil, fmt.Errorf("%s: state %s: last_visit %q is not a name of last_visits", p, name, s.LastVisit)
		}
		if s.Adds != "" {
			if s.Adds != path.Base(s.Adds) || strings.HasPrefix(s.Adds, ".") {
				return nil, fmt.Errorf("%s: state %s: adds %q: want the name of a file in states/", p, name, s.Adds)
			}
			if _, err := os.Stat(filepath.Join(dir, "states", s.Adds)); err != nil {
				return nil, fmt.Errorf("%s: state %s: %w", p, name, err)
			}
		}
		t.States[name] = State{Since: since, LastVisit: s.LastVisit, Adds: s.Adds}
	}
	return t, nil
}

// strictYAML decodes data into v and refuses a field v does not have.
func strictYAML(data []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	return dec.Decode(v)
}

// ledgerRel is the run's ledger, from template/.
func (t *Template) ledgerRel() string { return "proj/.factory/runs/" + t.Run + "/ledger.jsonl" }

// runRel is the run's run.json, from template/.
func (t *Template) runRel() string { return "proj/.factory/runs/" + t.Run + "/run.json" }

// readTemplate reads every file and folder of template/ into t.files, all but git.yaml and the ledger. It refuses a
// symlink, anything that is not a file or a folder, a name with @@ in it, a .git anywhere, and visit.json.
func (t *Template) readTemplate() error {
	root := filepath.Join(t.Dir, "template")
	for _, need := range []string{"factory.yaml", "store", "proj", gitFile, t.ledgerRel(), t.runRel()} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(need))); err != nil {
			return fmt.Errorf("the template has no %s: %w", need, err)
		}
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.Name() == ".git" {
			return fmt.Errorf("template/%s: a template holds no .git; the generator builds the project's repository from %s, and a pack is its files", rel, gitFile)
		}
		if strings.Contains(d.Name(), "@@") {
			return fmt.Errorf("template/%s has @@ in its name; a placeholder is written in a file's text, never in a name", rel)
		}
		if rel == visitFile {
			return fmt.Errorf("template/%s: the generator writes %s, the operator's last look; a template holds none", rel, visitFile)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			t.files = append(t.files, file{rel: rel, dir: true})
			return nil
		case !info.Mode().IsRegular():
			return fmt.Errorf("%s is not a file or a folder; a template holds only those", p)
		case rel == gitFile || rel == t.ledgerRel():
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		t.files = append(t.files, file{rel: rel, exec: info.Mode()&0o111 != 0, data: data,
			text: utf8.Valid(data) && !bytes.Contains(data, []byte{0})})
		return nil
	})
}

// fileOf is the template's file at rel, or nil.
func (t *Template) fileOf(rel string) *file {
	for i := range t.files {
		if t.files[i].rel == rel && !t.files[i].dir {
			return &t.files[i]
		}
	}
	return nil
}

// checkPlaceholders checks every placeholder of every text file: each is one of the three, and a hash names a file of
// the output that has no hash placeholder itself and is not run.json.
func (t *Template) checkPlaceholders() error {
	for _, f := range t.files {
		if f.text {
			if err := t.checkText("template/"+f.rel, string(f.data)); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkText checks the placeholders of text, a file of the fixture or a line of it, which where names.
func (t *Template) checkText(where, text string) error {
	for _, m := range placeholder.FindAllStringSubmatch(text, -1) {
		mark := m[1]
		switch {
		case mark == "ROOT":
		case timeMark.MatchString(mark):
			if _, err := offsetOf(mark); err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
		case strings.HasPrefix(mark, "SHA256:"):
			target := strings.TrimPrefix(mark, "SHA256:")
			f := t.fileOf(target)
			if f == nil || path.Clean(target) != target {
				return fmt.Errorf("%s: %s names no file of the template", where, m[0])
			}
			if target == t.runRel() {
				return fmt.Errorf("%s: %s names run.json, which Save rewrites after the hashes are written", where, m[0])
			}
			if f.text && strings.Contains(string(f.data), "@@SHA256:") {
				return fmt.Errorf("%s: %s names a file that holds a hash placeholder itself", where, m[0])
			}
		default:
			return fmt.Errorf("%s: %s is no placeholder; want @@ROOT@@, @@T+<ms>@@ or @@SHA256:<path>@@", where, m[0])
		}
	}
	return nil
}

// offsetOf is the offset of a time placeholder's mark, T+<ms>.
func offsetOf(mark string) (time.Duration, error) {
	m := timeMark.FindStringSubmatch(mark)
	if m == nil {
		return 0, fmt.Errorf("@@%s@@ is no time; want @@T+<ms>@@", mark)
	}
	ms, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || ms > maxDuration.Milliseconds() {
		return 0, fmt.Errorf("@@%s@@: the offset is too long", mark)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// readLedger reads the template's ledger into t.events and checks every line: no schema, seq or prev, a time that is
// one placeholder, the fixture's run, and nothing a ledger event does not hold. No event comes after the last.
func (t *Template) readLedger() error {
	p := filepath.Join(t.Dir, "template", filepath.FromSlash(t.ledgerRel()))
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if t.events, err = t.parseEvents(p, 1, string(data)); err != nil {
		return err
	}
	if len(t.events) == 0 {
		return fmt.Errorf("%s: no events; a run has at least one", p)
	}
	last := t.events[len(t.events)-1].offset
	for i, e := range t.events {
		if e.offset > last {
			return fmt.Errorf("%s:%d: the event comes after the last one, which the generator puts at now minus since", p, i+1)
		}
	}
	return nil
}

// parseEvents parses the lines of a ledger template, of the file p from its line first.
func (t *Template) parseEvents(p string, first int, text string) ([]event, error) {
	var events []event
	for i, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if line == "" && text == "" {
			break
		}
		where := fmt.Sprintf("%s:%d", p, first+i)
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			return nil, fmt.Errorf("%s: %w", where, err)
		}
		for _, k := range []string{"schema", "seq", "prev"} {
			if _, ok := fields[k]; ok {
				return nil, fmt.Errorf("%s: the line holds %s, which the ledger sets", where, k)
			}
		}
		var tm string
		if err := json.Unmarshal(fields["time"], &tm); err != nil || !placeholder.MatchString(tm) || placeholder.FindString(tm) != tm {
			return nil, fmt.Errorf(`%s: want "time":"@@T+<ms>@@"`, where)
		}
		offset, err := offsetOf(strings.Trim(tm, "@"))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", where, err)
		}
		if err := t.checkText(where, line); err != nil {
			return nil, err
		}
		// The line decodes as an event once its placeholders are written: any root, time and hash do.
		e, err := decodeEvent(expand(line, "/root", time.Unix(0, 0), func(string) string { return strings.Repeat("0", 64) }))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", where, err)
		}
		if e.Run != t.Run {
			return nil, fmt.Errorf("%s: the event is of run %q, the fixture's run is %s", where, e.Run, t.Run)
		}
		events = append(events, event{line: line, name: e.Name, offset: offset})
	}
	return events, nil
}

// decodeEvent decodes a ledger line whose placeholders are written, and refuses a field an event does not hold: the
// ledger would drop it.
func decodeEvent(line string) (gungnir.Event, error) {
	var e gungnir.Event
	dec := json.NewDecoder(strings.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&e); err != nil {
		return e, err
	}
	if e.Time.IsZero() {
		return e, errors.New("the event has no time")
	}
	return e, nil
}

// checkRunState checks that run.json, its placeholders written, is a run.json this build loads and saves, of the
// fixture's run.
func (t *Template) checkRunState() error {
	f := t.fileOf(t.runRel())
	if f == nil || !f.text {
		return fmt.Errorf("template/%s is not a text file", t.runRel())
	}
	return t.checkRunText("template/"+path.Dir(t.runRel()), f.data)
}

// checkRunText checks that data, a run.json's template in the folder that dir names, is a run.json of the fixture's
// run once its placeholders are written.
func (t *Template) checkRunText(dir string, data []byte) error {
	text := expand(string(data), "/root", time.Unix(0, 0), func(string) string { return strings.Repeat("0", 64) })
	s, err := run.ParseState(dir, []byte(text))
	if err != nil {
		return err
	}
	if s.ID != t.Run {
		return fmt.Errorf("%s/run.json: the run is %q, the fixture's run is %s", dir, s.ID, t.Run)
	}
	return nil
}

// readCommits reads git.yaml: its commits, none or more, each with a message and files of proj/. With none, the
// project is a repository with no commit, as a project is before its first. A committed file holds no
// placeholder, so the commits' hashes are the same in every generation.
func (t *Template) readCommits() error {
	p := filepath.Join(t.Dir, "template", gitFile)
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	var g struct {
		Commits []commit `yaml:"commits"`
	}
	if err := strictYAML(data, &g); err != nil {
		return fmt.Errorf("%s: %w", p, err)
	}
	for i, c := range g.Commits {
		if strings.TrimSpace(c.Message) == "" || len(c.Files) == 0 {
			return fmt.Errorf("%s: commit %d: want a message and files", p, i+1)
		}
		for _, name := range c.Files {
			f := t.fileOf("proj/" + name)
			switch {
			case path.Clean(name) != name || strings.HasPrefix(name, "../") || path.IsAbs(name) || f == nil:
				return fmt.Errorf("%s: commit %d: %q is no file of proj/", p, i+1, name)
			case placeholder.Match(f.data):
				return fmt.Errorf("%s: commit %d: %s holds a placeholder, so its commit would change with each generation", p, i+1, name)
			}
		}
	}
	t.commits = g.Commits
	return nil
}

// expand writes the root and time placeholders of text, root for @@ROOT@@ and start plus the offset for @@T+<ms>@@,
// and the hash placeholders with sha of their path. The template was checked: every placeholder is known.
func expand(text, root string, start time.Time, sha func(rel string) string) string {
	return placeholder.ReplaceAllStringFunc(text, func(m string) string {
		mark := m[2 : len(m)-2]
		switch {
		case mark == "ROOT":
			return root
		case strings.HasPrefix(mark, "SHA256:"):
			if sha == nil {
				return m
			}
			return sha(strings.TrimPrefix(mark, "SHA256:"))
		}
		offset, err := offsetOf(mark)
		if err != nil {
			return m
		}
		return stamp(start.Add(offset))
	})
}

// stamp writes a time as the fixture writes every time: UTC, to the millisecond.
func stamp(tm time.Time) string { return tm.UTC().Format("2006-01-02T15:04:05.000Z") }

// names is the sorted names of a map, for a message.
func names[V any](m map[string]V) []string {
	var ns []string
	for n := range m {
		ns = append(ns, n)
	}
	slices.Sort(ns)
	return ns
}
