package fixture

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The project's repository is built with these, so its commits' hashes, and every byte of its .git, are the same in
// every generation.
const (
	gitDate  = "2026-01-01T00:00:00Z"
	gitName  = "impeccable-fixture"
	gitEmail = "fixture@example.invalid"
	gitMain  = "main"
)

// SeenKey is the page's localStorage key of when the person last looked at a run: it and the run's id (page.js,
// SEEN_KEY).
const SeenKey = "ygg-graph-seen:"

// rootPattern is the output folders Generate writes into: an absolute path whose characters need no quoting in JSON
// or YAML, so @@ROOT@@ can stand in any string of either.
var rootPattern = regexp.MustCompile(`^/[A-Za-z0-9._+/-]*$`)

// Generate writes the fixture's run in the given state into out, a folder that does not exist or is empty: the
// factory.yaml, the store and the project with its run, and visit.json. Its clock is now: the run's last event
// happens at now minus since, and every other time keeps its offset from it, so the run's start is now - since -
// <the last event's offset>. A since below 0 is the state's default. Every time is written in UTC, and now and since
// are whole milliseconds. Generate never deletes anything.
//
// The ledger is written through internal/ledger, each event at its own time, and run.json through internal/run, with
// its anchor set to the ledger's head. The project's repository is built with git from git.yaml, with fixed dates
// and names, and its index is read from HEAD with no file's stat data, so its .git is the same in every generation.
//
// visit.json is what the page keeps of the operator's last look at the run, which the judge's browser is given before
// it opens the page: {"key": "ygg-graph-seen:<run>", "value": {"ms": <unix ms>, "state": <the run's state then>}}.
func Generate(t *Template, state string, since time.Duration, now time.Time, out string) error {
	return t.generate(state, since, now, out, "")
}

// generate is Generate with the text of @@ROOT@@ given: rootText, or the absolute out when it is empty. The files are
// written into out; the placeholder, and so every hash of a file that holds it, is of rootText. A golden test gives
// the same rootText whatever folder it generates into.
func (t *Template) generate(state string, since time.Duration, now time.Time, out, rootText string) error {
	st, ok := t.States[state]
	if !ok {
		return fmt.Errorf("fixture %s/%d has no state %q; its states: %s", t.ID, t.Version, state, strings.Join(names(t.States), ", "))
	}
	if st.Adds != "" {
		return fmt.Errorf("state %s adds events (states/%s), and this generator cannot write such a state yet", state, st.Adds)
	}
	if since < 0 {
		since = st.Since
	}
	switch {
	case now.IsZero():
		return errors.New("no clock: want now")
	case !now.Equal(now.Truncate(time.Millisecond)) || since%time.Millisecond != 0:
		return fmt.Errorf("now %s and since %s: want whole milliseconds", now.Format(time.RFC3339Nano), since)
	}
	now = now.UTC()
	last := t.events[len(t.events)-1].offset
	start := now.Add(-since - last)
	visitAt := t.LastVisits[st.LastVisit]
	if visitAt > last+since {
		return fmt.Errorf("state %s: last visit %s, %s from the start, would come after now, %s from the start; want a longer since",
			state, st.LastVisit, visitAt, last+since)
	}
	seen, err := viewStateAt(t.events, visitAt)
	if err != nil {
		return fmt.Errorf("state %s: last visit %s: %w", state, st.LastVisit, err)
	}
	root, err := emptyFolder(out)
	if err != nil {
		return err
	}
	if rootText == "" {
		rootText = root
	}
	if err := t.writeFiles(root, rootText, start); err != nil {
		return err
	}
	if err := buildRepo(filepath.Join(root, "proj"), t.commits); err != nil {
		return err
	}
	if err := t.writeRun(root, rootText, start); err != nil {
		return err
	}
	return writeVisit(root, t.Run, start.Add(visitAt), seen)
}

// emptyFolder makes out, or checks that it is an empty folder, and returns its absolute path.
func emptyFolder(out string) (string, error) {
	root, err := filepath.Abs(out)
	if err != nil {
		return "", err
	}
	if !rootPattern.MatchString(root) {
		return "", fmt.Errorf("--out %s: want a path of letters, digits and . _ + - / only, so it can stand in the run's files as it is", root)
	}
	entries, err := os.ReadDir(root)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return root, os.MkdirAll(root, 0o755)
	case err != nil:
		return "", err
	case len(entries) > 0:
		return "", fmt.Errorf("%s is not empty; the generator writes into a new or empty folder, and deletes nothing", root)
	}
	return root, nil
}

// writeFiles writes every file and folder of the template into root, with rootText for @@ROOT@@, placeholders written: first the root's and the
// times, then the hashes, of the files as they are on disk.
func (t *Template) writeFiles(root, rootText string, start time.Time) error {
	var hashed []file
	for _, f := range t.files {
		p := filepath.Join(root, filepath.FromSlash(f.rel))
		if f.dir {
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
			continue
		}
		data := f.data
		if f.text {
			data = []byte(expand(string(f.data), rootText, start, nil))
			if bytes.Contains(data, []byte("@@SHA256:")) {
				hashed = append(hashed, file{rel: f.rel, exec: f.exec, data: data})
			}
		}
		if err := writeFile(p, data, f.exec); err != nil {
			return err
		}
	}
	h := &hasher{root: root}
	for _, f := range hashed {
		data := expand(string(f.data), rootText, start, h.sha)
		if err := writeFile(filepath.Join(root, filepath.FromSlash(f.rel)), []byte(data), f.exec); err != nil {
			return err
		}
	}
	return h.err
}

