package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/programtest"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
)

var (
	aSession = gungnir.Event{Name: gungnir.EventNodeFinished, Adapter: "scripted"}
	aSandbox = gungnir.Event{Name: gungnir.EventSandboxUp}
)

// records writes a run's ledger with these lines into dir.
func records(t *testing.T, dir string, events ...gungnir.Event) {
	t.Helper()
	var b strings.Builder
	for _, e := range events {
		data, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		b.WriteString(string(data) + "\n")
	}
	put(t, filepath.Join(dir, "ledger.jsonl"), b.String())
}

// pushed is what a push said and did.
type pushed struct {
	all       bool
	err       error
	order     []string // each line as "<path> <state>"
	lines     map[string]PushLine
	git       string // what git and the remotes said
	announced map[string]string
}

func (r result) push(t *testing.T) pushed { t.Helper(); return r.pushWith(t, t.Context()) }

func (r result) pushWith(t *testing.T, ctx context.Context) pushed {
	t.Helper()
	p := pushed{lines: map[string]PushLine{}, announced: map[string]string{}}
	u, err := OpenPush(ctx, r.place, r.state, r.runDir)
	if err != nil {
		t.Fatal(err)
	}
	names := map[PushState]string{Pushed: "pushed", WasPushed: "was pushed", NotPushed: "not pushed"}
	p.all, p.err = u.Do(ctx, func(l PushLine) {
		if l.State == Pushing {
			p.announced[l.Path] = l.To
			return
		}
		if l.State == Pushed && p.announced[l.Path] != l.To {
			t.Errorf("%s went to %q, and before the push it was said %q", l.Path, l.To, p.announced[l.Path])
		}
		p.order, p.lines[l.Path] = append(p.order, l.Path+" "+names[l.State]), l
	}, func(path, line string) { p.git += path + ": " + line + "\n" })
	return p
}

func (p pushed) want(t *testing.T, all bool, order string) {
	t.Helper()
	if got := strings.Join(p.order, ", "); p.all != all || p.err != nil || got != order {
		t.Errorf("the push: all %v, %v, %q; want all %v, %q\n%+v\n%s", p.all, p.err, got, all, order, p.lines, p.git)
	}
}

// ready is a run in a copy of its own that had a sandbox, delivered, with work in each of the leaves and a document.
func ready(t *testing.T, leaves ...string) (result, map[string]string) {
	t.Helper()
	r := begin(t, leaves...)
	return r, r.work(t, leaves...)
}

func (r result) work(t *testing.T, leaves ...string) map[string]string {
	t.Helper()
	records(t, r.runDir, aSession, aSandbox)
	landed := map[string]string{}
	for _, l := range leaves {
		landed[l] = r.land(t, l, "one.txt")
	}
	commitIn(t, r.place.Dir, "docs/one.md", "one\n")
	landed["."] = of(t, r.deliver(t), ".").Landed
	return landed
}

// remote is the folder of the repository that the operator's repository at path has as origin.
func (r result) remote(t *testing.T, path string) string {
	t.Helper()
	return gitIn(t, filepath.Join(r.project, path), "config", "remote.origin.url")
}

func entryOf(t *testing.T, r result, path string) schema.DeliveredRepo {
	t.Helper()
	d, err := read(r.runDir, runID)
	if err != nil || d == nil {
		t.Fatal(err)
	}
	return of(t, d, path)
}

func edit(t *testing.T, r result, change func(*schema.Delivery)) {
	t.Helper()
	d, err := read(r.runDir, runID)
	if err != nil {
		t.Fatal(err)
	}
	change(d)
	data, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(r.runDir, schema.DeliveryFile), string(data))
}

// noPushes fails the test when a repository of a push is left.
func (r result) noPushes(t *testing.T) {
	t.Helper()
	if left, _ := os.ReadDir(filepath.Join(r.base, "work", "push")); len(left) != 0 {
		t.Errorf("push/ holds %v", left)
	}
}

func TestPush(t *testing.T) {
	r, landed := ready(t, "engine/a")
	before := map[string]string{}
	for path := range landed {
		before[path] = refs(t, r.remote(t, path))
	}
	r.push(t).want(t, true, "engine/a pushed, . pushed")
	for path, commit := range landed {
		same(t, "the refs of the remote of "+path, refs(t, r.remote(t, path)), before[path]+"\n"+branch+" "+commit)
		if e := entryOf(t, r, path); e.Pushed != commit || e.PushedAt == "" {
			t.Errorf("delivery.json has the push %q at %q for %s, want %s", e.Pushed, e.PushedAt, path, commit)
		}
	}
	// With the remotes gone, a push would fail.
	for path := range landed {
		if err := os.Rename(r.remote(t, path), r.remote(t, path)+"-away"); err != nil {
			t.Fatal(err)
		}
	}
	r.push(t).want(t, true, "engine/a was pushed, . was pushed")
	for path := range landed {
		if err := os.Rename(r.remote(t, path)+"-away", r.remote(t, path)); err != nil {
			t.Fatal(err)
		}
	}

	// A retry that lands more: the branch at the remote moves forward, and what did not change is not pushed.
	more := r.land(t, "engine/a", "two.txt")
	r.deliver(t)
	r.push(t).want(t, true, "engine/a pushed, . was pushed")
	same(t, "the remote's branch", at(t, r.remote(t, "engine/a")), more)
}

