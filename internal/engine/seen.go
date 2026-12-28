package engine

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"

	"github.com/ouroboric-dev/odin/internal/leaf"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/tree"
)

// What a stop shows, and the answer that is bound to it (change a-run-that-waits, part A). Every stop takes a record
// (newStop) before it writes its file, so that the file's commands hold the code, and fills it (recordShown) before the
// Save that stops the run. CheckSeen holds an answer to it.

// newStop gives the run a new stop record at node n for the approval point point.
func newStop(r *run.Run, n schema.Node, point gungnir.Gate) { r.State.NewStop(n.ID, point) }

// recordShown puts into the stop's record what the stop shows, as it is now: its gate file, gate (in the run folder);
// the typed outputs of the nodes since the last gate and of the node the run stands at, and the files that they
// published; and the head of each leaf's branch of the run, which is what an answer lets the run land.
func recordShown(ctx context.Context, r *run.Run, gate string) error {
	s := r.State
	var shown []gungnir.SeenItem
	add := func(kind gungnir.SeenKind, root, name string) error {
		hash, found, err := fileHash(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			return err
		}
		if !found && kind == gungnir.SeenGateFile {
			return fmt.Errorf("the gate file of the stop, %s in the run folder, is not there", name)
		}
		// A published file that is gone is shown as no bytes, so that no other text takes its place unseen.
		if (found || kind == gungnir.SeenFile) && !slices.ContainsFunc(shown, func(i gungnir.SeenItem) bool { return i.Kind == kind && i.Name == name }) {
			shown = append(shown, gungnir.SeenItem{Kind: kind, Name: name, Hash: hash})
		}
		return nil
	}
	if err := add(gungnir.SeenGateFile, r.Dir, filepath.ToSlash(gate)); err != nil {
		return err
	}
	for _, n := range shownNodes(r) {
		for _, ref := range outputsOf(s, n) {
			if err := add(gungnir.SeenOutput, r.Dir, ref.Path); err != nil {
				return err
			}
		}
		for _, f := range s.Published[n.ID] {
			if err := add(gungnir.SeenFile, r.Project, f.Path); err != nil {
				return err
			}
		}
	}
	for _, repo := range slices.Sorted(maps.Keys(s.Leaves)) {
		head, err := branchHead(ctx, r.Project, repo, s.Leaves[repo].Branch)
		if err != nil {
			return err
		}
		if head != "" {
			shown = append(shown, gungnir.SeenItem{Kind: gungnir.SeenCommit, Name: repo, Hash: head})
		}
	}
	s.Stop.Shown = shown
	return nil
}

// shownNodes is the nodes whose work a stop shows: those since the last gate, and the one that the run stands at.
func shownNodes(r *run.Run) []schema.Node {
	nodes := sinceLastGate(r)
	if at := r.State.Position; at < len(r.Nodes()) {
		nodes = append(slices.Clone(nodes), r.Nodes()[at])
	}
	return nodes
}

// outputsOf is the typed outputs that Odin kept of the sessions of node n: its own, its body's and its reviewers'.
func outputsOf(s *run.State, n schema.Node) (refs []run.OutputRef) {
	ids := []string{n.ID}
	for _, b := range n.Body {
		ids = append(ids, b.ID)
	}
	for _, rv := range n.Reviewers {
		ids = append(ids, n.SessionKey(rv))
	}
	for _, key := range slices.Sorted(maps.Keys(s.Outputs)) {
		// A fanout keeps the answer of each item under its body's id and the item's.
		if slices.ContainsFunc(ids, func(id string) bool { return key == id || len(n.Body) > 0 && strings.HasPrefix(key, id+"-") }) {
			refs = append(refs, s.Outputs[key])
		}
	}
	return refs
}

// notAsKept is the outputs that the stop shows and that are not as Odin kept them: changed, or gone. Every later step
// refuses such an output.
func notAsKept(r *run.Run) (changed []gungnir.SeenItem, err error) {
	for _, n := range shownNodes(r) {
		for _, ref := range outputsOf(r.State, n) {
			hash, there, err := fileHash(filepath.Join(r.Dir, filepath.FromSlash(ref.Path)))
			if err != nil {
				return nil, err
			}
			item := gungnir.SeenItem{Kind: gungnir.SeenOutput, Name: ref.Path, Hash: ref.SHA256}
			if (!there || hash != ref.SHA256) && !slices.Contains(changed, item) {
				changed = append(changed, item)
			}
		}
	}
	return changed, nil
}

