package engine

// How a failed session of a run with a gateway is judged (change credential-gateway-claude-code, R19 and R20): by what
// the gateway reported of it, and never by the program's words, which say "Failed to authenticate" for every 403.
// docs/architecture.md §Gateway holds the table.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/run"
)

// GatewayFault is what the gateway's report says of a session that failed.
type GatewayFault struct {
	Msg    string
	NoHint bool // the message says itself what to do, and a resume alone would not do it
}

func (f *GatewayFault) Error() string { return f.Msg }

// NoResumeHint says that the hint to fix the cause and resume is not to be printed under err.
func NoResumeHint(err error) bool {
	var f *GatewayFault
	return errors.As(err, &f) && f.NoHint
}

const (
	held  = " Until the resume, the leaf holds the session's uncommitted work."
	fault = " This is a fault of the factory, and no attempt was spent." + held
	// The end of the message for what this build will refuse again (R19).
	notAgain = " This build will refuse it again. Do not resume with it: update ygg, or file the line above."
)

// The kinds of the gateway's refusals that the same build would make again: of a path, query, field, type, value or
// model. Its limits, and a body it could not read, are not among them.
var refusedAgain = []string{"a method, path or query", "a path", "a way out", "a field", "a type", "a block with no type at",
	"a value of anthropic-beta", "a value at", "a model"}

// atItsCap says whether the session ended at its own cap on turns, tokens or time, or by its silence limit: the
// gateway then judges nothing. tctx is the session's context with its time cap. Gleipnir's runner tells of a stalled
// session in words alone, which gateway_verdict_test.go pins.
func atItsCap(tctx context.Context, res gungnir.Result, err error) bool {
	kind, _ := jormungandr.Classify(res, err)
	return kind == gungnir.FailureTokenLimit || kind == gungnir.FailureTurnLimit ||
		errors.Is(tctx.Err(), context.DeadlineExceeded) ||
		err != nil && strings.Contains(err.Error(), "the session was ended as stalled")
}

// judge returns how a session with a gateway ended: the adapter's result and error, or a *gungnir.SessionError of its
// own when the report decides. The first row of R19 that fits decides. A session that succeeded is not judged. lastTry
// says that no retry is left.
func judge(r *run.Run, res gungnir.Result, err error, rep gateway.Report, capped, lastTry bool) (gungnir.Result, error) {
	if err == nil && res.Status != gungnir.StatusFailed {
		return res, nil
	}
	usage := res.Usage
	var se *gungnir.SessionError
	if errors.As(err, &se) {
		usage = se.Usage
	}
	as := func(kind gungnir.FailureKind, msg string, noHint bool) (gungnir.Result, error) {
		return gungnir.Result{}, &gungnir.SessionError{Kind: kind, Usage: usage, Err: &GatewayFault{msg, noHint}}
	}
	factory := func(msg string) (gungnir.Result, error) { return as(gungnir.FailureInfra, msg+fault, false) }

	if rep.Rejected {
		return as(gungnir.FailureInfra, rejectedMessage(r)+held, true)
	}
	if capped {
		return res, err
	}
	if last := rep.Last; last != nil {
		switch {
		case last.Kind != "":
			msg := "the gateway refused " + refusalText(*last) + "." + fault
			if slices.Contains(refusedAgain, last.Kind) {
				return as(gungnir.FailureInfra, msg+notAgain, true)
			}
			return as(gungnir.FailureInfra, msg, false)
		case last.Status == 401:
			return factory("the provider answers this session 401" + inBrackets(last.Type) + ", and the gateway's own request did not confirm that the token is rejected.")
		case last.Status == 403:
			return factory("the provider answers this session 403" + inBrackets(last.Type) + ".")
		case last.Status == 429:
			// The value of the header alone decides (R20). One that does not begin with "allowed" pauses at once.
			value := last.Ratelimit
			if value == "" {
				value = "absent"
			}
			msg := "the provider still answers 429 (anthropic-ratelimit-unified-status: " + value + ")"
			if value == "rejected" {
				msg += ": a quota is used up"
			}
			kind := gungnir.FailureQuota
			if (value == "absent" || strings.HasPrefix(value, "allowed")) && !lastTry {
				kind = gungnir.FailureTransient
			}
			return as(kind, msg+"."+held, false)
		}
	}
	switch {
	case errors.Is(rep.Gone, gateway.ErrGivenUp):
		return factory(rep.Gone.Error() + ".")
	case rep.Gone != nil:
		return as(gungnir.FailureTransient, "the gateway ended while the session ran: "+rep.Gone.Error()+"."+held, false)
	case rep.Cut:
		return as(gungnir.FailureTransient, "the connection to the provider broke, and no answer followed."+held, false)
	case rep.NoReport:
		return factory("the gateway did not report the session's end in time, so the session cannot be judged.")
	case rep.Stranger && !rep.Asked:
		return factory("a request with an unknown placeholder came while the session ran, and none with its own: the gateway may not have learned the placeholder.")
	}
	return res, err
}

