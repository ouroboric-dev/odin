package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	gsession "github.com/ouroboric-dev/gleipnir/session"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// fakeGateway reports for each try of a session what the test says, in order; a try past the list reports a session
// that asked and was answered well.
type fakeGateway struct {
	at       string // the endpoint that rejects; "" for claude
	mu       sync.Mutex
	reports  map[string][]gateway.Report
	beginErr map[string][]error
	begun    map[string]int
	signed   map[string]chan struct{}
	rejected chan struct{}
	once     sync.Once
	finished []error // the error of the context of each Finish
	givenUp  chan struct{}
	small    func(ctx context.Context, step string) (*gateway.Small, error) // nil: every small request passes
}

func newFake() *fakeGateway {
	return &fakeGateway{reports: map[string][]gateway.Report{}, beginErr: map[string][]error{}, begun: map[string]int{}, signed: map[string]chan struct{}{},
		rejected: make(chan struct{}), givenUp: make(chan struct{})}
}

func (f *fakeGateway) reject()                   { f.once.Do(func() { close(f.rejected) }) }
func (f *fakeGateway) Rejected() <-chan struct{} { return f.rejected }
func (f *fakeGateway) RejectedAt() string        { return cmp.Or(f.at, schema.EndpointClaude) }

func (f *fakeGateway) GivenUp(string) <-chan struct{} { return f.givenUp }

func (f *fakeGateway) Small(ctx context.Context, step string) (*gateway.Small, error) {
	if f.small == nil {
		return &gateway.Small{Passed: true, Status: 200}, nil
	}
	return f.small(ctx, step)
}

func (f *fakeGateway) Begin(_ context.Context, key, _ string) (run.GatewaySession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.begun[key]++
	if errs := f.beginErr[key]; len(errs) > 0 {
		f.beginErr[key] = errs[1:]
		if errs[0] != nil {
			return nil, errs[0]
		}
	}
	if f.signed[key] == nil {
		f.signed[key] = make(chan struct{})
	}
	return &fakeSession{f, key, f.signed[key]}, nil
}

type fakeSession struct {
	f   *fakeGateway
	key string

	signed chan struct{}
}

func (s *fakeSession) Signed() <-chan struct{} { return s.signed }

// sign has the gateway say that the session key had signed reasoning, now and in its report.
func (f *fakeGateway) sign(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	rep := asked(gateway.Answer{Path: "/v1/chat/completions", Status: 403, Kind: "a request after signed reasoning, which its program would not send back"})
	rep.Signed = true
	f.reports[key] = []gateway.Report{rep}
	close(f.signed[key])
}

func (s *fakeSession) Gateway() *gungnir.SessionGateway {
	return &gungnir.SessionGateway{URL: "http://ygg-gateway-claude:8443", Placeholder: "made-up"}
}

func (s *fakeSession) Finish(ctx context.Context) gateway.Report {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
	s.f.finished = append(s.f.finished, ctx.Err())
	reports := s.f.reports[s.key]
	if len(reports) == 0 {
		return answered(200, "")
	}
	s.f.reports[s.key] = reports[1:]
	if reports[0].Rejected {
		s.f.reject()
	}
	return reports[0]
}

// asked is the report of a session whose last answer was last.
func asked(last gateway.Answer) gateway.Report {
	return gateway.Report{Ended: &gateway.Ended{}, Last: &last, Asked: true}
}

func answered(status int, ratelimit string) gateway.Report {
	return asked(gateway.Answer{Path: "/v1/messages", Status: status, Ratelimit: ratelimit})
}

func refusal(kind, what string, status int) gateway.Answer {
	return gateway.Answer{Path: "/v1/messages", Status: status, Kind: kind, Refused: what}
}

func refusedReport(kind, what string, status int) gateway.Report {
	r := asked(refusal(kind, what, status))
	r.Refused = []gateway.Answer{*r.Last}
	return r
}

func cutReport() gateway.Report { r := answered(200, ""); r.Cut = true; return r }

// words are what Claude Code says for every 403, also for the gateway's own. No message may hold them.
const words = "Failed to authenticate"

// The scripted agent knows no cap, so a step says it in its words, and capping gives the error its kind.
func failStep(kind, say string) string {
	if kind == "token-limit" || kind == "turn-limit" {
		say, kind = "cap "+kind, "agent"
	}
	return fmt.Sprintf("    - { error: %q, kind: %s }\n", say, kind)
}

const goodStep = "    - actions: [ { write: { path: build.txt, content: \"done\\n\" } } ]\n      result: { status: ok, output: '{\"summary\": \"done\"}' }\n"

// judged runs a loop of one node whose sessions fail as steps say and then work, with a gateway that reports reports.
func judged(t *testing.T, steps string, reports ...gateway.Report) (*run.Run, *fakeGateway, Outcome, *waits) {
	t.Helper()
	return judgedAt(t, func(*run.Run) {}, steps, reports...)
}

// judgedAt is judged with place called on the run before it goes on.
func judgedAt(t *testing.T, place func(*run.Run), steps string, reports ...gateway.Report) (*run.Run, *fakeGateway, Outcome, *waits) {
	t.Helper()
	w := &waits{}
	r := startWith(t, setup{pack: unitCheck, nodes: loopNode, script: "steps:\n  build:\n" + steps + goodStep, hooks: hooks(w)})
	f := newFake()
	f.reports["build"] = reports
	r.Gateway = f
	place(r)
	for role, a := range r.Setup.Agents {
		r.Setup.Agents[role] = wrapped{a, capping}
	}
	out, err := Advance(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	return r, f, out, w
}

func capping(ctx context.Context, t gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
	res, err := a.Run(ctx, t)
	var se *gungnir.SessionError
	if errors.As(err, &se) {
		if kind, ok := strings.CutPrefix(se.Err.Error(), "cap "); ok {
			se.Kind = gungnir.FailureKind(kind)
		}
	}
	return res, err
}

func attempt(r *run.Run) int { return r.State.Loops["build"].State.Attempt }

// resumed goes on with a run that stopped or paused, with a gateway that finds nothing wrong.
func resumed(t *testing.T, r *run.Run) *run.Run {
	t.Helper()
	r = reopen(t, r)
	r.Gateway = newFake()
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("the resume: %+v, %v", out, err)
	}
	return r
}

