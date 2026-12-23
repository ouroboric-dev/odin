package views

import (
	"regexp"
	"strings"
)

// listItem is a list item line: its spaces, its marker, and the spaces after the marker.
var listItem = regexp.MustCompile(`^( *)([-*+]|[0-9]{1,9}[.)])( +|$)`)

// thematicBreak is a line that is a thematic break, not a list item.
var thematicBreak = regexp.MustCompile(`^ {0,3}([-*_])( *[-*_]){2,} *$`)

// shapedItem is an item of the list a field holds, with its columns as the field wrote them and as shape writes
// them.
type shapedItem struct {
	content    int // the content column in the field
	newContent int // the content column in the shaped text
}

// shape is the view layout of one field. It changes only whitespace and line breaks, so that the list a field holds
// passes markdownlint: a list has a blank line before it and after it (MD032), and an unordered item is indented
// 2 spaces more than its parent's marker (MD007). A line inside a code fence stays as it is.
func shape(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	lines := fenceGuards(fenceSamples(strings.Split(s, "\n")))
	out := make([]string, 0, len(lines)+4)
	var stack []shapedItem
	open := ""      // the fence the field has opened, while it is open
	fenceDelta := 0 // how far the fence's lines move
	prevBlank := true
	var code []bool // by line of out: the line is a fence line or inside a fence
	for _, line := range lines {
		for len(code) < len(out) {
			code = append(code, false)
		}
		if open != "" {
			code = append(code, true)
			out = append(out, moveBy(line, fenceDelta))
			if fenceCloses(line, open) {
				open = ""
			}
			prevBlank = false
			continue
		}
		if strings.TrimSpace(line) == "" {
			out = append(out, "")
			prevBlank = true
			continue
		}
		n := len(line) - len(strings.TrimLeft(line, " "))
		m := listItem.FindStringSubmatch(line)
		if m != nil && !thematicBreak.MatchString(line) {
			inList := len(stack) > 0
			// An item of the innermost list whose content the line is not left of.
			for len(stack) > 0 && stack[len(stack)-1].content > n {
				stack = stack[:len(stack)-1]
			}
			base := 0
			if len(stack) > 0 {
				base = stack[len(stack)-1].content
			}
			if n-base <= 3 {
				if !inList && !prevBlank {
					out = append(out, "")
				}
				col := 0
				if len(stack) > 0 {
					col = stack[len(stack)-1].newContent
				}
				marker, rest := m[2], line[len(m[0]):]
				gap := len(m[3])
				if rest == "" || gap > 4 {
					gap = 1 // an item with no text, or whose text is a code block, has its content one space on
				}
				orig := n + len(marker) + gap
				if marker[0] == '-' || marker[0] == '*' || marker[0] == '+' {
					gap = 1
				}
				text := marker
				if rest != "" {
					text += strings.Repeat(" ", gap) + rest
				}
				out = append(out, strings.Repeat(" ", col)+text)
				stack = append(stack, shapedItem{content: orig, newContent: col + len(marker) + gap})
				prevBlank = false
				continue
			}
		}
		// Not an item: a line of the item above, or the end of its list.
		delta := 0
		if !prevBlank {
			if len(stack) > 0 && n < stack[len(stack)-1].content {
				out = append(out, "")
				stack = popBelow(stack, n)
			}
		} else {
			stack = popBelow(stack, n)
		}
		if len(stack) > 0 {
			top := stack[len(stack)-1]
			delta = top.newContent - top.content
		}
		base := 0
		if len(stack) > 0 {
			base = stack[len(stack)-1].content
		}
		if o := fenceOpen(line); o != "" && n-base <= 3 {
			open, fenceDelta = o, delta
			code = append(code, true)
			if strings.TrimSpace(strings.TrimLeft(line, " ")[len(o):]) == "" {
				line = strings.TrimRight(line, " ") + sampleLang // a fence with no language gets one
			}
			out = append(out, moveBy(line, delta))
			prevBlank = false
			continue
		}
		out = append(out, moveBy(line, delta))
		prevBlank = false
	}
	for len(code) < len(out) {
		code = append(code, false)
	}
	return strings.Join(trimTrailing(inlineLines(out, code), code), "\n")
}

// trimTrailing takes the trailing spaces off each line not marked in code, except two on a line that a line of text
// follows, which are a line break (MD009).
func trimTrailing(lines []string, code []bool) []string {
	for i, l := range lines {
		t := strings.TrimRight(l, " ")
		if code[i] || t == l {
			continue
		}
		if len(l)-len(t) == 2 && t != "" && i+1 < len(lines) && strings.TrimSpace(lines[i+1]) != "" {
			continue
		}
		lines[i] = t
	}
	return lines
}

// containerStart is a blockquote or list marker at the start of a line.
var containerStart = regexp.MustCompile(`^[ \t]*(> ?|[-*+][ \t]+|[0-9]{1,9}[.)][ \t]+)`)

// guardedLine reports whether mdsafe indents the line by four spaces: after any spaces and container markers it
// starts with #, --- or <, or it is all = or all -.
func guardedLine(line string) bool {
	for {
		next := containerStart.ReplaceAllString(line, "")
		if next == line {
			break
		}
		line = next
	}
	t := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "---") || strings.HasPrefix(t, "<") {
		return true
	}
	u := strings.TrimRight(t, " \t")
	return u != "" && (strings.Trim(u, "=") == "" || strings.Trim(u, "-") == "")
}

