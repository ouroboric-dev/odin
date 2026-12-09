package graphserve

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/graphmap"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The routes of a project's runs (watch spec §3.8): api/runs, api/run and api/view?run=. Each reads through the
// server's one runview.Reader, which reads only what spec §3.7 allows. A run id of a request is compared with
// run.ValidID before it is joined to a path. An error that wraps fs.ErrNotExist is a 404, any other refusal a 422.

// errNoProject answers a run route of a server started with no project.
var errNoProject = errors.New("the graph editor was started with no project, so it has no runs")

// serveRuns gives the list of the project's runs.
func (s *Server) serveRuns(w http.ResponseWriter) {
	if s.project == "" {
		fail(w, http.StatusNotFound, errNoProject)
		return
	}
	l, err := s.runs.List(s.project)
	if err != nil {
		fail(w, refusal(err), err)
		return
	}
	answerValid(w, schema.ContractRunList, l)
}

// serveRun gives the view of the run that id names.
func (s *Server) serveRun(w http.ResponseWriter, r *http.Request) {
	dir, err := s.runDir(r.URL.Query(), "id")
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	v, err := s.runs.View(dir)
	if err != nil {
		fail(w, refusal(err), err)
		return
	}
	answerRunView(w, v)
}

// serveRunPack gives the map of the pack the run pinned: graphmap.Build of its graph_dir, the contract part of the
// verdict only, since the pack was judged when the run started. A pack that is gone is a 404, and one that gives no
// map a 422, as for a pack of the store.
func (s *Server) serveRunPack(w http.ResponseWriter, q url.Values) {
	if len(q["pack"]) > 0 || len(q["realm"]) > 0 {
		fail(w, http.StatusNotFound, errors.New("name a pack or a run, not both, and no realm with a run"))
		return
	}
	dir, err := s.runDir(q, "run")
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	pack, err := s.runs.PackDir(dir)
	if err != nil {
		fail(w, refusal(err), err)
		return
	}
	v, err := graphmap.Build(pack)
	if err != nil {
		fail(w, refusal(err), err)
		return
	}
	answerValid(w, schema.ContractGraphView, v)
}

// runDir is the folder of the run the request's one value of key names. The value is a run id, or nothing is joined.
func (s *Server) runDir(q url.Values, key string) (string, error) {
	if s.project == "" {
		return "", errNoProject
	}
	ids := q[key]
	if len(ids) != 1 {
		return "", fmt.Errorf("name one run, with %s", key)
	}
	if !run.ValidID(ids[0]) {
		return "", fmt.Errorf("%q is not a run id", ids[0])
	}
	return run.Dir(s.project, ids[0]), nil
}

// refusal is the status of an error of a read: 404 for what is not there, 422 for what is there and refused.
func refusal(err error) int {
	if errors.Is(err, fs.ErrNotExist) {
		return http.StatusNotFound
	}
	return http.StatusUnprocessableEntity
}

// answerRunView answers with the view of a run after holding it to its whole contract: the schema, then the rules of
// RunView.Check that the schema cannot say. A view that breaks either is a 500.
func answerRunView(w http.ResponseWriter, v *schema.RunView) {
	if err := v.Check(); err != nil {
		fail(w, http.StatusInternalServerError, fmt.Errorf("the answer does not hold to %s: %w", schema.ContractRunView, err))
		return
	}
	answerValid(w, schema.ContractRunView, v)
}
