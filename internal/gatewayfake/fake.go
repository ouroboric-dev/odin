// Package gatewayfake is a stand-in for the engine of a run's gateway, for tests of Odin that must not need a
// container engine. It holds no token past the call that asks for it, and starts nothing.
package gatewayfake

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/gateway"
)

// Engines implements gateway.Engines.
type Engines struct {
	// NoImage makes HasImage answer that the image is not there.
	NoImage bool
	// OpenErr, if set, is what Open returns.
	OpenErr error
	// OnOpen, if set, runs while a gateway is opened; what it returns is what Open returns.
	OnOpen func() error
	// OnClose, if set, runs while a gateway is closed.
	OnClose func()
	// Fail, if set, is why the gateway of an endpoint does not start.
	Fail func(endpoint string) error
	// Status, when not 0, is the status of the provider's last answer to each session; 401 also rejects the token.
	Status int
	// Spent, if set, is what an endpoint that is not claude says of the one request of each session, and of each small one.
	Spent *gateway.Spent
	// OnBegin, if set, sees each session that begins.
	OnBegin func()

	mu       sync.Mutex
	Images   int                // the calls of HasImage
	Opened   []gateway.Options  // of each Open
	At       []gateway.Endpoint // of each gateway that was opened
	Tokens   []string           // what the Token of each gave; "" for an endpoint that needs none
	Programs []string           // of each session that began
	Places   []string           // the endpoint of each
	Sessions [][]string         // the models of each session that began
	Smalls   []string           // the endpoint, program, model and effort of each small request
	Closed   int
	running  []*running
}

var _ gateway.Engines = (*Engines)(nil)

// HasImage implements gateway.Engines.
func (e *Engines) HasImage(context.Context, string, sandbox.Config) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Images++
	return !e.NoImage, nil
}

// Open implements gateway.Engines: it asks for the tokens as the real one does.
func (e *Engines) Open(ctx context.Context, _ string, _ sandbox.Config, _ string, o gateway.Options, at ...gateway.Endpoint) ([]gateway.Running, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Opened = append(e.Opened, o)
	if e.OpenErr != nil {
		return nil, e.OpenErr
	}
	if e.OnOpen != nil {
		if err := e.OnOpen(); err != nil {
			return nil, err
		}
	}
	var out []gateway.Running
	for _, one := range at {
		token, err := "", error(nil)
		if one.Token != nil {
			token, err = one.Token(ctx)
		}
		if err == nil && e.Fail != nil {
			err = e.Fail(one.Name)
		}
		if err != nil && one.Without != nil {
			one.Without(err)
			out = append(out, nil)
			continue
		}
		if err != nil {
			return nil, err
		}
		g := &running{e: e, name: one.Name, rejected: make(chan struct{}), givenUp: make(chan struct{})}
		e.At, e.Tokens, e.running = append(e.At, one), append(e.Tokens, token), append(e.running, g)
		out = append(out, g)
	}
	return out, nil
}

// Count returns how many gateways were opened and closed.
func (e *Engines) Count() (opened, closed int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.At), e.Closed
}

// GiveUp has the gateway of the endpoint end for good.
func (e *Engines) GiveUp(endpoint string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, g := range e.running {
		if g.name == endpoint {
			close(g.givenUp)
		}
	}
}

// Reject has the endpoint reject its credential.
func (e *Engines) Reject(endpoint string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, g := range e.running {
		if g.name == endpoint {
			g.reject()
		}
	}
}

type running struct {
	e        *Engines
	name     string
	rejected chan struct{}
	once     sync.Once
	givenUp  chan struct{}
}

func (r *running) Begin(_ context.Context, program string, models []string) (gateway.Try, error) {
	r.e.mu.Lock()
	r.e.Sessions = append(r.e.Sessions, slices.Clone(models))
	r.e.Programs, r.e.Places = append(r.e.Programs, program), append(r.e.Places, r.name)
	n, hook := len(r.e.Sessions), r.e.OnBegin
	r.e.mu.Unlock()
	if hook != nil {
		hook()
	}
	return &try{r: r, placeholder: "made-up-placeholder-" + strconv.Itoa(n)}, nil
}

// Small implements gateway.Running: every small request passes.
func (r *running) Small(_ context.Context, program, model, effort string) (*gateway.Small, error) {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	r.e.Smalls = append(r.e.Smalls, strings.TrimSpace(strings.Join([]string{r.name, program, model, effort}, " ")))
	small := &gateway.Small{Model: model, Program: program, Effort: effort, Passed: true, Status: 200}
	if r.e.Spent != nil {
		small.Size, small.Spent = sentBytes, r.e.Spent
	}
	return small, nil
}

func (r *running) Rejected() <-chan struct{} { return r.rejected }
func (r *running) GivenUp() <-chan struct{}  { return r.givenUp }

// Lost implements gateway.Running.
func (r *running) Lost() error {
	select {
	case <-r.givenUp:
		return lost(r.name)
	default:
		return nil
	}
}

type lost string

func (l lost) Error() string        { return "made up: the gateway of " + string(l) + " is lost" }
func (l lost) Is(target error) bool { return target == gateway.ErrGivenUp }

func (r *running) reject() { r.once.Do(func() { close(r.rejected) }) }

func (r *running) Sandbox() gungnir.Gateway {
	return gungnir.Gateway{Network: "ygg-gw-fake", Name: gateway.Host(r.name), Port: 8443}
}

func (r *running) Close() error {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	r.e.Closed++
	if r.e.OnClose != nil {
		r.e.OnClose()
	}
	return nil
}

// sentBytes is the size of each request that was paid.
const sentBytes = 1000

type try struct {
	r           *running
	placeholder string
}

func (t *try) Gateway() *gungnir.SessionGateway {
	return &gungnir.SessionGateway{URL: "http://" + gateway.Host(t.r.name) + ":8443", Placeholder: t.placeholder}
}

func (t *try) Signed() <-chan struct{} { return nil }

func (t *try) Finish(context.Context) gateway.Report {
	status := t.r.e.Status
	if status == 0 {
		status = 200
	}
	last := &gateway.Answer{Path: "/v1/messages", Status: status}
	rep := gateway.Report{Ended: &gateway.Ended{Last: last}, Last: last}
	if spent := t.r.e.Spent; spent != nil {
		last.Size, last.Spent = sentBytes, spent
		rep.Asked, rep.Sent = true, []gateway.Sent{{Answer: *last, N: 1}}
	}
	if status == 401 {
		t.r.reject()
		rep.Rejected = true
	}
	return rep
}