// fenceGuards puts in a code fence each run of lines that starts, at the start of the field or after a blank line,
// with a line mdsafe would indent by four spaces, which would make the line a code block of its own. The fence runs
// to the next blank line or fence.
func fenceGuards(lines []string) []string {
	out := make([]string, 0, len(lines))
	open := ""
	prevBlank := true
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		switch {
		case open != "":
			if fenceCloses(line, open) {
				open = ""
			}
		case strings.TrimSpace(line) == "":
			prevBlank = true
			out = append(out, line)
			continue
		case fenceOpen(line) != "":
			open = fenceOpen(line)
		case prevBlank && guardedLine(line):
			end := i + 1
			for end < len(lines) && strings.TrimSpace(lines[end]) != "" && fenceOpen(lines[end]) == "" {
				end++
			}
			pad := strings.Repeat(" ", len(line)-len(strings.TrimLeft(line, " ")))
			longest := 0
			for _, l := range lines[i:end] {
				for r := l; ; {
					k := strings.IndexByte(r, '`')
					if k < 0 {
						break
					}
					run := backtickRun(r[k:])
					longest = max(longest, run)
					r = r[k+run:]
				}
			}
			fence := strings.Repeat("`", max(3, longest+1))
			out = append(out, pad+fence+sampleLang)
			out = append(out, lines[i:end]...)
			out = append(out, pad+fence)
			i = end - 1
			prevBlank = false
			continue
		}
		prevBlank = false
		out = append(out, line)
	}
	return out
}

// sampleLang is the language of a fence the layout adds, which markdownlint wants on every fence (MD040).
const sampleLang = "text"

// popBelow drops the items whose content column is right of n.
func popBelow(stack []shapedItem, n int) []shapedItem {
	for len(stack) > 0 && stack[len(stack)-1].content > n {
		stack = stack[:len(stack)-1]
	}
	return stack
}

// moveBy moves a line right by delta spaces, or left by as many as it has.
func moveBy(line string, delta int) string {
	switch {
	case delta > 0 && strings.TrimSpace(line) != "":
		return strings.Repeat(" ", delta) + line
	case delta < 0:
		lead := len(line) - len(strings.TrimLeft(line, " "))
		return line[min(lead, -delta):]
	}
	return line
}

// fenceOpen is the fence line opens, as CommonMark reads one (as mdsafe does): three or more backticks or tildes
// "" when it opens none.
func fenceOpen(line string) string {
	t := strings.TrimLeft(line, " ")
	run := fenceRunOf(t)
	if run == "" || (run[0] == '`' && strings.Contains(t[len(run):], "`")) {
		return ""
	}
	return run
}

// fenceCloses reports whether line closes the fence open.
func fenceCloses(line, open string) bool {
	t := strings.TrimLeft(line, " ")
	run := fenceRunOf(t)
	return run != "" && run[0] == open[0] && len(run) >= len(open) && strings.TrimSpace(t[len(run):]) == ""
}

// fenceRunOf is the run of three or more backticks or tildes t starts with, or "".
func fenceRunOf(t string) string {
	if t == "" || (t[0] != '`' && t[0] != '~') {
		return ""
	}
	n := len(t) - len(strings.TrimLeft(t, t[:1]))
	if n < 3 {
		return ""
	}
	return t[:n]
}

// indentOf is the width of the leading spaces and tabs of line (a tab is up to the next multiple of 4), and the
// rest of the line.
func indentOf(line string) (int, string) {
	w := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			w++
		case '\t':
			w += 4 - w%4
		default:
			return w, line[i:]
		}
	}
	return w, ""
}

// fenceSamples puts each sample in a field in a code fence: outside fences, two or more consecutive non-blank
// lines (or one, after a blank line), each indented 4 or more columns deeper than the non-blank line before them,
// the first not a list item.
// The first line of a field starts no sample. The lines in the fence lose their common indentation.
func fenceSamples(lines []string) []string {
	out := make([]string, 0, len(lines))
	open := ""
	ref := -1 // the indent of the last non-blank line outside a sample, -1 before the first
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if open != "" {
			if fenceCloses(line, open) {
				open = ""
			}
			out = append(out, line)
			continue
		}
		if o := fenceOpen(line); o != "" {
			open = o
			out = append(out, line)
			ref = 0
			continue
		}
		n, rest := indentOf(line)
		if rest == "" {
			out = append(out, line)
			continue
		}
		if ref >= 0 && n >= ref+4 && (!listItem.MatchString(line) || thematicBreak.MatchString(line)) {
			end := i
			for end < len(lines) {
				w, r := indentOf(lines[end])
				if r == "" || w < ref+4 {
					break
				}
				end++
			}
			if end-i >= 2 || strings.TrimSpace(lines[i-1]) == "" { // one line after a blank line is a code block too
				out = appendSample(out, lines[i:end])
				if end < len(lines) && strings.TrimSpace(lines[end]) != "" {
					out = append(out, "")
				}
				i = end - 1
				continue
			}
		}
		ref = n
		out = append(out, line)
	}
	return out
}

// appendSample appends the sample lines to out as a code fence, with a blank line before it.
func appendSample(out, sample []string) []string {
	common := -1
	for _, l := range sample {
		if w, _ := indentOf(l); common < 0 || w < common {
			common = w
		}
	}
	longest := 0
	body := make([]string, len(sample))
	for i, l := range sample {
		w, rest := indentOf(l)
		body[i] = strings.Repeat(" ", w-common) + rest
		for r := rest; r != ""; {
			k := strings.IndexByte(r, '`')
			if k < 0 {
				break
			}
			run := backtickRun(r[k:])
			longest = max(longest, run)
			r = r[k+run:]
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
		out = append(out, "")
	}
	out = append(out, fence+sampleLang)
	out = append(out, body...)
	return append(out, fence)
}
