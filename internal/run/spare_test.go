package run

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/gatewayfake"
)

// spareRun is a run whose step design, at claude, is done, and whose step build is left. The credential's command of claude
// writes to asked, and fails once broken is there. serve is the choice that the run started with.
type spareRun struct {
	placedRun
	t             *testing.T
	asked, broken string
	text          string
	said          []string
}

func newSpareRun(t *testing.T, serve *schema.Serve) *spareRun {
	t.Helper()
	dir := t.TempDir()
	s := &spareRun{t: t, asked: filepath.Join(dir, "asked"), broken: filepath.Join(dir, "broken")}
	s.text = strings.Replace(twoRacks, "claude: {}", "claude: { credential: { command: [sh, -c, 'echo asked >>"+s.asked+"; test ! -e "+s.broken+" && echo made-up-credential-of-claude'] } }", 1)
	s.placedRun = startPlaced(t, s.text, serve, func(st *State) { st.Position = 2 })
	s.fresh()
	return s
}

// fresh forgets what was asked and opened.
func (s *spareRun) fresh() *gatewayfake.Engines {
	_ = os.Remove(s.asked)
	engines := &gatewayfake.Engines{}
	s.hooks.Gateways, s.said = engines, nil
	return engines
}

// open resumes the run, and opens the gateways as its first sandbox does.
func (s *spareRun) open(holder *credentials.Holder, opts ...OpenOption) (*Run, error) {
	s.t.Helper()
	if holder == nil {
		holder = holderOf(s.t, s.config)
	}
	r, err := OpenWith(ctx, s.project, s.id, "", s.hooks, append(opts, WithCredentials(holder))...)
	if err != nil {
		return nil, err
	}
	s.t.Cleanup(func() { r.Close() })
	r.Say = func(line string) { s.said = append(s.said, line) }
	if _, err := r.Runner(ctx, "repos/app"); err != nil {
		return nil, err
	}
	return r, nil
}

func opened(e *gatewayfake.Engines) (names []string) {
	for _, one := range e.At {
		names = append(names, one.Name)
	}
	return names
}

// goesBack has a rejection send the work back to design, whose session is refused with what helps.
func (s *spareRun) goesBack(r *Run, why string) {
	s.t.Helper()
	r.State.Position = 0
	_, small := r.Gateway.Small(ctx, "design")
	_, begin := r.Gateway.Begin(ctx, "design", "design")
	for _, err := range []error{small, begin} {
		var closed *NotOpenError
		if !errors.As(err, &closed) {
			s.t.Fatalf("a session of design: %v", err)
		}
		for _, want := range []string{"the step design", "endpoints.claude", why, "such as a rejection: do not give it again", "ygg run resume " + s.id, "--serve <endpoint>"} {
			if !strings.Contains(err.Error(), want) {
				s.t.Errorf("the refusal lacks %q: %s", want, err)
			}
		}
	}
	if err := r.Save(); err != nil {
		s.t.Fatal(err)
	}
}

func (s *spareRun) begins(r *Run, step string) {
	s.t.Helper()
	if _, err := r.Gateway.Begin(ctx, step, step); err != nil {
		s.t.Errorf("a session of %s: %v", step, err)
	}
}

var claudeAndRack = &schema.Serve{Default: []string{"claude", "rack"}}

