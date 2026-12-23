package views

import (
	"regexp"
	"strings"
)

// autolink is an autolink <scheme:...>, as CommonMark reads one.
var autolink = regexp.MustCompile(`^<[A-Za-z][A-Za-z0-9+.-]{1,31}:[^\s<>]*>`)

// definition is a line that defines a reference: [label]: target.
var definition = regexp.MustCompile(`^ {0,3}\[([^\]]+)\]:`)

// labelSpaces is the whitespace a label collapses.
var labelSpaces = regexp.MustCompile(`\s+`)

// normLabel is a reference label as definitions and references compare it: in lower case, its whitespace collapsed.
func normLabel(s string) string {
	return strings.ToLower(strings.TrimSpace(labelSpaces.ReplaceAllString(s, " ")))
}

// inline makes the bare URLs and the undefined reference patterns of s code spans (see inlineLines). A line inside a
// code fence stays as it is.
func inline(s string) string {
	lines := strings.Split(s, "\n")
	code := make([]bool, len(lines))
	open := ""
	for i, line := range lines {
		if open != "" {
			code[i] = true
			if fenceCloses(line, open) {
				open = ""
			}
		} else if o := fenceOpen(line); o != "" {
			open, code[i] = o, true
		}
	}
	return strings.Join(inlineLines(lines, code), "\n")
}

// inlineLines makes, in each line not marked in code, a bare URL a code span and a bracketed pattern that is a
// reference with no definition in lines a code span, so that the lines pass markdownlint (MD034, MD052). It adds
// backticks only. Code spans, autolinks, inline links, the definitions and the references they define stay.
func inlineLines(lines []string, code []bool) []string {
	defs := map[string]bool{}
	for i, line := range lines {
		if m := definition.FindStringSubmatch(line); m != nil && !code[i] {
			defs[normLabel(m[1])] = true
		}
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = line
		if !code[i] && !definition.MatchString(line) {
			out[i] = inlineLine(codeSpans(line), defs)
		}
	}
	return out
}

// inlineLine is inlineLines for one line.
func inlineLine(s string, defs map[string]bool) string {
	var out []byte
	floor := 0 // out[:floor] holds a span or a link, which a code span may not reach into
	keep := func(t string) {
		out = append(out, t...)
		floor = len(out)
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s):
			out = append(out, s[i], s[i+1])
			i += 2
		case c == '`':
			n := backtickRun(s[i:])
			if end := closingRun(s, i+n, n); end >= 0 {
				keep(s[i:end])
				i = end
			} else {
				out = append(out, s[i:i+n]...)
				i += n
			}
		case c == '<':
			if m := autolink.FindString(s[i:]); m != "" {
				keep(m)
				i += len(m)
			} else {
				out = append(out, c)
				i++
			}
		case c == '[':
			end, wrap := bracket(s, i, defs)
			switch {
			case end < 0:
				out = append(out, c)
				i++
			case !wrap:
				keep(s[i:end])
				i = end
			default:
				start := floor
				if k := strings.LastIndexAny(string(out[floor:]), " \t`"); k >= 0 {
					start = floor + k + 1
				}
				stop := end
				for stop < len(s) && !strings.ContainsRune(" \t`", rune(s[stop])) {
					stop++
				}
				text := string(out[start:]) + s[i:stop]
				out = append(out[:start], codeSpan(text)...)
				floor = len(out)
				i = stop
			}
		case isURLStart(s, i):
			stop := i
			for stop < len(s) && !strings.ContainsRune(" \t`", rune(s[stop])) {
				stop++
			}
			for stop > i && strings.ContainsRune(".,;:)", rune(s[stop-1])) {
				stop--
			}
			out = append(out, codeSpan(s[i:stop])...)
			floor = len(out)
			i = stop
		default:
			out = append(out, c)
			i++
		}
	}
	return string(out)
}

