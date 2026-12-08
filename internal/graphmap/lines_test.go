package graphmap

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// head starts a graph.yaml: its nodes begin on line 5.
func head(nodes string) string { return "name: small\nversion: 0.1.0\nschema: 2\nnodes:\n" + nodes }

// layoutPack writes a pack with the graph and the one prompt the layouts name.
func layoutPack(t *testing.T, graph string) string {
	t.Helper()
	return writePack(t, map[string]string{"pack.yaml": smallPack, "graph.yaml": graph, "prompts/design.md": "Design it.\n"})
}

// spans lists "id line-end_line" of every node of a view, in the order of each.
func spans(nodes []schema.GraphViewNode) []string {
	var out []string
	each(nodes, func(n schema.GraphViewNode) { out = append(out, fmt.Sprintf("%s %d-%d", n.ID, n.Line, n.EndLine)) })
	return out
}

// Three spaces of Unicode that YAML reads as text, as their UTF-8 bytes: U+00A0, U+2003 and U+3000.
const nbsp, em, ideographic = "\xc2\xa0", "\xe2\x80\x83", "\xe3\x80\x80"

// The lines of every node of each layout, read from the layout by hand. Line is the line of the node's dash; the
// id is on it, or on one of the lines of keys after it.
func TestBuildLayouts(t *testing.T) {
	cases := []struct {
		name, graph string
		want        []string
	}{
		{"a dash alone on its line", head(`  - id: a
    kind: exec
    run: [x]
  -
    id: b
    kind: exec
    run: [y]
  - # a comment after the dash
    id: c
    kind: exec
    run: [z]
  -

    # a comment between the dash and the first key
    id: d
    kind: exec
    run: [w]
`), []string{"a 5-7", "b 8-11", "c 12-15", "d 16-21"}},

		{"a flush list after ---, comments, no last newline", `# top
---
name: small
version: 0.1.0
schema: 2
nodes:
- id: a
  kind: exec
  run: [x]
  # trailing comment in a

# between

- id: b
  kind: exec
  run:
  - y
  - z
# after last
# more`, []string{"a 7-9", "b 14-18"}},

		{"a flow list of values on many lines", head(`  - id: a
    kind: exec
    run: [
      x,
      y
    ]

  - id: b
    kind: exec
    run: [x,
      y]
`), []string{"a 5-10", "b 12-15"}},

		{"a quoted value that closes on a line that starts with #", head(`  - id: a
    kind: exec
    run:
      - sh
      - "echo
        one
        #two"
  # comment
  - id: b
    kind: exec
    run:
      - 'it''s
        #y'
  - id: c
    kind: exec
    run:
      - "say \"hi\" \
        #there"
  # the last comment
`), []string{"a 5-11", "b 13-17", "c 18-22"}},

		{"a document end line", head(`  - id: a
    kind: exec
    run: [x]
...
# after the end
`), []string{"a 5-7"}},

		{"block scalars", head(`  - id: a
    kind: exec
    run:
      - sh
      - -c
      - |+
        echo one
        # two

  - id: b
    kind: exec
    run:
      - >-
        folded
        # text
    timeout: 1m
  - id: c
    kind: exec
    timeout: 1m
    run:
      - |
        # only a hash line
  # a comment between
  - id: d
    kind: exec
    run:
      - |+

  # the scalar above has no text
  - id: e
    kind: grade
`), []string{"a 5-12", "b 14-20", "c 21-26", "d 28-31", "e 34-35"}},

		{"kind first, and the body before the id", head(`  - id: a
    kind: agent
    role: planner
    prompt: prompts/design.md
    scratch: true
    input: [brief, rejection]
    output: ygg.design/v1
  - kind: agent
    id: o
    role: planner
    prompt: prompts/design.md
    scratch: true
    input: [a, rejection]
    output: ygg.ui-outline/v1
  - nodes:
      - kind: agent
        id: s
        role: planner
        prompt: prompts/design.md
        scratch: true
        input: [o, rejection]
        output: ygg.ui-screen/v1
    kind: fanout
    id: f
    over: o
    assemble: ygg.ui/v1
`), []string{"a 5-11", "o 12-18", "f 19-30", "s 20-26"}},

		{"lists last in their node, a flow entry, comments at every indentation", head(`  - id: plan
    kind: agent
    role: planner
    prompt: prompts/design.md
    scratch: true
    input: [brief, rejection, refusal]
    output: ygg.plan/v1
  - id: tasks
    kind: foreach
    over: tasks
    nodes:
      - id: impl
        kind: loop
        realm: leaf
        role: implementer
        input: [task, plan, rejection, refusal]
        output: ygg.implement/v1
        reviewers:
          - id: r1
            role: reviewer
            prompt: prompts/design.md
            input: [task, change]
            output: ygg.review/v1
            # tail comment of r1

          - {id: r2, role: reviewer, prompt: prompts/design.md,
             input: [task, plan], output: ygg.review/v1
            }
          # tail comment at reviewer indent

        # tail comment at loop key indent
      # tail comment at body indent

      - id: land
        kind: merge
        realm: leaf
        back_to: impl
      # after the last body node

  # before grade
  - id: grade
    kind: grade

`), []string{"plan 5-11", "tasks 12-41", "impl 16-32", "r1 23-27", "r2 30-32", "land 38-41", "grade 45-46"}},

		{"keys of the file after nodes", `nodes:
  - id: a
    kind: exec
    run: [x]

  # last comment of the list
# the rest of the file
name: small

version: 0.1.0
schema: 2
`, []string{"a 2-4"}},

		{"a byte order mark, CRLF and a block scalar", "\xef\xbb\xbf" + strings.ReplaceAll(head(`  - id: a
    kind: exec
    run:
      - |
        one

        # two

  # between
  - id: b
    kind: exec
    run: [y]

`), "\n", "\r\n"), []string{"a 5-11", "b 14-16"}},

		{"a plain value on two lines", head(`  - id: a
    kind: exec
    run:
      - echo
        continued here

  - id: b
    kind: grade
`), []string{"a 5-9", "b 11-12"}},

		{"an anchor on a node, and an alias as a value", head(`  - &first
    id: a
    kind: exec
    run: &cmd [x]
  - id: b
    kind: exec
    run: *cmd
`), []string{"a 5-8", "b 9-11"}},

		// YAML takes only a space and a tab for blank: a line that holds another space of Unicode is text.
		{"a block scalar whose last line holds only a no-break space", head("  - id: a\n    kind: exec\n    run:\n" +
			"      - |\n        x\n        " + nbsp + "\n" +
			"  - id: b\n    kind: exec\n    run:\n" +
			"      - >-\n        y\n        " + ideographic + "\n\n" +
			"  - id: c\n    kind: grade\n"), []string{"a 5-10", "b 11-16", "c 18-19"}},
		{"a plain value whose last line holds only a space of Unicode", head("  - id: a\n    kind: exec\n    run:\n" +
			"      - echo\n        " + nbsp + "\n" +
			"  - id: b\n    kind: exec\n    run:\n" +
			"      - echo\n        " + em + "# text\n\n" +
			"  - id: c\n    kind: exec\n    run:\n" +
			"      - echo\n        " + ideographic + "\n  # a comment\n" +
			"  - id: d\n    kind: grade\n"), []string{"a 5-9", "b 10-14", "c 16-20", "d 22-23"}},

		// In a block scalar the spaces and tabs past the indentation of the text are text.
		{"a block scalar whose last line holds only spaces past its indentation", head("  - id: a\n    kind: exec\n    run:\n" +
			"      - |\n        x\n          \n\n" +
			"  - id: b\n    kind: exec\n    run:\n" +
			"      - |\n        y\n        \t\n" +
			"  - id: c\n    kind: exec\n    run:\n" +
			"      - |\n        z\n        \n      \n" +
			"  - id: d\n    kind: grade\n"), []string{"a 5-10", "b 12-17", "c 18-22", "d 25-26"}},
		// A blank line before the text that is longer than the first line of the text sets the indentation, so
		// the scalar has no text, and the line after it is a comment.
		{"a block scalar with no text after a long blank line", head("  - id: a\n    kind: exec\n    run:\n" +
			"      - sh\n      - |+\n            \n        # a comment, not text\n" +
			"  - id: b\n    kind: grade\n"), []string{"a 5-9", "b 12-13"}},

		{"a question mark that is text, before a key and before a node", head(`  - id: a
    kind: exec
    run:
      - echo
        ?
    timeout: 1m
  - id: b
    kind: exec
    run:
      - echo
        ?
  - id: c
    kind: grade
`), []string{"a 5-10", "b 11-15", "c 16-17"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := build(t, layoutPack(t, c.graph))
			if !v.Verdict.Contract.OK {
				t.Fatalf("the contract refused the layout: %s", v.Verdict.Contract.Refusal)
			}
			if got := spans(v.Nodes); !slices.Equal(got, c.want) {
				t.Errorf("the nodes span\n  %s\nwant\n  %s", strings.Join(got, ", "), strings.Join(c.want, ", "))
			}
		})
	}
}

