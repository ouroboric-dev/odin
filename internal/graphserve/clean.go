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
	"path/filepath"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/runclean"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/workspace"
)

// The dashboard's plan and clean routes (run-cleaning spec §3.5 and §4, RC-T05). GET api/clean-plan?id=&level= asks
// the cleaning engine for the plan of one run of the workspace and changes nothing. POST api/clean re-asks it, then
// starts `ygg runs rm` of the run in a process of its own, as write.go starts an answer, and answers 202: the server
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
	ref, refs, code, err := d.runRef(ws, ids[0])
	if err != nil {
		fail(w, code, err)
		return
	}
	var dec runclean.Decision
	if d.answers.busy(ref.Dir) {
		dec = runclean.Decision{Refused: true, Reason: fmt.Sprintf("the dashboard is cleaning or answering run %s: ask again once that has ended", ref.Run)}
	} else if dec, _, err = d.cleanDecision(ws, ref, refs, level, discard); err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	decision := "ok"
	if dec.Refused {
		decision = "refused"
	}
	answer(w, http.StatusOK, map[string]any{"decision": decision, "reason": dec.Reason, "bytes": dec.Bytes, "level": level.String()})
}

// serveClean answers POST api/clean with a body of exactly {id, level, discard_unpushed}. The order of the refusals is
// that of serveAnswer: the request's own faults first (403, 400, 422, 404), then what the run and the engine say (409).
// It starts `ygg runs rm ID --level L --yes [--discard-unpushed] --project P [--config C]` and answers 202; the process
// prints to the dashboard's OutputSink, as an answer's does, and the run has no other process of the dashboard's until
// it ends.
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
	ref, refs, code, err := d.runRef(ws, b.ID)
	if err != nil {
		fail(w, code, err)
		return
	}
	if !d.answers.reserve(ref.Dir) {
		fail(w, http.StatusConflict, fmt.Errorf("the dashboard is cleaning or answering run %s", ref.Run))
		return
	}
	// The engine looks at the run again with the run reserved: a run that started running since the plan is refused.
	dec, config, err := d.cleanDecision(ws, ref, refs, level, b.DiscardUnpushed)
	if err != nil {
		d.answers.release(ref.Dir)
		fail(w, http.StatusInternalServerError, err)
		return
	}
	if dec.Refused {
		d.answers.release(ref.Dir)
		fail(w, http.StatusConflict, errors.New(dec.Reason))
		return
	}
	project := runindex.ProjectOf(ref.Dir)
	args := []string{"runs", "rm", ref.Run, "--level", level.String(), "--yes"}
	if b.DiscardUnpushed {
		args = append(args, "--discard-unpushed")
	}
	args = append(args, "--project", project)
	if config != "" {
		args = append(args, "--config", config)
	}
	out, err := d.cleanOutput(project, ref.Run)
	if err != nil {
		d.answers.release(ref.Dir)
		fail(w, http.StatusInternalServerError, err)
		return
	}
	wait, err := d.start(Command{Args: args, Out: out})
	if err != nil {
		_ = out.Close() // the process is not running: nothing was written to lose
		d.answers.release(ref.Dir)
		fail(w, http.StatusInternalServerError, fmt.Errorf("could not start ygg runs rm: %w", err))
		return
	}
	go func() { // the process outlives the request; the run is free for another clean or answer when it ends
		_ = wait() // the process reports its result in the index (a run that went is gone) and in its output
		_ = out.Close()
		d.answers.release(ref.Dir)
	}()
	answer(w, http.StatusAccepted, map[string]any{"run": ref.Run, "level": level.String(), "started": true})
}

// cleanDecision is the engine's decision for the run of ref at level, made with refs, the index's runs of ws, and the
// real probe; then, at levels run and clone, the config the process stops the run's containers with, or a refusal
// when ws has none. It changes nothing.
func (d *Dashboard) cleanDecision(ws workspace.Entry, ref runindex.Ref, refs []runindex.Ref, level runclean.Level, discard bool) (runclean.Decision, string, error) {
	p, err := runclean.Make(refs, runclean.Request{Dirs: []string{ref.Dir}, Level: level, DiscardUnpushed: discard}, d.probe)
	if err != nil {
		return runclean.Decision{}, "", err
	}
	if len(p.Decisions) != 1 {
		return runclean.Decision{}, "", fmt.Errorf("the plan of one run holds %d decisions", len(p.Decisions))
	}
	dec := p.Decisions[0]
	if dec.Refused || level == runclean.Forget {
		return dec, "", nil
	}
	config, why := cleanConfig(ws)
	if why != "" {
		dec.Refused, dec.Bytes = true, 0
		dec.Reason = fmt.Sprintf("the dashboard removes a run's folder only once the sandbox engine of a factory config has stopped "+
			"the run's containers, and %s: run ygg runs rm %s --level %s --project %s --config <factory.yaml> in a shell, "+
			"or use --level forget, which removes only the run's lines of the index", why, ref.Run, level, runindex.ProjectOf(ref.Dir))
	}
	return dec, config, nil
}

// cleanConfig is the factory.yaml of ws's folder when it loads and has a sandbox section, else "" and why not. The
// path is built from the operator's list of workspaces, never from a request.
func cleanConfig(ws workspace.Entry) (config, why string) {
	if ws.Name == "" || !filepath.IsAbs(ws.Dir) {
		return "", "the run is of no workspace, so the dashboard has no factory.yaml for it"
	}
	p := filepath.Join(ws.Dir, "factory.yaml")
	f, err := schema.LoadFactory(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", fmt.Sprintf("the workspace %s has no %s", ws.Name, p)
	case err != nil:
		return "", fmt.Sprintf("the factory.yaml of the workspace %s does not load (%v)", ws.Name, err)
	case f.Sandbox == nil:
		return "", fmt.Sprintf("%s, the factory.yaml of the workspace %s, has no sandbox section", p, ws.Name)
	}
	return p, ""
}

// cleanOutput is the file the clean's process prints to: the OutputSink's, else the null device, and the null device
// too when the run's folder is gone (a run whose lines are all that is left to forget), where no log can be made.
func (d *Dashboard) cleanOutput(project, id string) (*os.File, error) {
	if d.output != nil {
		f, err := d.output(project, id, "", "clean")
		if !errors.Is(err, fs.ErrNotExist) {
			return f, err
		}
	}
	return os.OpenFile(os.DevNull, os.O_WRONLY, 0)
}
