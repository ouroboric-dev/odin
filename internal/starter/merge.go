package starter

import (
	"bytes"
	"strings"
)

// IgnorePath is the one starter file that is merged by lines, never written whole or replaced: the product's own
// .gitignore holds lines of its own (init's .factory/ among them) that no template knows.
const IgnorePath = ".gitignore"

// MergeLines returns have with each line of want that have lacks appended, and the lines it added. A line of want
// is one that is not blank and not a comment; it counts as present when a line of have is the same once spaces are
// trimmed (comments of have never match). have's own lines and order are kept, and nothing is removed. Added lines
// end as have's lines do: CRLF if have holds a CRLF, else LF; a last line of have with no end gets one first. Nothing
// is added, and have is returned as it is, when have holds every line.
func MergeLines(have []byte, want string) (merged []byte, added []string) {
	present := map[string]bool{}
	for _, l := range strings.Split(string(have), "\n") {
		present[strings.TrimSpace(l)] = true
	}
	for _, l := range strings.Split(want, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || present[l] {
			continue
		}
		present[l] = true
		added = append(added, l)
	}
	if len(added) == 0 {
		return have, nil
	}
	eol := "\n"
	if bytes.Contains(have, []byte("\r\n")) {
		eol = "\r\n"
	}
	out := bytes.Clone(have)
	if len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, eol...)
	}
	for _, l := range added {
		out = append(out, l+eol...)
	}
	return out, added
}