// fileHash is the hex SHA-256 of the regular file at path, and whether it is there: of no bytes when it is not. A
// link, a folder or a pipe in its place is not the file, and is never opened.
func fileHash(path string) (hash string, found bool, err error) {
	var data []byte
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
	case err != nil:
		return "", false, err
	case info.Mode().IsRegular():
		if data, err = os.ReadFile(path); err != nil { //nolint:gosec // a path that Odin recorded, in the run folder or the project
			return "", false, err
		}
		found = true
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), found, nil
}

// branchHead is the commit of the branch of the leaf at repo of project, "" when the leaf or the branch is not there.
// It runs git with the leaf's git dir as the tree gives it, never the one that the leaf's .git file names.
func branchHead(ctx context.Context, project, repo, branch string) (string, error) {
	root, rel, err := tree.FindRoot(ctx, project)
	if err != nil {
		return "", err
	}
	node, err := tree.Locate(ctx, root, filepath.Join(rel, filepath.FromSlash(repo)))
	if err != nil || !node.Present {
		return "", err
	}
	l, err := leaf.Open(node)
	if err != nil {
		return "", err
	}
	head, err := l.Rev(ctx, "refs/heads/"+branch)
	if err != nil {
		return "", ctx.Err()
	}
	return head, nil
}

// changedSince is what the stop showed that is another one now.
func changedSince(ctx context.Context, project, dir string, s *run.State) ([]gungnir.SeenItem, error) {
	var changed []gungnir.SeenItem
	for _, item := range s.Stop.Shown {
		var now string
		var err error
		switch item.Kind {
		case gungnir.SeenCommit:
			var branch string
			if rec, ok := s.Leaves[item.Name]; ok {
				branch = rec.Branch
			}
			now, err = branchHead(ctx, project, item.Name, branch)
		case gungnir.SeenFile:
			now, _, err = fileHash(filepath.Join(project, filepath.FromSlash(item.Name)))
		default:
			now, _, err = fileHash(filepath.Join(dir, filepath.FromSlash(item.Name)))
		}
		if err != nil {
			return nil, err
		}
		if now != item.Hash {
			changed = append(changed, item)
		}
	}
	return changed, nil
}

func namesOf(items []gungnir.SeenItem) string {
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = item.Name
	}
	return strings.Join(names, ", ")
}

// mustBePutBack reports whether a resume records nothing else in the place of one of changed: a leaf that moved; an
// output, which every later step reads as it was kept; and a gate file that is gone, but for the file of part-done,
// which is written again from what run.json holds.
func mustBePutBack(dir string, s *run.State, changed []gungnir.SeenItem) (bool, error) {
	for _, item := range changed {
		switch item.Kind {
		case gungnir.SeenCommit, gungnir.SeenOutput:
			return true, nil
		case gungnir.SeenGateFile:
			_, there, err := fileHash(filepath.Join(dir, filepath.FromSlash(item.Name)))
			if err != nil || !there && s.PendingGate != gungnir.GatePartDone {
				return err == nil, err
			}
		}
	}
	return false, nil
}

// Refusal is why a resume records nothing at a stop: nothing ran, and a person has to act.
type Refusal struct{ Why string }

func (r *Refusal) Error() string { return r.Why }

func refuseStop(format string, a ...any) error { return &Refusal{fmt.Sprintf(format, a...)} }

// refuseChanged is the refusal of a stop with changed, of which a resume records no other one.
func refuseChanged(s *run.State, changed []gungnir.SeenItem) error {
	return refuseStop("what run %s showed at this stop changed since: %s. A resume records no other one: put it back, or start a new run", s.ID, namesOf(changed))
}

