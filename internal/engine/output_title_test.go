package engine

import (
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
)

// savedTitle is the title run.json holds on disk.
func savedTitle(t *testing.T, r *run.Run) string {
	t.Helper()
	s, err := run.LoadStateToRead(r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return s.Title
}

func TestKeepOutputStoresProposalTitle(t *testing.T) {
	t.Parallel()
	r := earlierRun(t, stagedNodes, "steps: {}\n")
	keep := func(node string, c schema.Contract, doc string, attempt int) {
		t.Helper()
		if err := keepOutput(r, node, c, []byte(doc), attempt); err != nil {
			t.Fatal(err)
		}
	}
	keep("proposal", schema.ContractProposal, `{"title": "  Add a name to every run  "}`, 1)
	if r.State.Title != "Add a name to every run" || savedTitle(t, r) != r.State.Title {
		t.Fatalf("title = %q, saved %q", r.State.Title, savedTitle(t, r))
	}
	keep("other", schema.ContractSpec, `{"title": "Not a proposal"}`, 1)
	if r.State.Title != "Add a name to every run" {
		t.Fatalf("a node of another contract changed the title to %q", r.State.Title)
	}
	keep("proposal", schema.ContractProposal, `{"title": "A second title"}`, 2)
	if r.State.Title != "A second title" || savedTitle(t, r) != "A second title" {
		t.Fatalf("a later attempt left title %q", r.State.Title)
	}
	keep("proposal", schema.ContractProposal, `{"title": "`+strings.Repeat("x", 500)+`"}`, 3)
	if r.State.Title != "" || savedTitle(t, r) != "" {
		t.Fatalf("an invalid title was stored: %q", r.State.Title)
	}
	if _, ok := r.State.Outputs["proposal"]; !ok {
		t.Fatal("the output was not kept")
	}
	keep("proposal", schema.ContractProposal, `{"title": "Back again"}`, 4)
	keep("proposal", schema.ContractProposal, `not json`, 5)
	if r.State.Title != "Back again" {
		t.Fatalf("a decode error changed the title to %q", r.State.Title)
	}
}