func TestHowAFailedSessionIsJudged(t *testing.T) {
	t.Parallel()
	rejected := answered(401, "")
	rejected.Rejected = true
	died := gateway.Report{Gone: errors.New("the gateway ended: out of memory (exit code 137)"), Asked: true}
	given := gateway.Report{Gone: lostGateway{}, Asked: true}
	late := gateway.Report{NoReport: true}
	stranger := gateway.Report{Ended: &gateway.Ended{}, Stranger: true}
	nothing := gateway.Report{Ended: &gateway.Ended{}}
	for name, c := range map[string]struct {
		kind    string // of the adapter's error
		reports []gateway.Report
		status  run.Status
		spent   bool     // a loop attempt
		says    []string // in the outcome's error
		noHint  bool     // the usual hint to resume is not printed
	}{
		"1 rejected": {"agent", []gateway.Report{rejected}, run.StatusFailed, false,
			[]string{"endpoints.claude: the provider rejected the token (401), twice.", "CLAUDE_CODE_OAUTH_TOKEN", "ygg run resume"}, true},
		"2 the token cap":   {"token-limit", []gateway.Report{refusedReport("a field", "speed", 403)}, run.StatusDone, true, nil, false},
		"2 the turn cap":    {"turn-limit", []gateway.Report{refusedReport("a field", "speed", 403)}, run.StatusDone, true, nil, false},
		"3 a 403":           {"agent", []gateway.Report{asked(gateway.Answer{Path: "/v1/messages", Status: 403, Type: "permission_error"})}, run.StatusFailed, false, []string{"403", "permission_error"}, false},
		"3 a 401":           {"agent", []gateway.Report{answered(401, "")}, run.StatusFailed, false, []string{"401"}, false},
		"4 a used-up quota": {"agent", []gateway.Report{answered(429, "rejected")}, run.StatusPaused, false, []string{"429", "rejected"}, false},
		"5 a busy provider": {"agent", []gateway.Report{answered(429, "allowed")}, run.StatusDone, false, nil, false},
		"6 a refusal": {"agent", []gateway.Report{refusedReport("a field", "speed", 403)}, run.StatusFailed, false,
			[]string{`a field: "speed"`, "This build will refuse it again. Do not resume with it: update ygg, or file the line above."}, true},
		"6 a limit": {"agent", []gateway.Report{refusedReport("a request past what a session may have open", "", 503)}, run.StatusFailed, false,
			[]string{"a request past what a session may have open", "503"}, false},
		"7 a cut":                     {"agent", []gateway.Report{cutReport()}, run.StatusDone, false, nil, false},
		"7 the gateway ended":         {"agent", []gateway.Report{died}, run.StatusDone, false, nil, false},
		"7 it was started again":      {"agent", []gateway.Report{{Ended: &gateway.Ended{}, Asked: true, Died: errors.New("made up")}}, run.StatusDone, false, nil, false},
		"8 it cannot be started":      {"agent", []gateway.Report{given}, run.StatusFailed, false, []string{"the gateway ended 4 times in 10 minutes", "Then: ygg run resume r1 --project /made/up"}, true},
		"no report":                   {"agent", []gateway.Report{late}, run.StatusDone, false, nil, false},
		"9 nothing of these":          {"agent", []gateway.Report{answered(200, "")}, run.StatusDone, true, nil, false},
		"9 no request":                {"agent", []gateway.Report{nothing}, run.StatusDone, true, nil, false},
		"9 a stranger beside its own": {"agent", []gateway.Report{{Ended: &gateway.Ended{}, Stranger: true, Asked: true}}, run.StatusDone, true, nil, false},
		"9 no request, a stranger":    {"agent", []gateway.Report{stranger}, run.StatusFailed, false, []string{"placeholder"}, false},
		"9 a transient of its own":    {"transient", []gateway.Report{nothing}, run.StatusDone, false, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			steps, reports := failStep(c.kind, words), c.reports
			if c.kind == "turn-limit" { // a session with a contract is asked once more
				steps, reports = steps+steps, append(reports, reports...)
			}
			r, _, out, _ := judged(t, steps, reports...)
			if out.Status != c.status {
				t.Fatalf("Advance() = %+v; want %s", out, c.status)
			}
			if c.status != run.StatusDone {
				msg := out.Err.Error()
				for _, want := range c.says {
					if !strings.Contains(msg, want) {
						t.Errorf("the message lacks %q: %s", want, msg)
					}
				}
				if strings.Contains(msg, words) {
					t.Errorf("the message holds the program's words: %s", msg)
				}
				if !strings.Contains(msg, "uncommitted work") {
					t.Errorf("the message does not say that the leaf holds the work: %s", msg)
				}
				if NoResumeHint(out.Err) != c.noHint {
					t.Errorf("NoResumeHint = %v, want %v: %s", !c.noHint, c.noHint, msg)
				}
				if name != "1 rejected" && strings.Contains(msg, "Replace it") {
					t.Errorf("only the first row says to replace the token: %s", msg)
				}
				if attempt(r) != 1 {
					t.Errorf("loop attempt = %d, want 1", attempt(r))
				}
				r = resumed(t, r)
			}
			want := 1
			if c.spent {
				want = 2
			}
			if got := attempt(r); got != want {
				t.Errorf("loop attempt = %d, want %d", got, want)
			}
		})
	}
}

// inside is the report of a session at an endpoint of protocol openai whose last answer began with a 200 and then held
// an error with code, or with none for 0; cut says that the answer was not whole either.
func inside(code int, cut bool) gateway.Report {
	r := asked(gateway.Answer{Path: "/v1/chat/completions", Status: 200, Size: 10, Failed: &gateway.Failure{}, Cut: cut})
	if code != 0 {
		r.Last.Failed.Code = &code
	}
	r.Cut = cut
	return r
}

// cutWith is that of one whose last answer broke after status; 0 is a connection that broke before one.
func cutWith(status int) gateway.Report {
	r := asked(gateway.Answer{Path: "/v1/chat/completions", Status: status, Size: 10, Cut: true})
	r.Cut = true
	return r
}

// atHome puts every step of r at an endpoint of the operator's own.
func atHome(r *run.Run) {
	for i := range r.Setup.Steps {
		r.Setup.Steps[i].Endpoint = "home"
	}
}