// CheckSeen refuses an answer at the approval point gate with the code seen, for the run of s in dir of project,
// unless seen is the code of the stop that the run waits at and what that stop showed is unchanged. It reads, and
// writes nothing. A command makes it before it asks a source or sends anything, and again with the run's lock held.
func CheckSeen(ctx context.Context, project, dir string, s *run.State, gate, seen string) error {
	show, resume := s.Command("view status"), s.Command("run resume")
	switch {
	case s.Status != run.StatusStopped || s.Pending == "":
		return fmt.Errorf("run %s isn't waiting at an approval point. This says where it stands: %s", s.ID, show)
	case s.WaitsAt() != gate:
		return fmt.Errorf("run %s is waiting at %s, not %s", s.ID, s.WaitsAt(), gate)
	case s.Stop == nil:
		return fmt.Errorf("run %s was stopped by an older ygg, which kept no record of what it showed, so it takes no answer yet. This records it: %s", s.ID, resume)
	case seen == "":
		return fmt.Errorf("an answer needs --seen <code>, the code of the stop it is given to. This shows the stop: %s", show)
	case seen != s.Stop.Code:
		return fmt.Errorf("%s is not the code of the stop that run %s waits at now, so the answer was not given. This shows the stop: %s", seen, s.ID, show)
	}
	changed, err := changedSince(ctx, project, dir, s)
	if err != nil || len(changed) == 0 {
		return err
	}
	back, err := mustBePutBack(dir, s, changed)
	if err != nil {
		return err
	}
	next := "This records what is there now, under a new code: " + resume
	if back {
		next = "A resume records no other one: put it back, or start a new run"
	}
	// Each command ends its line: a full stop after one reads as part of it.
	return fmt.Errorf("what run %s showed at this stop changed since: %s. The answer was not given.\nThis shows the stop: %s\n%s",
		s.ID, namesOf(changed), show, next)
}

// recordAgain is what a resume does at a stop: it keeps the record of a stop whose files are unchanged. It makes one
// for a stop that an older ygg made. When something that the stop showed changed, it records what is there now under a
// new code, which the gate file then holds, saves, and says so; it refuses what has to be put back.
func recordAgain(ctx context.Context, r *run.Run) (said string, err error) {
	s := r.State
	if s.Stop == nil {
		return "", recordOlder(ctx, r)
	}
	changed, err := changedSince(ctx, r.Project, r.Dir, s)
	if err != nil || len(changed) == 0 {
		return "", err
	}
	back, err := mustBePutBack(r.Dir, s, changed)
	if err != nil {
		return "", err
	}
	if back {
		return "", refuseChanged(s, changed)
	}
	i := slices.IndexFunc(s.Stop.Shown, func(i gungnir.SeenItem) bool { return i.Kind == gungnir.SeenGateFile })
	if i < 0 {
		return "", fmt.Errorf("the record of the stop of run %s names no gate file", s.ID)
	}
	gate, old := s.Stop.Shown[i].Name, s.Stop.Code
	s.Reissue(s.Pending, s.PendingGate)
	path := filepath.Join(r.Dir, filepath.FromSlash(gate))
	_, there, err := fileHash(path)
	if err != nil {
		return "", err
	}
	if there {
		err = rewrite(path, func(data []byte) []byte {
			return bytes.ReplaceAll(data, []byte(run.SeenArgs(old)), []byte(run.SeenArgs(s.Stop.Code)))
		})
	} else if at := partToStart(s, r.Nodes()); at >= 0 { // only part-done comes here
		_, err = writePartFile(r, r.Nodes(), s.Parts[at].Waits)
	}
	if err != nil {
		return "", err
	}
	if err := recordShown(ctx, r, gate); err != nil {
		return "", err
	}
	return fmt.Sprintf("what this stop showed changed since: %s. It is recorded as it is now: read it again, and answer with the new code, %s",
		namesOf(changed), s.Stop.Code), r.Save()
}

