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
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
)

// Timeout is how long an adapter may run for one request. Only tests change it.
var Timeout = 60 * time.Second

// AnswerError is an error the tracker answered with.
type AnswerError struct{ Err gungnir.TrackerError }

// Error is one line. Each text of the adapter's in it is tamed on its own, as the news is, so that a long message never
// hides the state. Err holds the fields as the adapter wrote
// them, for code that compares them.
func (e *AnswerError) Error() string {
	s := "the tracker answered " + string(e.Err.Kind) + ": " + Tame(e.Err.Message)
	switch e.Err.Kind {
	case gungnir.TrackerErrorMoved:
		s += "; the item is now in " + Tame(e.Err.State)
	case gungnir.TrackerErrorUnknownState:
		if len(e.Err.States) > 0 {
			s += "; the tracker's states: " + Tame(strings.Join(e.Err.States, ", "))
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

// Do runs the adapter once with req and returns its checked answer. When the tracker answers an error, the answer
// comes back beside the *AnswerError, so that its news is not lost.
//
// An entry with settings is asked in version 2 of the protocol, with the settings, for every operation but describe.
// The adapter's describe comes first, once, and an adapter that does not list version 2 is refused.
func (c *Config) Do(ctx context.Context, req gungnir.TrackerRequest) (gungnir.TrackerAnswer, error) {
	req.Version = gungnir.TrackerProtocolVersion
	req.MappedStates = c.mappedStates()
	req.Target = &gungnir.TrackerTarget{Scope: c.Entry.Scope, URL: c.Entry.URL}
	if len(c.Entry.Settings) > 0 && req.Op != gungnir.TrackerOpDescribe {
		if c.versions == nil {
			if _, err := c.Do(ctx, gungnir.TrackerRequest{Op: gungnir.TrackerOpDescribe}); err != nil {
				return gungnir.TrackerAnswer{}, err
			}
		}
		if !slices.Contains(c.versions, gungnir.TrackerProtocolVersionSettings) {
			return gungnir.TrackerAnswer{}, refuse("trackers: project %q: the adapter %s does not speak version %d of the tracker protocol, which settings need",
				c.Entry.Project, c.Entry.Command, gungnir.TrackerProtocolVersionSettings)
		}
		req.Version = gungnir.TrackerProtocolVersionSettings
		req.Target.Settings = c.Entry.Settings
	}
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
	for _, secret := range c.secretsOrToken() {
		data = bytes.ReplaceAll(data, []byte(secret), []byte("[REDACTED]"))
	}
	bad := func(detail string) error {
		// The detail may quote the adapter's own text.
		return fmt.Errorf("the answer of the adapter %s to %s is missing or does not parse: %s", c.Entry.Command, req.Op, Tame(c.redactSecrets(detail)))
	}
	if len(bytes.TrimSpace(data)) == 0 {
		if runErr != nil {
			return gungnir.TrackerAnswer{}, bad(c.redactSecrets(runErr.Error()))
		}
		return gungnir.TrackerAnswer{}, bad("the adapter printed nothing")
	}
	// Every rule of the protocol on an answer holds here, those on the news and on the version among them.
	if err := schema.ValidateTrackerAnswer(data); err != nil {
		return gungnir.TrackerAnswer{}, bad(shownFaults(data, c.secretsOrToken(), err))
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
	c.redactText(&ans)
	if ans.Op != req.Op {
		return gungnir.TrackerAnswer{}, bad(fmt.Sprintf("the answer is for the op %q", ans.Op))
	}
	// An adapter that does not speak the request's version says so in version 1.
	if ans.Version != req.Version && (ans.Error == nil || ans.Version != gungnir.TrackerProtocolVersion) {
		return gungnir.TrackerAnswer{}, bad(fmt.Sprintf("the answer has the version %d", ans.Version))
	}
	if ans.Error != nil {
		return ans, &AnswerError{Err: *ans.Error}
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
	if req.Op == gungnir.TrackerOpDescribe {
		c.versions = ans.Versions
	}
	return ans, nil
}

// redactText takes the token out of the decoded texts of an answer's error, news and items: in the bytes it may be
// written with escapes, which the first pass does not see.
func (c *Config) redactText(ans *gungnir.TrackerAnswer) {
	ans.NotSent, ans.Stale = c.redactSecrets(ans.NotSent), c.redactSecrets(ans.Stale)
	item := func(it *gungnir.TrackerWireItem) {
		texts := []*string{&it.Ref, &it.Key, &it.Title, &it.Body, &it.State, &it.URL, &it.Parent, &it.Priority, &it.Type}
		for i := range it.DependsOn {
			texts = append(texts, &it.DependsOn[i])
		}
		for i := range it.Labels {
			texts = append(texts, &it.Labels[i])
		}
		for i := range it.BlockedBy {
			texts = append(texts, &it.BlockedBy[i])
		}
		if it.Approved != nil {
			texts = append(texts, &it.Approved.By, &it.Approved.At)
		}
		for _, t := range texts {
			*t = c.redactSecrets(*t)
		}
	}
	if ans.Item != nil {
		item(ans.Item)
	}
	for i := range ans.Items {
		item(&ans.Items[i])
	}
	if e := ans.Error; e != nil {
		e.Message, e.State = c.redactSecrets(e.Message), c.redactSecrets(e.State)
		for i := range e.States {
			e.States[i] = c.redactSecrets(e.States[i])
		}
	}
}

// shownFaults is faults for an answer the schema refused. A fault quotes names and values of the answer, in a form in
// which redact may not know a secret again, so the faults are those of the answer with its texts redacted first.
func shownFaults(data []byte, secrets []string, err error) string {
	if len(secrets) == 0 {
		return faults(err)
	}
	var doc any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if derr := dec.Decode(&doc); derr != nil {
		return derr.Error() // it quotes one character at most
	}
	// The copy below loses these two faults, and the fault itself would quote a name, so each has a line of its own.
	if _, terr := dec.Token(); !errors.Is(terr, io.EOF) {
		return "there is text after the JSON value"
	}
	if namedTwice(json.NewDecoder(bytes.NewReader(data))) {
		return "a name appears twice in one object"
	}
	redacted, merr := json.Marshal(redactAll(doc, secrets))
	if merr != nil {
		return merr.Error()
	}
	if rerr := schema.ValidateTrackerAnswer(redacted); rerr != nil {
		return faults(rerr)
	}
	return "it breaks the tracker protocol"
}

// namedTwice says that an object in the next value of dec, which is valid JSON, holds a name twice.
func namedTwice(dec *json.Decoder) bool {
	dec.UseNumber()
	tok, err := dec.Token()
	open, ok := tok.(json.Delim)
	if err != nil || !ok {
		return false
	}
	seen := map[string]bool{}
	for dec.More() {
		if open == '{' {
			t, err := dec.Token()
			name, _ := t.(string)
			if err != nil || seen[name] {
				return err == nil
			}
			seen[name] = true
		}
		if namedTwice(dec) {
			return true
		}
	}
	_, _ = dec.Token() // the closing bracket
	return false
}

// redactAll is v, a decoded JSON value, with every name and text in it redacted.
func redactAll(v any, secrets []string) any {
	switch v := v.(type) {
	case string:
		return redactSecrets(v, secrets)
	case []any:
		for i := range v {
			v[i] = redactAll(v[i], secrets)
		}
	case map[string]any:
		out := make(map[string]any, len(v))
		for name, x := range v {
			out[redactSecrets(name, secrets)] = redactAll(x, secrets)
		}
		return out
	}
	return v
}

// secretsOrToken is the credential values to redact: those Resolve recorded, or the token of a Config made by hand.
func (c *Config) secretsOrToken() []string {
	if len(c.secrets) > 0 {
		return c.secrets
	}
	if c.Token != "" {
		return []string{c.Token}
	}
	return nil
}

// redactSecrets puts [REDACTED] for every secret in s.
func (c *Config) redactSecrets(s string) string { return redactSecrets(s, c.secretsOrToken()) }

// redactSecrets puts [REDACTED] for every secret in s.
func redactSecrets(s string, secrets []string) string {
	for _, secret := range secrets {
		s = redact(s, secret)
	}
	return s
}

// faults is the text of a failed check of an answer. The faults at a field come first: the protocol is one schema of
// every operation's answer, so the others are long, and the line is cut.
func faults(err error) string {
	var ve *schema.ValidationError
	if !errors.As(err, &ve) {
		return err.Error()
	}
	var at, rest []string
	for _, e := range ve.Errors {
		if strings.HasPrefix(e, "/") && !strings.HasPrefix(e, "/op ") && !strings.HasPrefix(e, "/version ") {
			at = append(at, e)
		} else {
			rest = append(rest, e)
		}
	}
	return string(ve.Contract) + ": " + strings.Join(append(at, rest...), "; ")
}

// lineLimit is the most characters of a line that ygg prints from an adapter's news.
const lineLimit = 500

// Tame makes a text of a tracker or of an adapter one line a person can be shown: a line break or another control
// character or a Braille blank is a space, a character that is not seen is dropped (see unseen), and it is cut at
// lineLimit characters.
func Tame(s string) string {
	out := make([]rune, 0, lineLimit)
	for _, r := range s {
		if unseen(r) {
			continue
		}
		if spacedOut(r) {
			r = ' '
		}
		if out = append(out, r); len(out) == lineLimit {
			break
		}
	}
	return string(out)
}

// TameLines is Tame for a text of several lines, such as a body: it keeps the line breaks and the tabs, and is not cut.
func TameLines(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unseen(r):
			return -1
		case r == '\n' || r == '\t' || !spacedOut(r):
			return r
		}
		return ' '
	}, strings.ReplaceAll(s, "\r\n", "\n"))
}

// spacedOut says that r is shown as a space: a line break or another control character, and the Braille blank, which
// stands between words.
func spacedOut(r rune) bool {
	return r == brailleBlank || unicode.IsControl(r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
}

// blank says that r is shown as nothing, or as room only, though it is no format character or mark by its category: a
// blank letter, the blank of Braille, or a code point that Unicode says is not drawn.
func blank(r rune) bool {
	return r == brailleBlank || unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r)
}

const brailleBlank = '\u2800'

// unseen says that r has no use in a title or a line: it is blank but no Braille blank, or a format character that changes the direction of
// text or takes no room. The two joiners, which words and emoji need, and the signs that are written before a number are
// kept, and so is a variation selector, which belongs to the sign before it.
func unseen(r rune) bool {
	return blank(r) && r != brailleBlank || unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d' && !unicode.Is(unicode.Prepended_Concatenation_Mark, r)
}

// News returns the lines a person should see about the tracker's copy, or nil. now is the time the age is counted to.
func News(ans gungnir.TrackerAnswer, now time.Time) []string {
	var lines []string
	if ans.NotSent != "" {
		lines = append(lines, Tame("warning: a change is not sent to the tracker: "+ans.NotSent))
	}
	if ans.Stale != "" {
		lines = append(lines, Tame("warning: the tracker's copy is not up to date: "+ans.Stale))
	}
	if at, err := time.Parse(time.RFC3339, ans.AsOf); err == nil {
		age := max(now.Sub(at), 0).Truncate(time.Second)
		lines = append(lines, Tame("the answer is from the tracker's copy, last pulled "+age.String()+" ago"))
	}
	return lines
}

// redact puts [REDACTED] for the token in s. It also looks for it in a bare copy of s, without the format characters, the
// nonspacing marks (unicode.Cf and unicode.Mn) and the blank characters, which would else hide it. Only the stretch of s that holds it is
// replaced: the rest stays as written, since in many languages such a mark is part of a letter.
func redact(s, token string) string {
	if token == "" {
		return s
	}
	s = strings.ReplaceAll(s, token, "[REDACTED]")
	want, _ := bare(token)
	if want == "" {
		return s
	}
	copied, at := bare(s)
	var out strings.Builder
	done := 0 // how much of s is written
	for from := 0; ; {
		i := strings.Index(copied[from:], want)
		if i < 0 {
			break
		}
		first, last := from+i, from+i+len(want)-1
		out.WriteString(s[done:at[first]])
		out.WriteString("[REDACTED]")
		done, from = at[last]+1, last+1
	}
	out.WriteString(s[done:])
	return out.String()
}

// bare is s without its format characters, nonspacing marks and blank characters, and for each of its bytes the place in s. Bytes that are
// no UTF-8 are kept.
func bare(s string) (string, []int) {
	out, at := make([]byte, 0, len(s)), make([]int, 0, len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if !unicode.Is(unicode.Cf, r) && !unicode.Is(unicode.Mn, r) && !blank(r) {
			for k := range size {
				out, at = append(out, s[i+k]), append(at, i+k)
			}
		}
		i += size
	}
	return string(out), at
}

// Describe asks the adapter what it is and what it can do, and checks it serves the umbrella's tracker type.
func (c *Config) Describe(ctx context.Context) (gungnir.TrackerAnswer, error) {
	ans, err := c.Do(ctx, gungnir.TrackerRequest{Op: gungnir.TrackerOpDescribe})
	if err != nil {
		return ans, err
	}
	if ans.Tracker != c.Tracker.Type {
		return ans, refuse("the adapter %s serves the tracker %s, but umbrella.yaml's tracker block says %s", c.Entry.Command, Tame(c.redactSecrets(ans.Tracker)), c.Tracker.Type)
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

// Title is Tame for the title a run takes: without the blanks around it, and "" when nothing in it is seen.
func Title(s string) string {
	t := strings.TrimSpace(Tame(s))
	for _, r := range t {
		if !unicode.IsSpace(r) && !unicode.Is(unicode.Cf, r) && !unicode.Is(unicode.M, r) {
			return t
		}
	}
	return ""
}

// EscapeJSON writes each control and format character that a JSON text holds as it is as \uXXXX, so that a terminal
// does not act on it. A program reads the same text: such a character can only stand inside a string.
func EscapeJSON(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		switch {
		case r < 0x7f || !unicode.IsControl(r) && !unicode.Is(unicode.Cf, r):
			out = append(out, b[i:i+size]...)
		case r > 0xffff:
			high, low := utf16.EncodeRune(r)
			out = fmt.Appendf(out, `\u%04x\u%04x`, high, low)
		default:
			out = fmt.Appendf(out, `\u%04x`, r)
		}
		i += size
	}
	return out
}
