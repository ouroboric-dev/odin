package uireview

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
)

type memory struct {
	saved *Choices
	saves int
}

func (m *memory) Saved() (*Choices, error) { return m.saved, nil }

func (m *memory) Save(c Choices) (Saved, error) {
	d, err := Decisions(gallery(), 2, c)
	if err != nil {
		return Saved{}, err
	}
	m.saved, m.saves = &c, m.saves+1
	return Saved{Path: "/run/gates/ui-gate-2.decisions.json", Decisions: d}, nil
}

const port = 4321

const host = "127.0.0.1:4321"

func server(t *testing.T) (*Server, *memory) {
	t.Helper()
	m := &memory{}
	s, err := NewServer(review(t), m)
	if err != nil {
		t.Fatal(err)
	}
	return s, m
}

func ask(s *Server, method, target string, body string, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://"+host+"/", strings.NewReader(body))
	req.URL = &url.URL{Path: target}
	req.Host = host
	for k, v := range header {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.Handler(port).ServeHTTP(w, req)
	return w
}

func get(t *testing.T, s *Server, target string) *httptest.ResponseRecorder {
	t.Helper()
	w := ask(s, "GET", target, "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s = %d: %s", target, w.Code, w.Body)
	}
	return w
}

func good(s *Server) map[string]string {
	return map[string]string{"Origin": "http://" + host, "Content-Type": "application/json", "X-Ygg-Token": s.token}
}

const approval = `{"verdict": "approve", "reason": "Good.", "screens": [{"id": "home", "verdict": "approve"}, {"id": "viewer", "verdict": "approve", "reason": "Plain."}]}`

