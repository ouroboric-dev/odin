// Package uireview is the review of the UI gate (spec §7.1): the page on which the product owner looks at the
// prototypes of a UI design and decides, the server that gives the page to a browser on this machine only, and the
// decisions file (ygg.decisions/v1) her choices become. Saving a choice approves nothing: a person runs ygg run approve
// or ygg run reject.
//
// What the page shows was written by an agent, and what it saves is read by later sessions, so neither is trusted:
// the prototypes are the pages Odin wrote (uipage), each in a frame that may run no script and has no origin, and a
// choice reaches a session only as a document of the decisions contract.
package uireview

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/design"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/views"
)

// MaxFile bounds a decisions file: ygg run approve and ygg run reject read no larger one.
const MaxFile = 64 << 10

// Encode writes v as the files of a review are written, and as the script of the exported page writes them.
func Encode(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// The verdicts a person gives, on a screen and on the design as a whole.
const (
	Approve = "approve"
	Change  = "change"
)

// Review is what the page of one UI gate shows: the design waiting at the gate, and the run's design input. Round
// counts the times the run reached the gate, so what is said of one design is never taken for the next.
type Review struct {
	Run  string
	Gate string
	// Seen is the code of the stop that waits at the gate, which a command for an answer carries with --seen; "" for
	// a stop of an older ygg.
	Seen string
	// Project is the folder that a command for the run names with --project; "" names none (run.State.CommandProject).
	Project string
	Round   int
	UI      schema.UI
	Input   *design.Input
	// Compared is what the design keeps and changes of the earlier designs of the product; nil when there is none.
	Compared *views.Comparison
	// Measured is, by screen id, the open findings of the measured check: the screen was kept with them (spec §7.1).
	// A screen with none is not in it.
	Measured map[string][]string
	// Shells is, by shell name, the open findings of the measured check on a shell of the design, drawn alone: the
	// outline was kept with them. A shell with none is not in it. The page shows them once, where it names the
	// shells, and not on the screens that name the shell.
	Shells map[string]ShellFindings
}

// Command is ygg run <verb> for the run at its gate, as a person copies it.
func (r Review) Command(verb string) string {
	return r.command(r.Project, verb)
}

// ApproveCommand and RejectCommand are the commands that an exported page shows. They name no folder: the page
// goes to another person.
func (r Review) ApproveCommand() string { return r.command("", "approve") }
func (r Review) RejectCommand() string  { return r.command("", "reject") }

func (r Review) command(project, verb string) string {
	args := []string{r.Gate}
	if r.Seen != "" {
		args = append(args, "--seen", r.Seen)
	}
	return run.Command(project, "run "+verb, r.Run, args...)
}

// ShellFindings is what the measured check left open of one shell drawn alone: one line for each fault, and the
// folder of the pictures of that drawing, from the run folder.
type ShellFindings struct {
	Reasons  []string
	Pictures string
}

// Choices is what the person chose on the page, and why: what the page saves and reopens on.
type Choices struct {
	Verdict string         `json:"verdict"`
	Reason  string         `json:"reason,omitempty"`
	Screens []ScreenChoice `json:"screens"`
}

// ScreenChoice is the verdict on one screen. A change needs its reason.
type ScreenChoice struct {
	ID      string `json:"id"`
	Verdict string `json:"verdict"`
	Reason  string `json:"reason,omitempty"`
}

// ChoiceError is a choice that cannot be saved: the person changes it and saves again.
type ChoiceError struct{ why string }

func (e *ChoiceError) Error() string { return e.why }

func refused(format string, args ...any) error { return &ChoiceError{fmt.Sprintf(format, args...)} }

// ErrStale is a save from a page whose design no longer waits at the gate.
var ErrStale = errors.New("this design no longer waits at the approval point; nothing was saved")

// Decisions is the decisions file of c, the choices on every screen of u in round. A design with every screen
// approved gives the owner's decisions, which every later session reads. A design sent back gives the reason of a
// rejection, which the next design reads, and no decision: nothing said of a superseded design binds the next. The
// script of the exported page writes the same file.
func Decisions(u schema.UI, round int, c Choices) (schema.Decisions, error) {
	var d schema.Decisions
	if c.Verdict != Approve && c.Verdict != Change {
		return d, refused("say whether you approve the design or send it back")
	}
	by := map[string]ScreenChoice{}
	for _, s := range c.Screens {
		if !slices.ContainsFunc(u.Screens, func(x schema.Screen) bool { return x.ID == s.ID }) {
			return d, refused("%q is no screen of this design", s.ID)
		}
		if _, twice := by[s.ID]; twice {
			return d, refused("the screen %s is decided twice", s.ID)
		}
		by[s.ID] = s
	}
	overall := strings.TrimSpace(c.Reason)
	var said, kept, ids []string
	var screens []schema.Decision
	changes := 0
	for _, screen := range u.Screens {
		s, ok := by[screen.ID]
		reason := strings.TrimSpace(s.Reason)
		ids = append(ids, screen.ID)
		switch {
		case !ok || (s.Verdict != Approve && s.Verdict != Change):
			return d, refused("decide the screen %s", screen.ID)
		case s.Verdict == Change && reason == "":
			return d, refused("say what to change on the screen %s", screen.ID)
		case s.Verdict == Change:
			changes++
			said = append(said, "Screen "+screen.ID+", change it: "+reason)
		case reason != "":
			said = append(said, "Screen "+screen.ID+", approved: "+reason)
			screens = append(screens, schema.Decision{ID: fmt.Sprintf("ui-r%d-screen-%s", round, screen.ID), Text: "Screen " + screen.ID + ", approved: " + reason})
		default:
			kept = append(kept, screen.ID)
		}
	}
	switch {
	case c.Verdict == Approve && changes > 0:
		return d, refused("a design with a screen to change is sent back, not approved")
	case c.Verdict == Change && changes == 0 && overall == "":
		return d, refused("say why the design goes back, or what to change on a screen")
	case c.Verdict == Approve:
		text := "Approved the UI design's screens as prototyped: " + strings.Join(ids, ", ") + "."
		if overall != "" {
			text += "\n" + overall
		}
		d.Decisions = append([]schema.Decision{{ID: fmt.Sprintf("ui-r%d-screens", round), Text: text}}, screens...)
	default:
		parts := append([]string{"The product owner sends the UI design back."}, said...)
		if overall != "" {
			parts = append(parts, overall)
		}
		if len(kept) > 0 {
			parts = append(parts, "Approved as they are: "+strings.Join(kept, ", ")+".")
		}
		d.Reason = strings.Join(parts, "\n\n")
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return schema.Decisions{}, err
	}
	if err := schema.Validate(schema.ContractDecisions, raw); err != nil {
		return schema.Decisions{}, refused("the reasons are too long for a decisions file, which holds 4096 characters in one entry: shorten them")
	}
	file, err := Encode(d)
	if err != nil {
		return schema.Decisions{}, err
	}
	if len(file) > MaxFile {
		return schema.Decisions{}, refused("the reasons make a decisions file over 64 KiB, which ygg run approve does not read: shorten them")
	}
	return d, nil
}
