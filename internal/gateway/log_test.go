package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// logged reads the log's lines.
func logged(t *testing.T, path string) (lines []map[string]any, text string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m map[string]any
		if l == "" {
			continue
		}
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("a line that is no JSON: %s", l)
		}
		lines = append(lines, m)
	}
	return lines, string(b)
}

func of(lines []map[string]any, event, session string) (out []map[string]any) {
	for _, l := range lines {
		name, _ := l["session"].(string)
		if l["event"] == event && name == session {
			out = append(out, l)
		}
	}
	return out
}

func TestTheLog(t *testing.T) {
	t.Parallel()
	w, c := newWorld(), newClock()
	o := w.options()
	o.now, o.Log = c.now, filepath.Join(t.TempDir(), "gateway.jsonl")
	o.beginWait = 5 * time.Second
	var s *Session
	w.reply = func(w *world, key string, value map[string]any, say func(string)) {
		if key == "end" {
			name := quote(value["name"])
			say(`{"ended":{"name":` + name + `,"last":null,"counts":[{"path":"/v1/messages","model":"claude-sonnet-5","status":200,"n":7}]}}`)
			return
		}
		good(w, key, value, say)
	}
	g := open(t, o)
	s = begin(t, g)
	w.mu.Lock()
	say := w.say
	w.mu.Unlock()
	// What came from the session can hold its placeholder, and a careless gateway the token.
	say(`{"refused":{"name":"` + s.name + `","path":"/v1/` + s.placeholder + `","status":403,"kind":"a path","refused":"` + madeUp + `"}}`)
	say(`{"answered":{"name":"` + s.name + `","path":"/v1/messages","status":429,"type":"rate_limit_error","ratelimit":"rejected"}}`)
	say(`{"answered":{"name":"` + s.name + `","path":"/v1/messages","status":200}}`)
	many := begin(t, g)
	for range 1000 {
		say(`{"refused":{"name":"` + many.name + `","path":"/v1/x","status":403,"kind":"a path"}}`)
	}
	stranger := `{"refused":{"name":"","path":"/v1/messages","status":401,"kind":"a placeholder"}}`
	for range 500 {
		say(stranger)
	}
	// The next refusals come after a minute, and one line counts what was left.
	until(t, "the refusals are read", func() bool { _, text := logged(t, o.Log); return strings.Count(text, `"a placeholder"`) == 100 })
	time.Sleep(100 * time.Millisecond)
	if lines, _ := logged(t, o.Log); len(of(lines, "refused-rest", "")) != 0 {
		t.Error("the rest is counted within the minute")
	}
	c.pass(time.Minute)
	for range 500 {
		say(stranger)
	}
	for _, one := range []*Session{s, many} {
		if _, err := one.End(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	w.restart(t, 1)
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	lines, text := logged(t, o.Log)
	for _, secret := range []string{madeUp, s.placeholder, many.placeholder} {
		if strings.Contains(text, secret) {
			t.Error("the log holds the token or a placeholder")
		}
	}
	refused := of(lines, "refused", s.name)
	if len(refused) != 1 || refused[0]["path"] != "/v1/[removed]" || refused[0]["refused"] != "[removed]" || refused[0]["kind"] != "a path" {
		t.Errorf("the refusal: %v", refused)
	}
	if r := of(lines, "ratelimit", s.name); len(r) != 1 || r[0]["ratelimit"] != "rejected" || r[0]["status"] != 429.0 {
		t.Errorf("the header's value: %v", r)
	}
	if n := of(lines, "count", s.name); len(n) != 1 || n[0]["n"] != 7.0 || n[0]["model"] != "claude-sonnet-5" || n[0]["status"] != 200.0 {
		t.Errorf("the counts: %v", n)
	}
	total := 0
	for _, l := range lines {
		if l["session"] == many.name {
			total++
		}
	}
	left := of(lines, "left-out", many.name)
	if total != 202 || len(left) != 1 || left[0]["n"] != 800.0 { // 200 refusals, the line for the rest, and the count beside them
		t.Errorf("a session with 1,000 refusals has %d lines, and left out %v", total, left)
	}
	rest := 0.0
	for _, l := range of(lines, "refused-rest", "") {
		rest += l["n"].(float64)
	}
	if got := len(of(lines, "refused", "")); got != 100 || rest != 900 || len(of(lines, "refused-rest", "")) > 2 {
		t.Errorf("1,000 refusals with no placeholder: %d lines, then %v in %d", got, rest, len(of(lines, "refused-rest", "")))
	}
	if r := of(lines, "restart", ""); len(r) != 1 || r[0]["n"] != 1.0 || !strings.Contains(r[0]["reason"].(string), "no line for too long") {
		t.Errorf("the restart: %v", r)
	}
}
