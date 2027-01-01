package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// runScratch runs a scratch agent node (spec §3.3 rule 1): a planner gets a workspace of its own, not an
// umbrella and not a leaf. The workspace holds an empty out/ folder, for the agent's drafts, and the files of its
// inputs over the bound: what it reads is in its prompt, which promptFor builds from its declared inputs. What it
// produces is its typed output; Odin publishes that and its view into the project later (a publish node), after
// the approval point, and nothing of out/. A workspace is made again for every attempt and every retry, so a
// half-written one never reaches the next.
func runScratch(ctx context.Context, r *run.Run, n schema.Node) error {
	sp, err := scratchSession(ctx, r, n, nil)
	if err != nil {
		return err
	}
	res, ev, err := sessionForOutput(ctx, r, sp)
	if err != nil {
		return nodeError(err)
	}
	ev.Name, ev.Result = gungnir.EventNodeFinished, res.Summary
	if err := r.Log(ev); err != nil {
		return err
	}
	r.State.Summaries[n.ID] = res.Summary // its rejection and refusal go once its output passes the owner check (advance)
	return nil
}

// scratchSession makes the workspace of scratch agent node n and builds its session: n.ID names the session, the
// workspace and the ledger lines, so a fanout (change ui-design-per-screen) gives each item a copy of its body with an
// id of its own. extra holds the values only the caller has, such as the screen the session designs.
func scratchSession(ctx context.Context, r *run.Run, n schema.Node, extra map[string]string) (sessionSpec, error) {
	dir := r.ScratchDir(n.ID)
	project, err := seedWorkspace(ctx, r, n)
	if err != nil {
		return sessionSpec{}, &nodeFailure{err}
	}
	extra = withProject(extra, project)
	// The earlier designs are read from the project once in a run, before the first prompt that holds them.
	note := ""
	if declaresEarlierUI(n) {
		err := keepEarlierUI(ctx, r)
		if err == nil {
			note, err = earlierNote(r)
		}
		if err != nil {
			return sessionSpec{}, &nodeFailure{fmt.Errorf("node %s needs %s: %w", n.ID, schema.SourceEarlierUI, err)}
		}
	}
	text, err := promptFor(r, n, nil, extra)
	if err == nil {
		err = writeScenarioInputs(r, n) // after the prompt, which empties inputs/
	}
	if err != nil {
		return sessionSpec{}, err
	}
	// A try that failed starts again from a fresh workspace, with the same input files.
	reseed := func() error {
		project, err := seedWorkspace(ctx, r, n)
		if err != nil {
			return err
		}
		if _, err := promptFor(r, n, nil, withProject(extra, project)); err != nil {
			return err
		}
		return writeScenarioInputs(r, n)
	}
	// The session hands back one document of the node's contract, through the output channel: an output that
	// does not validate is asked for once more, with the errors, and a second one fails the node. A gate reads a
	// design-conformance verdict from there (spec §4.6).
	sp := sessionSpec{key: n.ID, step: stepOf(n, nil, extra), role: n.Role, text: text, output: schema.Contract(n.Output), maxTurns: n.MaxTurns, maxTokens: n.MaxTokens,
		timeout: time.Duration(n.Timeout), scratch: dir, reseed: reseed, note: note}
	switch sp.output {
	case schema.ContractUI:
		sp.verify = verifyUI(r)
	case schema.ContractUIOutline:
		sp.verify = verifyOutline(ctx, r, n)
	case schema.ContractScenarios:
		sp.verify = verifyScenarios(r, n)
	case schema.ContractDelta:
		sp.verify = verifyDelta(r)
	}
	return sp, nil
}

// verifyDelta refuses a delta that names a leaf the project does not list (change graph spec §3.5), which only the run
// knows: its contract's own check has refused a path that is not one. The session is asked once more, with the
// project's leaves named, as for the UI's check (verifyUI), and a second such answer fails the node.
func verifyDelta(r *run.Run) func([]byte, bool) error {
	return func(raw []byte, _ bool) error {
		d, err := schema.Decode[schema.Delta](schema.ContractDelta, raw)
		if err != nil || d.Blocked != nil {
			return err
		}
		listed := r.Setup.ProjectLeaves()
		var unlisted []string
		for _, l := range d.Leaves {
			if !slices.Contains(listed, l) {
				unlisted = append(unlisted, l)
			}
		}
		if len(unlisted) == 0 {
			return nil
		}
		leaves := "none: it lists no leaf"
		if len(listed) > 0 {
			leaves = strings.Join(listed, ", ")
		}
		return fmt.Errorf("the delta names %s, which the project does not list as a leaf; the project's leaves are %s", strings.Join(unlisted, ", "), leaves)
	}
}

