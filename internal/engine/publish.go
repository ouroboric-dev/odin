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
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/ouroboric-dev/gleipnir/scan"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/views"
	"go.yaml.in/yaml/v3"
)

// runPublish publishes the typed output of the scratch agent n.From into the project, under the folder the node
// names, and commits it in the project umbrella (spec §3.3 rule 1: "Odin commits the planner's output into L1
// after the spec approval point"). What it publishes is the output's JSON, the bytes Odin kept and validated, and
// its view, which Odin renders from it (change typed-boundaries, design §2: Markdown is a view); for a spec, also
// the leaves file, which Odin writes from the spec's typed leaves. Nothing of the node's out/ is published: out/
// holds the session's drafts. The documents are scanned for secrets first, when the run has a sandbox to scan in.
// Odin commits with host git, by explicit paths.
func runPublish(ctx context.Context, r *run.Run, n schema.Node) error {
	if skipped(r, n.From) {
		return skip(r, n, n.From+" did not run")
	}
	attempt, err := startAttempt(r, n)
	if err != nil {
		return err
	}
	if err := r.Log(gungnir.Event{Name: gungnir.EventNodeStarted, Node: n.ID, Attempt: attempt}); err != nil {
		return err
	}
	// A blocked output says what only a person can give: the run stops for one, before anything is scanned or
	// published, and approving runs the source again with the person's note as its rejection (ruling R43).
	switch b, err := blockedOf(r, n.From); {
	case err != nil:
		return &nodeFailure{fmt.Errorf("%s publishes the output of %s, and %w", n.ID, n.From, err)}
	case b != nil:
		return &hardStop{gate: gungnir.GateExternalInput, err: fmt.Errorf("%s is blocked: %s", n.From, b.Reason)}
	}
	docs, view, err := publication(r, n)
	if err != nil {
		return &nodeFailure{fmt.Errorf("%s publishes the output of %s, and %w", n.ID, n.From, err)}
	}
	if err := scanDocuments(ctx, r, n, docs); err != nil {
		return err
	}
	project := r.Project
	if staged, err := git.Run(ctx, project, "diff", "--cached", "--name-only"); err != nil {
		return err
	} else if staged != "" {
		return &nodeFailure{fmt.Errorf("the project has staged changes Odin didn't make (%s); commit or unstage them first", strings.ReplaceAll(staged, "\n", ", "))}
	}
	if n.Layout == schema.LayoutChange {
		if err := claimChangeFolder(ctx, r, path.Dir(view)); err != nil {
			return err
		}
	}
	var paths []string
	for _, d := range docs {
		paths = append(paths, d.path)
	}
	var stale []string
	if schema.Contract(r.State.Outputs[n.From].Contract) == schema.ContractScenarios {
		if stale, err = staleScenarios(ctx, project, view, paths); err != nil {
			return &nodeFailure{fmt.Errorf("publishing the scenarios under %s: %w", view, err)}
		}
	}
	write := map[string][]byte{}
	for _, d := range docs {
		write[d.path] = d.data
	}
	if err := guardFiles(ctx, r, n, "", write, stale); err != nil {
		return err
	}
	for _, d := range docs {
		if err := copyDocument(project, d.data, filepath.Join(project, filepath.FromSlash(d.path))); err != nil {
			return &nodeFailure{fmt.Errorf("publishing %s: %w", d.path, err)}
		}
	}
	var written []run.PublishedFile
	for _, d := range docs {
		sum := sha256.Sum256(d.data)
		written = append(written, run.PublishedFile{Path: d.path, SHA256: hex.EncodeToString(sum[:])})
	}
	if r.State.Published == nil {
		r.State.Published = map[string][]run.PublishedFile{}
	}
	r.State.Published[n.ID] = written
	gone, err := removeDocuments(project, stale)
	if err != nil {
		return &nodeFailure{fmt.Errorf("publishing the scenarios under %s: %w", view, err)}
	}
	ev := gungnir.Event{Name: gungnir.EventDocsPublished, Node: n.ID, Attempt: attempt}
	if _, err := git.Run(ctx, project, append([]string{"--literal-pathspecs", "add", "--"}, append(paths, gone...)...)...); err != nil {
		return err
	}
	if changed, err := git.Run(ctx, project, "diff", "--cached", "--name-only"); err != nil {
		return err
	} else if changed != "" {
		msg := fmt.Sprintf("Publish %s's documents %s%s)", n.From, runMark(r.State.ID), n.ID)
		if _, err := git.Run(ctx, project, append([]string{"--literal-pathspecs", "commit", "-q", "-m", msg, "--"}, append(paths, gone...)...)...); err != nil {
			return err
		}
		if ev.Commit, err = git.Run(ctx, project, "rev-parse", "HEAD"); err != nil {
			return err
		}
	}
	if ev.Commit == "" {
		ev.Note = fmt.Sprintf("%d file(s) under %s, unchanged", len(paths), n.To)
	} else {
		ev.Note = fmt.Sprintf("%d file(s) under %s: %s", len(paths), n.To, strings.Join(paths, ", "))
	}
	keepPrivate(ctx, r, n, docs, &ev)
	if len(gone) > 0 {
		ev.Note += fmt.Sprintf("; removed %d of an earlier answer: %s", len(gone), strings.Join(gone, ", "))
	}
	ref := r.State.Outputs[n.From]
	ref.View = view
	r.State.Outputs[n.From] = ref
	r.State.Summaries[n.ID] = ev.Note
	forgetGuard(ctx, r, n)
	return r.Log(ev)
}

