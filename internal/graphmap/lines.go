package graphmap

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// This file finds the lines of the file that an entry of a list takes: a node, or a reviewer. A later slice of
// the graph editor writes the file at these lines, so the rule is that a line is exact or is not given: a layout
// the code does not know for sure ends in an error that names the file, the line and the construct.

// The characters, beside LF and CR, at which the YAML library ends a line.
const (
	nextLine           = 0x85
	lineSeparator      = 0x2028
	paragraphSeparator = 0x2029
)

// checkText refuses a graph file whose lines the mapper would count otherwise than the YAML library does. The
// mapper counts a line at every LF, as the page does. The library also reads UTF-16, and it also ends a line at
// a CR alone, at U+0085, at U+2028 and at U+2029, wherever they are.
func checkText(file string, text []byte) error {
	line := 1
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRune(text[i:])
		odd := ""
		switch {
		case r == utf8.RuneError && size == 1:
			return fmt.Errorf("%s:%d: the file is not UTF-8 text, and the graph editor reads no other encoding", file, line)
		case r == '\n':
			line++
		case r == '\r' && (i+1 == len(text) || text[i+1] != '\n'):
			odd = "a lone CR"
		case r == nextLine, r == lineSeparator, r == paragraphSeparator:
			odd = fmt.Sprintf("U+%04X", r)
		}
		if odd != "" {
			return fmt.Errorf("%s:%d: a line break that is not LF or CRLF (%s): the graph editor counts the lines of a file by LF", file, line, odd)
		}
		i += size
	}
	return nil
}

