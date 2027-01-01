package gateway

// gateway.jsonl in the run's folder (change credential-gateway-claude-code, R22), one JSON object a line. Its values
// come from the gateway's lines, and what a session wrote can be among them: the token and every placeholder are taken
// out of each, and no header's value is kept but the one of R20.

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	sessionLines  = 200         // for one session, and then one that says how many were left out
	strangerLines = 100         // of the refusals with no live placeholder, and then lines that count the rest
	restEvery     = time.Minute // at most one of those
)

type entry struct {
	Time      string `json:"time"`
	Event     string `json:"event"`
	Endpoint  string `json:"endpoint"`
	Session   string `json:"session,omitempty"`
	Path      string `json:"path,omitempty"`
	Model     string `json:"model,omitempty"`
	Status    int    `json:"status,omitempty"`
	Type      string `json:"type,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Refused   string `json:"refused,omitempty"`
	Ratelimit string `json:"ratelimit,omitempty"`
	Reason    string `json:"reason,omitempty"`
	N         int    `json:"n,omitempty"`
}

// logFile is the one log of a run, which its gateways share. What a session writes to one gateway can hold what is another's,
// so the secrets of all are taken out of every line. A nil one writes nothing, and so does a journal of it.
type logFile struct {
	mu      sync.Mutex
	f       *os.File
	now     func() time.Time
	secrets []string
	failed  error // of the first write that failed
}

// journal is what the log keeps for the gateway of one endpoint. A nil journal writes nothing, and every method takes it.
type journal struct {
	*logFile
	endpoint string
	lines    map[string]int // by session
	left     map[string]int // by session: the lines past its limit
	alone    int            // the refusals with no live placeholder that have a line
	rest     int            // and those since the last line that counted them
	counted  time.Time      // when that line was written, or the last refusal with a line of its own
}

func openLog(path string, now func() time.Time, tokens []string) (*logFile, error) {
	if path == "" {
		return nil, nil //nolint:nilnil // no log
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // the path is in the run's folder
	if err != nil {
		return nil, fmt.Errorf("the gateway's log: %w", err)
	}
	return &logFile{f: f, now: now, secrets: slices.DeleteFunc(slices.Clone(tokens), func(t string) bool { return t == "" })}, nil // an endpoint can need none
}

// of is the journal of the gateway of an endpoint.
func (l *logFile) of(endpoint string) *journal {
	if l == nil {
		return nil
	}
	return &journal{logFile: l, endpoint: endpoint, lines: map[string]int{}, left: map[string]int{}}
}

func (l *logFile) close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return errors.Join(l.failed, l.f.Close())
}

// secret adds a value that no line may hold.
func (j *journal) secret(s string) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.secrets = append(j.secrets, s)
}

// write adds one line; the caller holds j.mu.
func (j *journal) write(e entry) {
	e.Time, e.Endpoint = j.now().UTC().Format(time.RFC3339), j.endpoint
	for _, v := range []*string{&e.Path, &e.Model, &e.Type, &e.Kind, &e.Refused, &e.Ratelimit, &e.Reason} {
		for _, secret := range j.secrets {
			*v = strings.ReplaceAll(*v, secret, "[removed]")
		}
	}
	// The gateway takes these two from the provider's answer: nothing but its own form of them goes into the log.
	if !ownForm(e.Type, 64) {
		e.Type = "other"
	}
	if !ownForm(e.Ratelimit, 32) {
		e.Ratelimit = "other"
	}
	b, err := json.Marshal(e)
	if err == nil {
		_, err = j.f.Write(append(b, '\n'))
	}
	if err != nil && j.failed == nil {
		j.failed = fmt.Errorf("the gateway's log: %w", err)
	}
}

// ownForm says whether s has the form of the gateway's own words: a-z and _, and at most n of them.
func ownForm(s string, n int) bool {
	return len(s) <= n && !strings.ContainsFunc(s, func(r rune) bool { return (r < 'a' || r > 'z') && r != '_' })
}

// ofSession adds a line of a session, within its limit; the caller holds j.mu.
func (j *journal) ofSession(e entry) {
	if j.lines[e.Session] >= sessionLines {
		j.left[e.Session]++
		return
	}
	j.lines[e.Session]++
	j.write(e)
}

// line adds what the log keeps of one line of the gateway: a refusal, the header's value of a 429, and the counts of a
// session's end.
func (j *journal) line(l Line) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	switch {
	case l.Refused != nil && l.Refused.Name == "":
		j.stranger(*l.Refused)
	case l.Refused != nil:
		a := l.Refused
		j.ofSession(entry{Event: "refused", Session: a.Name, Path: a.Path, Status: a.Status, Kind: a.Kind, Refused: a.Refused})
	case l.Answered != nil && l.Answered.Ratelimit != "":
		a := l.Answered
		j.ofSession(entry{Event: "ratelimit", Session: a.Name, Path: a.Path, Model: a.Model, Status: a.Status, Type: a.Type,
			Ratelimit: a.Ratelimit})
	case l.Ended != nil:
		for _, c := range l.Ended.Counts {
			// The counts are the session's sum, not one line for each thing it did: they are outside its limit.
			j.write(entry{Event: "count", Session: l.Ended.Name, Path: c.Path, Model: c.Model, Status: c.Status, N: c.N})
		}
	}
}

// stranger adds a refusal with no live placeholder; the caller holds j.mu.
func (j *journal) stranger(a Answer) {
	if j.alone < strangerLines {
		j.alone++
		j.counted = j.now()
		j.write(entry{Event: "refused", Path: a.Path, Status: a.Status, Kind: a.Kind, Refused: a.Refused})
		return
	}
	j.rest++
	if j.now().Sub(j.counted) >= restEvery {
		j.count()
	}
}

// count writes how many refusals were left out since the last such line; the caller holds j.mu.
func (j *journal) count() {
	if j.rest == 0 {
		return
	}
	j.write(entry{Event: "refused-rest", N: j.rest})
	j.rest, j.counted = 0, j.now()
}

func (j *journal) restart(n int, reason string) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.write(entry{Event: "restart", N: n, Reason: reason})
}

// gaveUp writes that the gateway cannot be started again.
func (j *journal) gaveUp(times int, reason string) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.write(entry{Event: "gave-up", N: times, Reason: reason})
}

// forget ends the lines of a session.
func (j *journal) forget(session string) {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.leftOut(session)
}

func (j *journal) leftOut(session string) {
	if n := j.left[session]; n > 0 {
		j.write(entry{Event: "left-out", Session: session, N: n})
		delete(j.left, session)
	}
}

// flush writes what was counted and not yet written, when the gateway ends.
func (j *journal) flush() {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.count()
}

// end writes what is left to say when the gateway is closed.
func (j *journal) end() {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, s := range slices.Sorted(maps.Keys(j.left)) {
		j.leftOut(s)
	}
	j.count()
}
