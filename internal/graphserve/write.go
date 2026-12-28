package graphserve

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

// The two routes that write (DD-T04): POST api/approve and POST api/reject, each with ?run=<id>. A route never runs the
// engine in its request: it starts `ygg run approve` or `ygg run reject`, as the operator would at the command line, in a
// process of its own, and answers 202 at once. The run's ledger shows what the process did. The process is in a group
// of its own, so a Ctrl-C to the server does not reach it; but its output is a pipe the server reads (AnswerLog), so
// when the server exits first the process ends at its next print, as a command does whose terminal closed. The
// dashboard's clean (clean.go) prints to a file instead, and so goes on to its end.

// Command is one process the server asks its Starter to start.
type Command struct {
	Args []string // the arguments of ygg: run approve|reject RUN GATE --project DIR [--note TEXT | --reason TEXT], or run rm (clean.go)
	Env  []string // the process's environment, credential variables included; nil inherits this process's
	Out  *os.File // where the process's standard output and error go; never nil (the Output sink, else the null device)
}

// Starter starts a process and returns at once. The function it returns waits for the process to end. A test gives a
// fake; the default starts this executable.
type Starter func(Command) (wait func() error, err error)

// EngineProbe reports whether the container engine answers, nil when it does. A test gives a fake; the default
// does nothing (a server with no probe answers as before).
type EngineProbe func(ctx context.Context, engine string) error

// OutputSink opens the file that takes what the process of verb ("approve" or "reject") prints, for a run of project and the gate it answers.
// The server closes the file when the process ends. AnswerLog is the one the graph editor uses.
type OutputSink func(project, runID, gate, verb string) (*os.File, error)

// startYgg is the default Starter: this executable with the command's arguments, detached in a group of its own.
func startYgg(c Command) (func() error, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, c.Args...) //nolint:gosec // G204: the program is this executable and no shell is involved; the arguments are the verb, a run id that run.ValidID accepted, a gate and a one-line note, built in serveAnswer
	cmd.Env = c.Env
	cmd.Stdout, cmd.Stderr = c.Out, c.Out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Wait, nil
}

// environOf is the environment a ygg that the server starts gets: the one the holder was given, which this process's
// own no longer is, so that the started ygg works when a credential's source is the environment. With no holder it is
// this process's.
func environOf(h *credentials.Holder) []string {
	if h == nil {
		return nil
	}
	return h.Environ()
}

// maxAnswerBody is the most a request of these routes may carry.
const maxAnswerBody = 64 << 10

// answerBody is the body of both routes: Gate is the node that waits, and Stop the approval point there that the page showed, since a
// stop and a loop of one node have the same name. Since is the time of that stop as the page has it (waiting.since), since a node
// can stop again for the same thing. Seen is the code of that stop (waiting.seen), which the command takes as --seen. Note is the
// approver's, Reason the rejecter's.
type answerBody struct {
	Gate   string    `json:"gate"`
	Stop   string    `json:"stop"`
	Since  time.Time `json:"since"`
	Seen   string    `json:"seen"`
	Note   string    `json:"note"`
	Reason string    `json:"reason"`
}