// runMark is the part of a publication's commit message that names the run that made it.
func runMark(id string) string { return "(run " + id + ", node " }

// document is one file a publish node writes: its path in the project, as a slash path, and its bytes.
type document struct {
	path string
	data []byte
}

// publication is what node n publishes of the output of n.From, at the paths the documents had when the agents
// wrote them, under n.To, with the run's date: the JSON and the view, and view, the view's path (a plan's is
// plan.md). A publish with layout change puts them in the change folder instead (changePublication). runPublish has
// stopped at a blocked output before it gets here.
func publication(r *run.Run, n schema.Node) ([]document, string, error) {
	if n.Layout == schema.LayoutChange {
		return changePublication(r, n)
	}
	c := schema.Contract(r.State.Outputs[n.From].Contract)
	date := dateOf(r.Setup)
	switch c {
	case schema.ContractDesign:
		d, raw, err := loadOutputBytes[schema.Design](r, n.From)
		if err != nil {
			return nil, "", err
		}
		base := path.Join(n.To, "1-product", "design", date+"-"+d.Slug)
		md, err := views.Render(c, d, front(r, n, d.Title+" design", date, base+".md"))
		return []document{{base + ".json", raw}, {base + ".md", md}}, base + ".md", err
	case schema.ContractSpec:
		sp, raw, err := loadOutputBytes[schema.Spec](r, n.From)
		if err != nil {
			return nil, "", err
		}
		base := path.Join(n.To, "2-engineering", "specs", date+"-"+sp.Slug)
		md, err := views.Render(c, sp, front(r, n, sp.Title+" spec", date, base+".md"))
		if err != nil {
			return nil, "", err
		}
		leaves, err := leavesFile(sp.Leaves, base+".json")
		return []document{{base + ".json", raw}, {base + ".md", md}, {path.Join(n.To, "leaves.yaml"), leaves}}, base + ".md", err
	case schema.ContractPlan:
		p, raw, err := loadOutputBytes[schema.Plan](r, n.From)
		if err != nil {
			return nil, "", err
		}
		dir := path.Join(n.To, "2-engineering", "plans", date+"-"+p.Slug)
		md, err := views.Render(c, p, front(r, n, p.Title+" plan", date, path.Join(dir, "plan.md")))
		if err != nil {
			return nil, "", err
		}
		tasks, err := views.Tasks(p, front(r, n, p.Title+" tasks", date, path.Join(dir, "tasks.md")))
		return []document{{path.Join(dir, "plan.json"), raw}, {path.Join(dir, "plan.md"), md}, {path.Join(dir, "tasks.md"), tasks}}, path.Join(dir, "plan.md"), err
	case schema.ContractReuseReview:
		rv, raw, err := loadOutputBytes[schema.ReuseReview](r, n.From)
		if err != nil {
			return nil, "", err
		}
		// A reuse review is named for the plan it reviews, and sits beside the other reviews.
		title, slug, err := reviewed(r, n.From)
		if err != nil {
			return nil, "", err
		}
		base := path.Join(n.To, "2-engineering", "reviews", date+"-"+slug+"-reuse-review")
		md, err := views.Render(c, rv, front(r, n, title+" reuse review", date, base+".md"))
		return []document{{base + ".json", raw}, {base + ".md", md}}, base + ".md", err
	}
	if c == schema.ContractUI {
		return publishUI(r, n, date)
	}
	if c == schema.ContractScenarios {
		// The scenarios are their own view: each feature file is published as its bytes, under <to>/scenarios/, which
		// the snapshot of the project holds for the scenarios check (change binding-contract-and-scenarios). The
		// folder is the view, and a new set replaces it whole (staleScenarios).
		sc, err := loadOutput[schema.Scenarios](r, n.From)
		if err != nil {
			return nil, "", err
		}
		dir := path.Join(n.To, scenariosDir)
		docs := make([]document, len(sc.Files))
		for i, f := range sc.Files {
			docs[i] = document{path.Join(dir, f.Name), []byte(f.Text)}
		}
		return docs, dir, nil
	}
	if c == schema.ContractAPI {
		// The binding contract is one OpenAPI document, published as its bytes: it is its own view, and every leaf's
		// copy holds the same bytes (change binding-contract-and-scenarios).
		ac, err := loadOutput[schema.APIContract](r, n.From)
		if err != nil {
			return nil, "", err
		}
		file := path.Join(n.To, contractDocs)
		return []document{{file, []byte(ac.OpenAPI)}}, file, nil
	}
	// The graph check refuses a publish node whose source has no view, when the run starts.
	return nil, "", fmt.Errorf("its output, a %s, has no view", c)
}

