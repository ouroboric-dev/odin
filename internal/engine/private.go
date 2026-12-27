package engine

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/private"
	"github.com/ouroboric-dev/odin/internal/run"
)

// This file says what goes from a private repository to a public one: the names in the documents that the run publishes, and the
// contract that a session reads. Nothing is refused, and nothing here fails a run: what cannot be read is said to be unknown. A project with
// nothing private gets no word of it.

// privateNames are the names of the project's private repositories, nil when it publishes nothing that everybody reads, or has none. Of a project
// that is not public it reads no file.
func privateNames(ctx context.Context, r *run.Run) (*private.Names, error) {
	if u := r.Setup.Project.Umbrella; u == nil || u.Visibility != gungnir.VisibilityPublic {
		return nil, nil
	}
	names, err := private.Of(ctx, r.Project, r.Operator)
	if err != nil {
		return nil, err
	}
	if !names.Public || !names.Any() {
		return nil, nil
	}
	return names, nil
}

// naming is a document of a publication and the private repositories that it names.
type naming struct {
	file  string
	names []string
}

// namings are the documents of docs that name a private repository which the project's own files do not show, and listed are the names that they do.
func namings(names *private.Names, docs []document) (out []naming, listed []string) {
	if names == nil {
		return nil, nil
	}
	for _, d := range docs {
		shown, others := names.Split(names.In(d.path, d.data))
		listed = append(listed, shown...)
		if len(others) > 0 {
			out = append(out, naming{d.path, others})
		}
	}
	slices.Sort(listed)
	return out, slices.Compact(listed)
}

// sentences says what the documents of all name: one sentence for those that name the same.
func sentences(all []naming) (out []string) {
	for i, a := range all {
		same := func(b naming) bool { return slices.Equal(a.names, b.names) }
		if slices.IndexFunc(all, same) < i {
			continue
		}
		var files []string
		for _, b := range all {
			if same(b) && !slices.Contains(files, b.file) {
				files = append(files, b.file)
			}
		}
		out = append(out, metrics.Clean(private.Say(fewOf(files), len(files) > 1, a.names))+".")
	}
	return out
}

// cannotTell is the sentence on what why keeps Odin from telling.
func cannotTell(what string, why error) string {
	return metrics.Clean(fmt.Sprintf("Odin can't tell whether %s: %v.", what, why))
}

// keepPrivate keeps in the run what the documents name that publish node n just committed, for its status and its report. The ledger
// line ev says that they do, and names nothing, since the evidence of a run has that line whole.
func keepPrivate(ctx context.Context, r *run.Run, n schema.Node, docs []document, ev *gungnir.Event) {
	names, err := privateNames(ctx, r)
	if err != nil {
		keepSaid(r, n.ID, []string{cannotTell("the documents of "+n.From+" name a private repository", err)})
		ev.Note += "; Odin can't tell whether they name a private repository"
		return
	}
	all, _ := namings(names, docs)
	keepSaid(r, n.ID, sentences(all))
	if len(all) > 0 {
		ev.Note += fmt.Sprintf("; %d of them name a private repository", len(all))
	}
}

// keepSaid makes said the sentences that the run keeps of node id.
func keepSaid(r *run.Run, id string, said []string) {
	delete(r.State.Private, id)
	if len(said) == 0 {
		return
	}
	if r.State.Private == nil {
		r.State.Private = map[string][]string{}
	}
	r.State.Private[id] = said
}

// gatePrivate is what a gate says of all this, in sentences: of documents, of contracts that a session reads, and of the files that one part of
// the plan needs of another, which the gate file has with that part.
type gatePrivate struct {
	documents, contracts, files []string
	unsure                      []string // what Odin could not tell
	listed                      []string // the private repositories that the documents name and the project's own files show
	open, committed             bool     // of the documents that name another: some are not committed yet, and some are
	where                       string   // that is committed in
}

// kept are the sentences that the run keeps of a gate that passed with no person: the publication keeps what its documents name.
func (p gatePrivate) kept() []string { return slices.Concat(p.files, p.contracts, p.unsure) }

