package routing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// MaxContractBytes is the largest OpenAPI document whose operations Odin reads. A larger one is not read, so a
// change to it is never "in the approved spec".
const MaxContractBytes = 4 << 20

// methods are the keys of a path item that hold an operation (OpenAPI 3.0 and 3.1), as the specification
// writes them.
var methods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

// notOperations are the other keys a path item may hold.
var notOperations = []string{"summary", "description", "servers", "parameters"}

// Operations returns the operations of an OpenAPI document, YAML or JSON, each as "METHOD /path", sorted by
// path and then by method. It reads only the document's own paths: a path item that is a reference, an alias
// or anything but a mapping, a key it does not know, a method not in small letters, a key given twice or a
// second document is an error, because an operation could hide there. A path is compared as it is written:
// /a/{id} and /a/{key} are two paths.
func Operations(doc []byte) ([]string, error) {
	if len(doc) > MaxContractBytes {
		return nil, fmt.Errorf("the document is over %d bytes", MaxContractBytes)
	}
	dec := yaml.NewDecoder(bytes.NewReader(doc))
	var root, more yaml.Node
	if err := dec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the document is empty")
		}
		return nil, err
	}
	if err := dec.Decode(&more); !errors.Is(err, io.EOF) {
		return nil, errors.New("the file holds more than one document")
	}
	top := &root
	if top.Kind == yaml.DocumentNode && len(top.Content) == 1 {
		top = top.Content[0]
	}
	fields, err := mapping(top, "the document")
	if err != nil {
		return nil, err
	}
	if v := fields["openapi"]; v == nil || v.Kind != yaml.ScalarNode || strings.TrimSpace(v.Value) == "" {
		return nil, errors.New("the document has no openapi field")
	}
	paths := fields["paths"]
	if paths == nil || (paths.Kind == yaml.ScalarNode && paths.Tag == "!!null") {
		return nil, nil
	}
	items, err := mapping(paths, "paths")
	if err != nil {
		return nil, err
	}
	var ops []string
	for p, item := range items {
		if strings.HasPrefix(p, "x-") {
			continue
		}
		if !strings.HasPrefix(p, "/") {
			return nil, fmt.Errorf("paths holds %q, which is not a path", p)
		}
		keys, err := mapping(item, "the path item "+p)
		if err != nil {
			return nil, err
		}
		for k, v := range keys {
			switch {
			case slices.Contains(methods, k):
				if v.Kind != yaml.MappingNode {
					return nil, fmt.Errorf("%s of %s is not an operation", k, p)
				}
				ops = append(ops, strings.ToUpper(k)+" "+p)
			case slices.Contains(notOperations, k) || strings.HasPrefix(k, "x-"):
			default:
				return nil, fmt.Errorf("the path item %s holds %q, which Odin does not read", p, k)
			}
		}
	}
	slices.SortFunc(ops, func(a, b string) int {
		am, ap, _ := strings.Cut(a, " ")
		bm, bp, _ := strings.Cut(b, " ")
		if c := strings.Compare(ap, bp); c != 0 {
			return c
		}
		return strings.Compare(am, bm)
	})
	return ops, nil
}

// mapping returns the keys of a YAML mapping with plain text keys. An alias, a merge key or a key given twice
// is an error.
func mapping(n *yaml.Node, what string) (map[string]*yaml.Node, error) {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s is not a mapping", what)
	}
	out := map[string]*yaml.Node{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if k.Kind != yaml.ScalarNode || k.Tag == "!!merge" {
			return nil, fmt.Errorf("%s has a key that is not plain text", what)
		}
		if _, twice := out[k.Value]; twice {
			return nil, fmt.Errorf("%s gives %q twice", what, k.Value)
		}
		out[k.Value] = v
	}
	return out, nil
}

// SpecHolds is whether a move's contract change is in the approved spec (spec §3.4, §7.1): OK, with the
// operations the move adds, each with its file, or not, with why.
type SpecHolds struct {
	OK    bool
	Added []string
	Why   string
}

// InApprovedSpec decides whether the contract change of a pointer move that lands one task is in the approved
// spec: the task has contract text; every operation (a path with a method) that the move adds to a contract
// file is an operation of that text; the move removes no operation; and oasdiff reports no breaking change.
// changes are the files the gate judged, text is the task's contract text and d is oasdiff, nil when the host
// has none. Every doubt says no: a file or a text that can't be read as OpenAPI, a contract that is new or
// deleted in the move (nothing to compare), a symlink, a changed file that is not a contract, no oasdiff, or
// an oasdiff that fails. The fields of an operation are not compared here: the spec-compliance reviewer and
// the leaf's contract check do that.
func InApprovedSpec(ctx context.Context, changes []Change, text string, d Differ) SpecHolds {
	no := func(format string, a ...any) SpecHolds { return SpecHolds{Why: fmt.Sprintf(format, a...)} }
	if strings.TrimSpace(text) == "" {
		return no("the task has no contract text")
	}
	wanted, err := Operations([]byte(text))
	if err != nil {
		return no("the task's contract text can't be read as OpenAPI: %v", err)
	}
	if len(changes) == 0 {
		return no("no contract file changed")
	}
	var added []string
	for _, c := range changes {
		switch {
		case !isContractName(c.Path):
			return no("%s: a changed file that is not a contract", c.Path)
		case c.OldMode == symlinkMode || c.NewMode == symlinkMode:
			return no("%s: a symlink", c.Path)
		case c.New == nil:
			return no("%s: the move deletes the contract", c.Path)
		case c.Old == nil:
			return no("%s: the contract is new in this move, so nothing shipped can be compared with it", c.Path)
		}
		before, err := Operations(c.Old)
		if err != nil {
			return no("%s: the shipped contract can't be read as OpenAPI: %v", c.Path, err)
		}
		after, err := Operations(c.New)
		if err != nil {
			return no("%s: the contract can't be read as OpenAPI: %v", c.Path, err)
		}
		for _, op := range before {
			if !slices.Contains(after, op) {
				return no("%s: the move removes %s", c.Path, op)
			}
		}
		for _, op := range after {
			if slices.Contains(before, op) {
				continue
			}
			if !slices.Contains(wanted, op) {
				return no("%s: the move adds %s, which the task's contract text does not hold", c.Path, op)
			}
			added = append(added, op+" ("+c.Path+")")
		}
	}
	// The structure holds. oasdiff is asked last, once for each file: it is the only word on a change to an
	// operation that was there before.
	if d == nil {
		return no("no oasdiff on the host to report whether the change breaks a client")
	}
	for _, c := range changes {
		delta, err := d.Diff(ctx, c.Old, c.New)
		if err != nil {
			return no("%s: oasdiff could not compare the contract: %v", c.Path, err)
		}
		if delta.Breaking {
			return no("%s: oasdiff reports a breaking change", c.Path)
		}
	}
	return SpecHolds{OK: true, Added: added}
}