func inlined(t *testing.T, page, tag string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<`+tag+`>(.*?)</`+tag+`>`).FindAllStringSubmatch(page, -1)
	if len(m) != 1 {
		t.Fatalf("the page holds %d <%s> elements, want one", len(m), tag)
	}
	return m[0][1]
}

func hashOf(s string) string {
	h := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(h[:]) + "'"
}

// The review page shows every screen in a sandboxed frame that may neither script nor be the page's origin, in both
// modes and at three widths, and runs only the script Odin wrote.
func TestTheReviewPage(t *testing.T) {
	s, _ := server(t)
	w := get(t, s, "/r/"+s.token+"/")
	page := w.Body.String()
	csp := w.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "script-src " + hashOf(inlined(t, page, "script")), "style-src " + hashOf(inlined(t, page, "style")),
		"frame-src http://" + host + "/f/" + s.frames + "/", "connect-src http://" + host + "/r/" + s.token + "/", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("the policy lacks %q: %s", want, csp)
		}
	}
	if strings.Contains(csp, "unsafe") {
		t.Errorf("the policy allows something unsafe: %s", csp)
	}
	for k, v := range map[string]string{"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cache-Control": "no-store", "X-Frame-Options": "DENY"} {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("another origin may read the page")
	}
	frames := regexp.MustCompile(`<iframe[^>]*>`).FindAllString(page, -1)
	if len(frames) != 3 {
		t.Fatalf("frames = %q, want one for each screen and one for the state", frames)
	}
	for _, f := range frames {
		if !strings.Contains(f, `sandbox=""`) {
			t.Errorf("a frame is not sandboxed whole: %s", f)
		}
	}
	// Every option is on the page.
	for _, want := range []string{`data-mode="light"`, `data-mode="dark"`, `data-width="390"`, `data-width="820"`, `data-width="1280"`,
		`/f/` + s.frames + `/light/home.html`, `/f/` + s.frames + `/dark/home.html`, `/f/` + s.frames + `/dark/viewer.html`,
		`/f/` + s.frames + `/light/viewer.expired.html`, `/f/` + s.frames + `/dark/viewer.expired.html`, "Address: <code>/photo/1</code>", "An expired link says so.", "Expired &lt;b&gt;link&lt;/b&gt;",
		`name="screen-home" value="approve"`, `name="screen-home" value="change"`, `name="overall" value="approve"`, `name="overall" value="change"`, "Press a photo."} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	// A name from the design reads as text, whatever it holds.
	if strings.Contains(page, "<script>alert(1)</script>") {
		t.Error("the design's words are markup in the review page")
	}
	if strings.Contains(page, " checked") {
		t.Error("a page with nothing saved has a choice made")
	}
}

// The page reopens on the saved choice.
func TestThePageReopensOnTheSavedChoice(t *testing.T) {
	s, m := server(t)
	m.saved = &Choices{Verdict: Change, Reason: "</textarea><b>no</b>", Screens: []ScreenChoice{{ID: "home", Verdict: Approve}, {ID: "viewer", Verdict: Change, Reason: "Bigger arrows."}}}
	page := get(t, s, "/r/"+s.token+"/").Body.String()
	for _, want := range []string{`name="screen-home" value="approve" checked`, `name="screen-viewer" value="change" checked`, `name="overall" value="change" checked`, ">Bigger arrows.</textarea>"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(page, "</textarea><b>") {
		t.Error("a saved reason is markup in the page")
	}
}

// A prototype is served as a document that can run no script, has an origin of its own, and loads nothing but the
// files of the design.
func TestThePrototypesAreServedSandboxed(t *testing.T) {
	s, _ := server(t)
	base := "/f/" + s.frames
	light, dark := get(t, s, base+"/light/home.html"), get(t, s, base+"/dark/home.html")
	if !strings.Contains(light.Body.String(), `<html lang="en" data-theme="light">`) || !strings.Contains(dark.Body.String(), `<html lang="en" data-theme="dark">`) {
		t.Error("the two modes are served alike")
	}
	policy := light.Header().Get("Content-Security-Policy")
	at := "http://" + host + base + "/"
	for _, want := range []string{"sandbox;", "default-src 'none'", "style-src " + at + ";", "font-src " + at, "img-src " + at, "frame-ancestors http://" + host} {
		if !strings.Contains(policy+";", want) {
			t.Errorf("the policy lacks %q: %s", want, policy)
		}
	}
	if strings.Contains(policy, "allow-") || strings.Contains(policy, "script-src") || strings.Contains(policy, "unsafe") {
		t.Errorf("a prototype may do too much: %s", policy)
	}
	if strings.Contains(light.Body.String(), s.token) || strings.Contains(light.Body.String(), "<script") {
		t.Error("a prototype holds the page's key, or a script")
	}
	for name, kind := range map[string]string{"tokens.css": "text/css", "fonts.css": "text/css", "components.css": "text/css", "recipes.css": "text/css",
		"logo/logo.svg": "image/svg+xml", "placeholder.svg": "image/svg+xml", "fonts/figtree/web/Figtree[wght].woff2": "font/woff2"} {
		w := get(t, s, base+"/dark/"+name)
		if !strings.HasPrefix(w.Header().Get("Content-Type"), kind) {
			t.Errorf("%s is served as %q", name, w.Header().Get("Content-Type"))
		}
		if !strings.HasPrefix(w.Header().Get("Content-Security-Policy"), "sandbox;") {
			t.Errorf("%s, opened by itself, is not sandboxed", name)
		}
		// A sandboxed frame has no origin, and a browser loads a face for it only when the answer allows it.
		if allowed := w.Header().Get("Access-Control-Allow-Origin"); (kind == "font/woff2") != (allowed == "*") {
			t.Errorf("%s: Access-Control-Allow-Origin = %q", name, allowed)
		}
	}
}

// Only the files of the design are served, to a request that holds a key and names this server.
func TestWhatIsNotServed(t *testing.T) {
	s, _ := server(t)
	base := "/f/" + s.frames
	for _, target := range []string{"/", "/r/", "/r/wrong/", "/r/" + s.frames + "/", "/f/" + s.token + "/light/home.html", "/f/wrong/light/home.html",
		base + "/home.html", base + "/sepia/home.html", base + "/light/", base + "/light/../home.html", base + "/light/../../../../etc/passwd",
		base + "/light//etc/passwd", base + "/light/tokens.json", base + "/light/ui-gate-2.decisions.json", "/r/" + s.token + "/../run.json", "/favicon.ico"} {
		if w := ask(s, "GET", target, "", nil); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d", target, w.Code)
		}
	}
	for _, other := range []string{"evil.example", "evil.example:4321", "127.0.0.1", "127.0.0.1:9999", "localhost.evil.example:4321", "[::1]:4321", ""} {
		for _, target := range []string{"/r/" + s.token + "/", base + "/light/home.html"} {
			if w := ask(s, "GET", target, "", map[string]string{"Host": other}); w.Code != http.StatusForbidden {
				t.Errorf("GET %s with Host %q = %d", target, other, w.Code)
			}
		}
	}
	if w := ask(s, "GET", "/r/"+s.token+"/", "", map[string]string{"Host": "localhost:4321"}); w.Code != http.StatusOK {
		t.Errorf("localhost = %d", w.Code)
	}
	for _, method := range []string{"POST", "PUT", "DELETE", "OPTIONS", "HEAD"} {
		w := ask(s, method, base+"/light/home.html", "", nil)
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s of a prototype = %d", method, w.Code)
		}
	}
	for _, method := range []string{"GET", "PUT", "OPTIONS"} {
		if w := ask(s, method, "/r/"+s.token+"/save", approval, good(s)); w.Code != http.StatusMethodNotAllowed || w.Header().Get("Access-Control-Allow-Headers") != "" {
			t.Errorf("%s of save = %d", method, w.Code)
		}
	}
	other, _ := server(t)
	if other.token == s.token || other.frames == s.frames || s.frames == s.token || len(s.token) < 32 {
		t.Errorf("the keys are not fresh and apart: %q %q", s.token, s.frames)
	}
}

// A save is taken only from the page itself: nothing another web page, a prototype or a guess sends is written.
func TestASaveIsRefusedUnlessThePageSendsIt(t *testing.T) {
	s, m := server(t)
	save := "/r/" + s.token + "/save"
	with := func(k, v string) map[string]string {
		h := good(s)
		if v == "-" {
			delete(h, k)
		} else {
			h[k] = v
		}
		return h
	}
	for name, c := range map[string]struct {
		target, body string
		header       map[string]string
		code         int
	}{
		"no origin":                  {save, approval, with("Origin", "-"), 403},
		"a sandboxed frame":          {save, approval, with("Origin", "null"), 403},
		"another page":               {save, approval, with("Origin", "https://evil.example"), 403},
		"another local page":         {save, approval, with("Origin", "http://127.0.0.1:9999"), 403},
		"the other name":             {save, approval, with("Origin", "http://localhost:4321"), 403},
		"another host":               {save, approval, with("Host", "evil.example:4321"), 403},
		"no token header":            {save, approval, with("X-Ygg-Token", "-"), 403},
		"the frames' key":            {save, approval, with("X-Ygg-Token", s.frames), 403},
		"a wrong path":               {"/r/wrong/save", approval, good(s), 404},
		"the frames' path":           {"/r/" + s.frames + "/save", approval, good(s), 404},
		"a form":                     {save, approval, with("Content-Type", "application/x-www-form-urlencoded"), 415},
		"plain text":                 {save, approval, with("Content-Type", "text/plain"), 415},
		"too large":                  {save, `{"reason": "` + strings.Repeat("x", 70<<10) + `"}`, good(s), 413},
		"not JSON":                   {save, "verdict=approve", good(s), 400},
		"an unknown field":           {save, strings.Replace(approval, `"verdict": "approve", "reason"`, `"approve_run": true, "verdict": "approve", "reason"`, 1), good(s), 400},
		"two documents":              {save, approval + approval, good(s), 400},
		"an incomplete choice":       {save, `{"verdict": "approve", "screens": []}`, good(s), 400},
		"a screen that is no screen": {save, strings.Replace(approval, `"id": "home"`, `"id": "../x"`, 1), good(s), 400},
	} {
		if w := ask(s, "POST", c.target, c.body, c.header); w.Code != c.code {
			t.Errorf("%s: %d %s, want %d", name, w.Code, w.Body, c.code)
		}
	}
	if m.saves != 0 {
		t.Fatalf("%d refused request(s) saved", m.saves)
	}
	w := ask(s, "POST", save, approval, good(s))
	if w.Code != http.StatusOK || m.saves != 1 || m.saved.Screens[1].Reason != "Plain." {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	var got struct {
		Path, Command string
		Decisions     schema.Decisions
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Command != "ygg run approve 20261205-100000-a1b2c3 ui-gate" || len(got.Decisions.Decisions) != 2 || got.Path == "" {
		t.Errorf("save answers %s", w.Body)
	}
	// The command of a review that was opened with --project names it, so that it answers the same run.
	s.review.Project = "/srv/example studio"
	if err := json.Unmarshal(ask(s, "POST", save, approval, good(s)).Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Command != "ygg run approve 20261205-100000-a1b2c3 ui-gate --project '/srv/example studio'" {
		t.Errorf("with a project, save answers the command %q", got.Command)
	}
}

// ygg run review listens on the loopback address alone, and stops when its context ends.
func TestServeListensOnLoopbackOnly(t *testing.T) {
	s, _ := server(t)
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, 0, func(u string) { ready <- u }) }()
	var address string
	select {
	case address = <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(10 * time.Second):
		t.Fatal("no address")
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Path != "/r/"+s.token+"/" {
		t.Fatalf("address = %q, %v", address, err)
	}
	res, err := http.Get(address)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "Gallery") {
		t.Errorf("GET = %d", res.StatusCode)
	}
	// Another address of this machine reaches nothing.
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			if c, err := net.DialTimeout("tcp", net.JoinHostPort(n.IP.String(), u.Port()), time.Second); err == nil {
				c.Close()
				t.Errorf("the server answers on %s", n.IP)
			}
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve() = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not stop")
	}
}

// The page for another device is one file: it holds every prototype and what it loads, no key and no server, and
// downloads the owner's choices as the same decisions file the server would save.
func TestTheExportedPage(t *testing.T) {
	b, err := Export(review(t))
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	policy := regexp.MustCompile(`<meta http-equiv="Content-Security-Policy" content="([^"]*)">`).FindStringSubmatch(page)
	if policy == nil {
		t.Fatal("the page has no policy")
	}
	csp := strings.ReplaceAll(policy[1], "&#39;", "'")
	csp = strings.ReplaceAll(csp, "&#43;", "+")
	for _, want := range []string{"default-src 'none'", "script-src " + hashOf(inlined(t, page, "script")), "font-src data:", "img-src data:"} {
		if !strings.Contains(csp, want) {
			t.Errorf("the policy lacks %q: %s", want, csp)
		}
	}
	for _, bad := range []string{"http://", "https://", "connect-src", "/f/", "/r/"} {
		if strings.Contains(csp, bad) {
			t.Errorf("the policy holds %q: %s", bad, csp)
		}
	}
	if n := strings.Count(page, "srcdoc="); n < 2 {
		t.Errorf("the page holds %d frames", n)
	}
	for _, want := range []string{"data:font/woff2;base64,", "data:image/svg+xml;base64,", "--color-accent", `data-offline="true"`, `sandbox=""`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, bad := range []string{`href=&#34;tokens.css`, `url(&#34;fonts/`, "<script>alert(1)</script>"} {
		if strings.Contains(page, bad) {
			t.Errorf("the page holds %q", bad)
		}
	}
}