// The table of model-endpoints, R25. A run that failed ends with exit code 1, and a paused one with 4 (internal/cli).
func TestHowAFailedSessionAtOpenAIIsJudged(t *testing.T) {
	t.Parallel()
	const (
		stops       = "stops"                   // at the first try, a fault of the factory
		pauses      = "pauses"                  // at the first try
		again       = "tries again, then stops" // after four tries
		againPauses = "tries again, then pauses"
	)
	rejected := answered(401, "")
	rejected.Rejected = true
	refused := cutWith(0) // no connection was made: the gateway's report holds no answer
	refused.Last = nil
	silent := gateway.Report{Ended: &gateway.Ended{}, Asked: true, Sent: []gateway.Sent{{Answer: gateway.Answer{Path: "/v1/chat/completions", Size: 10}, N: 1}}}
	afterGood := cutWith(0)
	afterGood.Last = &gateway.Answer{Path: "/v1/chat/completions", Status: 200, Size: 10}
	type row struct {
		report gateway.Report
		what   string
		says   string
	}
	rows := map[string]row{
		"a 401 that is confirmed":                     {rejected, stops, "endpoints.claude: the provider rejected the token (401), twice."},
		"a 401 that nothing confirmed":                {answered(401, ""), stops, "did not confirm"},
		"402":                                         {answered(402, ""), pauses, "402: the credit is used up."},
		"429":                                         {answered(429, ""), againPauses, "429"},
		"a 402 inside a stream":                       {inside(402, false), pauses, "402"},
		"a 429 inside a stream":                       {inside(429, false), againPauses, "429"},
		"a 400 inside a stream":                       {inside(400, false), stops, "400"},
		"a 503 inside a stream":                       {inside(503, false), again, "503"},
		"an error with no code inside a stream":       {inside(0, false), again, "with no code"},
		"a cut with the code 402":                     {inside(402, true), pauses, "402"},
		"a cut with the code 429":                     {inside(429, true), againPauses, "429"},
		"a cut with the code 403":                     {inside(403, true), stops, "403"},
		"a cut with the code 502":                     {inside(502, true), again, "502"},
		"a cut with an error with no code":            {inside(0, true), again, "with no code"},
		"a cut with the status 402":                   {cutWith(402), pauses, "402"},
		"a cut with the status 429":                   {cutWith(429), againPauses, "429"},
		"a cut with the status 404":                   {cutWith(404), stops, "404"},
		"a cut with the status 500":                   {cutWith(500), again, "500"},
		"a 409 inside a stream":                       {inside(409, false), stops, "409"},
		"a cut with the status 302":                   {cutWith(302), again, "broke"},
		"a cut with a status of success":              {cutWith(200), again, "broke"},
		"a cut with no status":                        {cutWith(0), again, "broke"},
		"no answer at all":                            {silent, again, "gave this session no answer"},
		"no connection was made":                      {refused, again, "broke"},
		"no connection was made, after a good answer": {afterGood, again, "broke"},
	}
	for _, status := range []int{400, 403, 404, 413, 422, 302, 405, 409, 410, 415, 451} { // the last six have no row of their own
		rows[fmt.Sprint(status)] = row{answered(status, ""), stops, fmt.Sprint(status)}
	}
	rows["404"] = row{answered(404, ""), stops, "404. It may not know the model by the name in endpoints.home.models."}
	for _, status := range []int{408, 500, 502, 503, 504, 529} {
		rows[fmt.Sprint(status)] = row{answered(status, ""), again, fmt.Sprint(status)}
	}
	for name, c := range rows {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tries, status := 1, run.StatusFailed
			if c.what == again || c.what == againPauses {
				tries = 4
			}
			if c.what == pauses || c.what == againPauses {
				status = run.StatusPaused
			}
			four := []gateway.Report{c.report, c.report, c.report, c.report}
			r, f, out, w := judgedAt(t, atHome, strings.Repeat(failStep("agent", words), tries), four[:tries]...)
			if out.Status != status || f.begun["build"] != tries || len(w.got) != tries-1 {
				t.Fatalf("Advance() = %+v after %d tries; want %s after %d", out, f.begun["build"], status, tries)
			}
			msg := out.Err.Error()
			if !strings.Contains(msg, c.says) || strings.Contains(msg, words) || !strings.Contains(msg, "uncommitted work") {
				t.Errorf("the message lacks %q or what the leaf holds, or has the program's words: %s", c.says, msg)
			}
			if !c.report.Rejected && c.says != "broke" && !strings.Contains(msg, "the endpoint home ") {
				t.Errorf("the message does not name the endpoint: %s", msg)
			}
			if strings.Contains(ledgerText(t, r), "anthropic-") { // also in the line of each retry
				t.Error("the ledger speaks of a header of claude")
			}
			if got := attempt(resumed(t, r)); got != 1 {
				t.Errorf("loop attempt = %d, want 1", got)
			}
		})
	}
	t.Run("a good answer in between", func(t *testing.T) {
		t.Parallel()
		r, f, out, _ := judgedAt(t, atHome, strings.Repeat(failStep("agent", words), 3), answered(429, ""), answered(503, ""), inside(0, true))
		if out.Status != run.StatusDone || f.begun["build"] != 4 || attempt(r) != 1 {
			t.Errorf("Advance() = %+v, %d tries, attempt %d", out, f.begun["build"], attempt(r))
		}
	})
	// The rest of the table is that of claude.
	t.Run("a refusal of the gateway", func(t *testing.T) {
		t.Parallel()
		_, _, out, _ := judgedAt(t, atHome, failStep("agent", words), refusedReport("a field", "speed", 403))
		if out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), `a field: "speed"`) {
			t.Errorf("Advance() = %+v", out)
		}
	})
	// What came to nothing at the server is not blamed on it when Odin knows another reason, and a session that asked nothing
	// or had an answer, and then worked on, had no silent server.
	for name, c := range map[string]struct {
		kind   string
		report gateway.Report
		status run.Status
		spent  int // the loop's attempt afterwards
	}{
		"its tokens, at a silent server":  {"token-limit", silent, run.StatusDone, 2},
		"its sandbox, at a silent server": {"infra", silent, run.StatusFailed, 1},
		"it asked nothing":                {"agent", gateway.Report{Ended: &gateway.Ended{}}, run.StatusDone, 2},
		"it had an answer":                {"agent", answered(200, ""), run.StatusDone, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, f, out, _ := judgedAt(t, atHome, failStep(c.kind, words), c.report)
			if out.Status != c.status || attempt(r) != c.spent || out.Err != nil && !strings.Contains(out.Err.Error(), words) {
				t.Errorf("Advance() = %+v after %d tries, attempt %d; want %s and %d, by the session's own words", out, f.begun["build"], attempt(r), c.status, c.spent)
			}
		})
	}
	t.Run("claude is as it was", func(t *testing.T) {
		t.Parallel()
		r, _, out, _ := judged(t, failStep("agent", words), silent)
		if out.Status != run.StatusDone || attempt(r) != 2 {
			t.Errorf("Advance() = %+v, attempt %d", out, attempt(r))
		}
	})
	// The guard ends a session that is silent for long. When a request had no answer then, the server was silent, and else
	// the program itself stood still (ruling 87).
	stalled := "opencode: no output for 10m0s: the session was ended as stalled"
	left := silent
	left.Left = true
	leftAfter := answered(200, "")
	leftAfter.Left = true
	leftAfter402 := answered(402, "")
	leftAfter402.Left = true
	// The gateway ended, or stalled, while the session waited for it: neither is the model's work (ruling 90).
	died, died400, late := answered(200, ""), answered(400, ""), gateway.Report{NoReport: true, Asked: true, Last: &gateway.Answer{Path: "/v1/chat/completions", Status: 200}}
	died.Died, died400.Died = errors.New("made up: it was killed"), errors.New("made up: it was killed")
	diedLeft := died
	diedLeft.Left = true
	const noAnswer = "the endpoint home gave no answer to a request of this session, which was ended for its silence. Look whether the server runs. One that is only slow needs a longer endpoints.home.inactivity"
	const ended, tooLate = "the gateway of home ended while the session ran: made up: it was killed.", "the gateway of home did not report the session's end in time."
	for name, c := range map[string]struct {
		kind, said string
		at         func(*run.Run)
		report     gateway.Report
		status     run.Status
		says       string // in the ledger; "" for the limit's own words alone
		spent      int
	}{
		"at a silent server":                           {"agent", stalled, atHome, left, run.StatusDone, noAnswer, 1},
		"at a server that is silent after two answers": {"agent", stalled, atHome, leftAfter, run.StatusDone, noAnswer, 1},
		"with no request open":                         {"agent", stalled, atHome, answered(200, ""), run.StatusDone, "", 2},
		"its tokens, with a request open":              {"token-limit", "over its limit", atHome, leftAfter, run.StatusDone, "", 2},
		"at claude":                                    {"agent", stalled, func(*run.Run) {}, leftAfter, run.StatusDone, "", 2},
		// The program waited for its next try.
		"no connection":                      {"agent", stalled, atHome, refused, run.StatusDone, "the connection to the endpoint home broke", 1},
		"no connection, after a good answer": {"agent", stalled, atHome, afterGood, run.StatusDone, "the connection to the endpoint home broke", 1},
		"a 503":                              {"agent", stalled, atHome, answered(503, ""), run.StatusDone, "answers this session with 503", 1},
		"a 429":                              {"agent", stalled, atHome, answered(429, ""), run.StatusDone, "answers this session with 429", 1},
		"a 402":                              {"agent", stalled, atHome, answered(402, ""), run.StatusPaused, "answers this session with 402", 1},
		"a 402, and then a request open":     {"agent", stalled, atHome, leftAfter402, run.StatusPaused, "answers this session with 402", 1},
		"a 400":                              {"agent", stalled, atHome, answered(400, ""), run.StatusDone, "", 2},
		"no connection, at claude":           {"agent", stalled, func(*run.Run) {}, afterGood, run.StatusDone, "", 2},
		"its gateway ended":                  {"agent", stalled, atHome, died, run.StatusDone, ended, 1},
		"its gateway ended, after a 400":     {"agent", stalled, atHome, died400, run.StatusDone, ended, 1},
		"its gateway ended, a request open":  {"agent", stalled, atHome, diedLeft, run.StatusDone, ended, 1},
		"its report came too late":           {"agent", stalled, atHome, late, run.StatusDone, tooLate, 1},
		"its gateway ended, at claude":       {"agent", stalled, func(*run.Run) {}, died, run.StatusDone, "", 2},
		"its report was late, at claude":     {"agent", stalled, func(*run.Run) {}, late, run.StatusDone, "", 2},
		"its tokens, when its gateway ended": {"token-limit", "over its limit", atHome, died, run.StatusDone, "", 2},
		"its tokens, after a 503":            {"token-limit", "over its limit", atHome, answered(503, ""), run.StatusDone, "", 2},
	} {
		t.Run("stalled: "+name, func(t *testing.T) {
			t.Parallel()
			r, f, out, _ := judgedAt(t, c.at, failStep(c.kind, c.said), c.report)
			if out.Status != c.status || attempt(r) != c.spent {
				t.Errorf("Advance() = %+v after %d tries, attempt %d; want %s in attempt %d", out, f.begun["build"], attempt(r), c.status, c.spent)
			}
			text := ledgerText(t, r)
			if c.says == "" && strings.Contains(text, "the endpoint home ") || !strings.Contains(text, c.says) {
				t.Errorf("the ledger lacks %q, or blames the server:\n%s", c.says, text)
			}
		})
	}
	t.Run("a cap is before an answer", func(t *testing.T) {
		t.Parallel()
		r, _, out, _ := judgedAt(t, atHome, failStep("token-limit", "over its limit"), answered(402, ""))
		if out.Status != run.StatusDone || attempt(r) != 2 {
			t.Errorf("Advance() = %+v, attempt %d; want the cap's", out, attempt(r))
		}
	})
	t.Run("a gateway that gave up is before a 5xx", func(t *testing.T) {
		t.Parallel()
		lost := answered(503, "")
		lost.Gone = lostGateway{}
		_, f, out, _ := judgedAt(t, atHome, failStep("agent", words), lost)
		if out.Status != run.StatusFailed || f.begun["build"] != 1 || !NoResumeHint(out.Err) {
			t.Errorf("Advance() = %+v after %d tries", out, f.begun["build"])
		}
	})
}