// isURLStart reports whether a bare http:// or https:// URL starts at s[i], not in the middle of a word.
func isURLStart(s string, i int) bool {
	if !strings.HasPrefix(s[i:], "http://") && !strings.HasPrefix(s[i:], "https://") {
		return false
	}
	if i > 0 {
		p := s[i-1]
		if p >= 'a' && p <= 'z' || p >= 'A' && p <= 'Z' || p >= '0' && p <= '9' {
			return false
		}
	}
	scheme := strings.Index(s[i:], "//") + 2
	return i+scheme < len(s) && s[i+scheme] != ' '
}

// backtickRun is the length of the run of backticks s starts with.
func backtickRun(s string) int {
	return len(s) - len(strings.TrimLeft(s, "`"))
}

// closingRun is the index of the next run of exactly n backticks in s from i, or -1; the index returned is past it.
func closingRun(s string, i, n int) int {
	for i < len(s) {
		if s[i] != '`' {
			i++
			continue
		}
		r := backtickRun(s[i:])
		if r == n {
			return i + r
		}
		i += r
	}
	return -1
}

// closeBracket is the index of the ] that closes the [ at s[i], or -1.
func closeBracket(s string, i int) int {
	depth := 0
	for j := i; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case '`':
			n := backtickRun(s[j:])
			if end := closingRun(s, j+n, n); end >= 0 {
				j = end - 1
			} else {
				j += n - 1
			}
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// bracket reads what the [ at s[i] opens: end is the index past a link or a reference, and wrap says that it is a
// reference with no definition. end is -1 when the bracket closes on no ].
func bracket(s string, i int, defs map[string]bool) (end int, wrap bool) {
	j := closeBracket(s, i)
	if j < 0 {
		return -1, false
	}
	label := s[i+1 : j]
	end = j + 1
	if end < len(s) && s[end] == '(' {
		depth := 0
		for k := end; k < len(s); k++ {
			switch s[k] {
			case '\\':
				k++
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					return k + 1, false
				}
			}
		}
		return end, false
	}
	if end < len(s) && s[end] == '[' {
		if k := closeBracket(s, end); k >= 0 {
			if l := s[end+1 : k]; strings.TrimSpace(l) != "" {
				label = l
			}
			end = k + 1
		}
	}
	if strings.TrimSpace(label) == "" {
		return end, false
	}
	return end, !defs[normLabel(label)]
}

// codeSpan is text as a code span, its backticks a run longer than any run in text.
func codeSpan(text string) string {
	run, longest := 0, 0
	for _, c := range text {
		if c == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if longest > 0 {
		return fence + " " + text + " " + fence
	}
	return fence + text + fence
}

// codeSpans writes the code spans of line so that they pass markdownlint (MD038): a span whose text starts or ends
// with a space is padded with one space on each side, and a span the field's agent nested another span in (a
// backtick span that ends in a space before a word that ends in two backticks) is one span whose text holds the
// inner backticks. Only the delimiters and the padding change; a backtick is never added, removed or escaped. A line
// whose backticks cannot be paired is left as it is.
func codeSpans(line string) string {
	if !strings.Contains(line, "`") {
		return line
	}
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
		text := line[i+n : end-n]
		if n == 1 && strings.HasSuffix(text, " ") {
			if k := nestedEnd(line, end); k > 0 {
				b.WriteString(codeSpan(line[i+1 : k-1]))
				i = k
				continue
			}
		}
		trimmed := strings.Trim(text, " ")
		if trimmed != "" && trimmed != text {
			text = trimmed
			b.WriteString(spaced(text))
		} else {
			b.WriteString(line[i:end])
		}
		i = end
	}
	return b.String()
}

// nestedEnd is the index past the run of two or more backticks that follows from in line after a word with no
// space in it, or -1.
func nestedEnd(line string, from int) int {
	p := strings.IndexByte(line[from:], '`')
	if p <= 0 || strings.ContainsAny(line[from:from+p], " \t") {
		return -1
	}
	if r := backtickRun(line[from+p:]); r >= 2 {
		return from + p + r
	}
	return -1
}

// spaced is text as a code span padded with one space on each side, its backticks a run longer than any run in text.
func spaced(text string) string {
	if strings.Contains(text, "`") {
		return codeSpan(text)
	}
	return "` " + text + " `"
}