// seedScratch makes the workspace of node n anew: an empty out/; for a node that declares the design input, a
// copy of the run's design input in design/; and for a node that declares the input project, a copy of the project's
// committed files in project/ (change graph spec §3.3), which a project over the cap or with a committed link fails
// before the session, leaving no project/. Nothing else of the project is copied in, not even the output of a node it
// reviews: a node's inputs are typed, and reach its prompt (change typed-boundaries); the ones over the bound are
// written by promptFor, after this, under inputs/, which it empties, and never under project/. Everything in Odin's
// own folder is replaced; nothing outside it is touched. The folder itself stays, emptied in place: the scratch
// sandbox mounts it and stays up across a retry and a refusal sent back, and a folder made again would not be the one
// its container sees (review I-3).
func seedScratch(ctx context.Context, r *run.Run, n schema.Node) error {
	_, err := seedWorkspace(ctx, r, n)
	return err
}

// seedWorkspace is seedScratch, and returns the section of the input project, with the commits of the copy it
// wrote, or "" for a node that does not declare it.
func seedWorkspace(ctx context.Context, r *run.Run, n schema.Node) (string, error) {
	dir := r.ScratchDir(n.ID)
	if err := emptyDir(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(dir, "out"), 0o755); err != nil {
		return "", err
	}
	inputs := sessionInputs(n, nil)
	if in := r.Setup.Design; in != nil && slices.Contains(inputs, schema.SourceDesignInput) {
		if err := in.Write(dir, designFolder); err != nil {
			return "", err
		}
	}
	if !slices.Contains(inputs, schema.SourceProject) {
		return "", nil
	}
	umbrella, leaves, err := r.ExportProject(ctx, filepath.Join(dir, projectFolder))
	if err != nil {
		return "", fmt.Errorf("node %s needs %s: %w", n.ID, schema.SourceProject, err)
	}
	return projectBody(umbrella, leaves), nil
}

// withProject is extra with the section of the input project, project, when there is one; extra itself, which may
// be the caller's, is not changed.
func withProject(extra map[string]string, project string) map[string]string {
	if project == "" {
		return extra
	}
	out := maps.Clone(extra)
	if out == nil {
		out = map[string]string{}
	}
	out[schema.SourceProject] = project
	return out
}

