package graphserve

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runclean"
	"github.com/ouroboric-dev/odin/internal/runindex"
	"github.com/ouroboric-dev/odin/internal/runview"
	"github.com/ouroboric-dev/odin/internal/workspace"
)

// The run dashboard (run-dashboard-workspaces spec §3.5 and §4): one server for every workspace of the operator's list,
// each with the run page over the runs the index holds for it. Under /g/<key>/:
//
//	api/workspaces                  ygg.workspace-list/v1
//	<ws>/runs/                      the run page of runpage, whose files and routes are under the same path
//	<ws>/runs/a/...                 the run page's files
//	<ws>/runs/api/runs              ygg.run-list/v1 of the workspace's index entries
//	<ws>/runs/api/run?id=           ygg.run-view/v1 of one run
//	<ws>/runs/api/view?run=         the map of the pack the run pinned
//	<ws>/runs/api/approve, reject   POST, as in write.go, in the project of the run
//	<ws>/runs/api/clean-plan?id=&level=  the cleaning engine's plan of one run, which changes nothing (clean.go)
//	<ws>/runs/api/clean             POST {id, level, discard_unpushed}: starts ygg run rm of the run (clean.go)
//	<ws>/runs/api/clean-log?id=     the end of the log of the run's last clean from this workspace (clean.go)
//
//	""                              the landing page: the workspaces, each with its running and total runs
//	a/...                           the landing page's files
//
// <ws> is a workspace of the list, or unassigned for the runs of no workspace. A request names a workspace and a run
// id; the run's folder is the one the index holds for that workspace, never a path of the request, and the run's
// project is the folder three levels above it. The list and the index are read again for every request.

// unassigned is the workspace segment of the runs of no workspace, a name no workspace may take.
const unassigned = workspace.Unassigned

// Source is what the dashboard reads for each request: the operator's workspaces, and the runs the index holds for
// each. Runs("") is the runs of no workspace, which the dashboard serves as unassigned. All is every run of the index,
// whatever its workspace: the plan of a clean looks at them for a run of another workspace with the same id.
type Source interface {
	Workspaces() ([]workspace.Entry, error)
	Runs(workspace string) ([]runindex.Ref, error)
	All() ([]runindex.Ref, error)
}

// DashboardOptions are what the dashboard reads from and starts.
type DashboardOptions struct {
	Source Source
	Key    string      // 32 hex characters; empty: a new random key
	Start  Starter     // as Options.Start
	Output OutputSink  // as Options.Output
	Probe  EngineProbe // as Options.Probe; nil: ProbeEngine
	// Credentials is as Options.Credentials.
	Credentials *credentials.Holder
	// ConfigDir is the operator's config folder: the logs of the dashboard's cleans are in its clean-logs/, outside
	// anything a clean removes. "": the dashboard starts no clean.
	ConfigDir string
	// Work is as Options.Work: the list says of a run in a copy there that its work is not delivered.
	Work string
}

// Dashboard serves the run dashboard. Every run route is answered by a Server of the run's project, made for the
// request, that shares the dashboard's reader, key, Starter, OutputSink and the runs being answered.
type Dashboard struct {
	src        Source
	key        string
	runs       *runview.Reader
	start      Starter
	output     OutputSink
	answers    *answers // one answer or clean at a time for a run folder, across every workspace
	probe      EngineProbe
	holder     *credentials.Holder // DashboardOptions.Credentials
	cleanProbe runclean.Probe
	config     string // DashboardOptions.ConfigDir
}

var dashboardKey = regexp.MustCompile(`^[0-9a-f]{32}$`)

// NewDashboard makes a dashboard over o.Source, with o.Key, or a new key of 16 random bytes in hex.
func NewDashboard(o DashboardOptions) (*Dashboard, error) {
	if o.Source == nil {
		return nil, errors.New("the dashboard needs the workspace list and the run index")
	}
	key := o.Key
	if key == "" {
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		key = hex.EncodeToString(b)
	}
	if !dashboardKey.MatchString(key) {
		return nil, errors.New("the dashboard's key is 32 lower case hex characters")
	}
	d := &Dashboard{src: o.Source, key: key, runs: newReader(o.Work), start: o.Start, output: o.Output,
		answers: &answers{running: map[string]bool{}}, probe: o.Probe, holder: o.Credentials, cleanProbe: runclean.NewProbe(),
		config: o.ConfigDir}
	if d.probe == nil {
		d.probe = ProbeEngine
	}
	if d.start == nil {
		d.start = startYgg
	}
	return d, nil
}

// Key is the key of the dashboard's paths.
func (d *Dashboard) Key() string { return d.key }

// Serve is Server.Serve with the dashboard's handler: 127.0.0.1 only, on port or a free one for 0, until ctx ends.
func (d *Dashboard) Serve(ctx context.Context, port int, ready func(address string)) error {
	return serve(ctx, port, d.key, d.Handler, ready)
}

