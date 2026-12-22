package views

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// lintRules are the markdownlint rules the views must pass, which lint checks.
var lintRules = []string{"MD032", "MD007"}

var (
	lintItem  = regexp.MustCompile(`^( *)([-*+]|[0-9]{1,9}[.)])( +|$)`)
	lintBreak = regexp.MustCompile(`^ {0,3}([-*_])( *[-*_]){2,} *$`)
	// lintStarter is a line that starts a block that ends a list without a blank line before it.
	lintStarter = regexp.MustCompile("^ *(#|>|<|```|~~~)")
)

// lintItemAt is an open list item: its marker column, its content column, whether it is unordered, and whether a
// list of its own is open in it.
type lintItemAt struct {
	marker, content int
	unordered       bool
	line            int // the item's first line
}

// lint checks the Markdown md of the view named view against rules (MD032 and MD007, as markdownlint v0.23.3 reads
// them with defaults) and returns the findings as "<view>:<line>: <rule>". It skips the front matter and the lines
// inside fenced code blocks.
func lint(view string, md []byte, rules []string) []string {
	want := map[string]bool{}
	for _, r := range rules {
		want[r] = true
	}
	var found []string
	add := func(line int, rule string) {
		if want[rule] {
			found = append(found, fmt.Sprintf("%s:%d: %s", view, line, rule))
		}
	}
	lines := strings.Split(string(md), "\n")
	first := 0
	if len(lines) > 0 && lines[0] == "---" {
		for i := 1; i < len(lines); i++ {
			if lines[i] == "---" {
				first = i + 1
				break
			}
		}
	}
	var stack []lintItemAt
	topList := false               // a list is open at the top level
	childList := map[int]bool{}    // by item line: a list is open in the item
	open := ""                     // the fence open
	prevBlank, prevText := true, 0 // prevText is the last non-blank line outside a fence
	// endList ends the items past keep, and the list of the item or the top level they were in, unless sibling, which
	// says that an item of that list follows; a list that ends with no blank line before is a finding.
	endList := func(keep int, blankBefore, sibling bool) {
		if !blankBefore {
			add(prevText, "MD032")
		}
		for _, it := range stack[keep:] {
			delete(childList, it.line)
		}
		if !sibling {
			if keep == 0 {
				topList = false
			} else {
				childList[stack[keep-1].line] = false
			}
		}
		stack = stack[:keep]
	}
	for i := first; i < len(lines); i++ {
		line, no := lines[i], i+1
		if open != "" {
			if fenceCloses(line, open) {
				open = ""
			}
			prevBlank, prevText = false, no
			continue
		}
		if strings.TrimSpace(line) == "" {
			prevBlank = true
			continue
		}
		n := len(line) - len(strings.TrimLeft(line, " "))
		m := lintItem.FindStringSubmatch(line)
		isItem := m != nil && !lintBreak.MatchString(line)
		if isItem || prevBlank || lintStarter.MatchString(line) {
			keep := len(stack)
			for keep > 0 && stack[keep-1].content > n {
				keep--
			}
			if keep < len(stack) {
				endList(keep, isItem || prevBlank, isItem)
			}
		}
		if isItem {
			base := 0
			if len(stack) > 0 {
				base = stack[len(stack)-1].content
			}
			if n-base <= 3 {
				active := topList
				if len(stack) > 0 {
					active = childList[stack[len(stack)-1].line]
				}
				if !active {
					parentLine := 0
					if len(stack) > 0 {
						parentLine = stack[len(stack)-1].line
					}
					if !prevBlank && (parentLine == 0 || prevText != parentLine) && prevText != 0 {
						add(no, "MD032")
					}
					if len(stack) == 0 {
						topList = true
					} else {
						childList[stack[len(stack)-1].line] = true
					}
				}
				unordered := m[2][0] == '-' || m[2][0] == '*' || m[2][0] == '+'
				if unordered {
					allUnordered, want := true, 0
					for _, p := range stack {
						allUnordered = allUnordered && p.unordered
					}
					if len(stack) > 0 {
						want = stack[len(stack)-1].marker + 2
					}
					if allUnordered && n != want {
						add(no, "MD007")
					}
				}
				gap := len(m[3])
				if m[0] == line || gap > 4 {
					gap = 1
				}
				stack = append(stack, lintItemAt{marker: n, content: n + len(m[2]) + gap, unordered: unordered, line: no})
				prevBlank, prevText = false, no
				continue
			}
		}
		if o := fenceOpen(line); o != "" && n-contentOf(stack) <= 3 {
			open = o
		}
		prevBlank, prevText = false, no
	}
	return found
}

// contentOf is the content column of the innermost open item.
func contentOf(stack []lintItemAt) int {
	if len(stack) == 0 {
		return 0
	}
	return stack[len(stack)-1].content
}

