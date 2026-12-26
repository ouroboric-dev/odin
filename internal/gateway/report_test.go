package gateway

import (
	"context"
	"errors"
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