// changePublication is what a publish with layout change publishes of the output of n.From (change graph spec §3.7),
// in the change folder (changeFolder): a proposal as proposal.json and proposal.md, a delta as delta.json and
// delta.md, and a plan as plan.json and tasks.md, with no plan.md. view is the view's path: a plan's is its tasks.md.
// Every view carries the run's start date, the folder's, so the three agree when the run crosses midnight. Gungnir
// refuses any other contract when the graph loads.
func changePublication(r *run.Run, n schema.Node) ([]document, string, error) {
	dir, err := changeFolder(r, n)
	if err != nil {
		return nil, "", err
	}
	date := startDate(r)
	at := func(name string) string { return path.Join(dir, name) }
	switch c := schema.Contract(r.State.Outputs[n.From].Contract); c {
	case schema.ContractProposal:
		p, raw, err := loadOutputBytes[schema.Proposal](r, n.From)
		if err != nil {
			return nil, "", err
		}
		md, err := views.Render(c, p, front(r, n, p.Title+" proposal", date, at("proposal.md")))
		return []document{{at("proposal.json"), raw}, {at("proposal.md"), md}}, at("proposal.md"), err
	case schema.ContractDelta:
		d, raw, err := loadOutputBytes[schema.Delta](r, n.From)
		if err != nil {
			return nil, "", err
		}
		md, err := views.Render(c, d, front(r, n, d.Title+" delta", date, at("delta.md")))
		return []document{{at("delta.json"), raw}, {at("delta.md"), md}}, at("delta.md"), err
	case schema.ContractPlan:
		p, raw, err := loadOutputBytes[schema.Plan](r, n.From)
		if err != nil {
			return nil, "", err
		}
		tasks, err := views.Tasks(p, front(r, n, p.Title+" tasks", date, at("tasks.md")))
		return []document{{at("plan.json"), raw}, {at("tasks.md"), tasks}}, at("tasks.md"), err
	default:
		return nil, "", fmt.Errorf("layout %s publishes %s, %s or %s, not %s", schema.LayoutChange, schema.ContractProposal, schema.ContractDelta, schema.ContractPlan, c)
	}
}

// changeFolder is the change folder of publish node n (change graph spec §3.7): <n.To>/2-engineering/changes/<date>-<slug>,
// where slug is the proposal's, the output of the one node of the graph whose output is ygg.proposal/v1, found by its
// contract and never by its id, and date the run's start date (startDate), so a run that crosses midnight keeps one
// folder.
func changeFolder(r *run.Run, n schema.Node) (string, error) {
	var from []string
	for _, m := range r.Setup.Graph.All() {
		if schema.Contract(m.Output) == schema.ContractProposal {
			from = append(from, m.ID)
		}
	}
	if len(from) != 1 {
		// The graph check refuses this when the graph loads.
		return "", fmt.Errorf("layout %s needs exactly one node whose output is %s; the graph has %d", schema.LayoutChange, schema.ContractProposal, len(from))
	}
	p, err := loadOutput[schema.Proposal](r, from[0])
	if err != nil {
		return "", fmt.Errorf("its change folder is named for the proposal, and %w", err)
	}
	if p.Slug == "" {
		return "", fmt.Errorf("its change folder is named for the proposal of %s, which has no slug", from[0])
	}
	return path.Join(n.To, "2-engineering", "changes", startDate(r)+"-"+p.Slug), nil
}