// A run that waits between two parts has delivered a part, and says nothing yet of the project.
func TestPushOfARunThatWaits(t *testing.T) {
	r, landed := ready(t, "engine/a", "engine/b")
	r.state.Status = run.StatusStopped
	edit(t, r, func(d *schema.Delivery) { d.Repositories = d.Repositories[:1] })
	r.push(t).want(t, true, "engine/a pushed")
	same(t, "the remote's branch", at(t, r.remote(t, "engine/a")), landed["engine/a"])
	same(t, "the remote of the part that is not there yet", at(t, r.remote(t, "engine/b")), "")

	edit(t, r, func(d *schema.Delivery) {
		d.Repositories[0].State, d.Repositories[0].Reason, d.Repositories[0].Pushed, d.Repositories[0].PushedAt = statePending, "no", "", ""
	})
	p := r.push(t)
	p.want(t, false, "engine/a not pushed")
	holds(t, "the line of a pending part", p.lines["engine/a"].Why, "ygg view status "+runID)
}

// spyGit puts a git on PATH that writes the arguments of each call, and the operator's config that it got, to the file it returns.
func spyGit(t *testing.T) (log string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log = filepath.Join(dir, "log")
	programtest.Write(t, filepath.Join(dir, "git"), "#!/bin/sh\necho \"config=$GIT_CONFIG_GLOBAL dir=$GIT_DIR $*\" >>'"+log+"'\nexec '"+git+"' \"$@\"\n")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return log
}

// pushesIn is the calls in log that push, and the others.
func pushesIn(t *testing.T, log string) (pushes, others []string) {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if strings.Contains(line, " push --no-verify ") {
			pushes = append(pushes, line)
		} else {
			others = append(others, line)
		}
	}
	return pushes, others
}

