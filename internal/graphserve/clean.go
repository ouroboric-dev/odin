package graphserve

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runclean"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/workspace"
)

// The dashboard's plan and clean routes (run-cleaning spec §3.5 and §4, RC-T05). GET api/clean-plan?id=&level= asks
// the cleaning engine for the plan of one run of the workspace and changes nothing. POST api/clean re-asks it, then
// starts `ygg run rm` of the run in a process of its own, as write.go starts an answer, and answers 202: the server
// never removes anything itself.
//
// No path of the request reaches the command line. The run is named by an id that run.ValidID accepts, looked up in
// the index of the request's workspace alone; its project is the folder of the index's line; the config is the
// factory.yaml of the workspace's folder in the operator's list. A run's folder is the one thing that ties its
// containers to it, so at levels run and clone the process must stop them first, with the engine of a factory config
// (RC-T03): when the workspace's folder holds no factory.yaml that loads with a sandbox section, the dashboard refuses
// those levels, and says how to clean the run in a shell.

// cleanFields are the fields of the clean route's body, each one required and none other taken.
var cleanFields = []string{"id", "level", "discard_unpushed"}

// cleanBody is the body of POST api/clean.
type cleanBody struct {
	ID              string
	Level           string
	DiscardUnpushed bool
}

// readCleanBody reads a body of exactly {id, level, discard_unpushed}: a body that is not one JSON object is a 400; a
// field that is not one of the three, given twice, of another type or null, or missing is a 422.
func readCleanBody(r io.Reader) (cleanBody, int, error) {
	var b cleanBody
	dec := json.NewDecoder(io.LimitReader(r, maxAnswerBody))
	bad := func(err error) (cleanBody, int, error) {
		return cleanBody{}, http.StatusBadRequest, fmt.Errorf("the body is one JSON object {id, level, discard_unpushed}: %w", err)
	}
	unfit := func(format string, a ...any) (cleanBody, int, error) {
		return cleanBody{}, http.StatusUnprocessableEntity, fmt.Errorf(format, a...)
	}
	if t, err := dec.Token(); err != nil {
		return bad(err)
	} else if t != json.Delim('{') {
		return bad(errors.New("it is not an object"))
	}
	seen := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return bad(err)
		}
		key, _ := t.(string) // a key of an object is a string, or Token failed
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return bad(err)
		}
		var into any
		switch key {
		case "id":
			into = &b.ID
		case "level":
			into = &b.Level
		case "discard_unpushed":
			into = &b.DiscardUnpushed
		default:
			return unfit("the body takes id, level and discard_unpushed, not %q", key)
		}
		if seen[key] {
			return unfit("the body gives %s twice", key)
		}
		seen[key] = true
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, into) != nil {
			return unfit("%s is %s", key, map[string]string{"id": "a run id", "level": "forget, run or clone",
				"discard_unpushed": "true or false"}[key])
		}
	}
	if _, err := dec.Token(); err != nil { // the object's closing brace
		return bad(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return bad(errors.New("something follows the object"))
	}
	for _, k := range cleanFields {
		if !seen[k] {
			return unfit("the body lacks %s: it is {id, level, discard_unpushed}", k)
		}
	}
	return b, 0, nil
}

// serveCleanPlan answers GET api/clean-plan?id=ID&level=L[&discard_unpushed=true]: the plan of that one run, {decision:
// ok or refused, reason, bytes, level}. It runs the engine's plan in the server and changes nothing; a run with a
// process of the dashboard's (a clean or an answer) is refused until the process ends.
func (d *Dashboard) serveCleanPlan(w http.ResponseWriter, r *http.Request, ws workspace.Entry) {
	if !sameSite(w, r) {
		return
	}
	q := r.URL.Query()
	ids, levels, discards := q["id"], q["level"], q["discard_unpushed"]
	if len(ids) != 1 {
		fail(w, http.StatusNotFound, errors.New("name one run, with id"))
		return
	}
	if len(levels) != 1 {
		fail(w, http.StatusUnprocessableEntity, errors.New("name one level, with level: forget, run or clone"))
		return
	}
	level, err := runclean.ParseLevel(levels[0])
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err)
		return
	}
	discard := false
	switch {
	case len(discards) > 1 || len(discards) == 1 && discards[0] != "true" && discards[0] != "false":
		fail(w, http.StatusUnprocessableEntity, errors.New("discard_unpushed is true or false, once"))
		return
	case len(discards) == 1:
		discard = discards[0] == "true"
	}
	ref, _, code, err := d.runRef(ws, ids[0])
	if err != nil {
		fail(w, code, err)
		return
	}
	var dec runclean.Decision
	if d.answers.busy(ref.Dir) {
		dec = runclean.Decision{Refused: true, Reason: fmt.Sprintf("the dashboard is cleaning or answering run %s: ask again once that has ended", ref.Run)}
	} else if dec, _, err = d.cleanDecision(ws, ref, level, discard); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	decision := "ok"
	if dec.Refused {
		decision = "refused"
	}
	answer(w, http.StatusOK, planSaid(dec, decision, level))
}