// runRoutes are the routes under <ws>/runs/, with the one method each takes. a/ is the run page's files.
var runRoutes = map[string]string{
	"": http.MethodGet, "a/": http.MethodGet, "api/runs": http.MethodGet, "api/run": http.MethodGet,
	"api/view": http.MethodGet, "api/approve": http.MethodPost, "api/reject": http.MethodPost,
	"api/clean-plan": http.MethodGet, "api/clean": http.MethodPost, "api/clean-log": http.MethodGet,
}

// Handler answers requests for the dashboard, on the port the server listens on, with graphserve's rules: only its own
// Host names, the key in the path, no-store, and no route outside the table.
func (d *Dashboard) Handler(port int) http.Handler {
	assets, landing := Assets(), DashboardAssets()
	return guard(port, d.key, func(w http.ResponseWriter, r *http.Request, rest string) {
		switch {
		case rest == "api/workspaces":
			if allow(w, r, http.MethodGet) {
				d.serveWorkspaces(w)
			}
			return
		case rest == "":
			if allow(w, r, http.MethodGet) {
				servePage(w, "dashboardpage/page.html", r.Host, keyPath(d.key))
			}
			return
		case strings.HasPrefix(rest, "a/"):
			if allow(w, r, http.MethodGet) {
				serveAsset(w, r, landing, strings.TrimPrefix(rest, "a/"))
			}
			return
		}
		name, sub, ok := strings.Cut(rest, "/")
		sub, inRuns := strings.CutPrefix(sub, "runs/")
		route := sub
		if strings.HasPrefix(sub, "a/") {
			route = "a/"
		}
		method, known := runRoutes[route]
		if !ok || !inRuns || !known || (name != unassigned && !schema.ValidWorkspace(name)) {
			http.NotFound(w, r)
			return
		}
		if !allow(w, r, method) {
			return
		}
		ws, code, err := d.workspace(name)
		if err != nil {
			fail(w, code, err)
			return
		}
		switch route {
		case "":
			servePage(w, "runpage/page.html", r.Host, keyPath(d.key)+name+"/runs/")
		case "a/":
			serveAsset(w, r, assets, strings.TrimPrefix(sub, "a/"))
		case "api/runs":
			d.serveRuns(w, ws)
		case "api/run":
			if s := d.runServer(w, ws, r.URL.Query(), "id"); s != nil {
				s.serveRun(w, r)
			}
		case "api/view":
			q := r.URL.Query()
			if _, ok := q["run"]; !ok {
				fail(w, http.StatusNotFound, errors.New("name a run: the dashboard has no pack of its own"))
				return
			}
			if s := d.runServer(w, ws, q, "run"); s != nil {
				s.serveRunPack(w, q)
			}
		case "api/approve", "api/reject":
			if !sameOrigin(w, r) {
				return
			}
			if s := d.runServer(w, ws, r.URL.Query(), "run"); s != nil {
				if ref, _, _, err := d.runRef(ws, r.URL.Query().Get("run")); err == nil {
					if _, engine, why, _ := cleanConfig(ws, ref.Dir); why == "" {
						s.engine, s.probe = engine, d.probe
					}
				}
				s.serveAnswer(w, r, strings.TrimPrefix(route, "api/"))
			}
		case "api/clean-plan":
			d.serveCleanPlan(w, r, ws)
		case "api/clean":
			d.serveClean(w, r, ws)
		case "api/clean-log":
			d.serveCleanLog(w, r, ws)
		}
	})
}

// workspace is the entry of the workspace a request names: unassigned, the runs of no workspace (name ""), or a
// workspace of the list, read for this request. A name the list does not hold is a 404.
func (d *Dashboard) workspace(name string) (workspace.Entry, int, error) {
	if name == unassigned {
		return workspace.Entry{}, 0, nil
	}
	all, err := d.src.Workspaces()
	if err != nil {
		return workspace.Entry{}, http.StatusInternalServerError, err
	}
	for _, e := range all {
		if e.Name == name {
			return e, 0, nil
		}
	}
	return workspace.Entry{}, http.StatusNotFound, fmt.Errorf("no workspace called %q", name)
}

// server is a Server of project for one request, with the dashboard's reader, key, Starter, OutputSink and answers.
func (d *Dashboard) server(project string) *Server {
	return &Server{cfg: &schema.Factory{}, project: project, runs: d.runs, key: d.key, start: d.start, output: d.output,
		credentials: d.holder, answers: d.answers}
}

// runServer is the Server of the project of the run that the request's one value of key names (runRef); else it
// answers as runRef says, and is nil.
func (d *Dashboard) runServer(w http.ResponseWriter, ws workspace.Entry, q url.Values, key string) *Server {
	ids := q[key]
	if len(ids) != 1 {
		fail(w, http.StatusNotFound, fmt.Errorf("name one run, with %s", key))
		return nil
	}
	ref, _, code, err := d.runRef(ws, ids[0])
	if err != nil {
		fail(w, code, err)
		return nil
	}
	return d.server(runindex.ProjectOf(ref.Dir))
}

