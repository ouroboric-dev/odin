package cli

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/shell"
)

// ygg run review gives the code of the stop in each command for an answer: on the terminal, on the page that it serves,
// in what the page gets when it saves, and on an exported page (change a-run-that-waits R2, T002).
func TestTheReviewAndItsPageGiveTheCode(t *testing.T) {
	t.Parallel()
	dir, id := uiToy(t)
	s, err := run.LoadState(run.Dir(dir, id))
	if err != nil {
		t.Fatal(err)
	}
	command := func(verb string) string { return "ygg run " + verb + " " + id + " ui-gate --seen " + s.Stop.Code }
	project := " --project " + shell.Line(dir)
	wants := func(what, text string, commands ...string) {
		t.Helper()
		for _, c := range commands {
			if !strings.Contains(text, c) {
				t.Errorf("%s lacks %q:\n%s", what, c, text)
			}
		}
	}

	export := filepath.Join(t.TempDir(), "review.html")
	code, out, errOut := ygg(t, "run", "review", id, "ui-gate", "--project", dir, "--export", export)
	if code != ExitDone {
		t.Fatalf("export: exit %d:\n%s%s", code, out, errOut)
	}
	wants("what the export says", out, command("approve")+project, command("reject")+project)
	wants("the exported page", read(t, export), `data-approve="`+command("approve")+`"`, `data-reject="`+command("reject")+`"`)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	from, to := io.Pipe()
	var served strings.Builder
	exit := make(chan int, 1)
	go func() {
		code := Main(ctx, []string{"run", "review", id, "ui-gate", "--project", dir}, to, io.Discard)
		_ = to.Close()
		exit <- code
	}()
	address, all := make(chan string, 1), make(chan struct{})
	go func() {
		defer close(all)
		lines := bufio.NewScanner(from)
		for lines.Scan() {
			served.WriteString(lines.Text() + "\n")
			if m := regexp.MustCompile(`http://127\.0\.0\.1:[0-9]+/r/[0-9a-f]+/`).FindString(lines.Text()); m != "" {
				address <- m
			}
		}
		close(address)
	}()
	var page string
	select {
	case page = <-address:
	case <-time.After(30 * time.Second):
		t.Fatal("ygg run review printed no address")
	}
	u, err := url.Parse(page)
	if err != nil || page == "" {
		t.Fatalf("ygg run review gave the address %q, %v", page, err)
	}
	ask := func(method, address, body string) string {
		t.Helper()
		req, err := http.NewRequest(method, address, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if method == http.MethodPost {
			req.Header.Set("Origin", "http://"+u.Host)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Ygg-Token", strings.Split(u.Path, "/")[2])
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s %s = %d %s, %v", method, address, res.StatusCode, data, err)
		}
		return string(data)
	}
	html := ask(http.MethodGet, page, "")
	// The commands that the page holds name no folder, as an exported page goes to another person.
	wants("the served page", html, `data-approve="`+command("approve")+`"`, `data-reject="`+command("reject")+`"`)
	wants("what the page gets when it saves", ask(http.MethodPost, page+"save", screensApproved), `"command":"`+command("approve")+" --project ")
	cancel()
	select {
	case code := <-exit:
		if code != ExitDone {
			t.Errorf("ygg run review: exit %d", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("ygg run review did not stop")
	}
	<-all
	wants("what ygg run review says", served.String(), command("approve")+project, command("reject")+project)
}

// A resume at a stop whose leaf has a new commit is refused, and says to put it back (change a-run-that-waits R2, T002).
func TestResumeAtAMovedLeafSaysToPutItBack(t *testing.T) {
	t.Parallel()
	dir, id, runDir, _ := atTheDesignGate(t)
	leaf := filepath.Join(dir, "repos", "app")
	in := func(args ...string) {
		t.Helper()
		if _, err := git.Run(t.Context(), leaf, args...); err != nil {
			t.Fatal(err)
		}
	}
	in("-c", "user.name=Reviewer", "-c", "user.email=reviewer@example.com", "commit", "-q", "--allow-empty", "-m", "Other work.")
	errOut := wantSeenRefusal(t, runDir, "repos/app", "run", "resume", id, "--project", dir)
	wantPutBack(t, errOut)
}