// planSaid is the answer of api/clean-plan.
func planSaid(dec runclean.Decision, decision string, level runclean.Level) map[string]any {
	said := map[string]any{"decision": decision, "reason": dec.Reason, "bytes": dec.Bytes, "level": level.String()}
	if dec.Copy != "" {
		said["copy"] = dec.Copy // the folder that goes whole
	}
	if len(dec.Notes) > 0 {
		said["notes"] = dec.Notes // the commits that go although their changes are held
	}
	return said
}

// serveClean answers POST api/clean with a body of exactly {id, level, discard_unpushed}. The order of the refusals is
// that of serveAnswer: the request's own faults first (403, 400, 422, 404), then what the run and the engine say (409).
// It starts `ygg run rm ID --level L --apply [--discard-unpushed] --project P [--config C]` and answers 202. The process
// prints to the run's clean log (openCleanLog), and when it ends the dashboard adds how it ended; the run has no other
// process of the dashboard's until then, and no other clean of its id, which shares the log, runs meanwhile.
func (d *Dashboard) serveClean(w http.ResponseWriter, r *http.Request, ws workspace.Entry) {
	if !sameOrigin(w, r) {
		return
	}
	b, code, err := readCleanBody(r.Body)
	if err != nil {
		fail(w, code, err)
		return
	}
	level, err := runclean.ParseLevel(b.Level)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err)
		return
	}
	ref, _, code, err := d.runRef(ws, b.ID)
	if err != nil {
		fail(w, code, err)
		return
	}
	if d.config == "" {
		fail(w, http.StatusInternalServerError, errors.New("the dashboard has no config folder to keep the log of a clean in: it starts none"))
		return
	}
	if !d.answers.reserve(ref.Dir) {
		fail(w, http.StatusConflict, fmt.Errorf("the dashboard is cleaning or answering run %s", ref.Run))
		return
	}
	logKey := "clean log " + ref.Run // not a folder: the key of the log, which every run of the id shares
	if !d.answers.reserve(logKey) {
		d.answers.release(ref.Dir)
		fail(w, http.StatusConflict, fmt.Errorf("the dashboard is cleaning a run %s of another project", ref.Run))
		return
	}
	free := func() {
		d.answers.release(logKey)
		d.answers.release(ref.Dir)
	}
	// The engine looks at the run again with the run reserved: a run that started running since the plan is refused.
	dec, config, err := d.cleanDecision(ws, ref, level, b.DiscardUnpushed)
	if err != nil {
		free()
		fail(w, http.StatusInternalServerError, err)
		return
	}
	if dec.Refused {
		free()
		fail(w, http.StatusConflict, errors.New(dec.Reason))
		return
	}
	project := runindex.ProjectOf(ref.Dir)
	args := []string{"run", "rm", ref.Run, "--level", level.String(), "--apply"}
	if b.DiscardUnpushed {
		args = append(args, "--discard-unpushed")
	}
	args = append(args, "--project", project)
	if config != "" {
		args = append(args, "--config", config)
	}
	out, err := openCleanLog(d.config, ref.Run, fmt.Sprintf("--- clean %s level %s workspace %s %s\n", ref.Run, level,
		segment(ws), time.Now().UTC().Format(time.RFC3339)))
	if err != nil {
		free()
		fail(w, http.StatusInternalServerError, fmt.Errorf("the log of the clean: %w", err))
		return
	}
	wait, err := d.start(Command{Args: args, Env: environOf(d.holder), Out: out})
	if err != nil {
		fmt.Fprintf(out, "start failed: %s\n", err)
		_ = out.Close() // the process is not running: nothing else is written
		free()
		fail(w, http.StatusInternalServerError, fmt.Errorf("could not start ygg run rm: %w", err))
		return
	}
	go func() { // the process outlives the request; the run is free for another clean or answer when it ends
		fmt.Fprintln(out, exitLine(wait()))
		_ = out.Close()
		free()
	}()
	answer(w, http.StatusAccepted, map[string]any{"run": ref.Run, "level": level.String(), "started": true})
}

