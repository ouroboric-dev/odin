package engine

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
)

const wantEnding = "ygg is ending the session's processes. This can take some minutes."

// An interrupt while a session runs is answered at once, while the session still ends: ending its processes can take
// minutes, and a person who sees nothing takes ygg for hung.
func TestAnInterruptSaysThatTheSessionIsBeingEnded(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n    - { error: stopped }\n"})
	said := make(chan string, 10)
	r.Say = func(line string) { said <- line }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var during []string
	for role, a := range r.Setup.Agents {
		r.Setup.Agents[role] = wrapped{a, func(c context.Context, task gungnir.Task, a gungnir.Agent) (gungnir.Result, error) {
			cancel() // the operator
			select {
			case line := <-said:
				during = append(during, line)
			case <-time.After(5 * time.Second):
			}
			return a.Run(c, task)
		}}
	}
	if _, err := Advance(ctx, r); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(during, []string{wantEnding}) || len(said) != 0 {
		t.Errorf("said while the session ended: %q, and %d more; want the one line", during, len(said))
	}
}

// With no session to end there is nothing to say.
func TestAnInterruptWithNoSessionSaysNothing(t *testing.T) {
	t.Parallel()
	r := startWith(t, setup{nodes: oneNode, script: "steps:\n  a:\n    - { result: { status: ok, summary: done, output: '{\"summary\": \"done\"}' } }\n"})
	said := make(chan string, 10)
	r.Say = func(line string) { said <- line }
	ctx, cancel := context.WithCancel(context.Background())
	if _, err := Advance(ctx, r); err != nil {
		t.Fatal(err)
	}
	cancel() // after the session
	select {
	case line := <-said:
		t.Errorf("said %q with no session running", line)
	case <-time.After(200 * time.Millisecond):
	}
}
