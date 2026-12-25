package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	gsession "github.com/ouroboric-dev/gleipnir/session"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// fakeGateway reports for each try of a session what the test says, in order; a try past the list reports a session
// that asked and was answered well.
type fakeGateway struct {
	mu       sync.Mutex
	reports  map[string][]gateway.Report
	beginErr map[string][]error
	begun    map[string]int
	rejected chan struct{}
	once     sync.Once
}

func newFake() *fakeGateway {
	return &fakeGateway{reports: map[string][]gateway.Report{}, beginErr: map[string][]error{}, begun: map[string]int{},
		rejected: make(chan struct{})}
}

func (f *fakeGateway) reject()                   { f.once.Do(func() { close(f.rejected) }) }
func (f *fakeGateway) Rejected() <-chan struct{} { return f.rejected }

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
	return &fakeSession{f, key}, nil
}

type fakeSession struct {
	f   *fakeGateway
	key string
}

func (s *fakeSession) Gateway() *gungnir.SessionGateway {
	return &gungnir.SessionGateway{URL: "http://ygg-gateway:8443", Placeholder: "made-up"}
}

func (s *fakeSession) Finish(context.Context) gateway.Report {
	s.f.mu.Lock()
	defer s.f.mu.Unlock()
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
	w := &waits{}
	r := startWith(t, setup{pack: unitCheck, nodes: loopNode, script: "steps:\n  build:\n" + steps + goodStep, hooks: hooks(w)})
	f := newFake()
	f.reports["build"] = reports
	r.Gateway = f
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
	given := gateway.Report{Gone: fmt.Errorf("the gateway ended 4 times in 10 minutes: %w", gateway.ErrGivenUp), Asked: true}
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
			[]string{"credentials.claude: the provider rejected the token (401), twice.", "CLAUDE_CODE_OAUTH_TOKEN", "ygg run resume"}, true},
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
		"7 a cut":                  {"agent", []gateway.Report{cutReport()}, run.StatusDone, false, nil, false},
		"7 the gateway ended":      {"agent", []gateway.Report{died}, run.StatusDone, false, nil, false},
		"8 it cannot be started":   {"agent", []gateway.Report{given}, run.StatusFailed, false, []string{"the gateway ended 4 times in 10 minutes"}, false},
		"no report":                {"agent", []gateway.Report{late}, run.StatusFailed, false, []string{"did not report"}, false},
		"9 nothing of these":       {"agent", []gateway.Report{answered(200, "")}, run.StatusDone, true, nil, false},
		"9 no request":             {"agent", []gateway.Report{nothing}, run.StatusDone, true, nil, false},
		"9 no request, a stranger": {"agent", []gateway.Report{stranger}, run.StatusFailed, false, []string{"placeholder"}, false},
		"9 a transient of its own": {"transient", []gateway.Report{nothing}, run.StatusDone, false, nil, false},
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

// untilEnded waits for the session's context to end, or says that it never did.
func untilEnded(ctx context.Context) (gungnir.Result, error) {
	select {
	case <-ctx.Done():
		return gungnir.Result{}, &gungnir.SessionError{Kind: gungnir.FailureAgent, Err: ctx.Err()}
	case <-time.After(30 * time.Second):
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
			return untilEnded(ctx)
		})
		check(t, out)
	})
	t.Run("a fanout with parallel 2", func(t *testing.T) {
		t.Parallel()
		f := newFake()
		r := parallelRun(t, 2, "")
		r.Gateway = f
		both := newTogether(r.Setup.Agents["planner"], 2)
		r.Setup.Agents["planner"] = wrapped{both, func(ctx context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			if !strings.HasPrefix(task.Node, "ui-screen-") {
				return a.Run(ctx, task)
			}
			if _, err := a.Run(ctx, task); err != nil {
				return gungnir.Result{}, err
			}
			if task.Node == "ui-screen-home" {
				f.reject()
			}
			return untilEnded(ctx)
		}}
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
		r.Setup.Agents["planner"] = wrapped{newTogether(r.Setup.Agents["planner"], 2), func(ctx context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			res, err := a.Run(ctx, task)
			if task.Node == "ui-screen-home" {
				return gungnir.Result{}, errors.New(words)
			}
			return res, err
		}}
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
	f.beginErr["build"] = []error{fmt.Errorf("the gateway ended 4 times in 10 minutes: %w", gateway.ErrGivenUp)}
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
	if len(f.reports["a"]) != 0 {
		t.Error("the session was not ended at the gateway")
	}
}