// serveAnswer answers a POST of approve or reject. The order of the refusals is the order of the cost: the request's
// own faults first (403, 404, 400, 422), then what the run's files and lock say (409).
func (s *Server) serveAnswer(w http.ResponseWriter, r *http.Request, verb string) {
	if !sameOrigin(w, r) {
		return
	}
	dir, err := s.runDir(r.URL.Query(), "run")
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	id := r.URL.Query().Get("run")
	var b answerBody
	dec := json.NewDecoder(io.LimitReader(r.Body, maxAnswerBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		fail(w, http.StatusBadRequest, fmt.Errorf("the body is {gate, stop, since, seen, note} or {gate, stop, since, seen, reason}: %w", err))
		return
	}
	if b.Gate == "" {
		fail(w, http.StatusUnprocessableEntity, errors.New("name the gate"))
		return
	}
	text, field := b.Note, "note"
	if verb == "reject" {
		text, field = b.Reason, "reason"
		if strings.TrimSpace(text) == "" {
			fail(w, http.StatusUnprocessableEntity, errors.New("a rejection needs a reason"))
			return
		}
	}
	if !singleLine(text) {
		fail(w, http.StatusUnprocessableEntity, fmt.Errorf("the %s is one line of text", field))
		return
	}
	project := runindex.ProjectOf(dir) // the server's, or the copy that the run works in
	if !isRunFolder(project, id) {
		fail(w, http.StatusNotFound, fmt.Errorf("no run %s in the project", id))
		return
	}
	st, err := run.LoadState(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		fail(w, http.StatusNotFound, err)
		return
	case err != nil:
		fail(w, http.StatusUnprocessableEntity, err)
		return
	case st.Pending == "":
		anotherStop(w, fmt.Errorf("run %s isn't waiting at an approval point", id))
		return
	case st.Pending != b.Gate:
		anotherStop(w, fmt.Errorf("run %s is waiting at %s, not %s", id, st.Pending, b.Gate))
		return
	case string(st.PendingGate) != b.Stop && b.Stop == "":
		fail(w, http.StatusConflict, errors.New("the answer does not say which approval point it is for. Load the page again"))
		return
	case string(st.PendingGate) != b.Stop:
		anotherStop(w, fmt.Errorf("run %s is waiting at %s for %s, and the answer is to %s. Load the page again", id, st.Pending, st.PendingGate, b.Stop))
		return
	}
	since, err := s.runs.PendingSince(dir, st.Pending)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err)
		return
	}
	if !since.Equal(b.Since) {
		anotherStop(w, fmt.Errorf("the answer is not to the stop that run %s waits at now, at %s for %s. Load the page again", id, st.Pending, st.PendingGate))
		return
	}
	if st.Stop == nil {
		fail(w, http.StatusConflict, fmt.Errorf("run %s was stopped by an older ygg, which kept no record of what it showed, so it takes no answer yet. This records it: %s", id, run.Command(project, "run resume", id)))
		return
	}
	if b.Seen != st.Stop.Code {
		anotherStop(w, fmt.Errorf("the answer is not to the stop that run %s waits at now, at %s for %s. Load the page again", id, st.Pending, st.PendingGate))
		return
	}
	if !s.reserve(dir) {
		fail(w, http.StatusConflict, fmt.Errorf("run %s is being answered", id))
		return
	}
	held, known := run.Locked(dir)
	if !known { // the command takes the run's lock itself, and so finds out
		s.release(dir)
		cmd, unsent := run.Command(project, "run "+verb, id, st.WaitsAt(), "--seen", b.Seen), ""
		if text != "" {
			cmd += " --" + field + ` "..."`
			unsent = " Your " + field + " was not sent: put it in place of the dots."
		}
		fail(w, http.StatusConflict, fmt.Errorf("%s, so the answer was not started.%s Look at the stop first: %s. To answer it, run: %s", run.CannotTell, unsent, run.Command(project, "view status", id), cmd))
		return
	}
	if held { // another ygg process, not started by this server, holds the run
		s.release(dir)
		fail(w, http.StatusConflict, fmt.Errorf("run %s is running: another process holds its lock", id))
		return
	}
	if s.engine != "" && s.probe != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		err := s.probe(ctx, s.engine)
		cancel()
		if err != nil {
			s.release(dir)
			fail(w, http.StatusServiceUnavailable, fmt.Errorf("the container engine %s doesn't answer, so run %s was not answered and is still waiting at %s: %w", s.engine, id, b.Gate, err))
			return
		}
	}
	args := []string{"run", verb, id, st.WaitsAt(), "--project", project, "--seen", b.Seen}
	if text != "" {
		args = append(args, "--"+field, text)
	}
	out, err := s.openOutput(project, id, b.Gate, verb)
	if err != nil {
		s.release(dir)
		fail(w, http.StatusInternalServerError, err)
		return
	}
	wait, err := s.start(Command{Args: args, Env: environOf(s.credentials), Out: out})
	if err != nil {
		_ = out.Close() // the process is not running: nothing was written to lose
		s.release(dir)
		fail(w, http.StatusInternalServerError, fmt.Errorf("could not start ygg run %s: %w", verb, err))
		return
	}
	go func() { // the process outlives the request; the run is free for another answer when it ends
		_ = wait() // the process reports its result in the answer log, which the run view reads
		_ = out.Close()
		s.release(dir)
	}()
	answer(w, http.StatusAccepted, map[string]any{"run": id, "gate": b.Gate, "started": true})
}

// anotherStop refuses (409) an answer to a stop that the run does not wait at now. earlier_stop tells the page so, which has words of
// its own for a person who sees the new stop already.
func anotherStop(w http.ResponseWriter, err error) {
	answer(w, http.StatusConflict, map[string]any{"error": err.Error(), "earlier_stop": true})
}

// sameOrigin refuses (403) an answer that another origin or site could have sent: an Origin that is not this server's,
// a fetch the browser marks cross-site, or a body that is not application/json, which a form cannot send.
func sameOrigin(w http.ResponseWriter, r *http.Request) bool {
	if !sameSite(w, r) {
		return false
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		fail(w, http.StatusForbidden, errors.New("the body is application/json"))
		return false
	}
	return true
}

// sameSite refuses (403) a request with an Origin that is not this server's, or a fetch the browser marks cross-site:
// the checks of sameOrigin that a GET, which has no body, can take.
func sameSite(w http.ResponseWriter, r *http.Request) bool {
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
		fail(w, http.StatusForbidden, errors.New("a request from another origin"))
		return false
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		fail(w, http.StatusForbidden, errors.New("a request from another site"))
		return false
	}
	return true
}

// openOutput is the file the process prints to: the sink's, else the null device.
func (s *Server) openOutput(project, id, gate, verb string) (*os.File, error) {
	if s.output != nil {
		return s.output(project, id, gate, verb)
	}
	return os.OpenFile(os.DevNull, os.O_WRONLY, 0)
}

// reserve marks the run of folder dir as being answered, false when it already is. The run's lock covers a process
// that has taken it; this covers the time before the process does, so two answers to one gate start one process. The
// key is the folder, not the id: a run of the same id in another project is another run.
func (s *Server) reserve(dir string) bool { return s.answers.reserve(dir) }

func (s *Server) release(dir string) { s.answers.release(dir) }

// reserve marks the run of folder dir as having a process of the server's, an answer's or a clean's; false when it
// already has one.
func (a *answers) reserve(dir string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.running[dir] {
		return false
	}
	a.running[dir] = true
	return true
}

func (a *answers) release(dir string) {
	a.mu.Lock()
	delete(a.running, dir)
	a.mu.Unlock()
}

// busy reports whether the run of folder dir has a process of the server's.
func (a *answers) busy(dir string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.running[dir]
}

// singleLine is the rule of the CLI's --note and --reason: no control character, no line or paragraph separator.
func singleLine(text string) bool {
	return strings.IndexFunc(text, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) }) < 0
}

// isRunFolder reports whether <project>/.factory/runs/<id> is a folder of its own, not a link. The lookup goes through
// the project's root, so it cannot leave the project.
func isRunFolder(project, id string) bool {
	root, err := os.OpenRoot(project)
	if err != nil {
		return false
	}
	defer root.Close()
	info, err := root.Lstat(path.Join(".factory", "runs", id))
	return err == nil && info.IsDir()
}