// loops is a foreach of two loops; each %s is the reviewers key of one of them.
const loops = `  - id: tasks
    kind: foreach
    over: tasks
    nodes:
      - id: one
        kind: loop
        realm: leaf
        role: implementer
        input: [task, rejection]
        output: ygg.implement/v1
%s      - id: two
        kind: loop
        realm: leaf
        role: implementer
        input: [task, rejection]
        output: ygg.implement/v1
%s`

// What Build does not map exactly it does not map at all: the contract accepts each of these graphs, and Build
// gives an error that names the file, the line and the construct, never a view with a wrong line.
func TestBuildUnmapped(t *testing.T) {
	two := func(run string) string {
		return head("  - id: a\n    kind: exec\n    run: " + run + "\n  - id: b\n    kind: exec\n    run: [y]\n")
	}
	utf16 := []byte{0xff, 0xfe}
	for _, r := range two("[x]") {
		utf16 = append(utf16, byte(r), 0)
	}
	// The three characters, beside LF and CR, at which the YAML library ends a line, as their UTF-8 bytes.
	const nel, ls, ps = "\xc2\x85", "\xe2\x80\xa8", "\xe2\x80\xa9"
	cases := []struct {
		name, graph string
		line        int
		want        string
	}{
		{"a lone CR in a quoted value", two("[echo, \"one\rtwo\"]"), 7, "lone CR"},
		{"a lone CR in a comment", head("  - id: a\n    kind: exec\n    run: [x]\n  # note\r  # more\n  - id: b\n    kind: grade\n"), 8, "lone CR"},
		{"CR alone as the line end", strings.ReplaceAll(two("[x]"), "\n", "\r"), 1, "lone CR"},
		{"U+0085 in a quoted value", two(`[echo, "one` + nel + `two"]`), 7, "U+0085"},
		{"U+2028 in a quoted value", two(`[echo, "one` + ls + `two"]`), 7, "U+2028"},
		{"U+2029 in a quoted value", two(`[echo, "one` + ps + `two"]`), 7, "U+2029"},
		{"UTF-16", string(utf16), 1, "UTF-8"},
		{"a byte that is not UTF-8", two("[x]") + "# \xff\n", 11, "UTF-8"},

		{"reviewers shared through an alias", head(fmt.Sprintf(loops, `        reviewers: &r
          - id: r1
            role: reviewer
            prompt: prompts/design.md
            input: [task, change]
            output: ygg.review/v1
`, "        reviewers: *r\n        max_turns: 5\n")), 27, "alias (*r)"},
		{"one reviewer shared through an alias", head(fmt.Sprintf(loops, `        reviewers:
          - &r1
            id: r1
            role: reviewer
            prompt: prompts/design.md
            input: [task, change]
            output: ygg.review/v1
`, "        reviewers:\n          - *r1\n")), 29, "alias (*r1)"},
		{"a merge key", head(`  - &base
    id: a
    kind: agent
    role: planner
    prompt: prompts/design.md
    scratch: true
    input: [brief, rejection]
    output: ygg.design/v1
  - <<: *base
    id: b
`), 13, "merge key"},
		{"nodes in flow style", `{"name": "small", "version": "0.1.0", "schema": 2, "nodes": [
  {"id": "a", "kind": "exec", "run": ["x"]},
  {"id": "c", "kind": "grade"}
]}
`, 1, "flow style"},
		{"a block scalar with an indentation indicator", head(`  - id: a
    kind: exec
    run:
      - sh
      - |2
            deep
          # shallow text of the scalar
  - id: b
    kind: grade
`), 9, "block scalar"},
		{"a block scalar with an anchor", head(`  - id: a
    kind: exec
    run:
      - sh
      - &s |
        text
  - id: b
    kind: grade
`), 9, "block scalar"},
		{"a quoted value with a tag", two(`[x, !!str "y"]`), 7, "quoted value"},

		{"a question mark alone on its line before a key of the file", `nodes:
  - id: a
    kind: grade
?
  name
: small
version: 0.1.0
schema: 2
`, 4, "explicit key (?)"},
		{"a question mark alone on its line before a key of a node", head(`  - id: o
    kind: agent
    role: planner
    prompt: prompts/design.md
    scratch: true
    input: [brief, rejection]
    output: ygg.ui-outline/v1
  - id: f
    nodes:
      - kind: agent
        id: s
        role: planner
        prompt: prompts/design.md
        scratch: true
        input: [o, rejection]
        output: ygg.ui-screen/v1
    ? # the key is below

      kind
    : fanout
    over: o
    assemble: ygg.ui/v1
`), 21, "explicit key (?)"},
		{"a question mark and the key nodes on one line", `name: small
version: 0.1.0
schema: 2
? nodes
: - id: a
    kind: grade
`, 4, "explicit key (?)"},
		{"a question mark and a key of the file on one line", `name: small
? version
: 0.1.0
schema: 2
nodes:
  - id: a
    kind: grade
`, 2, "explicit key (?)"},
		{"a question mark before the first key of a node", head(`  - ? id
    : a
    kind: grade
`), 5, "explicit key (?)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := layoutPack(t, c.graph)
			v, err := Build(dir)
			if err == nil {
				t.Fatalf("Build gave a view (contract %+v), nodes %v; want an error", v.Verdict.Contract, spans(v.Nodes))
			}
			at := fmt.Sprintf("%s/graph.yaml:%d: ", dir, c.line)
			if !strings.HasPrefix(err.Error(), at) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %v\nwant one that starts with %q and names %q", err, at, c.want)
			}
			t.Log(strings.TrimPrefix(err.Error(), dir+"/"))
		})
	}
}