// note is what the ledger has of a gate that passed with no person, whose file is file. The retrospective's session, the run page and the
// evidence of a run read the ledger, so it names nothing.
func (p gatePrivate) note(file string) string {
	n := len(p.documents) + len(p.kept())
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("%d line(s) on what goes from a private repository to a public one, in %s", n, filepath.ToSlash(file))
}

// privateAtGate is that of the gate n at the run's position. The plan gate has every document so far, and what the sessions of the plan's
// tasks read. Any other gate has the documents that it decides on, when one names a repository
// that no document before it named: who decides there is the last who can still have it taken out. A name that the project's own files show is
// apart, since it is no news to who reads the project.
func privateAtGate(ctx context.Context, r *run.Run, n schema.Node) (out gatePrivate) {
	if n.Gate == gungnir.GatePlan {
		if err := privateReads(r, &out); err != nil {
			out.unsure = append(out.unsure, cannotTell("a session that writes a public repository reads files of a private one", err))
		}
	}
	nodes := r.Nodes()[:r.State.Position]
	var from []schema.Node // the publish nodes of the outputs so far, in the order of these
	for _, m := range nodes {
		for _, p := range r.Nodes() {
			if _, ok := r.State.Outputs[m.ID]; ok && p.Kind == schema.KindPublish && p.From == m.ID && !skipped(r, m.ID) {
				from = append(from, p)
			}
		}
	}
	if len(from) == 0 {
		return out
	}
	names, err := privateNames(ctx, r)
	if err != nil {
		out.unsure = append(out.unsure, cannotTell("the documents of this run name a private repository", err))
	}
	if names == nil {
		return out
	}
	since := sinceLastGate(r)
	var shown []naming
	if out.where = "the run's copy"; r.Operator == "" {
		out.where = "this project"
	}
	named := map[string]bool{} // by a document that an earlier gate decided on
	for _, p := range from {
		if b, err := blockedOf(r, p.From); err == nil && b != nil {
			continue // it publishes nothing
		}
		docs, _, err := publication(r, p)
		if err != nil {
			out.unsure = append(out.unsure, cannotTell("the documents of "+p.From+" name a private repository", err))
			continue
		}
		all, listed := namings(names, docs)
		if n.Gate != gungnir.GatePlan && indexOf(since, p.From) < 0 {
			for _, a := range append(all, naming{names: listed}) {
				for _, p := range a.names {
					named[p] = true
				}
			}
			continue
		}
		fresh := func(p string) bool { return n.Gate == gungnir.GatePlan || !named[p] }
		for _, a := range all {
			if slices.ContainsFunc(a.names, fresh) {
				shown = append(shown, a)
				done := indexOf(nodes, p.ID) >= 0
				out.committed, out.open = out.committed || done, out.open || !done
			}
		}
		for _, p := range listed {
			if fresh(p) && !slices.Contains(out.listed, p) {
				out.listed = append(out.listed, p)
			}
		}
	}
	slices.Sort(out.listed)
	out.documents = sentences(shown)
	return out
}

