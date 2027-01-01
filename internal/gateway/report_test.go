package gateway

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// reporting is a gateway that says lines of its own when a session ends, before the report.
func reporting(before ...string) func(*world, string, map[string]any, func(string)) {
	return func(w *world, key string, value map[string]any, say func(string)) {
		if key == "end" {
			for _, l := range before {
				say(l)
			}
		}
		good(w, key, value, say)
	}
}

func finished(t *testing.T, reply func(*world, string, map[string]any, func(string))) (Report, *Gateway) {
	t.Helper()
	w := newWorld()
	w.reply = reply
	g := open(t, w.options())
	return begin(t, g).Finish(context.Background()), g
}

const (
	answered200 = `{"answered":{"name":"s1","path":"/v1/messages","model":"m","status":200}}`
	cut         = `{"cut":{"name":"s1","path":"/v1/messages","model":"m"}}`
)

func TestTheReportKeepsWhatTheLinesSaid(t *testing.T) {
	t.Parallel()
	refused := `{"refused":{"name":"s1","path":"/v1/messages","status":403,"kind":"a field","refused":"speed"}}`
	r, _ := finished(t, reporting(answered200, refused,
		`{"answered":{"name":"s1","path":"/v1/messages/count_tokens","status":400}}`,
		`{"answered":{"name":"s1","path":"/v1/messages/count_tokens","status":200}}`,
		`{"refused":{"name":"","path":"/v1/messages","status":401,"kind":"the authorization of this request"}}`))
	if r.Ended == nil || r.NoReport || r.Gone != nil || r.Cut || r.Rejected {
		t.Fatalf("report %+v", r)
	}
	if r.Last != nil {
		t.Errorf("last = %+v; the gateway's report says that there is none, and it decides", r.Last)
	}
	if len(r.Refused) != 1 || r.Refused[0].Refused != "speed" {
		t.Errorf("refused = %+v", r.Refused)
	}
	if len(r.CountFailed) != 1 || r.CountFailed[0].Status != 400 {
		t.Errorf("count_tokens = %+v", r.CountFailed)
	}
	if !r.Stranger || !r.Asked {
		t.Errorf("stranger %v, asked %v; want both", r.Stranger, r.Asked)
	}
}

func TestOnlyACutThatNoAnswerFollows(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		lines []string
		cut   bool
	}{
		"after a good answer": {[]string{answered200, cut}, true},
		"alone":               {[]string{cut}, true},
		"then answered":       {[]string{cut, answered200}, false},
		"then a count":        {[]string{cut, `{"answered":{"name":"s1","path":"/v1/messages/count_tokens","status":200}}`}, true},
		"of a count":          {[]string{`{"cut":{"name":"s1","path":"/v1/messages/count_tokens"}}`}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if r, _ := finished(t, reporting(c.lines...)); r.Cut != c.cut || !r.Asked {
				t.Errorf("cut %v, asked %v", r.Cut, r.Asked)
			}
		})
	}
}

func TestASessionThatAskedNothing(t *testing.T) {
	t.Parallel()
	r, _ := finished(t, nil)
	if r.Asked || r.Stranger || r.Last != nil || r.Ended == nil {
		t.Errorf("report %+v", r)
	}
}

func TestTheTokenIsRejected(t *testing.T) {
	t.Parallel()
	r, g := finished(t, reporting(`{"rejected":{}}`))
	if !r.Rejected {
		t.Errorf("report %+v", r)
	}
	select {
	case <-g.Rejected():
	default:
		t.Error("Rejected() is not closed")
	}
}

func TestTheReportOfAGatewayThatEnded(t *testing.T) {
	t.Parallel()
	r, _ := finished(t, func(w *world, key string, value map[string]any, say func(string)) {
		if key == "end" {
			say(`{"refused":{"name":"s1","path":"/v1/messages","status":403,"kind":"a field","refused":"speed"}}`)
			say(cut)
			w.die(1, "made to end")
			return
		}
		good(w, key, value, say)
	})
	if r.Ended != nil || r.Gone == nil || errors.Is(r.Gone, ErrNoReport) || !r.Cut || r.Last == nil || r.Last.Kind != "a field" {
		t.Errorf("report %+v", r)
	}
}