// startDate is the date the run started, in UTC, as 2006-01-02.
func startDate(r *run.Run) string { return r.State.Created.UTC().Format("2006-01-02") }

// claimChangeFolder refuses to publish into the change folder dir, a slash path from the project, when it holds a
// committed file whose last commit is not this run's (change graph spec §3.7), and names the file: a change folder of
// the same date and slug may be a person's, or an earlier run's. This run's own files are published over, as a gate's
// rejection that runs the delta again does.
func claimChangeFolder(ctx context.Context, r *run.Run, dir string) error {
	out, err := git.Output(ctx, r.Project, "ls-files", "-z", "--", ":(literal)"+dir)
	if err != nil {
		return err
	}
	for _, f := range strings.Split(string(out), "\x00") {
		if f == "" {
			continue
		}
		own, err := ownedByRun(ctx, r, r.Project, f)
		if err != nil {
			return err
		}
		if !own {
			return &nodeFailure{fmt.Errorf("the change folder %s holds %s, whose last commit is not this run's; Odin publishes a change only into a folder of the run's own", dir, f)}
		}
	}
	return nil
}

// ownedByRun reports whether the last commit of file, a slash path from the repo at project, is this run's: its
// message carries runMark(r.State.ID).
func ownedByRun(ctx context.Context, r *run.Run, project, file string) (bool, error) {
	msg, err := git.Run(ctx, project, "log", "-1", "--format=%B", "--", ":(literal)"+file)
	if err != nil {
		return false, err
	}
	return strings.Contains(msg, runMark(r.State.ID)), nil
}