func TestTheFirstRowThatFitsIsJudged(t *testing.T) {
	t.Parallel()
	// A cap on tokens with a refusal as the last answer is the cap's; a rejected token is before the cap.
	r := refusedReport("a field", "speed", 403)
	r.Rejected = true
	_, _, out, _ := judged(t, failStep("token-limit", "over its limit"), r)
	if out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "rejected the token") {
		t.Errorf("Advance() = %+v; the rejected token is the first row", out)
	}
}

// The silence guard is read by the words of Gleipnir's runner, which this pins.
type silent struct{ gungnir.Runner }

func (silent) Run(ctx context.Context, _ gungnir.Cmd) (gungnir.ExecResult, error) {
	<-ctx.Done()
	return gungnir.ExecResult{}, ctx.Err()
}

type mute struct{ gsession.Driver }

func (mute) Command(gungnir.Task) (gsession.Command, error) { return gsession.Command{}, nil }
func (mute) Usage([]byte) gungnir.Usage                     { return gungnir.Usage{} }

func TestTheSilenceLimitIsJudgedAsToday(t *testing.T) {
	t.Parallel()
	_, err := gsession.Run(context.Background(), gungnir.Task{Sandbox: silent{}, TranscriptDir: t.TempDir(), Node: "n", Role: "r", Attempt: 1}, mute{},
		gsession.Options{Name: "x", Inactivity: 10 * time.Millisecond})
	if err == nil || !atItsCap(context.Background(), gungnir.Result{}, err) {
		t.Errorf("a stalled session is not read as at its cap: %v", err)
	}
}

func TestA429(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"rejected", "other", "exceeded"} {
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			r, f, out, w := judged(t, failStep("transient", "Server is temporarily limiting requests (not your usage limit)"), answered(429, value))
			if out.Status != run.StatusPaused || len(w.got) != 0 || f.begun["build"] != 1 {
				t.Fatalf("Advance() = %+v after %d waits; want a pause at the first try", out, len(w.got))
			}
			want := "the provider still answers 429 (anthropic-ratelimit-unified-status: " + value + ")"
			if p := r.State.Paused; p == nil || !strings.Contains(p.Reason, want) {
				t.Fatalf("pause %+v; want %q", r.State.Paused, want)
			}
			if got := strings.Contains(r.State.Paused.Reason, "used up"); got != (value == "rejected") {
				t.Errorf("says a quota is used up: %v, for %s", got, value)
			}
			if got := attempt(resumed(t, r)); got != 1 {
				t.Errorf("loop attempt = %d, want 1", got)
			}
		})
	}
	four := func(last gateway.Report, value string) []gateway.Report {
		return []gateway.Report{answered(429, value), answered(429, value), answered(429, value), last}
	}
	limit := failStep("agent", "You've hit your session limit")
	for _, value := range []string{"allowed", "allowed_warning", "absent"} {
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			r, f, out, w := judged(t, strings.Repeat(limit, 4), four(answered(429, value), value)...)
			if out.Status != run.StatusPaused || len(w.got) != 3 || f.begun["build"] != 4 {
				t.Fatalf("Advance() = %+v after %d waits and %d tries; want a pause after four", out, len(w.got), f.begun["build"])
			}
			if p := r.State.Paused; !strings.Contains(p.Reason, value) || strings.Contains(p.Reason, "used up") {
				t.Errorf("pause %+v", p)
			}
			if got := attempt(resumed(t, r)); got != 1 {
				t.Errorf("loop attempt = %d, want 1", got)
			}
		})
	}
	t.Run("a good answer in between", func(t *testing.T) {
		t.Parallel()
		r, f, out, _ := judged(t, limit+limit, answered(429, "allowed"), answered(429, "allowed"))
		if out.Status != run.StatusDone || f.begun["build"] != 3 || attempt(r) != 1 {
			t.Errorf("Advance() = %+v, %d tries, attempt %d", out, f.begun["build"], attempt(r))
		}
	})
	t.Run("the last try ends on a broken connection", func(t *testing.T) {
		t.Parallel()
		_, _, out, _ := judged(t, strings.Repeat(limit, 4), four(cutReport(), "allowed")...)
		if out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "4 times in a row") {
			t.Errorf("Advance() = %+v; want the run stopped", out)
		}
	})
	t.Run("without a gateway", func(t *testing.T) {
		t.Parallel()
		w := &waits{}
		r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n" + failStep("quota", "out of credits"), hooks: hooks(w)})
		if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusPaused || !strings.Contains(r.State.Paused.Reason, "out of credits") {
			t.Errorf("Advance() = %+v, %v; want the adapter's own reading", out, err)
		}
	})
}

