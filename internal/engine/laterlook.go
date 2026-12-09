package engine

import (
	"bufio"
	"context"
	"errors"
	"io"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/leaf"
)

// Changed says which lines of the leaf changed between the commit of the attempt the reviewer last looked at and
// the leaf's commit now (spec §4.6): the loop bounds a later look's new findings by them. It reads the same look
// as the reviewer's change input (lookOf), so the two can't disagree. It is not known where that look has no
// commit: a run state written before the commits were kept, or a leaf the run does not track. Then the look is
// judged as a first look. A diff that git can't compute is not known either, and the ledger says why: nothing is
// lowered on a guess.
//
// Each file is named as git names it, from the leaf's root, and once more with the leaf's folder before it: a
// reviewer may write either.
func (l *loopSteps) Changed(ctx context.Context, attempt int, reviewer string, looked int) (jormungandr.Changed, bool, error) {
	look := lookOf(l.rec, reviewer, attempt)
	if look.commit == "" || look.attempt != looked {
		return nil, false, nil
	}
	changed, err := l.changedSince(ctx, look.commit)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, err
		}
		why := clip(strings.Join(strings.Fields(err.Error()), " "), 160)
		return nil, false, l.r.Log(gungnir.Event{Name: gungnir.EventLoopAttempt, Node: l.n.ID, Attempt: attempt,
			Result: "lines changed since the last look of " + reviewer + " not computed, so its look is not bounded: " + why})
	}
	out := jormungandr.Changed{}
	for file, spans := range changed {
		out[file] = spans
		out[path.Join(l.n.Repo, file)] = spans
	}
	return out, true, nil
}

// changedSince is the changed lines of the leaf from commit from to its commit now. Host git computes the diff with
// no context, and with nothing of the leaf running (diffArgs).
func (l *loopSteps) changedSince(ctx context.Context, from string) (jormungandr.Changed, error) {
	lf, err := l.r.Leaf(l.n.Repo)
	if err != nil {
		return nil, err
	}
	head, err := lf.Head(ctx)
	if err != nil {
		return nil, err
	}
	return diffLines(ctx, lf, from, head)
}

func diffLines(ctx context.Context, lf *leaf.Leaf, from, to string) (jormungandr.Changed, error) {
	var changed jormungandr.Changed
	err := lf.Pipe(ctx, func(rd io.Reader) error {
		var rerr error
		changed, rerr = changedLines(rd)
		return rerr
	}, diffCmd("--unified=0", from, to)...)
	return changed, err
}

// hunk is the header of a hunk of a patch with no context: the lines it takes from the old side, and where the
// lines it writes stand on the new side.
var hunk = regexp.MustCompile(`^@@ -[0-9]+(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@`)

// changedLines reads a patch that git made with no context (diffArgs and --unified=0) and returns, for each file
// of it, the lines of the new side that the change wrote. Where a hunk only takes lines away, it gives the lines
// that now stand beside the gap: the one before it and the one after. A file with no hunk on the new side (one
// that was removed, a change of mode, a binary file) is in the result with no line.
//
// A line of a hunk's body can look like a header, so the body is counted, not read: the header says how many
// lines it has.
func changedLines(rd io.Reader) (jormungandr.Changed, error) {
	changed := jormungandr.Changed{}
	br := bufio.NewReaderSize(rd, 64<<10)
	file, gone, body := "", false, 0
	for {
		line, more, err := br.ReadLine()
		if errors.Is(err, io.EOF) {
			return changed, nil
		}
		if err != nil {
			return nil, err
		}
		text := string(line)
		for more { // the rest of a line longer than the buffer: only its start is read
			if _, more, err = br.ReadLine(); err != nil {
				return nil, err
			}
		}
		switch {
		case body > 0 && strings.HasPrefix(text, `\`):
			// "\ No newline at end of file" is no line of the body.
		case body > 0:
			body--
		case strings.HasPrefix(text, "diff --git "):
			file, gone = pieceName(text), false
			if _, ok := changed[file]; !ok {
				changed[file] = nil
			}
		case file == "":
		case text == "+++ /dev/null":
			gone = true // the file was removed: no line of it is left to be near
		default:
			m := hunk.FindStringSubmatch(text)
			if m == nil {
				continue // a line of the file's header
			}
			start, n := count(m[2]), count(m[3])
			body = count(m[1]) + n
			switch {
			case n > 0:
				changed[file] = append(changed[file], jormungandr.Span{From: start, To: start + n - 1})
			case !gone:
				// Lines were taken away after line start: that line and the next one now stand beside the gap.
				changed[file] = append(changed[file], jormungandr.Span{From: max(start, 1), To: start + 1})
			}
		}
	}
}

// count is a number of a hunk's header; one that is left out is 1.
func count(s string) int {
	if s == "" {
		return 1
	}
	n, _ := strconv.Atoi(s)
	return n
}