// A session can have thousands of requests refused: the report keeps 200 of each kind and counts the rest.
func TestTheReportIsBounded(t *testing.T) {
	t.Parallel()
	lines := make([]string, 0, 500)
	for range 250 {
		lines = append(lines, `{"refused":{"name":"s1","path":"/v1/messages","status":403,"kind":"a field","refused":"speed"}}`,
			`{"answered":{"name":"s1","path":"/v1/messages/count_tokens","status":529}}`)
	}
	r, _ := finished(t, reporting(lines...))
	if len(r.Refused) != 200 || r.RefusedLeft != 50 || len(r.CountFailed) != 200 || r.CountFailedLeft != 50 {
		t.Errorf("%d refused and %d left, %d failed counts and %d left", len(r.Refused), r.RefusedLeft, len(r.CountFailed), r.CountFailedLeft)
	}
}

// The real Finish of a session that the gateway does not know, and of one whose report does not come.
func TestAReportThatSaysNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		answer         string
		unknown, noone bool
	}{
		"unknown":   {`{"ended":{"name":"s1","unknown":true}}`, true, false},
		"no report": {"", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld()
			w.reply = func(w *world, key string, value map[string]any, say func(string)) {
				if key != "end" {
					good(w, key, value, say)
				} else if c.answer != "" {
					say(c.answer)
				}
			}
			o := w.options()
			o.endWait = 100 * time.Millisecond
			r := begin(t, open(t, o)).Finish(context.Background())
			if (r.Gone != nil) != c.unknown || r.NoReport != c.noone || r.Ended != nil {
				t.Errorf("report %+v", r)
			}
		})
	}
}

// sentLine is a line of an endpoint that is not claude; spent is its tokens and cost as JSON.
func sentLine(kind, name string, status, size int, spent string) string {
	return fmt.Sprintf(`{%q:{"name":%q,"path":"/v1/chat/completions","model":"m","status":%d,"size":%d,"spent":%s}}`, kind, name, status, size, spent)
}

const (
	unknown  = `{"tokens":null,"cost":null}`
	known    = `{"tokens":{"input":7,"cached":2,"cache_write":1,"output":3},"cost":0.5}`
	confirms = `{"small":{"model":"m","program":"opencode","effort":"","passed":true,"status":200,"size":40,"spent":` + known + `,"confirms":true}}`
	noSend   = `{"cut":{"name":"s1","path":"/v1/chat/completions","model":"m"}}`
)

// summed is all that was sent, in requests, bytes, tokens and dollars.
func summed(all []Sent) (n, size int, tokens Tokens, cost float64) {
	for _, s := range all {
		n, size = n+s.N, size+s.Size
		if s.Spent != nil && s.Spent.Tokens != nil {
			tokens.Input += s.Spent.Tokens.Input
			tokens.Cached += s.Spent.Tokens.Cached
			tokens.CacheWrite += s.Spent.Tokens.CacheWrite
			tokens.Output += s.Spent.Tokens.Output
		}
		if s.Spent != nil && s.Spent.Cost != nil {
			cost += *s.Spent.Cost
		}
	}
	return n, size, tokens, cost
}