// splitLines gives the lines of a text that passed checkText, each without the CR of a CRLF, and the first
// without a byte order mark: the library counts neither in a column.
func splitLines(text []byte) []string {
	lines := strings.Split(strings.TrimPrefix(string(text), "\xef\xbb\xbf"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

// entry is one entry of a list of the file, a node or a reviewer: its mapping, the line of its dash, and the last
// line it may reach.
type entry struct {
	at    *yaml.Node
	line  int
	limit int
}

// errAt gives an error at a line of the file.
func (m *mapper) errAt(line int, format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s", m.file, line, fmt.Sprintf(format, args...))
}

// entries gives the entries of the list that the mapping at at holds under key (nodes or reviewers), which the
// contract read as want entries. limit is the last line the mapping may reach. An entry may reach the line
// before the next entry's dash, and the last entry the line before the mapping's next key.
func (m *mapper) entries(at *yaml.Node, key string, want, limit int) ([]entry, error) {
	seq, last := child(at, key, limit)
	switch {
	case seq == nil && want == 0:
		return nil, nil
	case seq == nil:
		return nil, m.errAt(at.Line, "the contract read %d %s here, and the file has no such key", want, key)
	case seq.Kind == yaml.AliasNode:
		return nil, m.errAt(seq.Line, "the list of %s is an alias (*%s): the graph editor maps no list that two nodes share", key, seq.Value)
	case seq.Kind != yaml.SequenceNode || len(seq.Content) != want:
		return nil, m.errAt(seq.Line, "the list of %s is not the one the contract read, which has %d", key, want)
	case seq.Style&yaml.FlowStyle != 0:
		return nil, m.errAt(seq.Line, "the list of %s is in flow style ([ ]): the graph editor maps a list with a dash for each entry", key)
	}
	out := make([]entry, want)
	column := 0
	for i, c := range seq.Content {
		switch {
		case c.Kind == yaml.AliasNode:
			return nil, m.errAt(c.Line, "an entry of %s is an alias (*%s): the graph editor maps no entry that two lists share", key, c.Value)
		case c.Kind != yaml.MappingNode:
			return nil, m.errAt(c.Line, "an entry of %s is not a mapping", key)
		}
		if err := m.plainKeys(c); err != nil {
			return nil, err
		}
		line, col, err := m.dash(c)
		if err != nil {
			return nil, err
		}
		if i > 0 && col != column {
			return nil, m.errAt(line, "the dashes of the list of %s are not in one column", key)
		}
		column = col
		out[i] = entry{at: c, line: line, limit: last}
		if i > 0 {
			out[i-1].limit = line - 1
		}
	}
	return out, nil
}

// plainKeys refuses a mapping the mapper cannot walk by the places of its keys: the file's mapping, a node or a
// reviewer. A merge key takes the keys from another place of the file, which has other lines. An explicit key
// starts at its question mark, and the library gives the place of the key's text, which may be lines below.
func (m *mapper) plainKeys(at *yaml.Node) error {
	for i := 0; i+1 < len(at.Content); i += 2 {
		k := at.Content[i]
		if k.ShortTag() == "!!merge" {
			return m.errAt(k.Line, "a merge key (<<): the graph editor maps no mapping that takes its keys from another")
		}
		if line, ok := m.explicit(k); ok {
			return m.errAt(line, "an explicit key (?): the graph editor maps no mapping with a key that a question mark starts")
		}
	}
	return nil
}

// markAlone is a line that holds the question mark of an explicit key and nothing of the key. The mark starts the
// line, or follows the dash of the entry whose first key it starts.
var markAlone = regexp.MustCompile(`^[ \t]*(?:-[ \t]+)*\?[ \t]*(?:#.*)?$`)

// explicit says whether the key k is written with a question mark, and gives the line of the mark. The mark is
// before the key on the key's line, or alone on a line above, with only blank lines and comments between. A mark
// alone that is further right than the key is no mark: it is the last line of a plain value of the key before.
func (m *mapper) explicit(k *yaml.Node) (int, bool) {
	text := []rune(m.line(k.Line))
	before := string(text[:min(max(k.Column-1, 0), len(text))])
	if strings.HasSuffix(strings.TrimRight(before, " \t"), "?") {
		return k.Line, true
	}
	if !blank(before) {
		return 0, false
	}
	for i := k.Line - 1; i >= 1; i-- {
		l := m.line(i)
		if between(l) {
			continue
		}
		return i, markAlone.MatchString(l) && strings.Index(l, "?") < k.Column
	}
	return 0, false
}

var (
	// dashFirst is a line that starts with the dash of an entry.
	dashFirst = regexp.MustCompile(`^ *-(?:[ \t]|$)`)
	// dashAlone is a line that holds a dash and nothing of the entry after it but an anchor or a tag.
	dashAlone = regexp.MustCompile(`^ *-(?:[ \t]+[&!][^ \t]*)*[ \t]*(?:#.*)?$`)
)

// dash finds the dash of the entry whose mapping is at c: its line and its indentation. The dash starts the
// line the mapping starts on, or it is alone on a line above, with only blank lines and comments between.
func (m *mapper) dash(c *yaml.Node) (line, column int, err error) {
	first := m.line(c.Line)
	if dashFirst.MatchString(first) {
		return c.Line, indent(first), nil
	}
	if indent(first) == c.Column-1 { // the mapping starts its line: the dash is above
		for i := c.Line - 1; i >= 1; i-- {
			l := m.line(i)
			if dashAlone.MatchString(l) {
				return i, indent(l), nil
			}
			if !between(l) {
				break
			}
		}
	}
	return 0, 0, m.errAt(c.Line, "the graph editor cannot find the dash of this entry of a list")
}

// child gives the value of a key of the mapping at at, or nil when the mapping has no such key, and the last
// line the value may reach: the line before the mapping's next key, or limit when the key is the last.
func child(at *yaml.Node, key string, limit int) (*yaml.Node, int) {
	for i := 0; i+1 < len(at.Content); i += 2 {
		if at.Content[i].Value != key {
			continue
		}
		if i+2 < len(at.Content) {
			limit = at.Content[i+2].Line - 1
		}
		return at.Content[i+1], limit
	}
	return nil, limit
}

// has says whether the file gives the mapping at at the key.
func has(at *yaml.Node, key string) bool {
	v, _ := child(at, key, 0)
	return v != nil
}

// line gives line i of the file, counted from 1, and nothing for a line the file does not have.
func (m *mapper) line(i int) string {
	if i < 1 || i > len(m.lines) {
		return ""
	}
	return m.lines[i-1]
}

// end gives the last line of an entry: the last line it may reach, less the lines at the end of that stretch
// that stand between the entry and what follows it. It is never before the last line of the entry's last value,
// where a line may look like a comment and be text.
func (m *mapper) end(e entry) (int, error) {
	floor, err := m.lastValue(e)
	if err != nil {
		return 0, err
	}
	end := min(e.limit, len(m.lines))
	if end < floor {
		return 0, m.errAt(e.line, "the graph editor cannot find where this entry of a list ends")
	}
	for end > floor && between(m.line(end)) {
		end--
	}
	return end, nil
}

// blank says whether a line holds nothing but spaces and tabs. YAML takes no other character for blank: a
// no-break space, or any other space of Unicode, is text.
func blank(line string) bool { return strings.Trim(line, " \t") == "" }

// between says whether a line holds nothing of a node: it is blank, a comment alone, or the end of the document
// (three dots at the start of the line).
func between(line string) bool {
	if blank(line) || strings.HasPrefix(strings.TrimLeft(line, " \t"), "#") {
		return true
	}
	rest, dots := strings.CutPrefix(line, "...")
	return dots && (rest == "" || rest[0] == ' ' || rest[0] == '\t')
}

// lastValue gives the last line of the last value of an entry. A plain value ends on a line that is no comment,
// so end finds it; a quoted value and a block scalar may end on a line that starts with #, so their last line is
// found here.
func (m *mapper) lastValue(e entry) (int, error) {
	n := e.at
	for len(n.Content) > 0 {
		n = n.Content[len(n.Content)-1]
	}
	switch {
	case n.Kind != yaml.ScalarNode: // an alias, or a list or mapping with nothing in it
		return n.Line, nil
	case n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0:
		return m.quoteEnd(n)
	case n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		return m.blockEnd(n, e.limit)
	}
	return n.Line, nil
}

// quoteEnd gives the line a quoted value closes on. The library gives the place of the value's first character,
// in characters of its line; with an anchor or a tag that is not the quote, and the value is not mapped.
func (m *mapper) quoteEnd(n *yaml.Node) (int, error) {
	quote := '"'
	if n.Style&yaml.SingleQuotedStyle != 0 {
		quote = '\''
	}
	text := []rune(m.line(n.Line))
	if n.Column > len(text) || text[n.Column-1] != quote {
		return 0, m.errAt(n.Line, "a quoted value with an anchor or a tag ends a node: the graph editor cannot tell where the value ends")
	}
	i := n.Column // the character after the opening quote
	for line := n.Line; line <= len(m.lines); line++ {
		for ; i < len(text); i++ {
			switch {
			case quote == '"' && text[i] == '\\':
				i++ // the character a backslash escapes, which may be a quote
			case quote == '\'' && text[i] == quote && i+1 < len(text) && text[i+1] == quote:
				i++ // two single quotes are one quote of the text
			case text[i] == quote:
				return line, nil
			}
		}
		text, i = []rune(m.line(line+1)), 0
	}
	return 0, m.errAt(n.Line, "the graph editor cannot find where this quoted value closes")
}

// blockHeader is the header of a block scalar with no indentation indicator, and what may follow it on its line.
var blockHeader = regexp.MustCompile(`^[|>][+-]?[ \t]*(?:#.*)?$`)

// blockHolder is what stands before the header of a block scalar this code maps: the dash or the key that holds
// the scalar, at the start of the line.
var blockHolder = regexp.MustCompile(`^ *(?:-|[A-Za-z_][A-Za-z0-9_-]*:)[ \t]+$`)

// blockEnd gives the last line of the text of a block scalar (| or >) that is the last value of an entry, which
// may reach the line limit. The text is the lines after the header that are indented as the first of them,
// with the blank lines among them, and such a line is text even when it starts with #. The first line of the
// text is indented more than the dash or the key that holds the scalar; a line that is not belongs to what
// follows, and the scalar has no text. The code knows that dash or key only when it starts the header's line,
// and the indentation of the text only when the header gives none: any other block scalar is not mapped.
//
// Two rules of the library for a line of spaces are held here. Among the text, the spaces and tabs of a line
// past the indentation of the text are text, so such a line may be the last of the scalar. Before the text, the
// longest blank line sets the indentation when it is longer than that of the first line that is not blank, and
// then that line is no text: the scalar has none.
func (m *mapper) blockEnd(n *yaml.Node, limit int) (int, error) {
	head := []rune(m.line(n.Line))
	if n.Column > len(head) || !blockHeader.MatchString(string(head[n.Column-1:])) || !blockHolder.MatchString(string(head[:n.Column-1])) {
		return 0, m.errAt(n.Line, "a block scalar with an indentation indicator, an anchor or a tag, or apart from its key or dash, ends a node: the graph editor cannot tell where its text ends")
	}
	last, holder, text, lead := n.Line, indent(m.line(n.Line)), -1, 0
	for i := n.Line + 1; i <= limit; i++ {
		l := m.line(i)
		switch {
		case blank(l) && text < 0:
			lead = max(lead, len(l))
			continue
		case blank(l):
			if len(l) > text {
				last = i
			}
			continue
		}
		if text < 0 {
			if indent(l) <= holder || indent(l) < lead {
				break // the scalar has no text
			}
			text = indent(l) // the first line of the text sets its indentation
		}
		if indent(l) < text {
			break
		}
		last = i
	}
	return last, nil
}

// indent counts the spaces a line starts with.
func indent(line string) int { return len(line) - len(strings.TrimLeft(line, " ")) }