// sideBySide runs three reviewers together, with a gateway, and do in place of the reviewers' agent.
func sideBySide(t *testing.T, f *fakeGateway, do func(context.Context, gungnir.Task, gungnir.Agent) (gungnir.Result, error)) (*run.Run, Outcome) {
	t.Helper()
	script, _ := roundScript(t, "{ in: 10, out: 10, turns: 1 }")
	r, _ := startSandboxed(t, threeReviewers, script)
	r.Gateway = f
	for role, a := range r.Setup.Agents {
		r.Setup.Agents[role] = wrapped{a, do}
	}
	out, err := Advance(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	return r, out
}

type wrapped struct {
	gungnir.Agent
	do func(context.Context, gungnir.Task, gungnir.Agent) (gungnir.Result, error)
}

func (w wrapped) Run(ctx context.Context, t gungnir.Task) (gungnir.Result, error) {
	return w.do(ctx, t, w.Agent)
}

// untilEnded waits for the session's context to end, and fails the test when it never does: the error alone would
// not, since the report of the gateway takes its place.
func untilEnded(t *testing.T, ctx context.Context) (gungnir.Result, error) {
	select {
	case <-ctx.Done():
		return gungnir.Result{}, &gungnir.SessionError{Kind: gungnir.FailureAgent, Err: ctx.Err()}
	case <-time.After(30 * time.Second):
		t.Error("the session was not ended")
		return gungnir.Result{}, errors.New("the session was not ended")
	}
}

func TestARejectedTokenEndsEverySession(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, out Outcome) {
		t.Helper()
		if out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "rejected the token") {
			t.Errorf("Advance() = %+v; want the run stopped for the token", out)
		}
	}
	t.Run("reviewers side by side", func(t *testing.T) {
		t.Parallel()
		f := newFake()
		var mu sync.Mutex
		waiting := 0
		all := make(chan struct{})
		_, out := sideBySide(t, f, func(ctx context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			if task.Node == "build" {
				return a.Run(ctx, task)
			}
			mu.Lock()
			if waiting++; waiting == 3 {
				close(all)
			}
			mu.Unlock()
			<-all
			if task.Node == "build-spec" {
				f.reject()
			}
			return untilEnded(t, ctx)
		})
		check(t, out)
	})
	t.Run("a fanout with parallel 2", func(t *testing.T) {
		t.Parallel()
		f := newFake()
		r := parallelRun(t, 2, "")
		r.Gateway = f
		both := newTogether(agentOf(r, "planner"), 2)
		setAgent(r, "planner", wrapped{both, func(ctx context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			if !strings.HasPrefix(task.Node, "ui-screen-") {
				return a.Run(ctx, task)
			}
			if _, err := a.Run(ctx, task); err != nil {
				return gungnir.Result{}, err
			}
			if task.Node == "ui-screen-home" {
				f.reject()
			}
			return untilEnded(t, ctx)
		}})
		out, err := Advance(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		check(t, out)
		if n := r.State.Attempts["ui-screen-login"]; n != 0 {
			t.Errorf("sessions of login = %d, want none", n)
		}
	})
}

func TestA403LetsTheOthersFinish(t *testing.T) {
	t.Parallel()
	forbidden := asked(gateway.Answer{Path: "/v1/messages", Status: 403, Type: "permission_error"})
	t.Run("reviewers side by side", func(t *testing.T) {
		t.Parallel()
		f := newFake()
		f.reports["build-spec"] = []gateway.Report{forbidden}
		r, out := sideBySide(t, f, func(ctx context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			res, err := a.Run(ctx, task)
			if task.Node == "build-spec" {
				return gungnir.Result{}, errors.New(words)
			}
			if task.Node != "build" && ctx.Err() != nil {
				return gungnir.Result{}, errors.New("a session beside it was ended")
			}
			return res, err
		})
		if out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "403") {
			t.Fatalf("Advance() = %+v; want the run stopped for the 403", out)
		}
		text := ledgerText(t, r)
		if strings.Contains(text, "a session beside it was ended") || f.begun["build-simple"] != 1 || f.begun["build-quality"] != 1 {
			t.Errorf("the reviewers beside it did not finish:\n%s", text)
		}
	})
	t.Run("a fanout with parallel 2", func(t *testing.T) {
		t.Parallel()
		f := newFake()
		f.reports["ui-screen-home"] = []gateway.Report{forbidden}
		r := parallelRun(t, 2, "")
		r.Gateway = f
		setAgent(r, "planner", wrapped{newTogether(agentOf(r, "planner"), 2), func(ctx context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			res, err := a.Run(ctx, task)
			if task.Node == "ui-screen-home" {
				return gungnir.Result{}, errors.New(words)
			}
			return res, err
		}})
		out, err := Advance(context.Background(), r)
		if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "403") {
			t.Fatalf("Advance() = %+v, %v; want the run stopped for the 403", out, err)
		}
		rec := r.State.Fanouts["ui-design"]
		// The third screen may have started, when the viewer's ended before the 403 came back.
		if rec == nil || !rec.Done["viewer"] || rec.Done["home"] {
			t.Errorf("the screen beside it did not finish: %+v", rec)
		}
	})
}

func TestARefusalAndASuccess(t *testing.T) {
	t.Parallel()
	start := refusedReport("a method, path or query", "GET /v1/quota", 403)
	start.Last = &gateway.Answer{Path: "/v1/messages", Status: 200}
	t.Run("a success warns, once for each thing", func(t *testing.T) {
		t.Parallel()
		both := start
		both.Refused = append(both.Refused, both.Refused[0], refusal("a field", "speed", 403))
		_, _, out, _ := judged(t, "", both)
		warn := strings.Join(out.Warn, "\n")
		if out.Status != run.StatusDone || strings.Count(warn, "GET /v1/quota") != 1 || strings.Count(warn, "speed") != 1 {
			t.Errorf("Advance() = %+v; want one warning for each thing", out)
		}
	})
	t.Run("a failure of its own spends an attempt", func(t *testing.T) {
		t.Parallel()
		// The refused path holds "quota", which pauses nothing.
		r, _, out, _ := judged(t, failStep("agent", "tests fail"), start)
		if out.Status != run.StatusDone || attempt(r) != 2 {
			t.Errorf("Advance() = %+v, attempt %d; want the next attempt", out, attempt(r))
		}
	})
	count := gateway.Answer{Path: "/v1/messages/count_tokens", Status: 403, Kind: "a field", Refused: "system"}
	for name, c := range map[string]gateway.Report{
		"a refused count": {Ended: &gateway.Ended{}, Asked: true, Last: &gateway.Answer{Path: "/v1/messages", Status: 200}, Refused: []gateway.Answer{count}},
		"a failed count": {Ended: &gateway.Ended{}, Asked: true, Last: &gateway.Answer{Path: "/v1/messages", Status: 200},
			CountFailed: []gateway.Answer{{Path: "/v1/messages/count_tokens", Status: 529}}},
	} {
		for kind, spent := range map[string]int{"agent": 2, "": 1} {
			t.Run(name+" "+kind, func(t *testing.T) {
				t.Parallel()
				steps := ""
				if kind != "" {
					steps = failStep(kind, "tests fail")
				}
				r, _, out, _ := judged(t, steps, c)
				if out.Status != run.StatusDone || attempt(r) != spent || !strings.Contains(strings.Join(out.Warn, "\n"), "count_tokens") {
					t.Errorf("Advance() = %+v, attempt %d; want attempt %d and a warning", out, attempt(r), spent)
				}
			})
		}
	}
	t.Run("all on another path", func(t *testing.T) {
		t.Parallel()
		_, _, out, _ := judged(t, failStep("agent", words), refusedReport("a method, path or query", "POST /v2/messages", 403))
		if out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "/v2/messages") {
			t.Errorf("Advance() = %+v; want a fault of the factory", out)
		}
	})
}