// Each request is in one place of one report: a session's in its Sent, the gateway's own after a 401 in the Confirms of
// the first session that finishes, and a small request that ygg asked for in none. Ended repeats the session's and adds
// nothing to them.
func TestEachRequestIsReportedOnce(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		switch {
		case key == "end" && value["name"] == "s1":
			say(sentLine("answered", "s1", 200, 10, known))
			say(sentLine("cut", "s1", 200, 20, unknown))
			say(noSend)
			say(`{"refused":{"name":"s1","path":"/v1/chat/completions","status":403,"kind":"a field","refused":"speed"}}`)
			say(sentLine("answered", "s2", 401, 30, unknown))
			say(confirms)
			say(strings.Replace(confirms, `,"confirms":true`, "", 1)) // the answer to one that ygg asked for
			say(`{"ended":{"name":"s1","counts":[{"path":"/v1/chat/completions","model":"m","status":200,"n":2}],` +
				`"last":{"name":"s1","path":"/v1/chat/completions","model":"m","status":200,"size":20,"spent":` + unknown + `,"cut":true},"spent":` + known + `}}`)
		default:
			good(w, key, value, say)
		}
	}
	g := open(t, w.options())
	one, two := begin(t, g), begin(t, g)
	first := one.Finish(t.Context())
	second := two.Finish(t.Context())
	n, size, tokens, cost := summed(first.Sent)
	if n != 2 || size != 30 || tokens != (Tokens{Input: 7, Cached: 2, CacheWrite: 1, Output: 3}) || cost != 0.5 {
		t.Errorf("the first session sent %+v", first.Sent)
	}
	if len(first.Confirms) != 1 || first.Confirms[0].Size != 40 || !first.Confirms[0].Confirms {
		t.Errorf("its Confirms = %+v; want the gateway's own request alone", first.Confirms)
	}
	if n, size, _, _ := summed(second.Sent); n != 1 || size != 30 || len(second.Confirms) != 0 {
		t.Errorf("the second session sent %+v, and Confirms = %+v", second.Sent, second.Confirms)
	}
	if first.Ended == nil || first.Ended.Spent == nil || *first.Ended.Spent.Cost != cost {
		t.Errorf("ended = %+v; it repeats what is known of Sent", first.Ended)
	}
}

// What was sent before the gateway ended stays, and the next one's is added to it.
func TestWhatWasSentBeforeARestart(t *testing.T) {
	t.Parallel()
	w := newWorld()
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		good(w, key, value, say)
		if key == "begin" {
			say(sentLine("answered", "s1", 200, 10*w.started(), known))
		}
	}
	g := open(t, w.options())
	s := begin(t, g)
	sent := func(n int) func() bool {
		return func() bool { g.mu.Lock(); defer g.mu.Unlock(); return len(s.seen.Sent) == n }
	}
	until(t, "the first line", sent(1))
	w.end(1)
	until(t, "the line of the next gateway", sent(2))
	r := s.Finish(t.Context())
	if n, size, tokens, cost := summed(r.Sent); n != 2 || size != 30 || tokens.Input != 14 || cost != 1 {
		t.Errorf("sent %+v; want the request of each gateway", r.Sent)
	}
	// It went on, so nothing else says that a request may have been open when the first gateway ended.
	if r.Died != nil || r.Gone != nil || !r.Restarted {
		t.Errorf("died %v, gone %v, restarted %v; want the last alone", r.Died, r.Gone, r.Restarted)
	}
	if next := begin(t, g).Finish(t.Context()); next.Restarted {
		t.Error("a session that began after the restart says that it saw it")
	}
}

// A session of many thousand requests: past 200 they are added up, those of one status with the same figures known.
func TestWhatWasSentIsBounded(t *testing.T) {
	t.Parallel()
	var lines []string
	for range 1000 {
		lines = append(lines, sentLine("answered", "s1", 200, 10, known), sentLine("cut", "s1", 200, 100, unknown),
			sentLine("answered", "s1", 503, 1, unknown), sentLine("answered", "s1", 200, 1000, `{"tokens":null,"cost":0.25}`))
	}
	r, _ := finished(t, reporting(lines...))
	if len(r.Sent) != 204 {
		t.Fatalf("%d entries; want 200 and one sum for each kind", len(r.Sent))
	}
	n, size, tokens, cost := summed(r.Sent)
	if n != 4000 || size != 1111000 || tokens != (Tokens{Input: 7000, Cached: 2000, CacheWrite: 1000, Output: 3000}) || cost != 750 {
		t.Errorf("%d requests, %d bytes, %+v, %v dollars", n, size, tokens, cost)
	}
	for _, s := range r.Sent[200:] {
		if s.N != 950 || s.Size%s.N != 0 {
			t.Errorf("a sum of other kinds: %+v", s)
		}
	}
	cost = 0.5
	one := Answer{Status: 200, Size: 1, Spent: &Spent{Tokens: &Tokens{Input: 7}, Cost: &cost}} // it can be the last answer, too
	if all := addSent(addSent(r.Sent[:200:200], one), one); all[200].N != 2 || one.Spent.Tokens.Input != 7 || cost != 0.5 {
		t.Errorf("a sum changed the answer that began it: %+v, %v", one.Spent.Tokens, cost)
	}
	zero := Answer{Status: 200, Size: 1, Spent: &Spent{Tokens: &Tokens{}, Cost: &cost}} // it says nothing, and is no part of a sum that does
	if all := addSent(addSent(r.Sent[:200:200], one), zero); len(all) != 202 || all[201].Spent.Tokens != nil || zero.Spent.Tokens == nil {
		t.Errorf("an answer of 0 tokens is summed with those that say some: %+v", all[200:])
	}
}

