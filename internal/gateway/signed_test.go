package gateway

import (
	"testing"
	"time"
)

// The word is of one session: the one beside it is not told, and a word that comes twice, as after a restart, is no fault.
func TestSignedReasoningIsSaidOfItsSession(t *testing.T) {
	t.Parallel()
	w := newWorld()
	g := open(t, w.options())
	begin := func() *Session {
		s, err := g.Begin(t.Context(), "claude-code", []string{"m"})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	one, other := begin(), begin()
	for range 2 {
		w.say(`{"signed-reasoning":{"name":` + quote(one.name) + `}}`)
	}
	select {
	case <-one.Signed():
	case <-time.After(10 * time.Second):
		t.Fatal("the session is not told")
	}
	if r := other.Finish(t.Context()); r.Signed {
		t.Error("the session beside it has the word in its report")
	}
	select {
	case <-other.Signed():
		t.Error("the session beside it is told")
	default:
	}
	if r := one.Finish(t.Context()); !r.Signed || r.Ended == nil {
		t.Errorf("the report: %+v", r)
	}
}