// runRef is the index's line of run id in ws, when the index holds that run for ws and the line names the run's own
// folder, with all the index's runs of ws; else the status to answer, 404, or 500 when the index cannot be read, and
// why. The id is checked with run.ValidID before it is looked up, and the folder is the index's. The routes name a run
// by its id alone, and two projects can hold a run of one id (the loop experiments resume one frozen run in a copy of
// the project per cell): when two folders of ws hold the id, it is a 409 naming their projects, and never one of them.
func (d *Dashboard) runRef(ws workspace.Entry, id string) (runindex.Ref, []runindex.Ref, int, error) {
	if !run.ValidID(id) {
		return runindex.Ref{}, nil, http.StatusNotFound, fmt.Errorf("%q is not a run id", id)
	}
	refs, err := d.src.Runs(ws.Name)
	if err != nil {
		return runindex.Ref{}, nil, http.StatusInternalServerError, err
	}
	var found []runindex.Ref
	for _, ref := range refs {
		if ref.Run == id {
			found = append(found, ref)
		}
	}
	switch {
	case len(found) == 0:
		return runindex.Ref{}, nil, http.StatusNotFound, fmt.Errorf("no run %s in the workspace", id)
	case len(found) > 1:
		projects := make([]string, 0, len(found))
		for _, ref := range found {
			projects = append(projects, projectName(ws.Dir, runindex.ProjectOf(ref.Dir)))
		}
		return runindex.Ref{}, nil, http.StatusConflict, fmt.Errorf("%d runs of the workspace have the id %s, in the projects %s: "+
			"the dashboard cannot tell which one you mean; open it with ygg graph in its project",
			len(found), id, strings.Join(projects, ", "))
	}
	// The line's folder must be <project>/.factory/runs/<id>, absolute and clean: the routes open the run by its
	// project and id, and that must be the folder the index holds, not another.
	ref := found[0]
	if !filepath.IsAbs(ref.Dir) || run.Dir(runindex.ProjectOf(ref.Dir), id) != ref.Dir {
		return runindex.Ref{}, nil, http.StatusNotFound, fmt.Errorf("the index holds no run folder for %s", id)
	}
	return ref, refs, 0, nil
}

// projectName names a project by its path relative to the workspace folder (an experiment's cells are laid out
// <cell>/project, so the base name alone would not tell them apart), or by its absolute folder when it lies outside.
func projectName(wsDir, project string) string {
	rel, err := filepath.Rel(wsDir, project)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return project
	}
	return rel
}

// refsOf are the index's runs of ws as ListRuns takes them.
func (d *Dashboard) refsOf(name string) ([]runview.RunRef, error) {
	refs, err := d.src.Runs(name)
	if err != nil {
		return nil, err
	}
	out := make([]runview.RunRef, 0, len(refs))
	for _, r := range refs {
		out = append(out, runview.RunRef{Dir: r.Dir, Product: r.Product, Leaf: r.Leaf, Brief: r.Brief})
	}
	return out, nil
}

// serveRuns gives the list of the workspace's runs, from the index's entries.
func (d *Dashboard) serveRuns(w http.ResponseWriter, ws workspace.Entry) {
	refs, err := d.refsOf(ws.Name)
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	answerValid(w, schema.ContractRunList, d.runs.ListRuns(ws.Dir, refs))
}

// serveWorkspaces gives each workspace of the list with its running and total runs, counted from the lists the run
// page reads, and unassigned after them when the index holds runs of no workspace.
func (d *Dashboard) serveWorkspaces(w http.ResponseWriter) {
	all, err := d.src.Workspaces()
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	out := schema.WorkspaceList{Workspaces: []schema.WorkspaceListEntry{}}
	count := func(name, dir string) (schema.WorkspaceListEntry, error) {
		refs, err := d.refsOf(name)
		if err != nil {
			return schema.WorkspaceListEntry{}, err
		}
		l := d.runs.ListRuns(dir, refs)
		e := schema.WorkspaceListEntry{Name: name, Total: len(l.Runs)}
		for _, r := range l.Runs {
			if r.State != nil && *r.State == "running" {
				e.Running++
			}
		}
		return e, nil
	}
	for _, ws := range all {
		e, err := count(ws.Name, ws.Dir)
		if err != nil {
			fail(w, http.StatusInternalServerError, err)
			return
		}
		out.Workspaces = append(out.Workspaces, e)
	}
	e, err := count("", "")
	if err != nil {
		fail(w, http.StatusInternalServerError, err)
		return
	}
	if e.Total > 0 {
		e.Name = unassigned
		out.Workspaces = append(out.Workspaces, e)
	}
	answerValid(w, schema.ContractWorkspaceList, out)
}
