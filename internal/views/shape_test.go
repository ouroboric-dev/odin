package views

import (
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

func TestShapeLaysOutLists(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"blank before and after", "The adapter needs:\n- type\n- stages\nthen more", "The adapter needs:\n\n- type\n- stages\n\nthen more"},
		{"nested two deeper", "- a\n    - b", "- a\n  - b"},
		{"top level at column 0", "x\n\n   - a\n     - b", "x\n\n- a\n  - b"},
		{"under an ordered item", "1. a\n      - b\n      - c", "1. a\n   - b\n   - c"},
		{"continuation moves with its item", "- a\n    - b\n      more of b\n- c", "- a\n  - b\n    more of b\n- c"},
		{"a list already laid out stays", "A:\n\n- a\n  - b\n\nB", "A:\n\n- a\n  - b\n\nB"},
		{"a fence stays", "```\n- a\n    - b\nx\n```\n- c", "```\n- a\n    - b\nx\n```\n\n- c"},
		{"a nested list after its parent's line needs no blank", "- a\n- b\n  - c", "- a\n- b\n  - c"},
		{"a thematic break is no item", "x\n* * *\ny", "x\n* * *\ny"},
		{"crlf", "a:\r\n- b", "a:\n\n- b"},
	} {
		if got := shape(c.in); got != c.want {
			t.Errorf("%s: shape(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

// A list in a field is laid out by every template function that takes a field, and the view passes the lint.
func TestAListInAFieldPassesTheLint(t *testing.T) {
	const field = "The adapter needs:\n- type\n- stages\nthen\n- a\n    - b"
	proposal := schema.Proposal{Title: "T", Slug: "x", Why: field, Changes: []string{field}, Unchanged: []string{field}, Success: []string{field},
		Risks: []string{field}, Decisions: []schema.Decided{{Date: day, Decision: field, Reason: field, Cites: []string{"a"}}},
		OpenQuestions: []schema.Question{{ID: "q1", Question: field, WhoCanAnswer: "w"}}}
	b, err := Render(schema.ContractProposal, proposal, Front{Title: "T", Date: day})
	if err != nil {
		t.Fatal(err)
	}
	if got := lint("proposal.md", b, lintRules); len(got) > 0 {
		t.Errorf("findings %q in:\n%s", got, b)
	}
	if !strings.Contains(string(b), "The adapter needs:\n\n- type\n- stages\n\nthen\n\n- a\n  - b\n") {
		t.Errorf("the field is not laid out:\n%s", b)
	}
	plan := schema.Plan{Title: "T", Slug: "x", Goal: field, Tasks: []schema.PlanTask{{ID: "x-T001", Title: "t", Criteria: []string{field}, NamedTest: field, Layer: "l", Size: "S", Text: field, Contract: field}}}
	for name, render := range map[string]func() ([]byte, error){
		"plan":  func() ([]byte, error) { return Render(schema.ContractPlan, plan, Front{Title: "T", Date: day}) },
		"tasks": func() ([]byte, error) { return Tasks(plan, Front{Title: "T", Date: day}) },
	} {
		b, err := render()
		if err != nil {
			t.Fatal(err)
		}
		if got := lint(name, b, lintRules); len(got) > 0 {
			t.Errorf("findings %q in:\n%s", got, b)
		}
	}
}

func TestShapeMakesURLsAndReferencesCode(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"a bare URL", "calls https://api.github.com for the issues", "calls `https://api.github.com` for the issues"},
		{"a URL at the end of a sentence", "see https://example.com/a.", "see `https://example.com/a`."},
		{"a URL in parentheses", "(see https://example.com)", "(see `https://example.com`)"},
		{"an autolink", "see <https://example.com>", "see <https://example.com>"},
		{"an inline link", "see [docs](https://example.com)", "see [docs](https://example.com)"},
		{"a URL in a code span", "see `https://example.com` now", "see `https://example.com` now"},
		{"a pattern", "names match ^[A-Za-z_][A-Za-z0-9_]*$ only", "names match `^[A-Za-z_][A-Za-z0-9_]*$` only"},
		{"a reference with its definition", "see [docs][d]\n\n[d]: https://example.com", "see [docs][d]\n\n[d]: https://example.com"},
		{"a shortcut with its definition", "see [D]\n\n[d]: https://example.com", "see [D]\n\n[d]: https://example.com"},
		{"a shortcut with none", "see [d] now", "see `[d]` now"},
		{"an escaped bracket", `see \[d] now`, `see \[d] now`},
		{"a URL in a fence", "```\nhttps://example.com\n```", "```\nhttps://example.com\n```"},
		{"a URL in a list item", "- see https://example.com", "- see `https://example.com`"},
	} {
		if got := shape(c.in); got != c.want {
			t.Errorf("%s: shape(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

func TestCodeSpanOutgrowsTheBackticksInIt(t *testing.T) {
	if got := codeSpan("a``b"); got != "``` a``b ```" {
		t.Errorf("codeSpan = %q", got)
	}
}

func TestLineAndCellMakeURLsCode(t *testing.T) {
	const in = "calls\nhttps://api.github.com | names ^[a-z]$"
	if got, want := shapedLine(in), "calls `https://api.github.com` | names `^[a-z]$`"; got != want {
		t.Errorf("shapedLine = %q, want %q", got, want)
	}
	if got, want := shapedCell(in), `calls `+"`https://api.github.com`"+` \| names `+"`^[a-z]$`"; got != want {
		t.Errorf("shapedCell = %q, want %q", got, want)
	}
}