// A gateway that cannot be started again says so at the next try's begin, too.
func TestARefusedBeginIsAFaultOfTheFactory(t *testing.T) {
	t.Parallel()
	w := &waits{}
	// The scripted agent takes its step by the session's number, and the refused try has one.
	r := startWith(t, setup{pack: unitCheck, nodes: loopNode, script: "steps:\n  build:\n" + goodStep + goodStep, hooks: hooks(w)})
	f := newFake()
	f.beginErr["build"] = []error{lostGateway{}}
	r.Gateway = f
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed || len(w.got) != 0 || !strings.Contains(out.Err.Error(), "4 times in 10 minutes") ||
		!strings.Contains(out.Err.Error(), "no attempt was spent") {
		t.Fatalf("Advance() = %+v, %v; want a fault of the factory", out, err)
	}
	if got := attempt(resumed(t, r)); got != 1 {
		t.Errorf("loop attempt = %d, want 1", got)
	}
}

func TestATimeCapIsJudgedAsToday(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-ctx.Done()
	if !atItsCap(ctx, gungnir.Result{}, errors.New("claude-code: the command was ended")) {
		t.Error("a session past its time is not read as at its cap")
	}
	if atItsCap(context.Background(), gungnir.Result{}, errors.New("claude-code: exit 1")) {
		t.Error("any failure is read as at a cap")
	}
}

func TestAnInterruptedSessionIsNotJudged(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n    - { error: stopped }\n"})
	f := newFake()
	f.reports["a"] = []gateway.Report{answered(403, "")}
	r.Gateway = f
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for role, a := range r.Setup.Agents {
		r.Setup.Agents[role] = wrapped{a, func(c context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			res, err := a.Run(c, task)
			cancel() // the operator
			return res, err
		}}
	}
	out, err := Advance(ctx, r)
	if err != nil || out.Status != run.StatusFailed || strings.Contains(out.Err.Error(), "403") {
		t.Errorf("Advance() = %+v, %v; want the interrupt, not the report", out, err)
	}
	if len(f.reports["a"]) != 0 || len(f.finished) != 1 || f.finished[0] != nil {
		t.Errorf("the session was not ended at the gateway with a live context: %v", f.finished)
	}
}

// A session can fail with a result and no error; it is judged as any failed one.
func TestAFailedResultIsJudged(t *testing.T) {
	t.Parallel()
	step := "    - { result: { status: failed, summary: '" + words + "' } }\n"
	r, _, out, _ := judged(t, step, refusedReport("a field", "speed", 403))
	if out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "speed") || attempt(r) != 1 {
		t.Errorf("Advance() = %+v, attempt %d; want the refusal, and no attempt", out, attempt(r))
	}
}

// Every kind that this build would refuse again says so, and no other.
func TestWhatIsRefusedAgain(t *testing.T) {
	t.Parallel()
	for kind, again := range map[string]bool{
		"a method, path or query": true, "a path": true, "a way out": true, "a field": true, "a type": true,
		"a block with no type at": true, "a value of anthropic-beta": true, "a value at": true, "a model": true,
		"an encoding": true, "an upgrade": true,
		"a body that is not the JSON it must be": false, "a check that took too long": false, "a body over 32 MiB": false,
		"a body that took more than 60 seconds": false, "a request past what a session may have open": false,
		"the authorization of this request": false,
	} {
		_, err := judge(nil, gungnir.Result{}, errors.New(words), refusedReport(kind, "", 403), false, false)
		if got := strings.Contains(err.Error(), "This build will refuse it again"); got != again || NoResumeHint(err) != again {
			t.Errorf("%s: refused again %v, want %v: %v", kind, got, again, err)
		}
	}
}

// Only a message of a session that will not be tried again says that the leaf holds its work.
func TestATransientMessageSaysNothingOfTheWork(t *testing.T) {
	t.Parallel()
	for name, rep := range map[string]gateway.Report{
		"a cut": cutReport(), "no report": {NoReport: true}, "the gateway ended": {Gone: errors.New("made up")},
		"a 429": answered(429, "allowed"),
	} {
		for _, last := range []bool{false, true} {
			_, err := judge(nil, gungnir.Result{}, errors.New(words), rep, false, last)
			if (name != "a 429" || !last) && gungnir.FailureOf(err) != gungnir.FailureTransient {
				t.Errorf("%s, last try %v: %v is not transient", name, last, err)
			}
			if got := strings.Contains(err.Error(), "uncommitted work"); got != last {
				t.Errorf("%s, last try %v: %v", name, last, err)
			}
		}
	}
}

// Words that the program wrote cannot make a session one that stalled, which is judged by no report.
func TestTheWordsOfAStallInTheMiddleDecideNothing(t *testing.T) {
	t.Parallel()
	said := "claude-code: exit 1: the session was ended as stalled\nand more of its standard error"
	for name, c := range map[string]struct {
		rep    gateway.Report
		status run.Status
		want   string
	}{
		"a 403": {asked(gateway.Answer{Path: "/v1/messages", Status: 403, Type: "permission_error"}), run.StatusFailed, "403"},
		"a 429": {answered(429, "rejected"), run.StatusPaused, "429"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, _, out, _ := judged(t, failStep("agent", said), c.rep)
			why := fmt.Sprint(out.Err)
			if out.Status != c.status || !strings.Contains(why, c.want) || attempt(r) != 1 {
				t.Errorf("Advance() = %+v, attempt %d", out, attempt(r))
			}
		})
	}
}

type interrupted struct {
	*fakeGateway
	cancel context.CancelFunc
}

func (g *interrupted) Begin(context.Context, string, string) (run.GatewaySession, error) {
	g.cancel()
	return nil, fmt.Errorf("the gateway did not begin the session: %w", context.Canceled)
}