// exitLine is the clean log's last line: how the process ended.
func exitLine(err error) string {
	var exit *exec.ExitError
	switch {
	case err == nil:
		return "exit 0"
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		return fmt.Sprintf("exit %d", exit.ExitCode())
	case errors.As(err, &exit):
		return "ended: " + exit.String()
	}
	return "ended: " + quoted(err.Error())
}

// segment is the workspace's segment of the dashboard's paths: its name, or unassigned.
func segment(ws workspace.Entry) string {
	if ws.Name == "" {
		return unassigned
	}
	return ws.Name
}

// cleanDecision is the engine's decision for the run of ref at level, made with every run of the index (a run of
// another workspace with the same id is one the containers' sweep cannot tell apart) and the real probe; then, at
// levels run and clone, the config the process stops the run's containers with, or a refusal when the dashboard cannot
// be sure of it. It never asks the engine with NoContainers: the process it starts always stops the containers. It
// changes nothing.
func (d *Dashboard) cleanDecision(ws workspace.Entry, ref runindex.Ref, level runclean.Level, discard bool) (runclean.Decision, string, error) {
	all, err := d.src.All()
	if err != nil {
		return runclean.Decision{}, "", err
	}
	var config, engine, why, way string
	if level != runclean.Forget {
		config, engine, why, way = cleanConfig(ws, ref.Dir)
	}
	// The engine checks that the config the run recorded names the engine of the one the process gets; the
	// dashboard's own check, the same file, is stricter, and when it refuses its reason is the one to give.
	// The process it starts reads the same config.yaml. With none that can be read, a run in a copy is refused.
	work := ""
	if d.config != "" {
		work, _ = workspace.ReadFolder(d.config)
	}
	p, err := runclean.Make(all, runclean.Request{Dirs: []string{ref.Dir}, Level: level, DiscardUnpushed: discard, Engine: engine, Work: work}, d.cleanProbe)
	if err != nil {
		return runclean.Decision{}, "", err
	}
	if len(p.Decisions) != 1 {
		return runclean.Decision{}, "", fmt.Errorf("the plan of one run holds %d decisions", len(p.Decisions))
	}
	dec := p.Decisions[0]
	if dec.Refused && (!dec.ByEngine || why == "") || level == runclean.Forget {
		return dec, "", nil
	}
	if why != "" {
		dec.Refused, dec.Bytes = true, 0
		dec.Reason = fmt.Sprintf("the dashboard removes a run's folder only once the sandbox engine of the config the run ran with "+
			"has stopped the run's containers, and %s: run ygg run rm %s --level %s --project %s --config %s in a shell, "+
			"or use --level forget, which removes only the run's lines of the index", why, ref.Run, level, quoted(runindex.ProjectOf(ref.Dir)), way)
	}
	return dec, config, nil
}

// cleanConfig is the config the clean's process stops the run of dir's containers with, and its sandbox engine: the
// factory.yaml of ws's folder, when the run's run.json says the run ran with that file, and it loads with a sandbox
// section. Else config is "" with why not, and way, the --config to name in a shell: the recorded config, or
// <factory.yaml> when none is. The path is built from the operator's list of workspaces, never from a request; the
// recorded one is only compared and shown.
func cleanConfig(ws workspace.Entry, dir string) (config, engine, why, way string) {
	way = "<factory.yaml>"
	st, err := run.LoadStateToRead(dir)
	switch {
	case err != nil:
		return "", "", fmt.Sprintf("its run.json cannot be read (%s), so the config it ran with is not known", quoted(err.Error())), way
	case st.ConfigPath == "":
		return "", "", "its run.json records no config, so the engine that holds its containers is not known", way
	}
	recorded := filepath.Clean(st.ConfigPath)
	way = quoted(recorded)
	if ws.Name == "" || !filepath.IsAbs(ws.Dir) {
		return "", "", fmt.Sprintf("the run ran with the config %s and is of no workspace, so the dashboard has no factory.yaml to match it", way), way
	}
	p := filepath.Join(ws.Dir, "factory.yaml")
	if recorded != p {
		return "", "", fmt.Sprintf("the run ran with the config %s, not %s, the factory.yaml of the workspace %s", way, quoted(p), ws.Name), way
	}
	f, _, err := credentials.Load(p, adapters.All)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", "", fmt.Sprintf("the workspace %s has no %s any more", ws.Name, quoted(p)), way
	case err != nil:
		return "", "", fmt.Sprintf("the factory.yaml of the workspace %s does not load (%s)", ws.Name, quoted(err.Error())), way
	case f.Sandbox == nil:
		return "", "", fmt.Sprintf("%s, the factory.yaml of the workspace %s, has no sandbox section", quoted(p), ws.Name), way
	}
	return p, f.Sandbox.Engine, "", ""
}