// rejectedMessage is the proposal's message of the first row, the only one that says to replace the token. It names
// where the token comes from: the config's command, or else the variable.
func rejectedMessage(r *run.Run) string {
	from := "in the variable " + credentials.EnvVar(schema.CredentialClaude)
	if c := r.Setup.Config.Credentials[schema.CredentialClaude].Command; len(c) > 0 {
		from = "where the command " + filepath.Base(c[0]) + " gets it"
	}
	return "credentials.claude: the provider rejected the token (401), twice. Replace it " + from + ", then run: ygg run resume " + r.State.ID + "."
}

func inBrackets(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

// refusalText names what a refusal of the gateway refused. The gateway made a name that came from the session fit to
// be written.
func refusalText(a gateway.Answer) string {
	what := a.Kind
	if a.Refused != "" {
		what += `: "` + a.Refused + `"`
	}
	return fmt.Sprintf("%s (HTTP %d on %s)", what, a.Status, a.Path)
}

// gatewayWarnings keeps a warning for each thing that a session was refused and still succeeded (succeeded), and for
// each request to count tokens that was refused or failed, which decides nothing. Each is kept once in a run, and the
// run ends with them.
func gatewayWarnings(r *run.Run, rep gateway.Report, succeeded bool) {
	add := func(w string) {
		if !slices.Contains(r.State.GatewayWarnings, w) {
			r.State.GatewayWarnings = append(r.State.GatewayWarnings, w)
		}
	}
	for _, a := range rep.Refused {
		if succeeded || a.Path == countPath {
			add("the gateway refused " + refusalText(a) + ", and the session still succeeded or went on. If sessions need it, update ygg or file this line.")
		}
	}
	for _, a := range rep.CountFailed {
		add(fmt.Sprintf("a request to %s was answered %d%s. It decides nothing, and there is nothing to do unless it repeats.", a.Path, a.Status, inBrackets(a.Type)))
	}
}

const countPath = "/v1/messages/count_tokens"

// beginAtGateway starts one try of the session at the run's gateway, when the run has one and the role needs it.
func beginAtGateway(ctx context.Context, r *run.Run, sp sessionSpec) (run.GatewaySession, error) {
	if r.Gateway == nil {
		return nil, nil //nolint:nilnil // no gateway: the adapter alone judges
	}
	select {
	case <-r.Gateway.Rejected():
		return nil, &gungnir.SessionError{Kind: gungnir.FailureInfra, Err: &GatewayFault{rejectedMessage(r) + held, true}}
	default:
	}
	s, err := r.Gateway.Begin(ctx, sp.key, sp.role)
	if err != nil {
		return nil, &gungnir.SessionError{Kind: gungnir.FailureInfra, Err: &GatewayFault{Msg: err.Error() + "." + fault}}
	}
	return s, nil
}

// untilRejected ends the session's context when the provider rejects the token: every live session stops at once.
func untilRejected(ctx context.Context, g run.Gateway) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		select {
		case <-g.Rejected():
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}