// privateReads puts into out which session of the plan's tasks writes a public repository and reads files of a private one: those that its
// part needs, and the contract that is its input api_contract. A project with no public repository has no such session.
func privateReads(r *run.Run, out *gatePrivate) error {
	if !slices.ContainsFunc(r.Setup.ProjectLeaves(), func(leaf string) bool { return r.Setup.VisibilityOf(leaf) == gungnir.VisibilityPublic }) {
		return nil
	}
	plan, err := planSoFar(r)
	if err != nil || plan == nil {
		return err
	}
	for _, part := range plan.Parts {
		for _, n := range part.Needs {
			if severalRepositories(*plan) && len(n.Files) > 0 && fromPrivate(r, n.Repository, part.Repository) {
				out.files = append(out.files, metrics.Clean(privateFiles(n.Repository, part.Repository)+" "+quoted(n.Files)+lookAtTheChange))
			}
		}
	}
	reads := func(m schema.Node) bool {
		return slices.Contains(sessionInputs(m, nil), schema.SourceAPIContract) ||
			slices.ContainsFunc(m.Reviewers, func(rv schema.Reviewer) bool {
				return slices.Contains(sessionInputs(m, &rv), schema.SourceAPIContract)
			})
	}
	if !slices.ContainsFunc(r.Setup.Graph.All(), reads) {
		return nil
	}
	seen := map[string]bool{}
	for _, t := range plan.Tasks {
		if seen[t.Layer] || r.Setup.VisibilityOf(t.Layer) != gungnir.VisibilityPublic {
			continue
		}
		seen[t.Layer] = true
		rl, err := r.Setup.RealmOf(t.Layer)
		if err != nil {
			return err
		}
		if rl.Pack.Leaf == nil || rl.Pack.Leaf.ContractCopy == nil {
			continue
		}
		owners, err := r.Setup.ContractOwners(t.Layer)
		if err != nil {
			return err
		}
		if len(owners) != 1 || !fromPrivate(r, owners[0], t.Layer) { // as apiContractOf: it gives none of several
			continue
		}
		owner, err := r.Setup.RealmOf(owners[0])
		if err != nil {
			return err
		}
		out.contracts = append(out.contracts, metrics.Clean(privateFiles(owners[0], t.Layer)+" "+quoted([]string{owner.Pack.Leaf.Contract})+lookAtTheChange))
	}
	return nil
}

// planSoFar is the last plan before the run's position, nil when there is none.
func planSoFar(r *run.Run) (*schema.Plan, error) {
	for _, m := range slices.Backward(r.Nodes()[:r.State.Position]) {
		if schema.Contract(r.State.Outputs[m.ID].Contract) == schema.ContractPlan {
			p, err := loadOutput[schema.Plan](r, m.ID)
			return &p, err
		}
	}
	return nil, nil
}

func fromPrivate(r *run.Run, from, to string) bool {
	return r.Setup.VisibilityOf(from) == gungnir.VisibilityPrivate && r.Setup.VisibilityOf(to) == gungnir.VisibilityPublic
}

// privateFiles begins the line on files of the private repository from that the session of the public repository to reads.
func privateFiles(from, to string) string {
	return fmt.Sprintf("%q is private and %q is public: the session that writes %q reads these files of %q:", from, to, to, from)
}

// lookAtTheChange ends that line. Odin cannot tell what a session took over, and the change itself is where most of it can be.
const lookAtTheChange = ". What it reads can end up in the code, the tests and the documents that it writes: look at the change for it before you push."

// section is evidence, the text of the gate file so far, and what the file has no word of yet.
func (p gatePrivate) section(evidence string) string {
	lines := slices.Concat(p.documents, p.unsure, p.contracts)
	if len(lines)+len(p.listed) == 0 {
		return evidence
	}
	var b strings.Builder
	if b.WriteString(evidence); evidence != "" {
		b.WriteString("\n")
	}
	if len(lines) == 0 {
		b.WriteString(mdsafe.Line(private.Listed("The documents of this run name", p.listed)) + "\n")
		return b.String()
	}
	b.WriteString("## From a private repository to a public one\n\n")
	for _, s := range lines {
		b.WriteString("- " + mdsafe.Line(s) + "\n")
	}
	if len(p.listed) > 0 {
		b.WriteString("- " + mdsafe.Line(private.Listed("The documents of this run also name", p.listed)) + "\n")
	}
	if p.committed {
		b.WriteString("\nThe documents, or some of them, are committed in " + p.where + " already. Odin pushes nothing: they are in no public repository before you push them. " +
			"A rejection does not take them out of the branch: it adds a commit, and a push takes the earlier ones along. " +
			"To keep a name out, start a new run, or rewrite the branch of the project before you push it.\n")
	}
	b.WriteString("\nOdin refuses none of this. ")
	if p.open {
		b.WriteString("To have the names taken out of the documents, reject with that as the reason, and write no private name in it. ")
	}
	if len(p.contracts) > 0 {
		b.WriteString("If a session must not read such files, reject with that as the reason, and write no private name in it. ")
	}
	b.WriteString("To go on as it is, approve.\n")
	return b.String()
}
