package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The contract input (change contract-input, spec §4.2 and §9.5). A leaf whose realm keeps a copy of another leaf's
// contract (pack.yaml leaf.contract_copy) consumes a leaf whose realm owns one (leaf.contract). Odin copies that
// contract, as the project records it, into the leaf's input folder: for a session that declares api_contract, and
// for the one check that compares the copy with it, for the length of that command. The file is never committed, and
// Odin removes it after the session or the command.

const (
	// APIContractFile is where the contract is in the leaf, whatever its owner calls it: the copy's check reads it here.
	APIContractFile = repoInputs + "/" + schema.SourceAPIContract + "/" + apiContractName
	apiContractName = "openapi.yaml"
	// maxAPIContract bounds the contract Odin copies.
	maxAPIContract = 4 << 20
)

// apiContract is the contract a leaf's copy follows, or why there is none. It is what a caller of promptFor puts in
// extra[schema.SourceAPIContract], as JSON.
type apiContract struct {
	None   string `json:"none,omitempty"` // why there is none; the rest is empty then
	Leaf   string `json:"leaf,omitempty"` // the consumed leaf, by its path from the project
	File   string `json:"file,omitempty"` // the contract's path in that leaf
	Commit string `json:"commit,omitempty"`
	Copy   string `json:"copy,omitempty"` // where the leaf of the session keeps its copy
	Data   []byte `json:"data,omitempty"`
}

// apiContractOf is the contract that the copy of node n's leaf follows: the contract of the one leaf it consumes whose
// realm owns one, at the commit the project records for it. A leaf whose realm keeps no copy, one that consumes no such
// leaf or more than one, and a contract the recorded commit does not hold as a file, give none, with the reason.
func apiContractOf(ctx context.Context, r *run.Run, n schema.Node) (apiContract, error) {
	rl, err := r.Setup.NodeRealm(n)
	if err != nil {
		return apiContract{}, &nodeFailure{err}
	}
	if rl.Pack.Leaf == nil || rl.Pack.Leaf.ContractCopy == nil {
		return apiContract{None: "this leaf's realm keeps no copy of another leaf's contract"}, nil
	}
	var owners []string
	var owner *realm.Realm
	if u := r.Setup.Project.Umbrella; u != nil {
		for _, q := range u.Children[n.Repo].Consumes {
			qr, err := r.Setup.RealmOf(q)
			if err != nil {
				return apiContract{}, &nodeFailure{err}
			}
			if qr.Pack.Leaf != nil && qr.Pack.Leaf.Contract != "" {
				owners, owner = append(owners, q), qr
			}
		}
	}
	switch len(owners) {
	case 0:
		return apiContract{None: "this leaf consumes no leaf whose realm owns a contract"}, nil
	case 1:
	default:
		return apiContract{None: fmt.Sprintf("this leaf consumes %d leaves that own a contract (%s), and its realm keeps one copy", len(owners), strings.Join(owners, ", "))}, nil
	}
	c := apiContract{Leaf: owners[0], File: owner.Pack.Leaf.Contract, Copy: rl.Pack.Leaf.ContractCopy.Path}
	c.Data, c.Commit, err = r.RecordedFile(ctx, c.Leaf, c.File, maxAPIContract)
	var no *run.NoRecordedFile
	switch {
	case errors.As(err, &no):
		return apiContract{None: no.Reason}, nil
	case err != nil:
		return apiContract{}, err
	}
	return c, nil
}

// withAPIContract puts the contract into extra when the session of node n (its reviewer rv, when set) declares
// api_contract.
func withAPIContract(ctx context.Context, r *run.Run, n schema.Node, rv *schema.Reviewer, extra map[string]string) error {
	if !slices.Contains(sessionInputs(n, rv), schema.SourceAPIContract) {
		return nil
	}
	c, err := apiContractOf(ctx, r, n)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	extra[schema.SourceAPIContract] = string(raw)
	return nil
}

// apiContractBody writes the contract of extra into the session's input folder and returns the section that names
// it, or says why there is none.
func apiContractBody(who string, extra map[string]string, files *inputFolder) (string, error) {
	raw, ok := extra[schema.SourceAPIContract]
	if !ok {
		return "", missingInput(who, schema.SourceAPIContract)
	}
	var c apiContract
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return "", &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, schema.SourceAPIContract, err)}
	}
	if c.None != "" {
		return "None: " + c.None + ", so there is no contract to copy.\n", nil
	}
	at, err := files.writeFolder(schema.SourceAPIContract, []document{{apiContractName, c.Data}})
	if err != nil {
		return "", &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, schema.SourceAPIContract, err)}
	}
	file := path.Join(at, apiContractName)
	return fmt.Sprintf("The contract of the leaf %s, which this leaf consumes, is in your leaf at %s: its file %s at the commit %.12s "+
		"that the project records for it, the file the acceptance run of a pointer move compares with. Odin wrote it for this session.\n\n"+
		"- Your leaf keeps its copy at %s. When your task changes what this leaf uses of the contract, copy the file whole over your copy "+
		"(cp %s %s) and never retype it; then regenerate what your leaf generates from the copy.\n"+
		"- The contract check compares your copy with this file. The contract may hold more than your copy; your copy may not promise "+
		"what the contract does not: an operation, a field or a rule such as a minimum length that the contract lacks or states otherwise.\n"+
		"- The file is not part of the leaf: do not change it, do not import from it or link to it. It is removed after the session.\n",
		c.Leaf, file, c.File, c.Commit, c.Copy, file, c.Copy), nil
}

// writeContractForCheck writes the contract into the leaf's input folder before check name runs, when name is the
// check of the realm that compares the leaf's copy with it, and says whether it wrote it: the caller then removes the
// folder after the command (dropInputs). Whatever the folder held is gone first, so the check finds only Odin's file,
// or none.
func (l *loopSteps) writeContractForCheck(ctx context.Context, rl *realm.Realm, name string) (bool, error) {
	if rl.Pack.Leaf == nil || rl.Pack.Leaf.ContractCopy == nil || rl.Pack.Leaf.ContractCopy.Check != name {
		return false, nil
	}
	files, err := inputFiles(l.r, l.n)
	if err != nil {
		return false, err
	}
	c, err := apiContractOf(ctx, l.r, l.n)
	if err != nil || c.None != "" {
		return false, err
	}
	if _, err := files.writeFolder(schema.SourceAPIContract, []document{{apiContractName, c.Data}}); err != nil {
		return true, &nodeFailure{fmt.Errorf("the check %s of %s needs the contract of %s: %w", name, l.n.ID, c.Leaf, err)}
	}
	return true, nil
}
