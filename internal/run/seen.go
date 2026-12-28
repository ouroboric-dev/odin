package run

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"

	"github.com/ouroboric-dev/odin/internal/shell"
)

// StopRecord is what the stop that a run waits at showed, and the code that an answer to it carries (change
// a-run-that-waits R1). A stop that an older ygg made has none, and takes no answer until a resume made one.
type StopRecord struct {
	Code string    `json:"code"` // 8 hex digits of the run id, the node, the approval point, At and Revision
	At   time.Time `json:"at"`   // when the record was made: not the time of the gate_pending line, which is logged later
	// Revision is raised by each answer that leaves the run at the stop, and by a resume that recorded a change.
	Revision int                `json:"revision,omitempty"`
	Shown    []gungnir.SeenItem `json:"shown,omitempty"`
}

// PublishedFile is a file that a publish node wrote in the project.
type PublishedFile struct {
	Path   string `json:"path"` // in the project, as a slash path
	SHA256 string `json:"sha256"`
}

// NewStop gives the run the record of a stop at node for the approval point point, with its code and nothing shown yet.
func (s *State) NewStop(node string, point gungnir.Gate) {
	s.Stop = &StopRecord{At: time.Now().UTC()}
	s.Stop.Code = stopCode(s.ID, node, point, s.Stop)
}

// Reissue gives the stop that the run waits at a new code. node and point are the stop's.
func (s *State) Reissue(node string, point gungnir.Gate) {
	s.Stop.Revision++
	s.Stop.Code = stopCode(s.ID, node, point, s.Stop)
}

func stopCode(id, node string, point gungnir.Gate, stop *StopRecord) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\n%s\n%s\n%s\n%d", id, node, point, stop.At.Format(time.RFC3339Nano), stop.Revision))
	return hex.EncodeToString(sum[:4])
}

// Answer is Command for verb, "run approve" or "run reject", at the approval point gate: the gate, the code of the
// stop with --seen, and then args. It is what is printed; a line that is saved is Command's, and gets the code when it
// is printed (WithCode).
func (s *State) Answer(verb, gate string, args ...string) string {
	words := []string{gate}
	if s.Stop != nil {
		words = append(words, "--seen", s.Stop.Code)
	}
	return s.Command(verb, append(words, args...)...)
}

// ownArgs is what Command can put behind the command of an answer between two parts, to the end of a line: each word as
// package shell writes it.
var ownArgs = regexp.MustCompile(`^(?: --(?:live|part|merged|project) (?:[` + shell.Unquoted + `]|'[^']*'|\\['\\])+)*$`)

// WithCode is line, a saved line that names a command for an answer between two parts, with the code of the stop that
// the run waits at in that command. Only the command that ends the line is Odin's: what a plan says comes before it,
// may quote a command, and stays as it is.
func (s *State) WithCode(line string) string {
	if s.Stop == nil {
		return line
	}
	command := Command("", "run approve", s.ID, string(gungnir.GatePartDone))
	at := strings.LastIndex(line, command)
	if at < 0 || !ownArgs.MatchString(line[at+len(command):]) {
		return line
	}
	at += len(command)
	return line[:at] + " " + SeenArgs(s.Stop.Code) + line[at:]
}

// SeenArgs is the two words that give the code of a stop to an answer, as a printed command has them.
func SeenArgs(code string) string { return strings.Join([]string{"--seen", code}, " ") }
