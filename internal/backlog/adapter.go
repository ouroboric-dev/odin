package backlog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
)

// Timeout is how long an adapter may run for one request. Only tests change it.
var Timeout = 60 * time.Second

// AnswerError is an error the tracker answered with.
type AnswerError struct{ Err gungnir.TrackerError }

func (e *AnswerError) Error() string {
	s := "the tracker answered " + string(e.Err.Kind) + ": " + e.Err.Message
	switch e.Err.Kind {
	case gungnir.TrackerErrorMoved:
		s += "; the item is now in " + e.Err.State
	case gungnir.TrackerErrorUnknownState:
		if len(e.Err.States) > 0 {
			s += "; the tracker's states: " + strings.Join(e.Err.States, ", ")
		}
	}
	return s
}

// mappedStates lists every state word of the stage map, each once, in stage flow order and then map order.
func (c *Config) mappedStates() []string {
	var words []string
	for _, stage := range gungnir.AllTrackerStages() {
		for _, w := range c.Tracker.Stages[stage] {
			if !slices.Contains(words, w) {
				words = append(words, w)
			}
		}
	}
	return words
}

// Do runs the adapter once with req and returns its checked answer.
func (c *Config) Do(ctx context.Context, req gungnir.TrackerRequest) (gungnir.TrackerAnswer, error) {
	req.Version = gungnir.TrackerProtocolVersion
	req.MappedStates = c.mappedStates()
	req.Target = &gungnir.TrackerTarget{Scope: c.Entry.Scope, URL: c.Entry.URL}
	in, err := json.Marshal(req)
	if err != nil {
		return gungnir.TrackerAnswer{}, err
	}

	tctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	var out bytes.Buffer
	cmd := exec.CommandContext(tctx, c.Entry.Command) //nolint:gosec // the operator's own factory.yaml names the program
	cmd.Dir = c.Project
	cmd.Env = c.Env
	cmd.Stdin = bytes.NewReader(in)
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 2 * time.Second
	runErr := cmd.Run()
	if errors.Is(tctx.Err(), context.DeadlineExceeded) {
		return gungnir.TrackerAnswer{}, fmt.Errorf("the adapter %s timed out after %gs", c.Entry.Command, Timeout.Seconds())
	}

	data := out.Bytes()
	if c.Token != "" {
		data = bytes.ReplaceAll(data, []byte(c.Token), []byte("[REDACTED]"))
	}
	bad := func(detail string) error {
		return fmt.Errorf("the answer of the adapter %s to %s is missing or does not parse: %s", c.Entry.Command, req.Op, detail)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		if runErr != nil {
			return gungnir.TrackerAnswer{}, bad(redact(runErr.Error(), c.Token))
		}
		return gungnir.TrackerAnswer{}, bad("the adapter printed nothing")
	}
	var ans gungnir.TrackerAnswer
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&ans); err != nil {
		return gungnir.TrackerAnswer{}, bad(err.Error())
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return gungnir.TrackerAnswer{}, bad("more than one JSON value")
	}
	if ans.Op != req.Op {
		return gungnir.TrackerAnswer{}, bad(fmt.Sprintf("the answer is for the op %q", ans.Op))
	}
	if ans.Version != gungnir.TrackerProtocolVersion {
		return gungnir.TrackerAnswer{}, bad(fmt.Sprintf("the answer has the version %d", ans.Version))
	}
	if ans.Error != nil {
		return gungnir.TrackerAnswer{}, &AnswerError{Err: *ans.Error}
	}
	if ans.Item != nil {
		if err := ans.Item.Check(); err != nil {
			return gungnir.TrackerAnswer{}, bad(fmt.Sprintf("item %q: %v", ans.Item.Key, err))
		}
	}
	for _, it := range ans.Items {
		if err := it.Check(); err != nil {
			return gungnir.TrackerAnswer{}, bad(fmt.Sprintf("item %q: %v", it.Key, err))
		}
	}
	return ans, nil
}

func redact(s, token string) string {
	if token == "" {
		return s
	}
	return strings.ReplaceAll(s, token, "[REDACTED]")
}

// Describe asks the adapter what it is and what it can do, and checks it serves the umbrella's tracker type.
func (c *Config) Describe(ctx context.Context) (gungnir.TrackerAnswer, error) {
	ans, err := c.Do(ctx, gungnir.TrackerRequest{Op: gungnir.TrackerOpDescribe})
	if err != nil {
		return ans, err
	}
	if ans.Tracker != c.Tracker.Type {
		return ans, refuse("the adapter %s serves the tracker %s, but umbrella.yaml's tracker block says %s", c.Entry.Command, ans.Tracker, c.Tracker.Type)
	}
	return ans, nil
}

// Require refuses when the adapter's describe answer does not allow ability: add, delete, comment, edit or state.
func Require(can *gungnir.TrackerCan, ability string) error {
	var ok bool
	if can != nil {
		switch ability {
		case "add":
			ok = can.Add
		case "delete":
			ok = can.Delete
		case "comment":
			ok = can.Comment
		case "edit":
			ok = can.Edit
		case "state":
			ok = can.State
		}
	}
	if ok {
		return nil
	}
	return refuse("the adapter cannot %s (describe says can.%s is false)", ability, ability)
}
