package graphserve

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/ouroboric-dev/odin/internal/run"
)

// The answer log (DD-T05): what the process of an approve or reject prints goes to answer-<gate>.log in the run's
// folder, so a command that fails before its first ledger line (a held lock, a bad config) still says why. The run
// view reads the file (internal/runview/answers.go).
const (
	maxAnswerLog   = 64 << 10 // a log longer than this when an answer starts is begun again
	maxAnswerBytes = 32 << 10 // the most one answer keeps of what its process prints
	maxGateName    = 64
)

// AnswerLog is the OutputSink of the graph editor: it opens <project>/.factory/runs/<id>/answer-<gate>.log, appends a
// line "--- <verb> <time>", and gives the write end of a pipe that a goroutine copies into the file, keeping at most
// maxAnswerBytes of this answer. The file closes when the process ends and the server closes the end it holds.
// Nothing is made outside the run's folder, and a link, in the folder's path or as the log, is refused.
func AnswerLog(project, id, gate, verb string) (*os.File, error) {
	if !run.ValidID(id) {
		return nil, fmt.Errorf("%q is not a run id", id)
	}
	if verb != "approve" && verb != "reject" {
		return nil, fmt.Errorf("%q is not a verb of an answer", verb)
	}
	dir := run.Dir(project, id)
	at := project
	for _, part := range []string{".factory", "runs", id} {
		at = filepath.Join(at, part)
		info, err := os.Lstat(at) //nolint:gosec // at is the project joined with .factory, runs and an id that run.ValidID accepted
		if err != nil {
			return nil, err
		}
		if !info.IsDir() { // a link is not a folder to Lstat
			return nil, fmt.Errorf("%s is not a folder: the answer log is made in a run's own folder only", part)
		}
	}
	root, err := os.OpenRoot(dir) //nolint:gosec // dir is the run folder of an id that run.ValidID accepted, and each part of it was checked to be a folder, not a link, above
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := "answer-" + gateFileName(gate) + ".log"
	flags := os.O_WRONLY | os.O_CREATE | os.O_APPEND | syscall.O_NOFOLLOW
	if info, err := root.Lstat(name); err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", name)
		}
		if info.Size() > maxAnswerLog {
			flags |= os.O_TRUNC
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	f, err := root.OpenFile(name, flags, 0o600)
	if err != nil {
		return nil, err
	}
	if _, err := fmt.Fprintf(f, "--- %s %s\n", verb, time.Now().UTC().Format(time.RFC3339)); err != nil {
		_ = f.Close() // the first error is the one to report
		return nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		_ = f.Close() // the first error is the one to report
		return nil, err
	}
	go func() {
		defer f.Close()
		defer r.Close()
		n, _ := io.Copy(f, io.LimitReader(r, maxAnswerBytes))
		if n == maxAnswerBytes {
			if extra, _ := io.Copy(io.Discard, r); extra > 0 { // drain: the process never blocks on a full pipe
				fmt.Fprintf(f, "\n[output cut at %d bytes]\n", maxAnswerBytes)
			}
		}
	}()
	return w, nil
}

// gateFileName is gate as a part of a file name: letters, digits, "_" and "-", the rest "_", at most maxGateName
// characters, never empty. A gate that names a path (a dot, a slash) names nothing outside the folder.
func gateFileName(gate string) string {
	var b strings.Builder
	for _, r := range gate {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= maxGateName {
			break
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}