// emptyDir removes everything in dir and keeps dir, so a mount of it stays valid. A dir that is not
// there is made; anything at its path that is not a folder, such as a symlink, is removed first.
func emptyDir(dir string) error {
	st, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return os.MkdirAll(dir, 0o755)
	case err != nil:
		return err
	case !st.IsDir():
		if err := os.Remove(dir); err != nil {
			return err
		}
		return os.MkdirAll(dir, 0o755)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

// The retrospective's copy of the transcripts stops at whichever bound it meets first.
const (
	maxRetroTranscripts     = 2000
	maxRetroTranscriptBytes = 64 << 20
)

// seedRecordFiles gives the workspace of a scratch node that reads the record what else the retrospective reads
// (change typed-boundaries §5): ledger.jsonl, a copy of the run's ledger whose grade lines keep only the totals, and
// transcripts/, a copy of the run's transcripts up to the bound. Every transcript was written by a session before
// the grade, and nothing of the grade's own folder is copied. It returns what the prompt says of them, and that the
// run was not graded when its grade was skipped.
func seedRecordFiles(r *run.Run, n schema.Node) (string, error) {
	ws := r.ScratchDir(n.ID)
	var grades []string
	skipped := false
	for _, m := range r.Setup.Graph.All() {
		if m.Kind == schema.KindGrade {
			grades = append(grades, m.ID)
			skipped = skipped || r.State.Summaries[m.ID] == metrics.GradeSkipped
		}
	}
	if err := copyLedger(filepath.Join(r.Dir, "ledger.jsonl"), filepath.Join(ws, "ledger.jsonl"), grades); err != nil {
		return "", fmt.Errorf("copying the ledger for %s: %w", n.ID, err)
	}
	c, err := copyTranscripts(filepath.Join(r.Dir, "transcripts"), filepath.Join(ws, "transcripts"), maxRetroTranscripts, maxRetroTranscriptBytes)
	if err != nil {
		return "", fmt.Errorf("copying the transcripts for %s: %w", n.ID, err)
	}
	note := retroNote(c)
	if skipped {
		note += "- The run was not graded: factory.yaml has no grader, so the record holds no grade and there is no score to look for.\n"
	}
	return note, nil
}

// transcriptCopy is how a copy of the transcripts went: the files it copied, the ones it skipped because each was
// larger than what was left of the bytes, the ones it left out once the file count was reached, and the files the run
// holds.
type transcriptCopy struct{ copied, skipped, leftOut, total int }

// retroNote is what the workspace note of the retrospective adds: where the ledger and the transcripts are, and,
// when the copy met its bound, how much of the transcripts it holds.
func retroNote(c transcriptCopy) string {
	note := "- ledger.jsonl is a copy of the run's ledger, one event a line, up to this session: ledger:SEQ names a line by its seq. " +
		"The lines of the grade keep its totals, and its own words are left out; the operator's judgements are left out.\n"
	switch {
	case c.total == 0:
		note += "- transcripts/ is empty: the run kept no transcript.\n"
	case c.copied < c.total:
		note += fmt.Sprintf("- transcripts/ holds %d of the run's %d transcript files, in name order: the copy holds at most %d files and %d MiB. "+
			"%d skipped, each larger than what was left of the bytes, and %d left out after the last file the count allowed; "+
			"they are not in this workspace. transcript:NAME names one.\n",
			c.copied, c.total, maxRetroTranscripts, maxRetroTranscriptBytes>>20, c.skipped, c.leftOut)
	default:
		note += fmt.Sprintf("- transcripts/ holds all %d of the run's transcript files, as its sessions wrote them: transcript:NAME names one.\n", c.total)
	}
	return note
}

// copyLedger copies the ledger at src to dst, a new file. The lines of the grade nodes (grades) lose their result
// and note, the grade's own words, such as a refusal that names the suite's scenarios; the grade_* events carry
// totals only and are copied as they are. The operator's judged lines, which hold a score, are left out, and so is the
// login name of a person who answered. The copy is for reading: its hash chain does not hold.
func copyLedger(src, dst string, grades []string) error {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	w := bufio.NewWriter(out)
	for sc.Scan() {
		line, err := ledgerLine(sc.Bytes(), grades)
		if err != nil {
			out.Close()
			return err
		}
		if line == nil {
			continue
		}
		w.Write(line)
		w.WriteByte('\n')
	}
	if err := sc.Err(); err != nil {
		out.Close()
		return err
	}
	if err := w.Flush(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// ledgerLine is one line of the ledger as the retrospective's copy holds it; nil leaves it out.
func ledgerLine(line []byte, grades []string) ([]byte, error) {
	var head struct {
		Node  string            `json:"ygg.node.id"`
		Name  gungnir.EventName `json:"event"`
		Login string            `json:"ygg.person.login"`
	}
	if err := json.Unmarshal(line, &head); err != nil {
		return nil, err
	}
	grade := slices.Contains(grades, head.Node)
	switch {
	case head.Name == gungnir.EventJudged:
		return nil, nil
	case !grade && head.Login == "":
		return line, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(line, &fields); err != nil {
		return nil, err
	}
	delete(fields, "ygg.person.login")
	if grade {
		delete(fields, "ygg.result")
		delete(fields, "ygg.note")
	}
	return json.Marshal(fields)
}

// copyTranscripts copies the regular files of the folder src into dst, made new, in name order, until maxFiles are
// copied: a file larger than what is left of maxBytes is skipped, and the copy goes on with the next. A src that is a
// link, or not a folder, is refused; a link in it is never followed nor copied, and a file that grows while it is read
// is cut at the size it had. A src that is not there gives an empty dst.
func copyTranscripts(src, dst string, maxFiles int, maxBytes int64) (transcriptCopy, error) {
	var c transcriptCopy
	if err := os.Mkdir(dst, 0o755); err != nil {
		return c, err
	}
	st, err := os.Lstat(src)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return c, nil
	case err != nil:
		return c, err
	case !st.IsDir():
		return c, fmt.Errorf("%s is %s, not a folder of the run's own", src, describeMode(st.Mode()))
	}
	dir, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return c, fmt.Errorf("%s is not a folder of the run's own: %w", src, err)
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return c, err
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	left := maxBytes
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		c.total++
		if c.copied >= maxFiles {
			c.leftOut++
			continue
		}
		info, err := e.Info()
		if err != nil {
			return c, err
		}
		if info.Size() > left {
			c.skipped++
			continue
		}
		if err := copyFile(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), info.Size()); err != nil {
			return c, err
		}
		c.copied++
		left -= info.Size()
	}
	return c, nil
}

// describeMode names what a path is that should have been a folder.
func describeMode(m fs.FileMode) string {
	switch {
	case m.IsRegular():
		return "a regular file"
	case m&fs.ModeSymlink != 0:
		return "a link"
	}
	return "a " + m.Type().String() + " file"
}

// copyFile copies at most n bytes of the regular file src to dst, a new file. Neither is opened through a link, and
// a src that is no longer a regular file is an error.
func copyFile(src, dst string, n int64) error {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	if st, err := in.Stat(); err != nil {
		return err
	} else if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", src)
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(in, n)); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