// recordOlder records the stop of an older ygg as its files are now, and writes its code into the commands that the
// gate file has for an answer, which a person copies. It refuses, with nothing written, a stop with an output that is
// not as Odin kept it, or whose gate file is gone.
func recordOlder(ctx context.Context, r *run.Run) error {
	s := r.State
	gate, err := stopGateFile(r)
	if err != nil {
		return err
	}
	if gate == "" {
		return refuseStop("the ledger of run %s names no gate file for the stop, so what it showed can't be recorded: start a new run", s.ID)
	}
	path := filepath.Join(r.Dir, filepath.FromSlash(gate))
	_, there, err := fileHash(path)
	if err != nil {
		return err
	}
	at := partToStart(s, r.Nodes())
	// The file of part-done is written again from the lines in run.json, which a ygg older still did not keep.
	again := s.PendingGate == gungnir.GatePartDone && at >= 0 && len(s.Parts[at].Waits) > 0
	if !there && !again {
		return refuseStop("the gate file of this stop, %s in the run folder, is gone, so what it showed can't be recorded: put it back, or start a new run", gate)
	}
	if changed, err := notAsKept(r); err != nil {
		return err
	} else if len(changed) > 0 {
		return refuseChanged(s, changed)
	}
	newStop(r, schema.Node{ID: s.Pending}, s.PendingGate)
	switch {
	case s.PendingGate != gungnir.GatePartDone:
		err = rewrite(path, func(data []byte) []byte { return addSeen(data, s.ID, s.WaitsAt(), s.Stop.Code) })
	case again: // without lines on record, the look that follows writes the file
		_, err = writePartFile(r, r.Nodes(), s.Parts[at].Waits)
	}
	if err != nil {
		return err
	}
	if err := recordShown(ctx, r, gate); err != nil {
		return err
	}
	return r.Save()
}

// rewrite writes the gate file at path, a regular file, as change makes it.
func rewrite(path string, change func([]byte) []byte) error {
	data, err := os.ReadFile(path) //nolint:gosec // the gate file, in the run folder
	if err != nil {
		return err
	}
	return os.WriteFile(path, change(data), 0o644) //nolint:gosec // as readable as run.json
}

// halfDone is the codes behind a command that earlier resumes left there, when they ended before they saved the run.
var halfDone = regexp.MustCompile(`^(?: --seen [0-9a-f]{8})+( |$)`)

// addSeen is data, the gate file of a stop with no record, with code in the commands of run id that answer at gate, in
// the place of any code that is there. Only the lines that ygg wrote for that are changed: the indented ones of the last
// Decide section. What a session wrote comes before it, and may quote a command.
func addSeen(data []byte, id, gate, code string) []byte {
	at := bytes.LastIndex(data, []byte("\n## Decide\n"))
	if at < 0 {
		return data
	}
	lines := strings.Split(string(data[at:]), "\n")
	for i, line := range lines {
		for _, verb := range []string{"run approve", "run reject"} {
			command := "    " + run.Command("", verb, id, gate)
			if rest, ok := strings.CutPrefix(line, command); ok && (rest == "" || rest[0] == ' ') {
				lines[i] = command + " " + run.SeenArgs(code) + halfDone.ReplaceAllString(rest, "$1")
			}
		}
	}
	return append(data[:at:at], strings.Join(lines, "\n")...)
}

// stopGateFile is the file of the stop that the run waits at, as the ledger's last gate_pending line of its node names
// it, "" when there is none.
func stopGateFile(r *run.Run) (string, error) {
	gate := ""
	_, err := ledger.Has(filepath.Join(r.Dir, "ledger.jsonl"), func(e gungnir.Event) bool {
		if e.Name == gungnir.EventGatePending && e.Node == r.State.Pending {
			gate = e.GateFile
		}
		return false
	})
	return gate, err
}

// seenOf is what the ledger line of an answer says it was bound to: the stop's code and record, and in given the
// SHA-256 of what the person gave with the answer, their decisions and more, each as JSON; of no bytes when they gave
// nothing. The person's login is never part of it: a hash of a login can be guessed. It is nil for a stop with no
// record.
func seenOf(r *run.Run, d schema.Decisions, more ...any) (*gungnir.Seen, error) {
	stop := r.State.Stop
	if stop == nil || len(stop.Shown) == 0 {
		return nil, nil
	}
	if given(d) {
		more = append([]any{d}, more...)
	}
	var data []byte
	for _, g := range more {
		j, err := json.Marshal(g)
		if err != nil {
			return nil, err
		}
		if !slices.Contains([]string{`null`, `""`, `[]`, `{}`}, string(j)) {
			data = append(append(data, j...), '\n')
		}
	}
	sum := sha256.Sum256(data)
	return &gungnir.Seen{Code: stop.Code, Shown: stop.Shown, Given: hex.EncodeToString(sum[:])}, nil
}