func TestLintFindsWhatMarkdownlintFinds(t *testing.T) {
	for _, c := range []struct {
		name, md string
		want     []string
	}{
		{"clean", "A:\n\n- a\n  - b\n- c\n\nB\n", nil},
		{"no blank before", "A:\n- a\n\nB\n", []string{"v:2: MD032"}},
		{"no blank after a fence", "- a\n\n```\n- x\n```\n- b\n", []string{"v:6: MD032"}},
		{"heading after", "- a\n# h\n", []string{"v:1: MD032"}},
		{"nested indent", "- a\n    - b\n", []string{"v:2: MD007"}},
		{"top indent", " - a\n", []string{"v:1: MD007"}},
		{"under ordered", "1. a\n   - b\n", nil},
		{"fence skipped", "```\n- a\n   - b\n```\n", nil},
		{"front matter skipped", "---\ntitle: x\n- a\n---\n\nx\n", nil},
	} {
		got := lint("v", []byte(c.md), lintRules)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: lint = %q, want %q", c.name, got, c.want)
		}
	}
}

// trackerViews are the four views of each tracker record folder in testdata/tracker, by name.
func trackerViews(t *testing.T) map[string]viewCase {
	t.Helper()
	front := Front{Title: "A tracker view", Date: day}
	dirs, err := filepath.Glob(filepath.Join("testdata", "tracker", "*"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]viewCase{}
	for _, dir := range dirs {
		read := func(name string) []byte {
			b, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			return b
		}
		change := filepath.Base(dir)
		proposal, err := schema.Decode[schema.Proposal](schema.ContractProposal, read("proposal.json"))
		if err != nil {
			t.Fatalf("%s/proposal.json: %v", change, err)
		}
		delta, err := schema.Decode[schema.Delta](schema.ContractDelta, read("delta.json"))
		if err != nil {
			t.Fatalf("%s/delta.json: %v", change, err)
		}
		plan, err := schema.Decode[schema.Plan](schema.ContractPlan, read("plan.json"))
		if err != nil {
			t.Fatalf("%s/plan.json: %v", change, err)
		}
		out[change+"/proposal.md"] = viewCase{proposal, func() ([]byte, error) { return Render(schema.ContractProposal, proposal, front) }}
		out[change+"/delta.md"] = viewCase{delta, func() ([]byte, error) { return Render(schema.ContractDelta, delta, front) }}
		out[change+"/plan.md"] = viewCase{plan, func() ([]byte, error) { return Render(schema.ContractPlan, plan, front) }}
		out[change+"/tasks.md"] = viewCase{plan, func() ([]byte, error) { return Tasks(plan, front) }}
	}
	return out
}

// allViews are the tracker views and the views of the golden fixtures.
func allViews(t *testing.T) map[string]viewCase {
	t.Helper()
	all := trackerViews(t)
	if len(all) == 0 {
		t.Log("testdata/tracker holds no record folder: only the fixtures' views are checked")
	}
	for name, vc := range goldenViews(t) {
		all["golden/"+name] = vc
	}
	return all
}

func TestTrackerViewsPassMarkdownLint(t *testing.T) {
	var findings []string
	for name, vc := range allViews(t) {
		b, err := vc.render()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		findings = append(findings, lint(name, b, lintRules)...)
	}
	if len(findings) > 0 {
		t.Errorf("markdownlint findings:\n%s", strings.Join(findings, "\n"))
	}
}

var (
	fenceLine  = regexp.MustCompile("(?m)^ *(```+|~~~+).*$")
	blankChars = regexp.MustCompile("[\\s`]+")
)

// bare is s with its fence lines, whitespace, backticks and the backslash before a pipe removed.
func bare(s string) string {
	s = fenceLine.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, `\|`, "|")
	return blankChars.ReplaceAllString(s, "")
}

func TestAViewKeepsTheWordsOfEveryField(t *testing.T) {
	all := allViews(t)
	rendered := map[string]string{}
	for name, vc := range all {
		b, err := vc.render()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		rendered[name] = bare(string(b))
	}
	for name, vc := range all {
		// A plan is two views, plan.md and tasks.md: a field of it is in one of them.
		var views []string
		for other, ovc := range all {
			if reflect.DeepEqual(vc.doc, ovc.doc) {
				views = append(views, rendered[other])
			}
		}
		view := strings.Join(views, "\n")
		walkStrings(reflect.ValueOf(vc.doc), "", func(path, s string) {
			if path == ".Slug" || strings.HasSuffix(path, ".Prototype") || strings.HasSuffix(path, ".Header") || strings.HasSuffix(path, ".Footer") {
				return // the slug names the folder, and a prototype, a header and a footer are HTML files: they are in no view
			}
			if w := bare(s); !strings.Contains(view, w) {
				t.Errorf("%s: the field %s is not in the view: %q", name, path, s)
			}
		})
	}
}

// walkStrings calls f for each string field of v, with its path.
func walkStrings(v reflect.Value, path string, f func(path, s string)) {
	switch v.Kind() {
	case reflect.String:
		f(path, v.String())
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			walkStrings(v.Elem(), path, f)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				walkStrings(v.Field(i), path+"."+v.Type().Field(i).Name, f)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			walkStrings(v.Index(i), fmt.Sprintf("%s[%d]", path, i), f)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			walkStrings(k, path+"{key}", f)
			walkStrings(v.MapIndex(k), fmt.Sprintf("%s[%v]", path, k), f)
		}
	}
}