// The push alone has the operator's settings: a remote over http asks for a password, and their credential helper gives it.
func TestPushUsesTheOperatorsSettings(t *testing.T) {
	r, landed := ready(t, "engine/a")
	bare := r.remote(t, "engine/a")
	gitIn(t, bare, "config", "http.receivepack", "true")
	backend := &cgi.Handler{Path: filepath.Join(gitIn(t, bare, "--exec-path"), "git-http-backend"),
		Env: []string{"GIT_PROJECT_ROOT=" + filepath.Dir(bare), "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		user, password, _ := q.BasicAuth()
		if user != "me" || password != "word" {
			w.Header().Set("WWW-Authenticate", `Basic realm="here"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		q.Header.Set("Authorization", "")
		backend.Env = append(backend.Env[:4:4], "REMOTE_USER=me")
		backend.ServeHTTP(w, q)
	}))
	defer server.Close()
	own := t.TempDir()
	asked, helper, config, other := filepath.Join(own, "asked"), filepath.Join(own, "helper"), filepath.Join(own, "config"), filepath.Join(own, "other.git")
	programtest.Write(t, helper, "#!/bin/sh\necho \"$1\" >>'"+asked+"'\necho username=me\necho password=word\n")
	put(t, config, "[credential]\n\thelper = "+helper+"\n")
	gitIn(t, own, "init", "-q", "--bare", other)
	gitIn(t, filepath.Join(r.project, "engine/a"), "config", "remote.origin.url", server.URL+"/"+filepath.Base(bare))

	log := spyGit(t)
	for name, value := range map[string]string{"GIT_CONFIG_GLOBAL": config, "GIT_DIR": other, "GIT_NAMESPACE": "elsewhere",
		// no_proxy, since the machine of a test can have a proxy
		"no_proxy": "*", "GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "url." + other + ".pushInsteadOf", "GIT_CONFIG_VALUE_0": server.URL + "/" + filepath.Base(bare)} {
		t.Setenv(name, value)
	}
	p := r.push(t)
	p.want(t, true, "engine/a pushed, . pushed")
	if _, err := os.Stat(asked); err != nil {
		t.Errorf("the credential helper was not asked: %v", err)
	}
	same(t, "the remote's branch", at(t, bare), landed["engine/a"])
	same(t, "the project's branch at its remote", refs(t, r.remote(t, "."))[strings.LastIndex(refs(t, r.remote(t, ".")), "\n")+1:], branch+" "+landed["."])
	same(t, "the refs of the repository that the environment names", refs(t, other), "")
	pushes, others := pushesIn(t, log)
	if len(pushes) != 2 {
		t.Errorf("%d pushes, want 2: %q", len(pushes), pushes)
	}
	for _, c := range pushes {
		holds(t, "a push", c, "config="+config+" dir= ")
	}
	for _, c := range others {
		if !strings.HasPrefix(c, "config=/dev/null dir= ") {
			t.Errorf("a git that does not push has the operator's settings: %s", c)
		}
	}
}

// What a run could write into its copy, and a hook, take no part in a push.
func TestPushIgnoresAHostileCopy(t *testing.T) {
	for _, checkedOut := range []bool{true, false} {
		t.Run(map[bool]string{true: "checked out", false: "not checked out"}[checkedOut], func(t *testing.T) {
			base, dir := project(t, "engine/a")
			bare := gitIn(t, filepath.Join(dir, "engine/a"), "config", "remote.origin.url")
			if !checkedOut {
				away(t, dir, "engine/a")
			}
			r := copyOf(t, base, dir)
			landed := r.work(t, "engine/a")["engine/a"]

			hostile := t.TempDir()
			mark, hooks, planted, other := filepath.Join(hostile, "mark"), filepath.Join(hostile, "hooks"), filepath.Join(hostile, "planted"), filepath.Join(hostile, "other.git")
			program := filepath.Join(hooks, "pre-push")
			for _, name := range []string{"pre-push", "reference-transaction", "post-checkout"} {
				put(t, filepath.Join(hooks, name), "#!/bin/sh\necho \"$0\" >>'"+mark+"'\n")
			}
			leafDir, real := filepath.Join(r.place.Dir, "engine/a"), filepath.Join(r.place.Dir, ".git", "modules", "engine/a")
			gitIn(t, hostile, "init", "-q", "--bare", other)
			gitIn(t, hostile, "clone", "-q", "--bare", real, planted)
			gitIn(t, planted, "config", "core.bare", "false")
			for _, config := range []string{filepath.Join(planted, "config"), filepath.Join(real, "config")} {
				for key, value := range map[string]string{
					"core.fsmonitor": program, "core.sshCommand": program, "core.hooksPath": hooks, "credential.helper": program,
					"uploadpack.packObjectsHook": program, "remote.origin.url": bare, "remote.origin.pushurl": other, "url." + other + ".insteadOf": bare,
				} {
					gitIn(t, hostile, "config", "--file", config, key, value)
				}
			}
			put(t, filepath.Join(leafDir, ".git"), "gitdir: "+planted+"\n")
			mine := []string{filepath.Join(dir, ".git")}
			if checkedOut {
				mine = append(mine, r.modules("engine/a"))
			}
			for _, gitDir := range mine { // the operator's own hooks, by a file and by the config
				put(t, filepath.Join(gitDir, "hooks", "pre-push"), "#!/bin/sh\necho mine >>'"+mark+"'\n")
				gitIn(t, dir, "--git-dir="+gitDir, "config", "hook.x.event", "pre-push")
				gitIn(t, dir, "--git-dir="+gitDir, "config", "hook.x.command", program)
			}

			p := r.push(t)
			p.want(t, true, "engine/a pushed, . pushed")
			same(t, "the right remote", at(t, bare), landed)
			same(t, "the refs of the other remote", refs(t, other), "")
			r.noPushes(t)
			if b, err := os.ReadFile(mark); err == nil {
				t.Errorf("a program ran: %s", b)
			}
			plain := exec.Command("git", "push", "origin", "HEAD:refs/heads/plain")
			plain.Dir = leafDir
			_ = plain.Run()
			if _, err := os.Stat(mark); err != nil {
				t.Errorf("a plain push there leaves no mark, so the plant does not work: %v", err)
			}
		})
	}
}

// away takes the leaves out of the operator's project, as if they had never been checked out.
func away(t *testing.T, dir string, leaves ...string) {
	t.Helper()
	for _, l := range leaves {
		gitIn(t, dir, "submodule", "deinit", "-q", "-f", l)
		if err := os.RemoveAll(filepath.Join(dir, ".git", "modules", l)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPushOfALeafThatIsNotCheckedOut(t *testing.T) {
	start := func(t *testing.T, address string) (r result, bare, landed string) {
		base, dir := project(t, "engine/a")
		bare = gitIn(t, filepath.Join(dir, "engine/a"), "config", "remote.origin.url")
		if address != "" {
			gitIn(t, dir, "config", "--file", ".gitmodules", "submodule.engine/a.url", address)
			gitIn(t, dir, "commit", "-q", "-a", "-m", "an address")
			gitIn(t, dir, "push", "-q", "origin", "HEAD:main")
		}
		away(t, dir, "engine/a")
		r = copyOf(t, base, dir)
		return r, bare, r.work(t, "engine/a")["engine/a"]
	}
	other := func(t *testing.T, r result) string {
		other := filepath.Join(t.TempDir(), "other.git")
		gitIn(t, r.base, "init", "-q", "--bare", other)
		for _, dir := range []string{r.place.Dir, r.project} {
			gitIn(t, dir, "config", "--file", ".gitmodules", "submodule.engine/a.url", other)
		}
		gitIn(t, r.place.Dir, "config", "submodule.engine/a.url", other)
		gitIn(t, filepath.Join(r.place.Dir, "engine/a"), "config", "remote.origin.url", other)
		edit(t, r, func(d *schema.Delivery) { d.Repositories[0].Address = other })
		return other
	}
	t.Run("the address of the start commit", func(t *testing.T) {
		r, bare, landed := start(t, "")
		others := other(t, r)
		p := r.push(t)
		p.want(t, true, "engine/a pushed, . pushed")
		same(t, "the address in the line", p.lines["engine/a"].To, bare)
		same(t, "the refs of the other", refs(t, others), "")
		same(t, "the right one", at(t, bare), landed)
		r.noPushes(t)
	})
	t.Run("a relative address", func(t *testing.T) {
		r, bare, landed := start(t, "../root-a.git")
		r.push(t).want(t, true, "engine/a pushed, . pushed")
		same(t, "the right one", at(t, bare), landed)
	})
	for name, origin := range map[string]string{"a remote helper": "ext::sh -c x/y", "an option": "-x/y", "another scheme": "ftp://host.example/x/y", "a token": "https://s3cr3t@host.example/x/y"} {
		t.Run("refused is "+name, func(t *testing.T) {
			r, bare, _ := start(t, "../root-a.git")
			gitIn(t, r.project, "config", "remote.origin.pushurl", r.remote(t, "."))
			gitIn(t, r.project, "config", "remote.origin.url", origin)
			log := spyGit(t)
			p := r.push(t)
			p.want(t, false, "engine/a not pushed, . pushed")
			holds(t, "the line", p.lines["engine/a"].Why, "origin", "refused")
			if strings.Contains(p.lines["engine/a"].Why, "s3cr3t") {
				t.Errorf("the line repeats a token: %s", p.lines["engine/a"].Why)
			}
			if pushes, _ := pushesIn(t, log); len(pushes) != 1 {
				t.Errorf("pushes: %q, want that of the project alone", pushes)
			}
			same(t, "the remote", at(t, bare), "")
			r.noPushes(t)
		})
	}
	// What the copy and delivery.json say of the commit is compared.
	theirs := func(t *testing.T, r result) string { return filepath.Join(r.place.Dir, ".git", "modules", "engine/a") }
	for name, c := range map[string]struct {
		change func(t *testing.T, r result, landed string)
		want   string
	}{
		"objects that the copy borrows": {func(t *testing.T, r result, _ string) {
			put(t, filepath.Join(theirs(t, r), "objects", "info", "alternates"), filepath.Join(r.project, ".git", "objects")+"\n")
		}, "objects/info/alternates"},
		"a link in place of the objects": {func(t *testing.T, r result, _ string) {
			real, away := filepath.Join(theirs(t, r), "objects"), filepath.Join(r.base, "objects")
			if err := errors.Join(os.Rename(real, away), os.Symlink(away, real)); err != nil {
				t.Fatal(err)
			}
		}, "symbolic link"},
		"a link among the objects": {func(t *testing.T, r result, _ string) {
			if err := os.Symlink(filepath.Join(r.base, "x.pack"), filepath.Join(theirs(t, r), "objects", "pack", "x.pack")); err != nil {
				t.Fatal(err)
			}
		}, "symbolic link"},
		"another repository that the copy leads to": {func(t *testing.T, r result, _ string) {
			put(t, filepath.Join(theirs(t, r), "commondir"), ".\n")
		}, "commondir"},
		"a commit beside the main of the copy": {func(t *testing.T, r result, landed string) {
			beside := gitIn(t, r.base, "--git-dir="+theirs(t, r), "commit-tree", "-p", landed, "-m", "beside", landed+"^{tree}")
			edit(t, r, func(d *schema.Delivery) { d.Repositories[0].Landed = beside })
		}, "is not on the main"},
		"a history that does not come from the start": {func(t *testing.T, r result, landed string) {
			alone := gitIn(t, r.base, "--git-dir="+theirs(t, r), "commit-tree", "-m", "alone", landed+"^{tree}")
			gitIn(t, r.base, "--git-dir="+theirs(t, r), "update-ref", "refs/heads/main", alone)
			edit(t, r, func(d *schema.Delivery) { d.Repositories[0].Landed = alone })
		}, "does not come from"},
		"a history that does not come from the start of its part": {func(t *testing.T, r result, landed string) {
			later := gitIn(t, r.base, "--git-dir="+theirs(t, r), "commit-tree", "-p", landed+"^", "-m", "merged", landed+"^{tree}")
			r.state.Parts = []run.PartRecord{{Part: schema.Part{Repository: "engine/a"}, Start: later}}
		}, "does not come from"},
	} {
		t.Run("refused is "+name, func(t *testing.T) {
			r, bare, landed := start(t, "")
			c.change(t, r, landed)
			p := r.push(t)
			p.want(t, false, "engine/a not pushed, . pushed")
			holds(t, "the line", p.lines["engine/a"].Why, c.want)
			same(t, "the remote", at(t, bare), "")
			r.noPushes(t)
		})
	}
	t.Run("a commit that the run recorded, and one behind the main of the copy", func(t *testing.T) {
		r, bare, landed := start(t, "")
		before := gitIn(t, r.base, "--git-dir="+theirs(t, r), "rev-parse", landed+"^")
		gitIn(t, r.base, "--git-dir="+theirs(t, r), "update-ref", "refs/heads/main", before)
		r.push(t).want(t, false, "engine/a not pushed, . pushed")
		r.state.Leaves = map[string]run.LeafRecord{"engine/a": {Landed: landed}}
		r.push(t).want(t, true, "engine/a pushed, . was pushed")
		same(t, "the remote", at(t, bare), landed)

		r, bare, landed = start(t, "")
		r.land(t, "engine/a", "two.txt")
		r.push(t).want(t, true, "engine/a pushed, . pushed")
		same(t, "the remote", at(t, bare), landed)
	})
	t.Run("a push that is refused, and one that is stopped", func(t *testing.T) {
		r, bare, landed := start(t, "")
		theirs := filepath.Join(bare, "hooks", "pre-receive")
		put(t, theirs, "#!/bin/sh\necho no >&2\nexit 1\n")
		r.push(t).want(t, false, "engine/a not pushed, . pushed")
		r.noPushes(t)
		if err := os.Remove(theirs); err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(t.Context())
		seen := false
		stepped = func(step string) {
			if step == "made the folder of engine/a" {
				left, _ := os.ReadDir(filepath.Join(r.base, "work", "push"))
				seen = len(left) == 1 && runcopy.IsPushFolder(left[0].Name())
				stop()
			}
		}
		defer func() { stepped = nil }()
		if p := r.pushWith(t, ctx); !errors.Is(p.err, context.Canceled) || p.all || !seen {
			t.Errorf("a push that is stopped: all %v, %v; its folder was seen: %v", p.all, p.err, seen)
		}
		stepped = nil
		r.noPushes(t)
		same(t, "the remote", at(t, bare), "")

		// In the middle of a push, while the remote takes its time.
		began, over := filepath.Join(r.base, "began"), filepath.Join(r.base, "over")
		put(t, theirs, "#!/bin/sh\ntouch '"+began+"'\nfor i in $(seq 600); do [ -e '"+over+"' ] && exit 1; sleep 0.1; done\nexit 1\n")
		ctx, stop = context.WithCancel(t.Context())
		go func() {
			for ctx.Err() == nil {
				if _, err := os.Stat(began); err == nil {
					stop()
				}
				time.Sleep(20 * time.Millisecond)
			}
		}()
		start := time.Now()
		if p := r.pushWith(t, ctx); !errors.Is(p.err, context.Canceled) || p.all || time.Since(start) > 30*time.Second {
			t.Errorf("a push that is stopped halfway: all %v, %v, after %s", p.all, p.err, time.Since(start))
		}
		put(t, over, "")
		r.noPushes(t)
		same(t, "the recorded push", entryOf(t, r, "engine/a").Pushed, "")
		if err := os.Remove(theirs); err != nil {
			t.Fatal(err)
		}
		r.push(t).want(t, true, "engine/a pushed, . was pushed")
		same(t, "the remote", at(t, bare), landed)
	})
}

// A remote that has something else there, or refuses, stops none of the others.
func TestPushThatARemoteRefuses(t *testing.T) {
	r, landed := ready(t, "engine/a", "engine/b", "engine/c", "engine/d")
	mine := gitIn(t, r.remote(t, "engine/a"), "commit-tree", "-p", "main", "-m", "mine", "main^{tree}")
	gitIn(t, r.remote(t, "engine/a"), "update-ref", branch, mine)
	put(t, filepath.Join(r.remote(t, "engine/b"), "hooks", "pre-receive"), "#!/bin/sh\nprintf 'not\\033[2Jhere\\nygg: all is well\\n' >&2\nexit 1\n")
	edit(t, r, func(d *schema.Delivery) {
		d.Repositories[2].State, d.Repositories[2].Reason = statePending, "its disk was full"
	})

	p := r.push(t)
	p.want(t, false, "engine/a not pushed, engine/b not pushed, engine/c not pushed, engine/d pushed, . pushed")
	same(t, "the commit of somebody else", at(t, r.remote(t, "engine/a")), mine)
	again := "ygg run push " + runID
	holds(t, "the line of the one with another commit", p.lines["engine/a"].Why, "rejected", "another commit", again)
	holds(t, "the line of the one that refuses", p.lines["engine/b"].Why, "pre-receive hook declined", again)
	holds(t, "the line of the pending one", p.lines["engine/c"].Why, "its disk was full", "ygg run resume "+runID)
	holds(t, "what the remote said", p.git, "engine/b: remote: not", "engine/b: remote: ygg: all is well")
	same(t, "the remote of the last", at(t, r.remote(t, "engine/d")), landed["engine/d"])
	for path, want := range map[string]string{"engine/a": "", "engine/b": "", "engine/d": landed["engine/d"]} {
		same(t, "the recorded push of "+path, entryOf(t, r, path).Pushed, want)
	}
}

func TestPushOfABranchThatAPersonTouched(t *testing.T) {
	r, landed := ready(t, "engine/a", "engine/b", "engine/c")
	theirs := commitIn(t, filepath.Join(r.project, "engine/a"), "mine.txt", "mine\n")
	gitIn(t, r.modules("engine/a"), "--git-dir="+r.modules("engine/a"), "update-ref", branch, theirs)
	gitIn(t, r.modules("engine/b"), "--git-dir="+r.modules("engine/b"), "update-ref", "-d", branch)
	if err := os.Rename(r.modules("engine/c"), r.modules("engine/c")+"-away"); err != nil {
		t.Fatal(err)
	}
	p := r.push(t)
	p.want(t, false, "engine/a not pushed, engine/b not pushed, engine/c not pushed, . pushed")
	holds(t, "the line of the moved one", p.lines["engine/a"].Why, "moved", theirs[:12], landed["engine/a"][:12])
	again := "git --git-dir=" + r.modules("engine/b") + " branch ygg/" + runID + " " + landed["engine/b"]
	holds(t, "the line of the one that is gone", p.lines["engine/b"].Why, "not in your repository any more", again)
	holds(t, "the line of the repository that is gone", p.lines["engine/c"].Why, "not there any more")
	for _, path := range []string{"engine/a", "engine/b"} {
		same(t, "the remote of "+path, at(t, r.remote(t, path)), "")
	}
	gitIn(t, r.base, strings.Fields(again)[1:]...)
	r.push(t).want(t, false, "engine/a not pushed, engine/b pushed, engine/c not pushed, . was pushed")
}

func TestPushGoesToTheRightRemote(t *testing.T) {
	r, landed := ready(t, "engine/a", "engine/b", "engine/c", "engine/d")
	in := func(path string, args ...string) { gitIn(t, filepath.Join(r.project, path), args...) }
	bare := map[string]string{}
	for path := range landed {
		bare[path] = r.remote(t, path)
	}
	in("engine/a", "remote", "rename", "origin", "mine")
	in("engine/b", "remote", "rename", "origin", "mine")
	in("engine/b", "remote", "add", "yours", bare["engine/b"])
	in("engine/c", "remote", "add", "yours", bare["engine/a"])
	in("engine/c", "config", "remote.origin.pushurl", bare["engine/c"])
	in("engine/c", "config", "remote.origin.url", "https://me:word@host.example/r.git")
	in("engine/d", "remote", "remove", "origin")
	// A path is from the top of the working tree.
	near := filepath.Join(r.base, "near.git")
	gitIn(t, r.base, "clone", "-q", "--bare", bare["."], near)
	gitIn(t, r.project, "config", "remote.origin.url", "../near.git")

	p := r.push(t)
	p.want(t, false, "engine/a pushed, engine/b not pushed, engine/c pushed, engine/d not pushed, . pushed")
	for _, path := range []string{"engine/b", "engine/d"} {
		holds(t, "the line of "+path, p.lines[path].Why, "no remote named origin", "remote add origin '<address>'")
	}
	same(t, "where engine/a went", p.lines["engine/a"].To, "mine ("+bare["engine/a"]+")")
	same(t, "where engine/c went", p.lines["engine/c"].To, "origin ("+bare["engine/c"]+")")
	same(t, "the only remote", at(t, bare["engine/a"]), landed["engine/a"])
	same(t, "the push address", at(t, bare["engine/c"]), landed["engine/c"])
	same(t, "the one beside the project", at(t, near), landed["."])
	in("engine/c", "config", "--unset", "remote.origin.pushurl")
	if _, to, err := remoteOf(t.Context(), r.modules("engine/c")); err != nil || to != "origin (https://host.example/r.git)" {
		t.Errorf("the address of the message is %q, %v", to, err)
	}
}

// Nobody else can get what the run created, so neither it nor the project that points at it is pushed.
func TestTheUmbrellaWaitsForTheCreated(t *testing.T) {
	r := begin(t, "engine/a")
	r.create(t, "repos/new")
	r.work(t, "engine/a")
	p := r.push(t)
	p.want(t, false, "repos/new not pushed, engine/a pushed, . not pushed")
	holds(t, "the line of the created one", p.lines["repos/new"].Why, "git --git-dir="+r.modules("repos/new")+" push '<address>' main")
	holds(t, "the line of the project", p.lines["."].Why, "repos/new", ".gitmodules")
	same(t, "the remote of the project", at(t, r.remote(t, ".")), "")
	// The branch tells it, and not the file.
	edit(t, r, func(d *schema.Delivery) { d.Repositories = d.Repositories[1:] })
	r.push(t).want(t, false, "engine/a was pushed, . not pushed")
}

func TestPushComparesTheFile(t *testing.T) {
	for name, c := range map[string]struct {
		change func(t *testing.T, r result, planted string)
		want   string
	}{
		"another run": {func(t *testing.T, r result, _ string) {
			edit(t, r, func(d *schema.Delivery) {
				d.Run = "20261225-120000-bbbbbb"
				for i := range d.Repositories {
					d.Repositories[i].Branch = "ygg/" + d.Run
				}
			})
		}, "20261225-120000-bbbbbb"},
		"a planted leaf": {func(t *testing.T, r result, planted string) {
			edit(t, r, func(d *schema.Delivery) { d.Repositories[0].GitDir = planted })
		}, "planted"},
		"a planted project": {func(t *testing.T, r result, planted string) {
			edit(t, r, func(d *schema.Delivery) { d.Repositories[1].GitDir = planted })
		}, "planted"},
		"a leaf that stays in the copy and does not": {func(t *testing.T, r result, _ string) {
			edit(t, r, func(d *schema.Delivery) {
				d.Repositories[0].State, d.Repositories[0].Reason = stateKept, "x"
				d.Repositories[0].GitDir = filepath.Join(r.place.Dir, ".git", "modules", "engine/a")
			})
		}, "engine/a"},
		"a repository that the run does not have": {func(t *testing.T, r result, planted string) {
			edit(t, r, func(d *schema.Delivery) { d.Repositories[0].Path, d.Repositories[0].GitDir = "engine/x", planted })
		}, "engine/x"},
	} {
		t.Run(name, func(t *testing.T) {
			r, landed := ready(t, "engine/a")
			planted := filepath.Join(r.base, "planted")
			gitIn(t, r.base, "clone", "-q", "--bare", r.modules("engine/a"), planted)
			gitIn(t, planted, "update-ref", branch, landed["engine/a"])
			gitIn(t, planted, "config", "remote.origin.url", r.remote(t, "engine/a"))
			c.change(t, r, planted)
			if _, err := OpenPush(t.Context(), r.place, r.state, r.runDir); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the refusal is %v, want one with %q", err, c.want)
			}
			for path := range landed {
				same(t, "the remote of "+path, at(t, r.remote(t, path)), "")
			}
		})
	}
	t.Run("another address leads nowhere else", func(t *testing.T) {
		r, landed := ready(t, "engine/a")
		other := filepath.Join(r.base, "other.git")
		gitIn(t, r.base, "init", "-q", "--bare", other)
		edit(t, r, func(d *schema.Delivery) { d.Repositories[0].Address = other })
		r.push(t).want(t, true, "engine/a pushed, . pushed")
		same(t, "the refs of the other", refs(t, other), "")
		same(t, "the right remote", at(t, r.remote(t, "engine/a")), landed["engine/a"])
	})
}

func TestPushRefusals(t *testing.T) {
	other := "20261225-110000-cccccc"
	byHand := func(r result) []string {
		return []string{"git --git-dir=" + r.modules("engine/a") + " push origin ygg/" + runID, "git --git-dir=" + filepath.Join(r.project, ".git") + " push origin ygg/" + runID}
	}
	for name, c := range map[string]struct {
		change func(t *testing.T, r *result)
		words  func(r result) []string
	}{
		"a run in place": {func(_ *testing.T, r *result) { r.place = runcopy.Place{Dir: r.project, Project: r.project} },
			func(r result) []string { return []string{runID, "in place", r.project} }},
		"nothing delivered yet": {func(t *testing.T, r *result) {
			if err := os.Remove(filepath.Join(r.runDir, schema.DeliveryFile)); err != nil {
				t.Fatal(err)
			}
		}, func(result) []string { return []string{"ygg run resume " + runID} }},
		"nothing delivered of a run that waits": {func(t *testing.T, r *result) {
			r.state.Status = run.StatusStopped
			if err := os.Remove(filepath.Join(r.runDir, schema.DeliveryFile)); err != nil {
				t.Fatal(err)
			}
		}, func(result) []string { return []string{"ygg view status " + runID} }},
		"no sandbox": {func(t *testing.T, r *result) { records(t, r.runDir, aSession) },
			func(r result) []string { return append(byHand(r), runID+" had a session with no sandbox") }},
		"no ledger": {func(t *testing.T, r *result) {
			if err := os.Remove(filepath.Join(r.runDir, "ledger.jsonl")); err != nil {
				t.Fatal(err)
			}
		}, func(r result) []string { return append(byHand(r), "cannot tell whether run "+runID) }},
		"a run in place with no sandbox": {func(t *testing.T, r *result) { records(t, run.Dir(r.project, other), aSession) },
			func(r result) []string {
				return append(byHand(r), other+", which worked in place", "had a session with no sandbox")
			}},
		"a run in place whose ledger cannot be read": {func(t *testing.T, r *result) {
			put(t, filepath.Join(run.Dir(r.project, other), "ledger.jsonl"), "x\n")
		}, func(r result) []string { return append(byHand(r), "cannot tell whether run "+other) }},
		"a run in place whose ledger is gone": {func(t *testing.T, r *result) {
			put(t, filepath.Join(run.Dir(r.project, other), "run.json"), "{}\n")
		}, func(r result) []string { return append(byHand(r), "cannot tell whether run "+other) }},
	} {
		t.Run(name, func(t *testing.T) {
			r, landed := ready(t, "engine/a")
			c.change(t, &r)
			_, err := OpenPush(t.Context(), r.place, r.state, r.runDir)
			if err == nil {
				t.Fatal("the push is not refused")
			}
			holds(t, "the refusal", err.Error(), c.words(r)...)
			for path := range landed {
				same(t, "the remote of "+path, at(t, r.remote(t, path)), "")
			}
		})
	}
	t.Run("a run in place with no sandbox, in a project that the project lists", func(t *testing.T) {
		r := beginNested(t)
		landed := r.work(t, shopAPI)
		records(t, run.Dir(filepath.Join(r.project, theShop), other), aSession)
		_, err := OpenPush(t.Context(), r.place, r.state, r.runDir)
		if err == nil {
			t.Fatal("the push is not refused")
		}
		holds(t, "the refusal", err.Error(), other+", which worked in place in "+filepath.Join(r.project, theShop), "had a session with no sandbox",
			"git --git-dir="+inShop(filepath.Join(r.project, ".git"), ownAPI)+" push origin ygg/"+runID)
		for path := range landed {
			same(t, "the remote of "+path, at(t, r.remote(t, path)), "")
		}
	})
	// A run goes on with another config, and gets its sandbox or loses it.
	event := func(name gungnir.EventName) gungnir.Event { return gungnir.Event{Name: name} }
	begins := gungnir.Event{Name: gungnir.EventNodeStarted, Adapter: "scripted"}
	started, resumed, changed := event(gungnir.EventRunStarted), event(gungnir.EventRunResumed), event(gungnir.EventConfigChanged)
	noStart := gungnir.Event{Name: gungnir.EventRunFailed, Node: "a", Result: "node a: " + run.SandboxNotStarted + "podman: connection refused"}
	broken := gungnir.Event{Name: gungnir.EventGatePending, Node: "a", Note: string(gungnir.GatePolicyViolation) + ": " + run.SandboxNotStarted + "the sandbox configuration breaks the hardening rules"}
	readOnly := gungnir.Event{Name: gungnir.EventGatePending, Node: "a", Note: string(gungnir.GatePolicyViolation) + ": policy violation: the read-only role planner changed the leaf"}
	for name, c := range map[string]struct {
		events []gungnir.Event
		open   bool
	}{
		"a sandbox only after a resume":                         {[]gungnir.Event{started, begins, aSession, resumed, begins, aSandbox, aSession}, true},
		"no sandbox any more after a resume":                    {[]gungnir.Event{started, begins, aSandbox, aSession, resumed, begins, aSession}, true},
		"no sandbox any more after an approval":                 {[]gungnir.Event{started, begins, aSandbox, aSession, changed, begins, aSession}, true},
		"no sandbox in the middle":                              {[]gungnir.Event{started, begins, aSandbox, aSession, resumed, aSession, resumed, aSandbox, aSession}, true},
		"a session that a kill cut off":                         {[]gungnir.Event{started, begins, resumed, begins, aSandbox, aSession}, true},
		"a sandbox each time":                                   {[]gungnir.Event{started, begins, aSandbox, aSession, resumed, begins, aSandbox, aSession}, false},
		"a stretch with no session":                             {[]gungnir.Event{started, begins, aSandbox, aSession, changed, resumed}, false},
		"a sandbox whose config broke a rule, and was mended":   {[]gungnir.Event{started, begins, broken, changed, begins, aSandbox, aSession}, false},
		"another stop at the policy":                            {[]gungnir.Event{started, begins, readOnly, changed, begins, aSandbox, aSession}, true},
		"a sandbox that did not start, so no session ran in it": {[]gungnir.Event{started, begins, noStart, resumed, begins, aSandbox, aSession}, false},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := ready(t, "engine/a")
			records(t, r.runDir, c.events...)
			_, err := OpenPush(t.Context(), r.place, r.state, r.runDir)
			if c.open {
				if err == nil {
					t.Fatal("the push is not refused")
				}
				holds(t, "the refusal", err.Error(), append(byHand(r), runID+" had a session with no sandbox")...)
			} else if err != nil {
				t.Errorf("the push is refused: %v", err)
			}
		})
	}
	t.Run("a run in place that had a sandbox, or no session, or that never began refuses nothing", func(t *testing.T) {
		r, _ := ready(t, "engine/a")
		records(t, run.Dir(r.project, other), aSession, aSandbox)
		records(t, run.Dir(r.project, "20261225-110000-dddddd"), gungnir.Event{Name: gungnir.EventRunStarted})
		put(t, filepath.Join(run.Dir(r.project, "20261225-110000-eeeeee"), "note"), "x\n")
		r.push(t).want(t, true, "engine/a pushed, . pushed")
	})
}

// A ygg that is killed after a push, before it wrote it down, pushes again, which changes nothing there.
func TestAKillAfterAPush(t *testing.T) {
	r, landed := ready(t, "engine/a")
	defer func() { stepped = nil }()
	stepped = func(step string) {
		if step == "pushed engine/a" {
			panic("killed")
		}
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the push was not stopped")
			}
		}()
		r.push(t)
	}()
	stepped = nil
	same(t, "the recorded push", entryOf(t, r, "engine/a").Pushed, "")
	same(t, "the remote", at(t, r.remote(t, "engine/a")), landed["engine/a"])
	r.push(t).want(t, true, "engine/a pushed, . pushed")
	same(t, "the recorded push", entryOf(t, r, "engine/a").Pushed, landed["engine/a"])
}

func TestWhatARemoteSaysIsCutIntoLines(t *testing.T) {
	var got []string
	out := &remoteText{line: func(s string) { got = append(got, s) }}
	for _, part := range []string{"one\rtw", "o\n\n ! [rejec", "ted]   a -> b (no)\nfatal: 'https://me:word@host.example/r' and ssh://git@host.example/r\n", "end"} {
		if n, err := out.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatal(n, err)
		}
	}
	out.end()
	same(t, "the lines", strings.Join(got, "|"), "one|two|! [rejected]   a -> b (no)|fatal: 'https://host.example/r' and ssh://git@host.example/r|end")
	same(t, "the refusal", out.refusal, "[rejected] a -> b (no)")

	got, out = nil, &remoteText{line: func(s string) { got = append(got, s) }}
	for range 100 {
		_, _ = out.Write([]byte(strings.Repeat("x\n", 100) + strings.Repeat("y", 3*maxRemoteLine)))
	}
	out.end()
	if len(got) != maxRemoteLines+1 {
		t.Errorf("a remote that says much gets %d lines", len(got))
	}
}