// The script of the exported page writes the decisions file itself; it must write what Decisions writes. It runs where
// node is installed.
func TestTheExportedPageWritesTheSameDecisions(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	cases := []Choices{
		choices(Approve, " Good. ", ScreenChoice{ID: "viewer", Verdict: Approve, Reason: "Keep it plain.\nReally."}, okHome),
		choices(Approve, "", okHome, okViewer),
		choices(Change, "", okHome, noViewer),
		choices(Change, "Start over.", okHome, okViewer),
		choices(Change, "Both.", ScreenChoice{ID: "home", Verdict: Change, Reason: "Too dense."}, noViewer),
	}
	in, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	program := script + "\nconst cases = " + string(in) + ";\nconsole.log(JSON.stringify(cases.map(c => compose(['home','viewer'], 2, c))));\n"
	if err := os.WriteFile(dir+"/page.js", []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, dir+"/page.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got []schema.Decisions
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for i, c := range cases {
		want, err := Decisions(gallery(), 2, c)
		if err != nil {
			t.Fatal(err)
		}
		if got[i].Reason != want.Reason || !slices.Equal(got[i].Decisions, want.Decisions) {
			t.Errorf("case %d: the page writes %+v, ygg writes %+v", i, got[i], want)
		}
	}
}

// The page and its script name the commands by their new names alone.
func TestPageNamesOnlyTheNewCommands(t *testing.T) {
	s, _ := server(t)
	js, err := os.ReadFile("page.js")
	if err != nil {
		t.Fatal(err)
	}
	page := get(t, s, "/r/"+s.token+"/").Body.String()
	old := regexp.MustCompile(`\bygg (approve|reject|review)\b`)
	for name, text := range map[string]string{"the page": page, "page.js": string(js)} {
		if m := old.FindString(text); m != "" {
			t.Errorf("%s names the old command %q", name, m)
		}
	}
	for _, want := range []string{"Saving approves nothing. The operator then runs ygg run approve or ygg run reject."} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	for _, want := range []string{"decisions.reason ? page.dataset.reject : page.dataset.approve", "is ygg run review still running? "} {
		if !strings.Contains(string(js), want) || !strings.Contains(page, want) {
			t.Errorf("the script lacks %q", want)
		}
	}
}