// quoted is s as it is when it holds no control or format character, else quoted with those escaped, so a path with a
// newline in it cannot forge a line of what the page shows (the rule of ygg run rm's output).
func quoted(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0 {
		return s
	}
	return strconv.Quote(s)
}

// The clean logs: <config>/clean-logs/<run id>.log, one per run id, begun again by each clean of the id. They are
// outside every project and run folder, so a clean that removes the run's folder, or fails half way through it, keeps
// its words. The dashboard makes the folder (0700) and the files (0600); no part of the path is a link it follows.
const (
	cleanLogs       = "clean-logs"
	maxCleanLogTail = 16 << 10 // what api/clean-log gives of a log: its end
	maxCleanLogHead = 256      // the most of a log's first line api/clean-log reads
)

// cleanLogsRoot opens the clean-logs folder of config, made when create is set and it is missing. A link as the folder is
// refused.
func cleanLogsRoot(config string, create bool) (*os.Root, error) {
	root, err := os.OpenRoot(config)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if create {
		if err := root.Mkdir(cleanLogs, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	info, err := root.Lstat(cleanLogs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() { // a link is not a folder to Lstat
		return nil, fmt.Errorf("%s is not a folder", filepath.Join(config, cleanLogs))
	}
	return root.OpenRoot(cleanLogs)
}

// openCleanLog begins the log of run id again with the line head, and gives it open for appending: what the process
// prints follows the head. A log that is a link or not a regular file is refused.
func openCleanLog(config, id, head string) (*os.File, error) {
	if !run.ValidID(id) {
		return nil, fmt.Errorf("%q is not a run id", id)
	}
	root, err := cleanLogsRoot(config, true)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := id + ".log"
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_APPEND|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := io.WriteString(f, head); err != nil {
		_ = f.Close() // the first error is the one to report
		return nil, err
	}
	return f, nil
}

// serveCleanLog answers GET api/clean-log?id=ID with the end of the log of the run's last clean, {log}, when that
// clean was started from this workspace (the log's first line names it): the run may be gone from the index by then.
// It is under the checks of the plan route; it reads through no link and changes nothing.
func (d *Dashboard) serveCleanLog(w http.ResponseWriter, r *http.Request, ws workspace.Entry) {
	if !sameSite(w, r) {
		return
	}
	ids := r.URL.Query()["id"]
	if len(ids) != 1 || !run.ValidID(ids[0]) {
		fail(w, http.StatusNotFound, errors.New("name one run, with id"))
		return
	}
	id := ids[0]
	none := func() {
		fail(w, http.StatusNotFound, fmt.Errorf("no clean of run %s was started from this workspace", id))
	}
	if d.config == "" {
		none()
		return
	}
	root, err := cleanLogsRoot(d.config, false)
	if err != nil {
		none()
		return
	}
	defer root.Close()
	f, err := root.OpenFile(id+".log", os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		none()
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		none()
		return
	}
	head := make([]byte, maxCleanLogHead)
	n, _ := io.ReadFull(f, head)
	line, _, _ := bytes.Cut(head[:n], []byte("\n"))
	fields := strings.Fields(string(line))
	// --- clean <id> level <level> workspace <segment> <time>
	if len(fields) != 8 || fields[0] != "---" || fields[1] != "clean" || fields[2] != id || fields[5] != "workspace" || fields[6] != segment(ws) {
		none()
		return
	}
	from := max(info.Size()-maxCleanLogTail, 0)
	tail, err := io.ReadAll(io.NewSectionReader(f, from, maxCleanLogTail))
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	answer(w, http.StatusOK, map[string]string{"log": string(tail)}) // JSON: the page puts it in as text, never as markup
}
