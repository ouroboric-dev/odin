package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The binding contract (change binding-contract-and-scenarios, spec §4.2). A run whose graph has a node that writes
// ygg.contract/v1, the contract step, binds the API's whole contract: Odin publishes it to docs/contract/openapi.yaml,
// readiness checks that the plan builds each operation once, init writes it into the API leaf and the web leaf's copy,
// and every check in a leaf's sandbox is given its hash and the operations built so far. A run whose graph has no such
// node does none of this.

const (
	// ContractEnv names to a check in a leaf's sandbox the SHA-256 of the binding contract's bytes, which the API
	// leaf's contract and the web leaf's copy must have. It comes from the output Odin kept, never from a leaf.
	ContractEnv = "YGG_CONTRACT_SHA256"
	// OperationsEnv names to the same check the operationIds built so far, separated by commas: every id built, in
	// the contract's order, the health route's included wherever the contract lists it. The realms read it as a set.
	OperationsEnv = "YGG_OPERATIONS"
	// contractDocs is where a publish node puts the binding contract, under its folder.
	contractDocs = "contract/openapi.yaml"
)

// binding is the run's binding contract, as the node that wrote it kept it.
type binding struct {
	node   string                // the node that wrote it
	text   []byte                // the document, the bytes every copy of it holds
	sha256 string                // of text, in lowercase hex
	ops    []schema.APIOperation // its operations, in the document's order
}

// binds reports whether the run's graph has a node that writes a binding contract.
func binds(r *run.Run) bool {
	return slices.ContainsFunc(r.Nodes(), func(n schema.Node) bool { return schema.Contract(n.Output) == schema.ContractAPI })
}

// bindingOf is the run's binding contract; nil when the graph has no node that writes one. A graph with more than one,
// or a contract the run has not kept, or not as a contract that holds the health route, fails the node.
func bindingOf(r *run.Run) (*binding, error) {
	var ids []string
	for _, n := range r.Nodes() {
		if schema.Contract(n.Output) == schema.ContractAPI {
			ids = append(ids, n.ID)
		}
	}
	switch len(ids) {
	case 0:
		return nil, nil
	case 1:
	default:
		return nil, &nodeFailure{fmt.Errorf("the graph has %d nodes that write a binding contract (%s), and a run binds one", len(ids), strings.Join(ids, ", "))}
	}
	key := ids[0] + "\x00" + r.State.Outputs[ids[0]].SHA256
	if b, ok := bindings.Load(key); ok {
		return b.(*binding), nil
	}
	c, err := loadOutput[schema.APIContract](r, ids[0])
	if err != nil {
		return nil, &nodeFailure{fmt.Errorf("the run binds the contract that %s writes, and %w", ids[0], err)}
	}
	if c.Blocked != nil {
		return nil, &nodeFailure{fmt.Errorf("the run binds the contract that %s writes, and its output is blocked: %s", ids[0], c.Blocked.Reason)}
	}
	ops, err := c.Operations()
	if err != nil {
		return nil, &nodeFailure{fmt.Errorf("the run binds the contract that %s writes, and %w", ids[0], err)}
	}
	sum := sha256.Sum256([]byte(c.OpenAPI))
	b := &binding{node: ids[0], text: []byte(c.OpenAPI), sha256: hex.EncodeToString(sum[:]), ops: ops}
	bindings.Store(key, b)
	return b, nil
}

// bindings holds each binding contract bindingOf has read, by the node that wrote it and the SHA-256 of the output the
// run kept, which loadOutput checks the file against: every check of a run reads the binding, and a contract of up to
// MaxAPIContractBytes is parsed once, not once a check. A contract written again (a rejection) is another output, of
// another hash, and read anew. Nothing in a binding changes once it is read.
var bindings sync.Map

// built is the operations built when task is: the health route's, which the API leaf has from its template, and those
// of the done tasks and of task ("" for none). Every id is in the contract's order, the health route's included.
func (b *binding) built(r *run.Run, task string) ([]string, error) {
	i := slices.IndexFunc(b.ops, func(o schema.APIOperation) bool { return o.Method == http.MethodGet && o.Path == schema.HealthPath })
	if i < 0 {
		return nil, &nodeFailure{fmt.Errorf("the binding contract that %s wrote has no GET %s", b.node, schema.HealthPath)}
	}
	want := map[string]bool{b.ops[i].ID: true}
	for _, f := range r.State.Features {
		if f.Status == schema.TaskDone || task != "" && f.Slug() == task {
			for _, id := range f.Operations {
				want[id] = true
			}
		}
	}
	var ids []string
	for _, o := range b.ops {
		if want[o.ID] {
			ids = append(ids, o.ID)
		}
	}
	return ids, nil
}

