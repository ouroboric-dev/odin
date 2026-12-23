package views

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// lintRules are the markdownlint rules the views must pass, which lint checks.
var lintRules = []string{"MD032", "MD007", "MD034", "MD052", "MD038", "MD009", "MD040", "MD046", "MD060"}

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

// lint checks the Markdown md of the view named view against rules (as markdownlint v0.23.3 reads them with the
// umbrella's config: MD009 with two spaces for a line break, MD046 with fenced blocks, MD060 in the compact style) and returns the findings as "<view>:<line>: <rule>". It skips the front matter and the lines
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
	defined := map[string]bool{} // the labels the document defines
	for _, line := range lines[first:] {
		if m := definition.FindStringSubmatch(line); m != nil {
			defined[normLabel(m[1])] = true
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
		if k := len(line) - len(strings.TrimRight(line, " ")); k > 0 {
			nextBlank := i+1 >= len(lines) || strings.TrimSpace(lines[i+1]) == ""
			if k == 1 || strings.TrimSpace(line) == "" || (k >= 2 && nextBlank) {
				add(no, "MD009")
			}
		}
		if strings.TrimSpace(line) == "" {
			prevBlank = true
			continue
		}
		if lintTableRow(line) {
			add(no, "MD060")
		}
		if !definition.MatchString(line) {
			if lintSpaceInSpan(line) {
				add(no, "MD038")
			}
			text := lintCodeSpans(line)
			if lintBare.MatchString(lintLinkTarget.ReplaceAllString(lintAutolink.ReplaceAllString(text, ""), "")) {
				add(no, "MD034")
			}
			if lintUndefined(text, defined) {
				add(no, "MD052")
			}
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
			if strings.TrimSpace(strings.TrimLeft(line, " ")[len(o):]) == "" {
				add(no, "MD040")
			}
		} else if prevBlank && n-contentOf(stack) >= 4 {
			add(no, "MD046")
		}
		prevBlank, prevText = false, no
	}
	return found
}

// lintTableRow reports whether line is a table row whose cells are not in the compact style: one space each side
// of the text, and one space in an empty cell (MD060).
func lintTableRow(line string) bool {
	if !strings.HasPrefix(line, "|") || !strings.HasSuffix(line, "|") || len(line) < 2 {
		return false
	}
	var cells []string
	start := 1
	for i := 1; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '|':
			cells = append(cells, line[start:i])
			start = i + 1
		}
	}
	for _, c := range cells {
		if strings.TrimSpace(c) == "" {
			if c != " " {
				return true
			}
		} else if strings.TrimLeft(c, " ") != c[1:] || strings.TrimRight(c, " ") != c[:len(c)-1] || c[0] != ' ' || c[len(c)-1] != ' ' {
			return true
		}
	}
	return false
}

var (
	lintBare       = regexp.MustCompile(`https?://[^\s]`)
	lintAutolink   = regexp.MustCompile(`<[A-Za-z][A-Za-z0-9+.-]*:[^\s<>]*>`)
	lintLinkTarget = regexp.MustCompile(`\]\([^)]*\)`)
	lintRef        = regexp.MustCompile(`\[([^\[\]]*)\](\[([^\[\]]*)\])?`)
)

// lintCodeSpans is line with its code spans (a run of N backticks up to the next run of N) blanked.
func lintCodeSpans(line string) string {
	var b strings.Builder
	for i := 0; i < len(line); {
		if line[i] == '\\' && i+1 < len(line) {
			b.WriteString(line[i : i+2])
			i += 2
			continue
		}
		if line[i] != '`' {
			b.WriteByte(line[i])
			i++
			continue
		}
		n := backtickRun(line[i:])
		end := closingRun(line, i+n, n)
		if end < 0 {
			b.WriteString(line[i : i+n])
			i += n
			continue
		}
		i = end
		b.WriteByte(' ')
	}
	return b.String()
}

// lintSpaceInSpan reports whether line holds a code span (a run of N backticks up to the next run of N) whose text
// starts or ends with a space, unless it is padded with one space on each side and is not all spaces (MD038).
func lintSpaceInSpan(line string) bool {
	for i := 0; i < len(line); {
		if line[i] == '\\' && i+1 < len(line) {
			i += 2
			continue
		}
		if line[i] != '`' {
			i++
			continue
		}
		n := backtickRun(line[i:])
		end := closingRun(line, i+n, n)
		if end < 0 {
			i += n
			continue
		}
		text := line[i+n : end-n]
		i = end
		left, right := strings.HasPrefix(text, " "), strings.HasSuffix(text, " ")
		if !left && !right {
			continue
		}
		padded := left && right && len(text) > 2 && strings.Trim(text, " ") != "" && text[1] != ' ' && text[len(text)-2] != ' '
		if !padded {
			return true
		}
	}
	return false
}

