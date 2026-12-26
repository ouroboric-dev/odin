package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// Owner decisions are checked, not hoped for (change typed-boundaries, design §4): the spec must cite every decision
// the product owner gave at the gates, in one of its decisions or deviations. Odin checks it on the spec's kept output
// right after the spec node, before the conformance review. A spec that misses one goes back to the spec node once,
// with the missing ids as its refusal; another miss stops the run at the next gate, which shows the ids. An open
// question with no answer stays allowed: the spec decides it.
//
// The same check sends back, once, a spec that names a repository that the project lacks when the run's graph creates
// none; the second time the run fails there, before a gate and before the plan is paid for.

// checkOwnerDecisions lists the ids of the owner decisions in ds that no decision and no deviation of spec cites, each
// once, in the order the gates gave them.
func checkOwnerDecisions(spec schema.Spec, ds []run.GateDecisions) []string {
	cited := map[string]bool{}
	for _, d := range spec.Decisions {
		for _, id := range d.Cites {
			cited[id] = true
		}
	}
	for _, d := range spec.Deviations {
		for _, id := range d.Cites {
			cited[id] = true
		}
	}
	var missing []string
	for _, g := range ds {
		for _, d := range g.Decisions.Decisions {
			if !cited[d.ID] && !slices.Contains(missing, d.ID) {
				missing = append(missing, d.ID)
			}
		}
	}
	return missing
}

// uncitedWords start every refusal of a spec for the owner decisions it misses.
const uncitedWords = "the spec does not cite the product owner's decisions "

// uncitedRefusal is the refusal of a spec that misses the owner decisions ids.
func uncitedRefusal(ids []string) string {
	return uncitedWords + strings.Join(ids, ", ") + ": cite each in a decision or a deviation"
}

// uncited lists the owner decisions the spec node kept does not cite. A blocked spec is left to its publish, which
// stops for a person (ruling R43), and a node that kept no spec cites nothing it could miss.
func uncited(r *run.Run, node string) ([]string, error) {
	if schema.Contract(r.State.Outputs[node].Contract) != schema.ContractSpec {
		return nil, nil
	}
	spec, err := loadOutput[schema.Spec](r, node)
	if err != nil {
		return nil, err
	}
	if spec.Blocked != nil {
		return nil, nil
	}
	return checkOwnerDecisions(spec, r.State.Decisions), nil
}

// noNewRepository is in every refusal of a spec for its new repositories, so that the next check knows it was told.
const noNewRepository = "this graph creates no repository"

// maxSpecReturns is how often a spec goes back to its node in all: once for the owner decisions, once for a repository.
const maxSpecReturns = 2

// newRepositories lists the repositories that the spec node kept names and the project lacks, when the run comes to an
// init node and none of them creates any: init would refuse them, after the plan was paid for. A blocked spec is left to
// its publish.
func newRepositories(r *run.Run, node string) ([]string, error) {
	inits := false
	nodes := r.Nodes()
	for _, m := range nodes[indexOf(nodes, node)+1:] {
		if m.Kind == schema.KindInit {
			inits = true
			if m.Creates {
				return nil, nil
			}
		}
	}
	if !inits {
		return nil, nil
	}
	spec, err := loadOutput[schema.Spec](r, node)
	if err != nil || spec.Blocked != nil {
		return nil, err
	}
	var lacks []string
	for _, p := range spec.Leaves.Paths() {
		if _, ok := r.Setup.Project.Umbrella.Children[p]; !ok {
			lacks = append(lacks, p)
		}
	}
	return lacks, nil
}

// namesNew says of a spec that it names lacks, repositories that the project does not have.
func namesNew(lacks []string) string {
	return "the spec names " + strings.Join(lacks, ", ") + ", which the project lacks"
}

// checkOlderSpecs fails a run that an older ygg may have started, and that is still before its init node, when a spec it
// kept names a repository that the graph may not create: the plan is not paid for. A spec that is written again is left
// to specCheck.
func checkOlderSpecs(r *run.Run, nodes []schema.Node) (*schema.Node, error) {
	at := min(max(r.State.Position, 0), len(nodes))
	if !r.Setup.MaybeOlder() || at == len(nodes) ||
		!slices.ContainsFunc(nodes[at+1:], func(m schema.Node) bool { return m.Kind == schema.KindInit }) {
		return nil, nil
	}
	for i, n := range nodes[:at] {
		if schema.Contract(r.State.Outputs[n.ID].Contract) != schema.ContractSpec {
			continue
		}
		lacks, err := newRepositories(r, n.ID)
		if err != nil {
			return &nodes[i], err
		}
		if len(lacks) > 0 {
			return &nodes[i], errors.New(r.Setup.NoNewRepository(namesNew(lacks)))
		}
	}
	return nil, nil
}

