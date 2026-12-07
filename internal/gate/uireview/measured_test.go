package uireview

import (
	"strings"
	"testing"
)

// A screen that was kept with open findings of the measured check is marked before its prototype, on the served page
// and on the exported one, with each finding as its text: a finding names an element by the words of a session's
// markup (spec §7.1). A screen with none shows nothing of it, and the policy of the page still holds its style.
func TestAScreenWithOpenFindingsIsMarkedBeforeItsPrototype(t *testing.T) {
	t.Parallel()
	findings := []string{
		`The screen viewer at 390 px, touches-the-side: <p> "Wide words" touches the side of the window (needs 12)`,
		`The state expired of the screen viewer at 390 and 1280 px, low-link: <a> "</li><script>alert(2)</script>" stands alone and is 18px high (needs 24)`,
	}
	rv := review(t)
	rv.Measured = map[string][]string{"viewer": findings}
	m := &memory{}
	s, err := NewServer(rv, m)
	if err != nil {
		t.Fatal(err)
	}
	w := get(t, s, "/r/"+s.token+"/")
	served := w.Body.String()
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "style-src "+hashOf(inlined(t, served, "style"))) {
		t.Errorf("the policy does not hold the page's style: %s", csp)
	}
	exported, err := Export(rv)
	if err != nil {
		t.Fatal(err)
	}
	for name, page := range map[string]string{"served": served, "exported": string(exported)} {
		_, body, _ := strings.Cut(page, "<body")
		home, viewer, ok := strings.Cut(body, `data-screen="viewer"`)
		if !ok {
			t.Fatalf("the %s page has no card of the viewer", name)
		}
		viewer, _, _ = strings.Cut(viewer, "data-summary")
		mark, frame := strings.Index(viewer, "Open findings"), strings.Index(viewer, "<iframe")
		first := strings.Index(viewer, `<li>The screen viewer at 390 px, touches-the-side: &lt;p&gt; &#34;Wide words&#34; touches the side of the window (needs 12)</li>`)
		second := strings.Index(viewer, `&lt;a&gt; &#34;&lt;/li&gt;&lt;script&gt;alert(2)&lt;/script&gt;&#34; stands alone`)
		if mark < 0 || first < mark || second < first || frame < second {
			t.Errorf("the %s page does not show the mark, then the two findings as text, then the prototype of the viewer:\n%s", name, viewer[:min(len(viewer), 1500)])
		}
		if strings.Contains(home, "Open findings") || strings.Contains(home, "data-open-findings") || strings.Count(body, "data-open-findings") != 1 {
			t.Errorf("the %s page marks a screen that has no open finding", name)
		}
		if strings.Contains(page, "<script>alert(2)</script>") {
			t.Errorf("a finding is markup in the %s page", name)
		}
	}
	// A review with no open finding shows nothing of the measured check.
	none, _ := server(t)
	plain := get(t, none, "/r/"+none.token+"/").Body.String()
	if strings.Contains(plain, "Open findings") || strings.Contains(plain, "data-open-findings") {
		t.Error("a page with no open finding shows the mark")
	}
}