// lintUndefined reports whether text, which has no code spans, holds a reference whose label no definition has.
func lintUndefined(text string, defined map[string]bool) bool {
	for _, m := range lintRef.FindAllStringSubmatchIndex(text, -1) {
		if m[0] > 0 && text[m[0]-1] == '\\' {
			continue
		}
		label, full := text[m[2]:m[3]], m[4] >= 0
		if full && strings.TrimSpace(text[m[6]:m[7]]) != "" {
			label = text[m[6]:m[7]]
		}
		if !full && m[1] < len(text) && text[m[1]] == '(' || strings.TrimSpace(label) == "" {
			continue
		}
		if !defined[normLabel(label)] {
			return true
		}
	}
	return false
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
		{"no blank after a fence", "- a\n\n```text\n- x\n```\n- b\n", []string{"v:6: MD032"}},
		{"heading after", "- a\n# h\n", []string{"v:1: MD032"}},
		{"nested indent", "- a\n    - b\n", []string{"v:2: MD007"}},
		{"top indent", " - a\n", []string{"v:1: MD007"}},
		{"under ordered", "1. a\n   - b\n", nil},
		{"fence skipped", "```text\n- a\n   - b\n```\n", nil},
		{"one trailing space", "a \nb\n", []string{"v:1: MD009"}},
		{"line break", "a  \nb\n", nil},
		{"trailing spaces end a paragraph", "a  \n\nb\n", []string{"v:1: MD009"}},
		{"fence without language", "```\nx\n```\n\n```text\nx\n```\n", []string{"v:1: MD040"}},
		{"indented code", "a\n\n    b\n", []string{"v:3: MD046"}},
		{"indented continuation", "a\n    b\n", nil},
		{"empty cell", "| a | b |\n| --- | --- |\n| x |  |\n| y | |\n", []string{"v:3: MD060"}},
		{"padded cell", "| a |\n| --- |\n|  x |\n", []string{"v:3: MD060"}},
		{"front matter skipped", "---\ntitle: x\n- a\n---\n\nx\n", nil},
	} {
		got := lint("v", []byte(c.md), lintRules)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: lint = %q, want %q", c.name, got, c.want)
		}
	}
}

// trackerStrings are field values of the tracker records that once failed markdownlint, copied from them.
var trackerStrings = []string{
	"func (w TrackerWireItem) Check() error returns an error that names the field for the first fault it finds, nil otherwise:\n- ref, key, title or state is the empty string (body may be empty);\n- title holds a NUL byte (U+0000), a line feed or a carriage r",
	"New file `trackertest/types.go` with the exported types:\n- `const TokenEnv = \"YGG_TRACKER_TOKEN\"`.\n- `var ErrUnsupported = errors.New(\"unsupported\")`.",
	"token_env is a string matching ^[A-Za-z_][A-Za-z0-9_]*$. Any other field in an entry is refused.",
	"    url: https://api.github.com",
	"add to Umbrella the field `Tracker *UmbrellaTracker `yaml:\"tracker,omitempty\"``, after Children",
	"a protocol error reads `does not match the protocol: ` and the case is followed by ` (Fault: unsupported)` or ` (stale)`, joined by `; `",
	"a factory.yaml that loads today, with the list\ntrackers:\n  - project: github.com/acme/shop\n    kind: command",
	"tracker-protocol.schema.json defines it in its $defs. The field Tracker *UmbrellaTracker has the YAML tag `tracker,omitempty`.",
}

