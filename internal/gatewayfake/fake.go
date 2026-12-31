// Package gatewayfake is a stand-in for the engine of a run's gateway, for tests of Odin that must not need a
// container engine. It holds no token past the call that asks for it, and starts nothing.
package gatewayfake

import (
	"context"
	"slices"
	"strconv"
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
	// Status, when not 0, is the status of the provider's last answer to each session; 401 also rejects the token.
	Status int
	// OnBegin, if set, sees each session that begins.
	OnBegin func()

	mu       sync.Mutex
	Images   int               // the calls of HasImage
	Opened   []gateway.Options // of each Open
	Tokens   []string          // what each Open's Token gave; "" for an endpoint that needs none
	Programs []string          // of each session that began
	Sessions [][]string        // the models of each session that began
	Closed   int
}

var _ gateway.Engines = (*Engines)(nil)

// Serves implements gateway.Engines: the stand-in serves every endpoint.
func (*Engines) Serves(string) bool { return true }

// HasImage implements gateway.Engines.
func (e *Engines) HasImage(context.Context, string, sandbox.Config) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Images++
	return !e.NoImage, nil
}

// Open implements gateway.Engines: it asks for the token as the real one does.
func (e *Engines) Open(ctx context.Context, _ string, _ sandbox.Config, _ string, o gateway.Options) (gateway.Running, error) {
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
	token := ""
	if o.Token != nil {
		var err error
		if token, err = o.Token(ctx); err != nil {
			return nil, err
		}
	}
	e.Tokens = append(e.Tokens, token)
	return &running{e: e, rejected: make(chan struct{}), givenUp: make(chan struct{})}, nil
}

// Count returns how many gateways were opened and closed.
func (e *Engines) Count() (opened, closed int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.Opened), e.Closed
}

type running struct {
	e        *Engines
	rejected chan struct{}
	once     sync.Once
	givenUp  chan struct{}
}

func (r *running) Begin(_ context.Context, program string, models []string) (gateway.Try, error) {
	r.e.mu.Lock()
	r.e.Sessions = append(r.e.Sessions, slices.Clone(models))
	r.e.Programs = append(r.e.Programs, program)
	n, hook := len(r.e.Sessions), r.e.OnBegin
	r.e.mu.Unlock()
	if hook != nil {
		hook()
	}
	return &try{r: r, placeholder: "made-up-placeholder-" + strconv.Itoa(n)}, nil
}

// Small implements gateway.Running: every small request passes.
func (r *running) Small(_ context.Context, program, model, effort string) (*gateway.Small, error) {
	return &gateway.Small{Model: model, Program: program, Effort: effort, Passed: true, Status: 200}, nil
}

func (r *running) Rejected() <-chan struct{} { return r.rejected }
func (r *running) GivenUp() <-chan struct{}  { return r.givenUp }

func (r *running) Sandbox() *gungnir.Gateway {
	return &gungnir.Gateway{Network: "ygg-gw-fake", Name: gateway.Host, Port: 8443}
}

func (r *running) Close() error {
	r.e.mu.Lock()
	defer r.e.mu.Unlock()
	r.e.Closed++
	return nil
}

type try struct {
	r           *running
	placeholder string
}

func (t *try) Gateway() *gungnir.SessionGateway {
	return &gungnir.SessionGateway{URL: "http://" + gateway.Host + ":8443", Placeholder: t.placeholder}
}

func (t *try) Finish(context.Context) gateway.Report {
	status := t.r.e.Status
	if status == 0 {
		status = 200
	}
	last := &gateway.Answer{Path: "/v1/messages", Status: status}
	rep := gateway.Report{Ended: &gateway.Ended{Last: last}, Last: last}
	if status == 401 {
		t.r.once.Do(func() { close(t.r.rejected) })
		rep.Rejected = true
	}
	return rep
}