// specCheck runs the checks on the output agent node n just kept, when it is a spec: the owner decisions that it must
// cite, and the repositories that it may not name (newRepositories). A miss sends the spec back to n itself with every
// reason, once for each of the two (s.Returns[n.ID] counts them, as for a back_to; a rejection that runs n again starts
// the count over): the refusal is n's input, and a *sentBack makes the walk run n again. A repository that n was told of
// fails n. So does the first one in a run that an older ygg may have started: a refusal would stay in the run, and the
// older program, which creates it, would hand it to its next session. A decision after n went back for one lets the run
// go on to the next gate, which stops for a person with the ids (reachGate); with no gate after n, n fails.
func specCheck(r *run.Run, n schema.Node) error {
	if schema.Contract(n.Output) != schema.ContractSpec {
		return nil
	}
	missing, err := uncited(r, n.ID)
	if err != nil {
		return &nodeFailure{err}
	}
	lacks, err := newRepositories(r, n.ID)
	if err != nil {
		return &nodeFailure{err}
	}
	s, nodes := r.State, r.Nodes()
	back := s.Returns[n.ID]
	told := back >= 1 && strings.Contains(s.Refusals[n.ID], noNewRepository) // the refusal that n just read
	var reasons []string
	if len(lacks) > 0 {
		if told || back >= maxSpecReturns || r.Setup.MaybeOlder() {
			return &nodeFailure{errors.New(r.Setup.NoNewRepository(namesNew(lacks)))}
		}
		reasons = append(reasons, fmt.Sprintf("%s, and %s: use the project's own (%s), or return the spec blocked with the reason why a new one is needed",
			namesNew(lacks), noNewRepository, strings.Join(r.Setup.Project.Umbrella.Paths(), ", ")))
	}
	if len(missing) > 0 {
		reasons = append(reasons, uncitedRefusal(missing))
	}
	if len(reasons) == 0 {
		return nil
	}
	onlyRepository := told && back < maxSpecReturns && !strings.Contains(s.Refusals[n.ID], uncitedWords)
	if len(lacks) == 0 && back >= 1 && !onlyRepository {
		at := indexOf(nodes, n.ID)
		if at >= 0 && slices.ContainsFunc(nodes[at+1:], func(m schema.Node) bool { return m.Kind == schema.KindGate && !willSkip(r, n, m) }) {
			return nil
		}
		return &nodeFailure{fmt.Errorf("%s after Odin sent it back once, and no approval point follows for a person to decide", uncitedRefusal(missing))}
	}
	s.Returns[n.ID]++
	refusal := strings.Join(reasons, "\n")
	if err := r.Log(gungnir.Event{Name: gungnir.EventNodeReturned, Node: n.ID, Attempt: s.Returns[n.ID], Task: n.Task,
		Result: fmt.Sprintf("back to %s, %d of %d", n.ID, s.Returns[n.ID], maxSpecReturns), Note: refusal}); err != nil {
		return err
	}
	s.Refusals[n.ID] = refusal
	if err := r.Save(); err != nil {
		return err
	}
	return &sentBack{to: n.ID}
}

// willSkip reports whether gate g is a UI gate that the run will skip, as far as the spec that node n just kept tells:
// the design g reviews runs for a UI realm only, reads that spec, and the spec names no such leaf.
func willSkip(r *run.Run, n, g schema.Node) bool {
	if g.Gate != gungnir.GateUI {
		return false
	}
	nodes := r.Nodes()
	i := indexOf(nodes, g.Reruns)
	if i < 0 || nodes[i].When != schema.WhenUIRealm || !slices.Contains(nodes[i].Input, n.ID) {
		return false
	}
	spec, err := loadOutput[schema.Spec](r, n.ID)
	if err != nil {
		return false
	}
	ui, _, err := namesUIRealm(r, &spec.Leaves)
	return err == nil && !ui // an error stops the run at the design, before its gate
}

// uncitedSince lists the owner decisions that a spec kept by one of nodes still does not cite: the nodes since the
// last gate, which the gate decides on.
func uncitedSince(r *run.Run, nodes []schema.Node) ([]string, error) {
	var all []string
	for _, m := range nodes {
		missing, err := uncited(r, m.ID)
		if err != nil {
			return nil, err
		}
		for _, id := range missing {
			if !slices.Contains(all, id) {
				all = append(all, id)
			}
		}
	}
	return all, nil
}
