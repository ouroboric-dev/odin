package engine

// How a failed session of a run with a gateway is judged (changes credential-gateway-claude-code, R19 and
// R20, and model-endpoints, R25): by what the gateway reported of it, and never by the program's words, which say
// "Failed to authenticate" for every 403.
// docs/architecture.md §Gateway holds the table.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/gateway"
	"github.com/ouroboric-dev/odin/internal/metrics"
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
	return errors.As(err, &f) && f.NoHint || errors.Is(err, errPartsInPlace)
}

const (
	// held is said of a session that stops or pauses the run; one that is tried again keeps nothing of its work.
	held    = " Until the resume, the leaf holds the session's uncommitted work."
	noSpend = " This is a fault of the factory, and no attempt was spent."
	unspent = " No attempt was spent." // where the factory is not at fault
	fault   = noSpend + held
	// The end of the message for what this build will refuse again (R19).
	notAgain = " This build will refuse it again. Do not resume with it: update ygg, or file the line above."
)

// The kinds of the gateway's refusals that the same build would make again: of a path, query, field, type, value or
// model. Its limits, and a body it could not read, are not among them.
var refusedAgain = []string{"a method, path or query", "a path", "a way out", "a field", "a type", "a block with no type at",
	"a value of anthropic-beta", "a value at", "a model", "an encoding", "an upgrade"}

// atItsCap says whether the session ended at its own cap on turns, tokens or time, or by its silence limit: the
// gateway then judges nothing. tctx is the session's context with its time cap. Gleipnir's runner tells of a stalled
// session in words alone, which gateway_verdict_test.go pins.
func atItsCap(tctx context.Context, res gungnir.Result, err error) bool {
	kind, _ := jormungandr.Classify(res, err)
	return kind == gungnir.FailureTokenLimit || kind == gungnir.FailureTurnLimit ||
		errors.Is(tctx.Err(), context.DeadlineExceeded) ||
		stalled(err)
}

// stalled says whether err is that of a session that Gleipnir's guard ended for its silence.
func stalled(err error) bool {
	return err != nil && strings.HasSuffix(err.Error(), ": the session was ended as stalled")
}

// failed is what the last answer of a session at an endpoint of protocol openai failed with: its HTTP status, or the code
// of the error inside an answer that began well, which is a 500 when it gave none. It is 0 for an answer that did not
// fail, and for a cut that says neither. words is the same for a person.
func failed(a gateway.Answer) (code int, words string) {
	switch {
	case a.Failed != nil && a.Failed.Code == nil:
		return 500, "an error with no code inside its answer"
	case a.Failed != nil:
		return *a.Failed.Code, fmt.Sprintf("the error %d inside its answer", *a.Failed.Code)
	case a.Status >= 400, a.Status >= 300 && !a.Cut: // the gateway follows no redirect
		return a.Status, strconv.Itoa(a.Status)
	}
	return 0, ""
}

// openAIKind is the table of model-endpoints, R25, for the code that an endpoint of protocol openai failed with; "" for 0. A
// code that it does not name is a fault of the factory as a 400 is: a loop's attempts are for the work of the model.
func openAIKind(code int, lastTry bool) gungnir.FailureKind {
	switch {
	case code == 0:
		return ""
	case code == 402, code == 429 && lastTry:
		return gungnir.FailureQuota
	case code == 408, code == 429, code >= 500:
		return gungnir.FailureTransient
	}
	return gungnir.FailureInfra // a 401 that is confirmed is Report.Rejected
}

// judge is judgeAt for claude.
func judge(r *run.Run, res gungnir.Result, err error, rep gateway.Report, capped, lastTry bool) (gungnir.Result, error) {
	return judgeAt(run.Step{Endpoint: schema.EndpointClaude}, r, res, err, rep, capped, lastTry)
}