// boundEnv is what a check that node runs is given in a run with a binding contract: ContractEnv and OperationsEnv,
// with the operations of the node's task. It is nil in a run with none.
func boundEnv(r *run.Run, node string) (map[string]string, error) {
	b, err := bindingOf(r)
	if err != nil || b == nil {
		return nil, err
	}
	task := ""
	if i := indexOf(r.Nodes(), node); i >= 0 {
		task = r.Nodes()[i].Task
	}
	ids, err := b.built(r, task)
	if err != nil {
		return nil, err
	}
	return map[string]string{ContractEnv: b.sha256, OperationsEnv: strings.Join(ids, ",")}, nil
}

// boundKey is what a check record keeps of boundEnv's variables (run.CheckRecord.Bound): "" for none.
func boundKey(env map[string]string) string {
	if env == nil {
		return ""
	}
	return env[ContractEnv] + " " + env[OperationsEnv]
}

// contractLeaf is the leaf a task's layer names that owns the API's contract (its realm's leaf.contract), from the
// project's leaves and those of the leaves file spec (nil for none); "" when there is none, which readiness refuses
// as Odin's own mistake (schema.ErrContractLeaf). More than one fails the node: a run binds one contract.
func contractLeaf(r *run.Run, spec *schema.Leaves) (string, error) {
	realmOf := map[string]string{}
	if u := r.Setup.Project.Umbrella; u != nil {
		for _, p := range u.Paths() {
			if u.Children[p].Kind == schema.ChildLeaf {
				realmOf[p] = u.Children[p].Realm
			}
		}
	}
	var pins []schema.Pin
	if spec != nil {
		for _, p := range spec.Paths() {
			realmOf[p] = spec.Leaves[p].Realm
		}
		pins = leavesPins(spec)
	}
	rs, _, err := r.PlanRealms(pins)
	if err != nil {
		return "", &nodeFailure{err}
	}
	var owners []string
	for p, name := range realmOf {
		if rl := rs.Realms[name]; rl != nil && rl.Pack.Leaf != nil && rl.Pack.Leaf.Contract != "" {
			owners = append(owners, p)
		}
	}
	slices.Sort(owners)
	switch len(owners) {
	case 0:
		return "", nil
	case 1:
		return owners[0], nil
	}
	return "", &nodeFailure{fmt.Errorf("the leaves %s each own an API contract, and the run binds one contract", strings.Join(owners, ", "))}
}

// copyContract writes the run's binding contract into each leaf whose realm owns the API's contract (leaf.contract) or
// keeps a copy of it (leaf.contract_copy.path), in a commit of its own on main, which the project records, as
// copyDesign does: a task starts from it. A leaf that holds the contract already gets no commit. A run with no binding
// contract writes nothing.
func copyContract(ctx context.Context, r *run.Run, n schema.Node) error {
	b, err := bindingOf(r)
	if err != nil || b == nil {
		return err
	}
	for _, p := range r.Setup.Leaves() {
		rl, err := r.Setup.RealmOf(p)
		if err != nil {
			return &nodeFailure{err}
		}
		var files []string
		if l := rl.Pack.Leaf; l != nil {
			if l.Contract != "" {
				files = append(files, l.Contract)
			}
			if l.ContractCopy != nil {
				files = append(files, l.ContractCopy.Path)
			}
		}
		if len(files) == 0 {
			continue
		}
		lf, err := r.Leaf(p)
		if err != nil {
			return err
		}
		if err := lf.Guard(); err != nil {
			return &nodeFailure{err}
		}
		for _, f := range files {
			if err := copyDocument(lf.Dir(), b.text, filepath.Join(lf.Dir(), filepath.FromSlash(f))); err != nil {
				return &nodeFailure{fmt.Errorf("writing the binding contract into %s as %s: %w", p, f, err)}
			}
		}
		message := fmt.Sprintf("ygg: run %s, node %s: the binding contract %.12s", r.State.ID, n.ID, b.sha256)
		if err := commitCopy(ctx, r, n, lf, p, files, message, "binding contract"); err != nil {
			return err
		}
	}
	return nil
}

// boundTask is the section of a task's input in a run with a binding contract: that the contract binds, and the
// operations the task builds, by operationId. It is "" in a run with none.
func boundTask(r *run.Run, f schema.Feature) string {
	if !binds(r) {
		return ""
	}
	text := "\n### The API's contract\n\n" + mdsafe.Text("The API's contract is binding: Odin wrote it whole into the API leaf, and into the copy a leaf that consumes it keeps, before any task, and the checks refuse a change to it. Build what it says as it says it; if the task cannot be built as the contract is written, do not change the contract: answer blocked and say what is wrong.") + "\n\n"
	if len(f.Operations) == 0 {
		return text + mdsafe.Text("This task builds no operation of the contract.") + "\n"
	}
	ids := make([]string, len(f.Operations))
	for i, id := range f.Operations {
		ids[i] = mdsafe.Line(id)
	}
	return text + mdsafe.Text("This task builds these operations of the contract, by operationId:") + "\n\n" + mdsafe.Bullets(ids)
}
