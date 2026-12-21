// Package runname holds the rules for the name a run shows: a rename, a reference with a title, or the brief's heading.
package runname

import (
	"io"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxName      = 80
	maxHeadBytes = 64 << 10
)

// Inputs are the texts Shown chooses from.
type Inputs struct {
	Rename, Reference, Title, Heading string
}

// Heading is the text of the first ATX heading line (1 to 6 #) of a brief, trimmed, or "".
func Heading(brief string) string {
	for _, line := range strings.Split(brief, "\n") {
		line = strings.TrimRight(line, "\r")
		n := 0
		for n < len(line) && line[n] == '#' {
			n++
		}
		if n >= 1 && n <= 6 && n < len(line) && line[n] == ' ' {
			return strings.TrimSpace(line[n:])
		}
	}
	return ""
}

// HeadingOfFile is the Heading of the first 64 KiB of a regular file, or "".
func HeadingOfFile(path string) string {
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(path) //nolint:gosec // the caller names the brief; Lstat above refused all but a regular file
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxHeadBytes))
	if err != nil {
		return ""
	}
	return Heading(string(b))
}

// Reference is the capture group of pattern (exactly one group) in the heading, or "".
func Reference(pattern, heading string) string {
	if pattern == "" || heading == "" {
		return ""
	}
	re, err := regexp.Compile(pattern)
	if err != nil || re.NumSubexp() != 1 {
		return ""
	}
	m := re.FindStringSubmatch(heading)
	if m == nil {
		return ""
	}
	return m[1]
}

// Valid reports whether name may be shown as a run's name.
func Valid(name, user string) bool {
	if name == "" || utf8.RuneCountInString(name) > maxName {
		return false
	}
	if strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, "~") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	rs := []rune(name)
	if len(rs) >= 2 && rs[1] == ':' && unicode.IsLetter(rs[0]) && rs[0] < utf8.RuneSelf {
		return false
	}
	return !hasWord(rs, []rune(user))
}

func hasWord(text, word []rune) bool {
	if len(word) == 0 {
		return false
	}
	text = []rune(strings.ToLower(string(text)))
	word = []rune(strings.ToLower(string(word)))
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for i := 0; i+len(word) <= len(text); i++ {
		if string(text[i:i+len(word)]) != string(word) {
			continue
		}
		if i > 0 && isWord(text[i-1]) {
			continue
		}
		if j := i + len(word); j < len(text) && isWord(text[j]) {
			continue
		}
		return true
	}
	return false
}

// Shown is the name to show: the rename, else "reference title", else the heading, else "".
func Shown(in Inputs, user string) string {
	if Valid(in.Rename, user) {
		return in.Rename
	}
	if in.Title != "" {
		joined := in.Title
		ok := Valid(in.Title, user)
		if in.Reference != "" {
			joined = in.Reference + " " + in.Title
			ok = ok && Valid(in.Reference, user) && Valid(joined, user)
		}
		if ok {
			return joined
		}
	}
	if Valid(in.Heading, user) {
		return in.Heading
	}
	return ""
}

// Fallback is the text shown when no name applies: the run id's date and the graph.
func Fallback(id, graph string) string {
	// The id's time is read here, not by runindex.IDTime: runindex imports run, and run imports this package.
	if len(id) < 15 {
		return graph
	}
	t, err := time.Parse("20060102-150405", id[:15])
	if err != nil {
		return graph
	}
	return t.Format("2006-01-02") + " " + graph
}