// judgeAt returns how a session of st ended: the adapter's result and error, or a *gungnir.SessionError of its
// own when the report decides. The first row of R19 that fits decides. A session that succeeded is not judged. lastTry
// says that no retry is left.
func judgeAt(st run.Step, r *run.Run, res gungnir.Result, err error, rep gateway.Report, capped, lastTry bool) (gungnir.Result, error) {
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
		return as(gungnir.FailureInfra, rejectedMessage(r, held), true)
	}
	if rep.Signed {
		return as(gungnir.FailureInfra, signedMessage(r, held, st), true)
	}
	at := st.Endpoint
	claude := at == schema.EndpointClaude || at == "" // "" is an agent that asks no model
	transient := func(msg string) (gungnir.Result, error) {
		if lastTry {
			msg += held
		}
		return as(gungnir.FailureTransient, msg, false)
	}
	var kind gungnir.FailureKind // of the table for openai, and what it says
	var answer string
	if rep.Last != nil && !claude {
		code, said := failed(*rep.Last)
		kind, answer = openAIKind(code, lastTry), "the endpoint "+at+" answers this session with "+said+toDo(code, st)
	}
	lost := "" // what the gateway itself did, which is no work of the model's
	switch {
	case rep.Died != nil: // it was started again, and no answer of the session followed
		lost = gatewayOf(st) + " ended while the session ran: " + rep.Died.Error() + "."
	case rep.NoReport:
		lost = gatewayOf(st) + " did not report the session's end in time."
	}
	switch {
	case !capped:
	case claude || !stalled(err):
		return res, err
	case rep.Cut || kind == gungnir.FailureTransient || kind == gungnir.FailureQuota: // the program waited for its next try
	case lost != "":
		return transient(lost)
	case rep.Left: // it was the server that was silent, and not the program
		return transient("the endpoint " + at + " gave no answer to a request of this session, which was ended for its silence. Look whether the server runs. One that is only slow needs a longer endpoints." + at + ".inactivity.")
	default:
		return res, err
	}
	if last := rep.Last; last != nil {
		switch {
		case last.Kind != "":
			msg := gatewayOf(st) + " refused " + refusalText(*last) + "." + fault
			if slices.Contains(refusedAgain, last.Kind) {
				return as(gungnir.FailureInfra, msg+notAgain, true)
			}
			return as(gungnir.FailureInfra, msg, false)
		case kind == gungnir.FailureInfra && last.Status == 401:
			return factory(answer + ", and the gateway's own request did not confirm that the credential is rejected.")
		case kind == gungnir.FailureInfra:
			return factory(answer + ".")
		case kind == gungnir.FailureQuota:
			return as(kind, answer+"."+held, false)
		case !claude: // what is tried again comes after a gateway that ended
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
			if value == "absent" || strings.HasPrefix(value, "allowed") {
				if !lastTry {
					return as(gungnir.FailureTransient, msg+".", false)
				}
			}
			return as(gungnir.FailureQuota, msg+"."+held, false)
		}
	}
	known, _ := jormungandr.Classify(res, err)
	switch {
	case errors.Is(rep.Gone, gateway.ErrGivenUp): // its text is the whole message, so no hint follows it
		return as(gungnir.FailureInfra, rep.Gone.Error(), true)
	case rep.Gone != nil:
		return transient(gatewayOf(st) + " ended while the session ran: " + rep.Gone.Error() + ".")
	case rep.Died != nil:
		return transient(lost)
	case kind == gungnir.FailureTransient:
		return transient(answer + ".")
	case rep.Cut && !claude:
		return transient("the connection to the endpoint " + at + " broke, and no answer followed.")
	case rep.Cut:
		return transient("the connection to the provider broke, and no answer followed.")
	case rep.NoReport:
		// A machine that stalls for a while must not end an unattended run.
		return transient(lost)
	case !claude && rep.Asked && rep.Last == nil && known == gungnir.FailureAgent:
		// The session asked, and nothing answered. A reason of its own, such as its sandbox's end, comes first.
		return transient("the endpoint " + at + " gave this session no answer. Look whether the server runs.")
	case rep.Stranger && !rep.Asked:
		return factory("a request with an unknown placeholder came while the session ran, and none with its own: the gateway may not have learned the placeholder.")
	}
	return res, err
}