// hasher hashes the output's files by their path from the output folder, as expand takes them, and keeps the first
// error of a read.
type hasher struct {
	root string
	err  error
}

func (h *hasher) sha(rel string) string {
	data, err := os.ReadFile(filepath.Join(h.root, filepath.FromSlash(rel)))
	if err != nil && h.err == nil {
		h.err = err
	}
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

func writeFile(p string, data []byte, exec bool) error {
	mode := os.FileMode(0o644)
	if exec {
		mode = 0o755
	}
	if err := os.WriteFile(p, data, mode); err != nil {
		return err
	}
	return os.Chmod(p, mode) // as written, whatever the umask
}

// writeRun writes the run's ledger through internal/ledger, then sets run.json's anchor to its head through
// internal/run.
func (t *Template) writeRun(root, rootText string, start time.Time) error {
	dir := run.Dir(filepath.Join(root, "proj"), t.Run)
	h := &hasher{root: root}
	l, err := ledger.Open(filepath.Join(dir, "ledger.jsonl"), ledger.Anchor{})
	if err != nil {
		return err
	}
	for _, e := range t.events {
		ev, err := decodeEvent(expand(e.line, rootText, start, h.sha))
		if err == nil {
			err = h.err
		}
		if err != nil {
			l.Close()
			return err
		}
		if err := l.Append(ev); err != nil {
			l.Close()
			return err
		}
	}
	head := l.Head()
	if err := l.Close(); err != nil {
		return err
	}
	s, err := run.LoadState(dir)
	if err != nil {
		return err
	}
	s.Ledger = head
	return s.Save(dir)
}

// viewStateAt is the run's state, as the page reads it (run.view.run.state), at offset at from its start: after its
// last event by then. A gate that waits is stopped; a pause, a failure and the end are paused, failed and done; any
// other event is of a run whose process is at work, which holds the run's lock, so the run is running.
func viewStateAt(events []event, at time.Duration) (string, error) {
	var last *event
	for i := range events {
		if events[i].offset <= at {
			last = &events[i]
		}
	}
	if last == nil {
		return "", fmt.Errorf("%s from the start is before the run's first event", at)
	}
	switch last.name {
	case gungnir.EventGatePending:
		return string(run.StatusStopped), nil
	case gungnir.EventRunPaused:
		return string(run.StatusPaused), nil
	case gungnir.EventRunFailed:
		return string(run.StatusFailed), nil
	case gungnir.EventRunFinished:
		return string(run.StatusDone), nil
	}
	return string(run.StatusRunning), nil
}

// writeVisit writes visit.json: the page's key of the run's last look, and its value.
func writeVisit(root, runID string, at time.Time, state string) error {
	type value struct {
		MS    int64  `json:"ms"`
		State string `json:"state"`
	}
	v := struct {
		Key   string `json:"key"`
		Value value  `json:"value"`
	}{SeenKey + runID, value{at.UnixMilli(), state}}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(root, "visit.json"), append(data, '\n'), false)
}

// buildRepo makes proj a git repository with the commits, in order, each of its files as they are in proj. No user's
// config is read; the names and dates are fixed. The index is then read from HEAD, with no file's stat data in it,
// so it too is the same in every generation; git refreshes it when it next looks at the files.
func buildRepo(proj string, commits []commit) error {
	if err := git(proj, "init", "-q", "--template=", "--initial-branch="+gitMain); err != nil {
		return err
	}
	for _, c := range commits {
		if err := git(proj, append([]string{"add", "--"}, c.Files...)...); err != nil {
			return err
		}
		if err := git(proj, "commit", "-q", "--no-verify", "-m", c.Message); err != nil {
			return err
		}
	}
	if len(commits) == 0 {
		return nil // a repository with no commit: no HEAD, and no index
	}
	return git(proj, "read-tree", "HEAD")
}

// git runs git in dir with gitCommand's environment.
func git(dir string, args ...string) error {
	if output, err := gitCommand(dir, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("git %s in %s: %w\n%s", strings.Join(args, " "), dir, err, output)
	}
	return nil
}

// gitCommand is git with args in dir, with a fixed environment: none of the caller's GIT_ variables, no global or
// system config, no write git would make only to keep its index fresh, and the fixture's author, committer and date.
func gitCommand(dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(context.Background(), "git", args...)
	cmd.Dir = dir
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") && !strings.HasPrefix(kv, "TZ=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "TZ=UTC",
		"GIT_AUTHOR_NAME="+gitName, "GIT_AUTHOR_EMAIL="+gitEmail, "GIT_AUTHOR_DATE="+gitDate,
		"GIT_COMMITTER_NAME="+gitName, "GIT_COMMITTER_EMAIL="+gitEmail, "GIT_COMMITTER_DATE="+gitDate)
	return cmd
}