// blockedOf is the blocked field of the output node kept, nil when the output is not blocked: every agent output
// may carry one (change typed-boundaries, design §1). It reads the kept bytes, as Odin validated them.
func blockedOf(r *run.Run, node string) (*gungnir.Blocked, error) {
	_, raw, err := loadOutputBytes[json.RawMessage](r, node)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Blocked *gungnir.Blocked `json:"blocked"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	return doc.Blocked, nil
}

// reviewed is the title and the slug of the output that node reviews: the plan a reuse review is of.
func reviewed(r *run.Run, node string) (title, slug string, err error) {
	nodes := r.Nodes()
	i := indexOf(nodes, node)
	if i < 0 || nodes[i].Reviews == "" {
		return "", "", fmt.Errorf("%s reviews no node, and its review is named for the plan it reviews", node)
	}
	of := nodes[i].Reviews
	switch c := schema.Contract(r.State.Outputs[of].Contract); c {
	case schema.ContractPlan:
		p, err := loadOutput[schema.Plan](r, of)
		return p.Title, p.Slug, err
	case schema.ContractSpec:
		sp, err := loadOutput[schema.Spec](r, of)
		return sp.Title, sp.Slug, err
	case schema.ContractDesign:
		d, err := loadOutput[schema.Design](r, of)
		return d.Title, d.Slug, err
	default:
		return "", "", fmt.Errorf("%s reviews %s, whose output (%s) has no title or slug to name its review for", node, of, c)
	}
}

// front is the front matter of the view of n.From, at view: its title, the run's date, and links to the views
// already published of the outputs the node read, relative to the view.
func front(r *run.Run, n schema.Node, title, date, view string) views.Front {
	related := []string{}
	nodes := r.Nodes()
	if i := indexOf(nodes, n.From); i >= 0 {
		for _, in := range sessionInputs(nodes[i], nil) {
			if ref, ok := r.State.Outputs[in]; ok && ref.View != "" {
				if rel, err := filepath.Rel(path.Dir(view), ref.View); err == nil {
					related = append(related, filepath.ToSlash(rel))
				}
			}
		}
	}
	return views.Front{Title: title, Date: date, Related: related}
}

// leavesFile is leaves.yaml, written from the spec's typed leaves: the tasks and init nodes read it, and the
// project keeps it as it kept the file the spec stage wrote before its output was typed.
func leavesFile(l schema.Leaves, from string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("# Written by Odin from the leaves of the spec, " + path.Base(from) + ".\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(l); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// publishStage is the folder of the source's scratch workspace where Odin writes the documents it will publish,
// for the scan: the bytes it will commit, not anything an agent can change after.
const publishStage = ".publish"

// scanDocuments looks for secrets in the documents, in the scratch sandbox of the node whose output they are,
// where gitleaks is pinned (spec §14). A run with no sandbox has nowhere to run the scanner, and only scripted
// agents. Secrets are a hard stop at real-secrets-or-user-data with nothing published; a scan that could not run
// fails the node, because no answer is never "clean". Odin writes the documents under publishStage in the
// workspace, at their paths in the project, and runs the scan there, so its report names them as the project will.
func scanDocuments(ctx context.Context, r *run.Run, n schema.Node, docs []document) error {
	runner, err := r.ScratchRunner(ctx, n.From, n.From)
	if err != nil {
		return sandboxStart(err)
	}
	if runner == nil || len(docs) == 0 {
		return nil
	}
	listed := make([]string, len(docs))
	data := make([][]byte, len(docs))
	for i, d := range docs {
		listed[i], data[i] = d.path, d.data
	}
	if err := stageDocuments(filepath.Join(r.ScratchDir(n.From), publishStage), listed, data); err != nil {
		return err
	}
	err = scan.Run(ctx, inDir{runner, publishStage}, listed)
	var found *scan.FoundError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &found):
		// Approving this stop runs n.From again, with the findings as its rejection (Approve).
		r.State.Reasons[n.From] = secretRejection(found)
		return &hardStop{gate: gungnir.GateRealSecrets, err: err}
	}
	return &nodeFailure{err}
}

// secretRejection is what the node whose output the scan stopped is told when it runs again: each finding's rule
// and place, in the documents Odin rendered from its output, safe for a prompt as it is (the rejection input). A
// finding never holds the secret's text.
func secretRejection(found *scan.FoundError) string {
	places := make([]string, len(found.Findings))
	for i, f := range found.Findings {
		places[i] = fmt.Sprintf("- %s at %s:%d", mdsafe.Line(f.Rule), mdsafe.Line(f.File), f.Line)
	}
	return "Odin's secret scan found what looks like a secret in the documents of your last output, so nothing was published:\n\n" +
		strings.Join(places, "\n") + "\n\nWrite your output again without it. The new output is scanned again before it is published."
}

// stageDocuments makes stage anew and writes each document's bytes in it, at its path, as a new file.
func stageDocuments(stage string, files []string, docs [][]byte) error {
	if err := emptyDir(stage); err != nil {
		return err
	}
	for i, f := range files {
		p := filepath.Join(stage, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		w, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
		if err != nil {
			return err
		}
		_, err = w.Write(docs[i])
		if cerr := w.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// inDir runs every command in dir, a folder of the runner's workspace.
type inDir struct {
	gungnir.Runner
	dir string
}

func (d inDir) Run(ctx context.Context, c gungnir.Cmd) (gungnir.ExecResult, error) {
	c.Dir = path.Join(d.dir, c.Dir)
	return d.Runner.Run(ctx, c)
}

// noSymlinks refuses a path under the project if any part of it that exists, from the project down, is a
// symlink: a write or a read through one would leave the project. Parts that don't exist yet are fine.
func noSymlinks(project, path string) error {
	rel, err := filepath.Rel(project, path)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("%s is not inside the project", path)
	}
	cur := project
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, seg)
		st, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symlink", cur)
		}
	}
	return nil
}

// copyDocument writes data, a document as publication made it, to dst, making dst's folders. Nothing on
// the way to dst may be a symlink: a document must land where the node says, inside the project.
func copyDocument(project string, data []byte, dst string) error {
	if err := noSymlinks(project, dst); err != nil {
		return err
	}
	if st, err := os.Lstat(dst); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s exists and is not a regular file", dst)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

// staleScenarios are the files under dir, the folder of the published scenarios, that the project's git tracks and the
// new set (published, their paths) lacks. The publication removes them (removeDocuments): the scenarios
// check reads every feature file of the folder, so a scenario of an earlier answer must not stay there. A file git does
// not track is not Odin's, and is left as it is.
func staleScenarios(ctx context.Context, project, dir string, published []string) ([]string, error) {
	tracked, err := git.Output(ctx, project, "--literal-pathspecs", "ls-files", "-z", "--", dir)
	if err != nil || len(tracked) == 0 {
		return nil, err
	}
	return slices.DeleteFunc(strings.Split(strings.TrimSuffix(string(tracked), "\x00"), "\x00"), func(p string) bool { return slices.Contains(published, p) }), nil
}

// removeDocuments removes the files at paths from the project, and returns the paths, for the publication's commit.
func removeDocuments(project string, paths []string) ([]string, error) {
	var gone []string
	for _, p := range paths {
		file := filepath.Join(project, filepath.FromSlash(p))
		if err := noSymlinks(project, file); err != nil {
			return nil, err
		}
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		gone = append(gone, p)
	}
	return gone, nil
}