// An endpoint that the choice of the command does not name, and that only done steps use, is neither opened nor asked for its
// credential. The work goes back to its step, and the next resume opens it.
func TestAnEndpointThatWasLeft(t *testing.T) {
	t.Parallel()
	s := newSpareRun(t, claudeAndRack)
	if err := os.WriteFile(s.broken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	engines := s.fresh()
	r, err := s.open(nil, WithServe("home"))
	if err != nil {
		t.Fatal(err)
	}
	if got := opened(engines); !slices.Equal(got, []string{"home"}) || len(s.said) != 0 {
		t.Errorf("opened %q, and said %q", got, s.said)
	}
	if _, err := os.Stat(s.asked); err == nil {
		t.Error("the credential of claude was asked for")
	}
	if at := r.State.Steps["design"].Endpoint; at != "claude" {
		t.Errorf("the record has the step design at %q", at)
	}
	s.begins(r, "build")
	s.goesBack(r, "does not name it")
	r.Close()
	if _, err := s.open(nil); err == nil || !strings.Contains(err.Error(), "endpoints.claude.credential") {
		t.Errorf("a step with work left does without its endpoint: %v", err)
	}
	if err := os.Remove(s.broken); err != nil {
		t.Fatal(err)
	}
	engines = s.fresh()
	if r, err = s.open(nil); err != nil {
		t.Fatal(err)
	}
	if got := opened(engines); !slices.Equal(got, []string{"claude", "home"}) {
		t.Errorf("the resume opened %q", got)
	}
	s.begins(r, "design")
}

// One that the choice names is opened as the others are. When it cannot be, the run says so once and goes on.
func TestASpareEndpointThatIsOutOfReach(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		serve *schema.Serve
		does  func(*spareRun, *gatewayfake.Engines)
		why   string
	}{
		"no credential": {claudeAndRack, func(s *spareRun, _ *gatewayfake.Engines) {
			if err := os.WriteFile(s.broken, nil, 0o600); err != nil {
				s.t.Fatal(err)
			}
		}, "endpoints.claude.credential: the command sh failed"},
		"no gateway": {claudeAndRack, func(_ *spareRun, e *gatewayfake.Engines) {
			e.Fail = func(endpoint string) error {
				if endpoint == "claude" {
					return errors.New("made up: no start")
				}
				return nil
			}
		}, "made up: no start"},
		"reached": {serve: claudeAndRack, does: func(*spareRun, *gatewayfake.Engines) {}},
	} {
		s := newSpareRun(t, c.serve)
		c.does(s, s.hooks.Gateways.(*gatewayfake.Engines))
		r, err := s.open(nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := []string{"claude", "rack"}
		if c.why != "" {
			want = want[1:]
			if len(s.said) != 1 || !strings.Contains(s.said[0], "endpoints.claude is not open: "+c.why) || !strings.Contains(s.said[0], "the run goes on") {
				t.Errorf("%s: said %q", name, s.said)
			}
		} else if len(s.said) != 0 {
			t.Errorf("%s: said %q", name, s.said)
		}
		if got := opened(s.hooks.Gateways.(*gatewayfake.Engines)); !slices.Equal(got, want) {
			t.Errorf("%s: opened %q, want %q", name, got, want)
		}
		s.begins(r, "build")
		if c.why != "" {
			s.goesBack(r, c.why)
		} else {
			r.State.Position = 0
			s.begins(r, "design")
		}
	}
}

func TestASpareGatewayIsGivenUp(t *testing.T) {
	t.Parallel()
	s := newSpareRun(t, claudeAndRack)
	engines := s.fresh()
	r, err := s.open(nil)
	if err != nil {
		t.Fatal(err)
	}
	s.begins(r, "build")
	engines.GiveUp("claude")
	s.begins(r, "build")
	s.begins(r, "build")
	if len(s.said) != 1 || !strings.Contains(s.said[0], "endpoints.claude is not open: its gateway ended") {
		t.Errorf("said %q", s.said)
	}
	s.goesBack(r, "its gateway ended")
	r.Close()
	engines = s.fresh()
	if r, err = s.open(nil); err != nil {
		t.Fatal(err)
	}
	s.begins(r, "design")
	engines.GiveUp("rack") // which build needs still
	if _, err := r.Gateway.Begin(ctx, "design", "design"); err == nil || !strings.Contains(err.Error(), "the gateway of rack is lost") {
		t.Errorf("the run goes on without a gateway that it needs: %v", err)
	}
}

// A process that waits holds the credentials of its start, so it opens the endpoint again although the command fails by now.
func TestAWaitingProcessKeepsASpareEndpoint(t *testing.T) {
	t.Parallel()
	s := newSpareRun(t, claudeAndRack)
	holder := holderOf(t, s.config)
	r, err := s.open(holder)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	if err := os.WriteFile(s.broken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	engines := s.fresh()
	if r, err = s.open(holder); err != nil {
		t.Fatal(err)
	}
	if got := opened(engines); !slices.Equal(got, []string{"claude", "rack"}) || len(s.said) != 0 {
		t.Errorf("opened %q, and said %q", got, s.said)
	}
	r.State.Position = 0
	s.begins(r, "design")
	// What it must have before an answer: the endpoints of the steps that are left.
	for position, want := range map[int][]string{2: {"rack"}, 0: {"claude", "rack"}} {
		r.State.Position = position
		if got, err := r.Setup.EndpointsWith(r.Setup.Config, s.config, r.State); err != nil || !slices.Equal(got, want) {
			t.Errorf("at %d an answer needs %q, %v, want %q", position, got, err, want)
		}
	}
	r.Close()
	// Its credential is for the server that it was asked for, and goes to no other.
	if err := os.WriteFile(s.config, []byte(strings.Replace(s.text, "claude: { credential: { command: [sh,", "claude: { credential: { command: [bash,", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	engines = s.fresh()
	if r, err = s.open(holder); err != nil {
		t.Fatal(err)
	}
	if got := opened(engines); !slices.Equal(got, []string{"rack"}) || len(s.said) != 1 || !strings.Contains(s.said[0], "endpoints.claude is not open: its address, its protocol or its credential's source changed since the run began to wait") {
		t.Errorf("with another source: opened %q, and said %q", got, s.said)
	}
	s.goesBack(r, "credential's source changed")
}

// What was sent back before the gateways open has work again, so the run does not say that it goes on without its endpoint.
func TestARejectionBeforeTheGatewaysOpen(t *testing.T) {
	t.Parallel()
	s := newSpareRun(t, claudeAndRack)
	if err := os.WriteFile(s.broken, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := OpenWith(ctx, s.project, s.id, "", s.hooks, WithCredentials(holderOf(t, s.config)))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	r.Say = func(line string) { s.said = append(s.said, line) }
	r.State.Position = 0
	if _, err := r.Runner(ctx, "repos/app"); err != nil {
		t.Fatal(err)
	}
	s.goesBack(r, "endpoints.claude.credential: the command sh failed")
	if len(s.said) != 0 {
		t.Errorf("said %q", s.said)
	}
}

// An endpoint is spare when the choice names it for a step alone, or when nobody made a choice.
func TestTheChoiceNamesASpareEndpoint(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		serve *ServeRecord
		want  []string
	}{
		"for a step": {&ServeRecord{By: "--serve", Default: []string{"rack"}, Steps: map[string]string{"design": "claude"}}, []string{"claude", "rack"}},
		"no choice":  {nil, []string{"claude", "rack"}},
		"another":    {&ServeRecord{By: "--serve", Default: []string{"rack"}}, []string{"rack"}},
	} {
		s := newSpareRun(t, claudeAndRack)
		st, err := LoadState(Dir(s.project, s.id))
		if err != nil {
			t.Fatal(err)
		}
		st.Serve = c.serve
		if err := st.Save(Dir(s.project, s.id)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.open(nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := opened(s.hooks.Gateways.(*gatewayfake.Engines)); !slices.Equal(got, c.want) {
			t.Errorf("%s: opened %q, want %q", name, got, c.want)
		}
	}
}

// Only ygg run retry can take up a task again, so only it needs the endpoints of the tasks that are done.
func TestAResumeNeedsNoEndpointOfADoneTask(t *testing.T) {
	t.Parallel()
	s := newSpareRun(t, claudeAndRack)
	st, err := LoadState(Dir(s.project, s.id))
	if err != nil {
		t.Fatal(err)
	}
	st.Expanded = map[string]bool{"design": true}
	if err := errors.Join(st.Save(Dir(s.project, s.id)), os.WriteFile(s.broken, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	r, err := s.open(nil)
	if err != nil {
		t.Fatalf("a resume: %v", err)
	}
	r.Close()
	if r, err := OpenForRetryWith(ctx, s.project, s.id, "", s.hooks, WithCredentials(holderOf(t, s.config))); err == nil || !strings.Contains(err.Error(), "endpoints.claude.credential") {
		if r != nil {
			r.Close()
		}
		t.Errorf("a retry: %v", err)
	}
}

// A realm that opens the host of an endpoint is no need of a step, so the resume is refused whatever is left to do.
func TestARealmThatOpensAnEndpointIsRefusedAtAnyResume(t *testing.T) {
	t.Parallel()
	const host = "proxy.golang.org" // the realm of the toy opens it
	for name, c := range map[string]struct {
		position int
		serve    string
		url      string
	}{
		"one that a step left uses":   {2, "", "http://127.0.0.1:18081/v1"},
		"one that no step uses":       {2, "", "http://127.0.0.1:18080/v1"},
		"no step is left":             {3, "", "http://127.0.0.1:18080/v1"},
		"and the choice names no one": {3, "home", "http://127.0.0.1:18081/v1"},
	} {
		s := newSpareRun(t, claudeAndRack)
		st, err := LoadState(Dir(s.project, s.id))
		if err != nil {
			t.Fatal(err)
		}
		st.Position = c.position
		text := strings.Replace(s.text, c.url, "https://"+host+"/v1", 1)
		if err := errors.Join(st.Save(Dir(s.project, s.id)), os.WriteFile(s.config, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
		s.fresh()
		var opts []OpenOption
		if c.serve != "" {
			opts = append(opts, WithServe(c.serve))
		}
		r, err := OpenWith(ctx, s.project, s.id, "", s.hooks, append(opts, WithCredentials(holderOf(t, s.config)))...)
		if err == nil {
			r.Close()
			t.Errorf("%s: the run goes on", name)
			continue
		}
		if !strings.Contains(err.Error(), "opens the host of endpoints.") || !strings.Contains(err.Error(), "start a new run") || strings.Contains(err.Error(), host) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(s.asked); err == nil {
			t.Errorf("%s: a credential was asked for", name)
		}
	}
}

// A run whose steps left ask no model needs no engine for a gateway either.
func TestOnlySpareEndpoints(t *testing.T) {
	t.Parallel()
	s := newSpareRun(t, claudeAndRack)
	st, err := LoadState(Dir(s.project, s.id))
	if err != nil {
		t.Fatal(err)
	}
	st.Position = 3
	if err := st.Save(Dir(s.project, s.id)); err != nil {
		t.Fatal(err)
	}
	engines := s.fresh()
	engines.NoImage = true
	r, err := s.open(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(engines.At) != 0 || len(s.said) != 2 || !strings.Contains(s.said[0], "the gateway's image") {
		t.Errorf("opened %q, and said %q", opened(engines), s.said)
	}
	s.goesBack(r, "the gateway's image")
}

// An interrupt while the credential of a spare endpoint is asked for ends the command, and is no reason to go on without it.
func TestAnInterruptAtASpareEndpoint(t *testing.T) {
	t.Parallel()
	s := newSpareRun(t, claudeAndRack)
	if err := os.WriteFile(s.config, []byte(strings.Replace(s.text, "test ! -e", "sleep 60; test ! -e", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	stopped, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for stopped.Err() == nil {
			if _, err := os.Stat(s.asked); err == nil {
				cancel()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	r, err := OpenWith(stopped, s.project, s.id, "", s.hooks, WithCredentials(holderOf(t, s.config)))
	if err == nil {
		r.Close()
	}
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "endpoints.claude.credential") {
		t.Errorf("the run is opened after an interrupt, or refused for another reason: %v", err)
	}
}

// The socket of a spare server on this machine: its folder is missing, or it cannot be made.
//
// serial: sets XDG_RUNTIME_DIR.
func TestTheSocketOfASpareEndpoint(t *testing.T) {
	swapped := strings.NewReplacer("planner: { agent: claude-code, model: opus }", "planner: { agent: opencode, model: glimmer }",
		"implementer: { agent: opencode, model: glimmer }", "implementer: { agent: claude-code, model: opus }").Replace(twoRacks)
	for _, folder := range []bool{true, false} {
		p := startPlaced(t, swapped, claudeAndRack, func(st *State) { st.Position = 2 })
		engines := &gatewayfake.Engines{}
		p.hooks.Gateways = engines
		if !folder {
			t.Setenv("XDG_RUNTIME_DIR", "")
		}
		r, err := OpenWith(ctx, p.project, p.id, "", p.hooks, WithCredentials(holderOf(t, p.config, "CLAUDE_CODE_OAUTH_TOKEN=made-up")))
		if err != nil {
			t.Fatal(err)
		}
		defer r.Close()
		var said []string
		r.Say = func(line string) { said = append(said, line) }
		if folder {
			rack := r.Setup.Config.Endpoints["rack"]
			rack.URL = "https://127.0.0.1:18081/v1" // which no socket serves
			r.Setup.Config.Endpoints["rack"] = rack
		}
		if _, err := r.Runner(ctx, "repos/app"); err != nil {
			t.Fatal(err)
		}
		if got := opened(engines); !slices.Equal(got, []string{"claude"}) || len(said) != 1 || !strings.Contains(said[0], "endpoints.rack is not open: ") {
			t.Errorf("with a folder %v: opened %q, and said %q", folder, got, said)
		}
	}
}