// rejectedMessage is the proposal's message of the first row, the only one that says to replace the token. It names the
// endpoint that rejected it, which need not be that of the session, and where the token comes from: the config's command,
// or else the variable. also is said before the command to run, which
// ends the message.
func rejectedMessage(r *run.Run, also string) string {
	endpoint := r.Gateway.RejectedAt()
	command, variable := credentials.SourceOf(r.Setup.Config, endpoint)
	from := credentialOf(r, endpoint)
	switch {
	case len(command) > 0:
		from = "Replace it where the command " + filepath.Base(command[0]) + " gets it"
	case variable != "":
		from = "Replace it in the variable " + variable
	}
	return "endpoints." + endpoint + ": the provider rejected the token (401), twice." + also + " " + from + ", then run: " + resumeCommand(r)
}

func inBrackets(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

// gatewayOf is the gateway of the endpoint of st in the words of a message: a run can have several.
func gatewayOf(st run.Step) string {
	if st.Endpoint == "" {
		return "the gateway"
	}
	return "the gateway of " + st.Endpoint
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

// maxWarnings is how many warnings of the gateway a run keeps; the rest are counted. What a session asks for is what
// they quote, so without a limit a session could fill the run's state.
const maxWarnings = 50

// gatewayWarnings keeps a warning for each thing that a session was refused and still succeeded (succeeded), and for
// each request to count tokens that was refused or failed, which decides nothing. Each is kept once in a run, and the
// run ends with them.
func gatewayWarnings(r *run.Run, st run.Step, rep gateway.Report, succeeded bool) {
	kept := map[string]bool{}
	for _, w := range r.State.GatewayWarnings {
		kept[w] = true
	}
	add := func(w string) {
		switch w = metrics.Clean(w); {
		case kept[w]:
		case len(r.State.GatewayWarnings) >= maxWarnings:
			r.State.GatewayWarningsLeft++
		default:
			kept[w] = true
			r.State.GatewayWarnings = append(r.State.GatewayWarnings, w)
		}
	}
	for _, a := range rep.Refused {
		if succeeded || a.Path == countPath {
			add(gatewayOf(st) + " refused " + refusalText(a) + ", and the session still succeeded or went on. If sessions need it, update ygg or file this line")
		}
	}
	for _, a := range rep.CountFailed {
		add(fmt.Sprintf("a request to %s at %s was answered %d%s. It decides nothing, and there is nothing to do unless it repeats", a.Path, st.Endpoint, a.Status, inBrackets(a.Type)))
	}
	r.State.GatewayWarningsLeft += rep.CountFailedLeft
	if succeeded {
		r.State.GatewayWarningsLeft += rep.RefusedLeft
	}
}

const countPath = "/v1/messages/count_tokens"

// beginAtGateway starts one try of the session at the gateway of its endpoint, when the run has one and the step needs it.
// The cost of the small requests that it asked for first is added to small.
func beginAtGateway(ctx context.Context, r *run.Run, sp sessionSpec, small *gungnir.Usage) (run.GatewaySession, error) {
	if r.Gateway == nil {
		return nil, nil //nolint:nilnil // no gateway: the adapter alone judges
	}
	select {
	case <-r.Gateway.Rejected():
		return nil, &gungnir.SessionError{Kind: gungnir.FailureInfra, Err: &GatewayFault{rejectedMessage(r, ""), true}}
	default:
	}
	if err := r.BeforeSessions(ctx, func() error { return askSmall(ctx, r, small) }); err != nil {
		return nil, err
	}
	s, err := r.Gateway.Begin(ctx, sp.key, sp.step)
	if err != nil {
		return nil, atGateway(ctx, err)
	}
	return s, nil
}

// untilLost ends the context of a session of step when a provider rejects its token: every live session stops at once. One
// with a gateway, gs, also ends when that one cannot be started again, or says that the session had signed reasoning.
func untilLost(ctx context.Context, g run.Gateway, step string, gs run.GatewaySession) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	givenUp := g.GivenUp(step) // nil for a step with none
	var signed <-chan struct{}
	if gs != nil {
		signed = gs.Signed()
	}
	go func() {
		select {
		case <-g.Rejected():
			cancel()
		case <-givenUp:
			cancel()
		case <-signed:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}