// A Ctrl-C while the session begins is the operator's, and no fault of the factory.
func TestAnInterruptWhileASessionBegins(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n" + goodStep})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Gateway = &interrupted{newFake(), cancel}
	out, err := Advance(ctx, r)
	msg := fmt.Sprint(out.Err, err)
	if strings.Contains(msg, "fault of the factory") || !strings.Contains(msg, "context canceled") {
		t.Errorf("Advance() = %+v, %v; want the interrupt", out, err)
	}
}

// The session is given what the gateway's session holds.
func TestTheSessionIsGivenItsPlaceholder(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n" + goodStep})
	r.Gateway = newFake()
	var got *gungnir.SessionGateway
	for role, a := range r.Setup.Agents {
		r.Setup.Agents[role] = wrapped{a, func(ctx context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			got = task.Gateway
			return a.Run(ctx, task)
		}}
	}
	if _, err := Advance(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Placeholder != "made-up" || got.URL != "http://ygg-gateway-claude:8443" {
		t.Errorf("task.Gateway = %+v", got)
	}
}

// A session past its node's time is the cap's, whatever the report says.
func TestASessionPastItsTimeIsNotJudged(t *testing.T) {
	t.Parallel()
	node := strings.Replace(oneNode, "kind: agent,", "kind: agent, timeout: 200ms,", 1)
	r := startWith(t, setup{nodes: node, script: "steps:\n  a:\n    - hang: true\n"})
	f := newFake()
	f.reports["a"] = []gateway.Report{refusedReport("a field", "speed", 403)}
	r.Gateway = f
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed || strings.Contains(out.Err.Error(), "speed") {
		t.Errorf("Advance() = %+v, %v; want the time cap", out, err)
	}
}

// After the token was rejected no session begins.
func TestNoSessionBeginsAfterARejectedToken(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n" + goodStep})
	f := newFake()
	f.reject()
	r.Gateway = f
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed || f.begun["a"] != 0 || !strings.Contains(out.Err.Error(), "rejected the token") ||
		strings.Contains(out.Err.Error(), "uncommitted") {
		t.Errorf("Advance() = %+v, %v, %d begins", out, err, f.begun["a"])
	}
}

type needsNone struct{ *fakeGateway }

func (needsNone) Begin(context.Context, string, string) (run.GatewaySession, error) {
	return nil, nil //nolint:nilnil // a role that needs no gateway
}

func (needsNone) GivenUp(string) <-chan struct{} { return nil }

// A session of a role that needs no gateway still ends when the token is rejected, and spends no attempt.
func TestARejectedTokenEndsASessionWithNoneOfItsOwn(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{pack: unitCheck, nodes: loopNode, script: "steps:\n  build:\n" + goodStep + goodStep})
	f := newFake()
	r.Gateway = needsNone{f}
	for role, a := range r.Setup.Agents {
		r.Setup.Agents[role] = wrapped{a, func(ctx context.Context, _ gungnir.Task, _ gungnir.Agent) (gungnir.Result, error) {
			f.reject()
			return untilEnded(t, ctx)
		}}
	}
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "rejected the token") || attempt(r) != 1 {
		t.Errorf("Advance() = %+v, %v, attempt %d", out, err, attempt(r))
	}
}

// The message of a rejected token names the program of the credential's command alone.
func TestTheRejectedTokensMessageNamesTheProgramAlone(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n" + goodStep})
	r.Setup.Config.Endpoints = map[string]schema.Endpoint{schema.EndpointClaude: {
		Credential: &schema.CredentialSource{Command: []string{"/opt/made-up/secret-tool", "lookup", "made-up-item"}}}}
	r.Gateway = newFake()
	msg := rejectedMessage(r, "")
	if !strings.Contains(msg, "the command secret-tool gets it") || strings.Contains(msg, "made-up") {
		t.Errorf("rejectedMessage() = %s", msg)
	}
}

// It names the endpoint that rejected its token, whatever the session's own is, and where that token comes from.
func TestTheRejectedTokensMessageNamesItsEndpoint(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n" + goodStep})
	from := func(program string) schema.Endpoint {
		return schema.Endpoint{Credential: &schema.CredentialSource{Command: []string{program}}}
	}
	r.Setup.Config.Endpoints = map[string]schema.Endpoint{"claude": from("tool-of-claude"), "rack": from("tool-of-rack"),
		"home": {Credential: &schema.CredentialSource{Env: "MADE_UP_HOME_KEY"}}, "bare": {}}
	for at, want := range map[string]string{"claude": "where the command tool-of-claude gets it", "rack": "where the command tool-of-rack gets it", "home": "in the variable MADE_UP_HOME_KEY",
		"bare": "(401), twice. The config names none: give one in endpoints.bare.credential, then run: "} {
		f := newFake()
		f.at = at
		r.Gateway = f
		if msg := rejectedMessage(r, ""); !strings.HasPrefix(msg, "endpoints."+at+": the provider rejected the token") || !strings.Contains(msg, want) {
			t.Errorf("at %s: %s", at, msg)
		}
	}
}

// What a session made the gateway refuse cannot fill run.json: 50 warnings, then one line that counts the rest, and no
// control character.
func TestTheWarningsAreBounded(t *testing.T) {
	t.Parallel()
	many := gateway.Report{Ended: &gateway.Ended{}, Asked: true, Last: &gateway.Answer{Path: "/v1/messages", Status: 200},
		RefusedLeft: 5, CountFailedLeft: 2}
	for i := range 200 {
		many.Refused = append(many.Refused, refusal("a field", fmt.Sprintf("f%d\x1b[2J", i), 403))
	}
	r, _, out, _ := judged(t, "", many)
	if out.Status != run.StatusDone || len(r.State.GatewayWarnings) != 50 || len(out.Warn) < 51 {
		t.Fatalf("Advance() = %v; %d warnings kept, %d printed", out.Status, len(r.State.GatewayWarnings), len(out.Warn))
	}
	if strings.Contains(strings.Join(out.Warn, "\n"), "\x1b") || !strings.Contains(out.Warn[len(out.Warn)-1], "157 more refusals or failed requests of the gateway were not listed") {
		t.Errorf("the last warning: %q", out.Warn[len(out.Warn)-1])
	}
	for _, w := range out.Warn {
		if strings.HasSuffix(w, ".") { // ygg ends each warning with its own full stop
			t.Errorf("a warning with a full stop of its own: %q", w)
		}
	}
}

// A begin that fails started nothing, so its message says nothing of uncommitted work.
func TestAFailedBeginSaysNothingOfTheWork(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n" + goodStep})
	f := newFake()
	f.beginErr["a"] = []error{errors.New("made up")}
	r.Gateway = f
	out, err := Advance(context.Background(), r)
	msg := fmt.Sprint(out.Err)
	if err != nil || out.Status != run.StatusFailed || !strings.Contains(msg, "no attempt was spent") || strings.Contains(msg, "uncommitted") {
		t.Errorf("Advance() = %+v, %v", out, err)
	}
}

// A session that failed makes no warning of what it was refused, and counts none as left out.
func TestAFailedSessionMakesNoWarning(t *testing.T) {
	t.Parallel()
	refused := refusedReport("a method, path or query", "GET /v1/quota", 403)
	refused.Last = &gateway.Answer{Path: "/v1/messages", Status: 200}
	refused.RefusedLeft = 5
	r, _, out, _ := judged(t, failStep("agent", "tests fail"), refused)
	if out.Status != run.StatusDone || len(r.State.GatewayWarnings) != 0 || r.State.GatewayWarningsLeft != 0 || len(out.Warn) != 0 {
		t.Errorf("Advance() = %+v; kept %q and %d more", out, r.State.GatewayWarnings, r.State.GatewayWarningsLeft)
	}
}