// trackerViews are the four views of a proposal, a delta and a plan that hold the trackerStrings, by name.
func trackerViews(t *testing.T) map[string]viewCase {
	t.Helper()
	front := Front{Title: "A tracker view", Date: day}
	proposal := schema.Proposal{Title: "Tracker", Slug: "tracker", Why: trackerStrings[0], Changes: trackerStrings, Unchanged: trackerStrings, Success: trackerStrings, Risks: trackerStrings}
	delta := schema.Delta{Title: "Tracker"}
	task := schema.PlanTask{ID: "tracker-T001", Title: "Task", Criteria: trackerStrings, NamedTest: "a_test.go:TestA", Layer: "repos/a", Size: "M", Text: strings.Join(trackerStrings, "\n\n")}
	plan := schema.Plan{Title: "Tracker", Slug: "tracker", Goal: trackerStrings[1], Risks: trackerStrings, Notes: trackerStrings, Tasks: []schema.PlanTask{task}}
	for i, s := range trackerStrings {
		delta.Requirements = append(delta.Requirements, schema.Requirement{ID: fmt.Sprintf("R%d", i+1), Kind: "added", Where: "spec", Text: s})
	}
	return map[string]viewCase{
		"tracker/proposal.md": {proposal, func() ([]byte, error) { return Render(schema.ContractProposal, proposal, front) }},
		"tracker/delta.md":    {delta, func() ([]byte, error) { return Render(schema.ContractDelta, delta, front) }},
		"tracker/plan.md":     {plan, func() ([]byte, error) { return Render(schema.ContractPlan, plan, front) }},
		"tracker/tasks.md":    {plan, func() ([]byte, error) { return Tasks(plan, front) }},
	}
}

// allViews are the tracker views and the views of the golden fixtures.
func allViews(t *testing.T) map[string]viewCase {
	t.Helper()
	all := trackerViews(t)
	if len(all) < 4 {
		t.Fatal("no tracker views to check")
	}
	for name, vc := range goldenViews(t) {
		all["golden/"+name] = vc
	}
	return all
}

// markdownlintVersion is the version of markdownlint-cli2 the umbrella pins.
const markdownlintVersion = "0.23.3"

// markdownlintReady returns the path of markdownlint-cli2 when it is on PATH at the pinned version and config
// exists; otherwise tool is "" and skip says which of the three is wrong.
func markdownlintReady(lookPath func(string) (string, error), version func(path string) (string, error), config string) (tool, skip string) {
	path, err := lookPath("markdownlint-cli2")
	if err != nil {
		return "", "markdownlint-cli2 is not on PATH"
	}
	v, err := version(path)
	if err != nil || v != markdownlintVersion {
		if err != nil {
			return "", fmt.Sprintf("markdownlint-cli2 at %s gave no version (%v); want v%s", path, err, markdownlintVersion)
		}
		return "", fmt.Sprintf("markdownlint-cli2 is v%s; want v%s", v, markdownlintVersion)
	}
	if _, err := os.Stat(config); err != nil {
		return "", fmt.Sprintf("no markdownlint config at %s", config)
	}
	return path, ""
}

// markdownlintRunVersion runs the tool with no arguments and reads the version from the first line of its output
// ("markdownlint-cli2 v0.23.3 (markdownlint v...)"), whatever the exit status.
func markdownlintRunVersion(path string) (string, error) {
	out, _ := exec.Command(path).CombinedOutput() //nolint:gosec // the path comes from exec.LookPath
	first, _, _ := strings.Cut(string(out), "\n")
	_, rest, ok := strings.Cut(first, " v")
	if !ok {
		return "", errors.New("no version in the first line of its output")
	}
	v, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
	return v, nil
}

