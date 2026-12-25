package runview

import (
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/metrics"
)

// What the approve and reject routes of the graph editor leave in a run's folder (DD-T05): answer-<gate>.log, one per
// gate, each answer after a line "--- <verb> <time>" followed by what the process printed. The view reads each file
// the way it reads the ledger (openIn: no link on the path, a regular file) and gives the last answer of each.
const (
	answerPrefix   = "answer-"
	answerSuffix   = ".log"
	maxAnswerFile  = 1 << 20 // a file larger than this is not read
	answerTail     = 64 << 10
	maxAnswerLines = 8 // the last lines of an answer's output that the view keeps
	maxAnswerText  = maxNote
)

var (
	answerHead = regexp.MustCompile(`^--- (approve|reject) (\S+)$`)
	ansiCode   = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)`)
)

// answers reads the answer logs of the run: nil when there is none. A file that is a link, not a regular file, too
// large or of no answer is left out; a reason that names a path is never given. live says that a process holds the run's
// lock, or that it cannot be told: the newest answer, whose process that is, is then not called ended.
func answers(at runAt, live bool) []schema.RunViewAnswer {
	d, err := openIn(at.project, at.rel(""), folder)
	if err != nil {
		return nil
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close() // a read-only folder: a close error loses nothing
	if err != nil {
		return nil
	}
	var out []schema.RunViewAnswer
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, answerPrefix) || !strings.HasSuffix(name, answerSuffix) || len(name) <= len(answerPrefix+answerSuffix) {
			continue
		}
		if a, ok := readAnswer(at, name); ok {
			a.Gate = metrics.Clean(strings.TrimSuffix(strings.TrimPrefix(name, answerPrefix), answerSuffix))
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil
	}
	slices.SortFunc(out, func(a, b schema.RunViewAnswer) int {
		switch {
		case a.Since != nil && b.Since != nil && !a.Since.Equal(*b.Since):
			return a.Since.Compare(*b.Since)
		case a.Since == nil && b.Since != nil:
			return -1
		case a.Since != nil && b.Since == nil:
			return 1
		}
		return strings.Compare(a.Gate, b.Gate)
	})
	if live {
		out[len(out)-1].State = "running"
	}
	return out
}

// readAnswer reads the last answer of one file: its tail, from the last separator line.
func readAnswer(at runAt, name string) (schema.RunViewAnswer, bool) {
	f, err := openIn(at.project, at.rel(name), maxAnswerFile)
	if err != nil {
		return schema.RunViewAnswer{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return schema.RunViewAnswer{}, false
	}
	if info.Size() > answerTail {
		if _, err := f.Seek(info.Size()-answerTail, io.SeekStart); err != nil {
			return schema.RunViewAnswer{}, false
		}
	}
	b, err := io.ReadAll(io.LimitReader(f, answerTail+1))
	if err != nil {
		return schema.RunViewAnswer{}, false
	}
	lines := strings.Split(strings.ToValidUTF8(string(b), "?"), "\n")
	last := -1
	for i, l := range lines {
		if answerHead.MatchString(l) {
			last = i
		}
	}
	if last < 0 {
		return schema.RunViewAnswer{}, false
	}
	m := answerHead.FindStringSubmatch(lines[last])
	a := schema.RunViewAnswer{Verb: m[1], State: "ended"}
	if t, err := time.Parse(time.RFC3339, m[2]); err == nil {
		a.Since = &t
	}
	home, _ := os.UserHomeDir()
	var kept []string
	for _, l := range lines[last+1:] {
		l = ansiCode.ReplaceAllString(l, "")
		l = strings.ReplaceAll(l, at.project, ".")
		if home != "" && len(home) > 1 {
			l = strings.ReplaceAll(l, home, "~")
		}
		if l = metrics.Clean(l); l != "" {
			kept = append(kept, l)
		}
	}
	if len(kept) > maxAnswerLines {
		kept = kept[len(kept)-maxAnswerLines:]
	}
	a.Text = capText(strings.Join(kept, "\n"), maxAnswerText)
	return a, true
}

// capText cuts s to at most n bytes at a character, keeping its end, which is where a process says why it stopped.
func capText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	for len(s) > 0 && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}
