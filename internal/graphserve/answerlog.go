package graphserve

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/ouroboric-dev/odin/internal/run"
)

// The answer log (DD-T05): what the process of an approve or reject prints goes to answer-<gate>.log in the run's
// folder, so a command that fails before its first ledger line (a held lock, a bad config) still says why. The run
// view reads the file (internal/runview/answers.go). What the process of a dashboard's clean (RC-T05) prints goes to
// clean.log of the run's folder: a clean that removes the folder leaves its result in the index, one that fails leaves
// its words there.
const (
	maxAnswerLog   = 64 << 10 // a log longer than this when an answer starts is begun again
	maxAnswerBytes = 32 << 10 // the most one answer keeps of what its process prints
	maxGateName    = 64
)

// AnswerLog is the OutputSink of the graph editor and the dashboard: it opens <project>/.factory/runs/<id>/answer-<gate>.log,
// or clean.log for the verb clean, which names no gate, appends a line "--- <verb> <time>", and gives the write end of
// a pipe that a goroutine copies into the file, keeping at most maxAnswerBytes of this answer. The file closes when the process ends and the server closes the end it holds.
// Nothing is made outside the run's folder, and a link, in the folder's path or as the log, is refused.
func AnswerLog(project, id, gate, verb string) (*os.File, error) {
	if !run.ValidID(id) {
		return nil, fmt.Errorf("%q is not a run id", id)
	}
	name := "answer-" + gateFileName(gate) + ".log"
	switch {
	case verb == "clean" && gate != "":
		return nil, fmt.Errorf("a clean answers no gate, and %q is one", gate)
	case verb == "clean":
		name = "clean.log" // never a gate's: those all begin answer-
	case verb != "approve" && verb != "reject":
		return nil, fmt.Errorf("%q is not a verb of an answer or a clean", verb)
	}
	// The run's folder is reached through the project's own root, one part at a time, so that no part can be a link
	// and nothing can lead out of the project.
	proj, err := os.OpenRoot(project)
	if err != nil {
		return nil, err
	}
	defer proj.Close()
	at := ""
	for _, part := range []string{".factory", "runs", id} {
		at = path.Join(at, part)
		info, err := proj.Lstat(at)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() { // a link is not a folder to Lstat
			return nil, fmt.Errorf("%s is not a folder: the answer log is made in a run's own folder only", part)
		}
	}
	root, err := proj.OpenRoot(at)
	if err != nil {
		return nil, err
	}
	defer root.Close()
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
