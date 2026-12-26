package shell

import (
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Own is a text of Odin's own with line breaks of its own, which Tell leaves as it is.
type Own string

// Tell is fmt.Fprintf for what a command says to a person. The lines of the format are Odin's. A value may come from elsewhere, such
// as an error that holds what a program printed: each further line of it is indented, so that no line of it starts a line.
func Tell(w io.Writer, format string, args ...any) {
	for i, a := range args {
		switch a.(type) {
		case Own, int: // an int may be the width of another value
		default:
			args[i] = below{a}
		}
	}
	fmt.Fprintf(w, format, args...)
}

// below prints its value with each line after the first indented, and with no line break at the end. A carriage return before a
// line break is part of it.
type below struct{ value any }

func (b below) Format(f fmt.State, verb rune) {
	text := fmt.Sprintf(fmt.FormatString(f, verb), b.value)
	for i, line := range strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n"), "\n") {
		if i > 0 {
			fmt.Fprint(f, "\n")
			if line != "" {
				fmt.Fprint(f, "  ")
			}
		}
		fmt.Fprint(f, line)
	}
}

// Screen is a writer to a terminal, which acts on nothing that is written: a control character, a character that turns the
// direction of the text and a byte that is no character are escaped, as Shown does. A line break and a tab stay. In a text that is
// JSON, the escapes stand for the characters. It is safe for use by several writers at once.
type Screen struct {
	mu   sync.Mutex
	w    io.Writer
	rest []byte // the start of a character whose end was not written yet
}

// NewScreen is a Screen that writes to w.
func NewScreen(w io.Writer) *Screen { return &Screen{w: w} }

func (s *Screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(p), s.write(append(s.rest, p...), false)
}

// Flush writes the start of a character that nothing followed.
func (s *Screen) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.write(s.rest, true) // nobody is left to tell
}

func (s *Screen) write(p []byte, end bool) error {
	out := make([]byte, 0, len(p))
	for len(p) > 0 && (end || utf8.FullRune(p)) {
		r, n := utf8.DecodeRune(p)
		switch {
		case r == utf8.RuneError && n == 1:
			out = fmt.Appendf(out, `\x%02x`, p[0])
		case r == '\n' || r == '\t' || !acts(r):
			out = append(out, p[:n]...)
		case r < ' ':
			q := strconv.Quote(string(r))
			out = append(out, q[1:len(q)-1]...)
		default:
			out = fmt.Appendf(out, `\u%04x`, r)
		}
		p = p[n:]
	}
	s.rest = append([]byte(nil), p...)
	if len(out) == 0 {
		return nil
	}
	_, err := s.w.Write(out)
	return err
}

// acts reports whether a terminal may act on r, or take it for a line break.
func acts(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r)
}

// colours matches the sequences with which a program colours its output, moves in it or sets a title.
var colours = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)

// Log is the output of a program that a person asks to see: it keeps its lines, and loses its colours and each other character on
// which a terminal acts.
func Log(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(colours.ReplaceAllString(s, ""))
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && acts(r) {
			return -1
		}
		return r
	}, s)
}