// The warnings of the gateway are printed by the run that is done, and not at each stop on the way.
func TestAStopPrintsNoWarningOfTheGateway(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n    - { error: stopped }\n"})
	r.State.GatewayWarnings, r.State.GatewayWarningsLeft = []string{"a made-up warning"}, 3
	r.Gateway = newFake()
	out, err := Advance(context.Background(), r)
	if err != nil || out.Status != run.StatusFailed || len(out.Warn) != 0 {
		t.Errorf("Advance() = %+v, %v; want no warning", out, err)
	}
}

// The command in the message is the one that finds this run, and nothing is stuck to the end of its project's path.
func TestTheRejectedTokensCommandFindsTheRun(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n" + goodStep})
	r.Gateway = newFake()
	r.State.CommandProject = "/made/up"
	want := "then run: " + r.State.Command("run resume")
	for _, between := range []string{"", held} {
		if msg := rejectedMessage(r, between); !strings.HasSuffix(msg, want) || !strings.Contains(msg, "--project /made/up") ||
			!strings.Contains(msg, between) {
			t.Errorf("rejectedMessage() = %s", msg)
		}
	}
	r.State.CommandProject = ""
	if msg := rejectedMessage(r, held); !strings.HasSuffix(msg, "then run: ygg run resume "+r.State.ID+".") {
		t.Errorf("rejectedMessage() = %s", msg)
	}
}

// lostGateway is the error of a gateway that cannot be started again, whose text is the whole message.
type lostGateway struct{}

func (lostGateway) Error() string {
	return "the gateway ended 4 times in 10 minutes (last: made up). This is a fault of the factory, and no attempt was spent. Until the resume, a leaf may hold uncommitted work of its session. Run: ygg doctor. Then: ygg run resume r1 --project /made/up"
}
func (lostGateway) Is(target error) bool { return target == gateway.ErrGivenUp }

// The message of a gateway that gave up says itself what to do: it is said once, and no other hint follows it.
func TestAGiveUpHasOneHint(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, out Outcome) {
		t.Helper()
		msg := fmt.Sprint(out.Err)
		if out.Status != run.StatusFailed || !NoResumeHint(out.Err) || strings.Count(msg, "ygg run resume") != 1 ||
			!strings.HasSuffix(msg, "--project /made/up") || !strings.Contains(msg, "uncommitted work") ||
			strings.Count(msg, "fault of the factory") != 1 {
			t.Errorf("Advance() = %+v: %s", out, msg)
		}
	}
	t.Run("at a begin", func(t *testing.T) {
		t.Parallel()
		r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n" + goodStep})
		f := newFake()
		f.beginErr["a"] = []error{lostGateway{}}
		r.Gateway = f
		out, err := Advance(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		check(t, out)
	})
	t.Run("while the session runs", func(t *testing.T) {
		t.Parallel()
		r := startWith(t, setup{pack: unitCheck, nodes: loopNode, script: "steps:\n  build:\n" + goodStep + goodStep})
		f := newFake()
		f.reports["build"] = []gateway.Report{{Gone: lostGateway{}, Asked: true}}
		r.Gateway = f
		for role, a := range r.Setup.Agents {
			r.Setup.Agents[role] = wrapped{a, func(ctx context.Context, _ gungnir.Task, _ gungnir.Agent) (gungnir.Result, error) {
				close(f.givenUp)
				return untilEnded(t, ctx) // the live session is ended
			}}
		}
		out, err := Advance(context.Background(), r)
		if err != nil {
			t.Fatal(err)
		}
		check(t, out)
		if attempt(r) != 1 {
			t.Errorf("loop attempt = %d, want 1", attempt(r))
		}
	})
}

// A session of a role that needs no gateway goes on when the gateway gave up.
func TestAGiveUpLeavesASessionWithNoneOfItsOwn(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n" + goodStep})
	f := newFake()
	close(f.givenUp)
	r.Gateway = needsNone{f}
	for role, a := range r.Setup.Agents {
		r.Setup.Agents[role] = wrapped{a, func(ctx context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			select {
			case <-ctx.Done():
				return gungnir.Result{}, ctx.Err()
			case <-time.After(200 * time.Millisecond):
				return a.Run(ctx, task)
			}
		}}
	}
	if out, err := Advance(context.Background(), r); err != nil || out.Status != run.StatusDone {
		t.Errorf("Advance() = %+v, %v", out, err)
	}
}

// A run can have several gateways, so a line that a run keeps names the endpoint of its own, and one that two of them say
// alike is kept for each.
func TestWhatAGatewaySaidNamesItsEndpoint(t *testing.T) {
	t.Parallel()
	refused := refusedReport("a model", "other", 403)
	died := gateway.Report{Ended: &gateway.Ended{}, Died: errors.New("made up"), Asked: true}
	gone := gateway.Report{Gone: errors.New("made up"), Asked: true}
	for name, c := range map[string]struct {
		report gateway.Report
		want   string // %s is the endpoint
	}{
		"a refusal":     {refused, `the gateway of %s refused a model: "other"`},
		"it ended":      {gone, "the gateway of %s ended while the session ran"},
		"started again": {died, "the gateway of %s ended while the session ran"},
		"no report":     {gateway.Report{NoReport: true, Asked: true}, "the gateway of %s did not report the session's end in time"},
		"a cut":         {cutWith(0), "the connection to the endpoint %s broke"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for at, place := range map[string]func(*run.Run){"home": atHome, "claude": atClaude} {
				if name == "a cut" && at == "claude" {
					continue
				}
				r, _, _, _ := judgedAt(t, place, failStep("agent", words), c.report)
				if text, want := ledgerText(t, r), fmt.Sprintf(c.want, at); !strings.Contains(strings.ReplaceAll(text, `\"`, `"`), want) {
					t.Errorf("the ledger lacks %q:\n%s", want, text)
				}
			}
		})
	}

	r, _ := smallRun(t, "a")
	count := gateway.Report{Refused: refused.Refused, CountFailed: []gateway.Answer{{Path: countPath, Status: 500}}}
	for _, at := range []string{"home", "rack", "home"} {
		gatewayWarnings(r, run.Step{Endpoint: at}, count, true)
	}
	kept := r.State.GatewayWarnings
	if len(kept) != 4 || r.State.GatewayWarningsLeft != 0 {
		t.Fatalf("kept %d warnings, want 2 for each of 2 endpoints: %q", len(kept), kept)
	}
	for i, want := range []string{"the gateway of home refused", "a request to " + countPath + " at home was", "the gateway of rack refused", "a request to " + countPath + " at rack was"} {
		if !strings.HasPrefix(kept[i], want) {
			t.Errorf("warning %d is %q, want it to begin with %q", i, kept[i], want)
		}
	}
}

func atClaude(r *run.Run) {
	for i := range r.Setup.Steps {
		r.Setup.Steps[i].Endpoint = schema.EndpointClaude
	}
}