func TestMarkdownlintStepSaysWhyItSkips(t *testing.T) {
	config := filepath.Join(t.TempDir(), "cfg.yaml")
	if err := os.WriteFile(config, []byte("default: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	found := func(string) (string, error) { return "/bin/mdl", nil }
	missing := func(string) (string, error) { return "", errors.New("not found") }
	ver := func(v string) func(string) (string, error) {
		return func(string) (string, error) { return v, nil }
	}
	for _, c := range []struct {
		name     string
		look     func(string) (string, error)
		version  func(string) (string, error)
		config   string
		tool     string
		contains []string
	}{
		{"not on path", missing, ver("0.23.3"), config, "", []string{"markdownlint-cli2", "not on PATH"}},
		{"other version", found, ver("0.22.0"), config, "", []string{"0.22.0", "v0.23.3"}},
		{"no config", found, ver("0.23.3"), config + ".none", "", []string{config + ".none"}},
		{"ready", found, ver("0.23.3"), config, "/bin/mdl", nil},
	} {
		tool, skip := markdownlintReady(c.look, c.version, c.config)
		if tool != c.tool {
			t.Errorf("%s: tool = %q, want %q", c.name, tool, c.tool)
		}
		if c.contains == nil && skip != "" {
			t.Errorf("%s: skip = %q, want none", c.name, skip)
		}
		if c.contains != nil && skip == "" {
			t.Errorf("%s: no skip message", c.name)
		}
		for _, w := range c.contains {
			if !strings.Contains(skip, w) {
				t.Errorf("%s: skip = %q, want it to name %q", c.name, skip, w)
			}
		}
	}
}

// markdownlintRun writes every rendered view to dir under the name "<change>-<view>" and runs the tool at tool with
// config on them; err is not nil when the tool exits non-zero, and out is its combined output.
func markdownlintRun(dir, tool, config string, rendered map[string][]byte) (out []byte, err error) {
	args := []string{"--config", config}
	for name, b := range rendered {
		file := filepath.Join(dir, strings.ReplaceAll(name, "/", "-"))
		if err := os.WriteFile(file, b, 0o600); err != nil {
			return nil, err
		}
		args = append(args, file)
	}
	return exec.Command(tool, args...).CombinedOutput() //nolint:gosec // the tool is the one markdownlintReady found
}

func TestMarkdownlintRunPassesTheConfigAndFilesAndKeepsTheToolOutput(t *testing.T) {
	dir := t.TempDir()
	tool := filepath.Join(dir, "fake")
	script := "#!/bin/sh\necho \"args: $*\"\necho finding MD999\nexit 1\n"
	if err := os.WriteFile(tool, []byte(script), 0o700); err != nil { //nolint:gosec // a fake tool must be executable
		t.Fatal(err)
	}
	out, err := markdownlintRun(t.TempDir(), tool, "/cfg.yaml", map[string][]byte{"item/protocol-tasks.md": []byte("# x\n")})
	if err == nil {
		t.Fatal("a tool that exits 1 gave no error")
	}
	for _, w := range []string{"--config /cfg.yaml", "item-protocol-tasks.md", "finding MD999"} {
		if !strings.Contains(string(out), w) {
			t.Errorf("output %q lacks %q", out, w)
		}
	}
}

func TestMarkdownlintRunVersionReadsTheFirstLineWhateverTheExitStatus(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "fake")
	script := "#!/bin/sh\necho 'markdownlint-cli2 v0.23.3 (markdownlint v0.40.0)'\necho 'more v1.0'\nexit 2\n"
	if err := os.WriteFile(tool, []byte(script), 0o700); err != nil { //nolint:gosec // a fake tool must be executable
		t.Fatal(err)
	}
	if v, err := markdownlintRunVersion(tool); err != nil || v != "0.23.3" {
		t.Errorf("version = %q, %v; want 0.23.3", v, err)
	}
}

func TestMarkdownlintRunVersionIgnoresALineEndingAndSaysWhenThereIsNoVersion(t *testing.T) {
	run := func(body string) (string, error) {
		tool := filepath.Join(t.TempDir(), "fake")
		if err := os.WriteFile(tool, []byte("#!/bin/sh\n"+body), 0o700); err != nil { //nolint:gosec // a fake tool must be executable
			t.Fatal(err)
		}
		return markdownlintRunVersion(tool)
	}
	if v, err := run("printf 'markdownlint-cli2 v0.23.3\\r\\n'\n"); err != nil || v != "0.23.3" {
		t.Errorf("version = %q, %v; want 0.23.3", v, err)
	}
	if v, err := run("echo usage\n"); err == nil {
		t.Errorf("output with no version gave %q and no error", v)
	}
}

func TestTrackerViewsPassMarkdownLint(t *testing.T) {
	rendered := map[string][]byte{}
	var findings []string
	for name, vc := range allViews(t) {
		b, err := vc.render()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		rendered[name] = b
		findings = append(findings, lint(name, b, lintRules)...)
	}
	if len(findings) > 0 {
		t.Errorf("markdownlint findings:\n%s", strings.Join(findings, "\n"))
	}
	t.Run("markdownlint-cli2", func(t *testing.T) {
		config, err := filepath.Abs(filepath.Join("..", "..", "..", "..", ".markdownlint.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		tool, skip := markdownlintReady(exec.LookPath, markdownlintRunVersion, config)
		if skip != "" {
			t.Skip(skip)
		}
		if out, err := markdownlintRun(t.TempDir(), tool, config, rendered); err != nil {
			t.Errorf("markdownlint-cli2 failed: %v\n%s", err, out)
		}
	})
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