// A cut at an endpoint that is not claude says what the provider answered, so it is a last answer without a report too.
func TestACutThatWasSentIsTheLastAnswer(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		lines []string
		last  int // the status, 0 for none
	}{
		"after a good answer":    {[]string{sentLine("answered", "s1", 200, 10, known), sentLine("cut", "s1", 402, 10, unknown)}, 402},
		"no connection was made": {[]string{sentLine("answered", "s1", 503, 10, unknown), noSend}, 503},
		"at claude":              {[]string{answered200, `{"cut":{"name":"s1","path":"/v1/messages","model":"m","status":500}}`}, 200},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, _ := finished(t, func(w *world, key string, value map[string]any, say func(string)) {
				if key == "end" {
					for _, l := range c.lines {
						say(l)
					}
					w.die(1, "made to end")
					return
				}
				good(w, key, value, say)
			})
			if r.Last == nil || r.Last.Status != c.last || !r.Cut || r.Ended != nil {
				t.Errorf("report %+v", r)
			}
		})
	}
}

// A request that its session left before an answer has a size and no status. It is sent and never the last answer, and
// what the gateway ended with stays: also where the report itself calls it the last. A cut with no status is one, and
// claude, whose lines have no size, stays as it is.
func TestALineWithNoStatusIsNoAnswer(t *testing.T) {
	t.Parallel()
	left := sentLine("answered", "s1", 0, 20, unknown)
	ended := func(last string) string { return `{"ended":{"name":"s1","counts":[],"last":` + last + `}}` }
	of := func(line string) string { return strings.TrimSuffix(line[strings.Index(line, ":")+1:], "}") }
	died := sentLine("cut", "s1", 0, 20, unknown)
	for name, c := range map[string]struct {
		lines  []string
		status int // of the last answer, -1 for none
		sent   int
		cut    bool
	}{
		"after an answer":              {[]string{sentLine("answered", "s1", 503, 10, unknown), left, ended(of(left))}, 503, 2, false},
		"alone":                        {[]string{left, ended(of(left))}, -1, 1, false},
		"the report knows the answer":  {[]string{sentLine("answered", "s1", 402, 10, unknown), left, ended(of(sentLine("answered", "s1", 402, 10, unknown)))}, 402, 2, false},
		"after a cut, which stays one": {[]string{died, left, ended(of(left))}, 0, 2, true},
		"a cut with no status":         {[]string{sentLine("answered", "s1", 503, 10, unknown), died, ended(strings.TrimSuffix(of(died), "}") + `,"cut":true}`)}, 0, 2, true},
		"at claude":                    {[]string{answered200, ended(`{"name":"s1","path":"/v1/messages","model":"m"}`)}, 0, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, _ := finished(t, func(w *world, key string, value map[string]any, say func(string)) {
				if key != "end" {
					good(w, key, value, say)
					return
				}
				for _, l := range c.lines {
					say(l)
				}
			})
			status := -1
			if r.Last != nil {
				status = r.Last.Status
			}
			if status != c.status || len(r.Sent) != c.sent || r.Cut != c.cut || !r.Asked || r.Ended == nil {
				t.Errorf("report %+v with the last answer %+v; want the status %d and %d sent", r, r.Last, c.status, c.sent)
			}
			if name == "a cut with no status" && !r.Last.Cut {
				t.Errorf("the last answer is %+v; want the cut of the gateway's report", *r.Last)
			}
		})
	}
}
