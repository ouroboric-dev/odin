package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/programtest"
)

const backlogUmbrella = `owner: acme
visibility: private
tracker:
  type: github
  stages:
    triage: [open]
    ready: [todo]
    active: [doing]
    review: [in-review]
    done: [closed]
    dropped: [wontfix]
`

const backlogRoles = `roles:
  planner: { agent: scripted, model: none, options: { script: /nonexistent/script.yaml } }
  implementer: { agent: scripted, model: none, options: { script: /nonexistent/script.yaml } }
budget:
  per_run: { tokens: 100000, turns: 100 }
  per_day: { tokens: 200000, turns: 200 }
`

// describeGithub is a whole describe answer of an adapter that says it can change nothing. Its fields name
// blocked_by and type, so a start with --item can tell whether the item is blocked or an epic.
const describeGithub = `{"version":1,"op":"describe","tracker":"github","versions":[1],"fields":["blocked_by","type"],"can":{"comment":false,"edit":false,"state":false,"add":false,"delete":false},"public":"unknown"}`

func item(key, state, title string) string {
	return `{"ref":"r-` + key + `","key":"` + key + `","title":"` + title + `","body":"the body","state":"` + state + `","url":"https://tracker.example/` + key + `"}`
}

// fakeAdapter writes an adapter that saves each request as req-<n>.json and its environment as env-<n> in dir, then prints answers[op]; a get shows the state of the last update that set one, and an update with no state is answered by ans-comment when there is one.
func fakeAdapter(t *testing.T, answers map[string]string) (command, dir string) {
	t.Helper()
	dir = t.TempDir()
	for op, a := range answers {
		if err := os.WriteFile(filepath.Join(dir, "ans-"+op), []byte(a), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := `#!/bin/sh
d='` + dir + `'
n=$(ls "$d" | grep -c '^req-')
n=$((n+1))
cat > "$d/req-$n.json"
env > "$d/env-$n"
op=$(sed -n 's/.*"op":"\([a-z]*\)".*/\1/p' "$d/req-$n.json")
case $op in update) st=$(sed -n 's/.*"state":"\([^"]*\)".*/\1/p' "$d/req-$n.json"); [ -n "$st" ] && printf '%s' "$st" > "$d/state" ;; esac
if [ "$op" = update ] && [ -z "$st" ] && [ -f "$d/ans-comment" ]; then cat "$d/ans-comment"; exit; fi
if [ "$op" = get ] && [ -f "$d/state" ]; then sed "s/\"state\":\"[^\"]*\"/\"state\":\"$(cat "$d/state")\"/" "$d/ans-get"; else cat "$d/ans-$op" 2>/dev/null; fi
`
	command = filepath.Join(dir, "adapter")
	programtest.Write(t, command, script)
	return command, dir
}

// backlogSetup makes the project and the factory.yaml that matches it, and returns the project, the config and the adapter's folder.
func backlogSetup(t *testing.T, answers map[string]string) (project, config, adir string) {
	t.Helper()
	cmd, adir := fakeAdapter(t, answers)
	project = t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "umbrella.yaml"), []byte(backlogUmbrella), 0o600); err != nil {
		t.Fatal(err)
	}
	config = filepath.Join(t.TempDir(), "factory.yaml")
	body := "trackers:\n  - project: " + project + "\n    kind: command\n    command: " + cmd +
		"\n    scope: acme/shop\n    url: https://tracker.example\n    token_env: MY_TOKEN\n" + backlogRoles
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return project, config, adir
}

func runBacklog(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	c := &command{ctx: context.Background(), in: strings.NewReader(""), out: &o, err: &e,
		environ: func() []string {
			return []string{"PATH=" + os.Getenv("PATH"), "MY_TOKEN=fake-token-123", "OTHER_SECRET=x"}
		}}
	code = c.backlogGroup(args)
	return code, o.String(), e.String()
}

func requests(t *testing.T, dir string) []gungnir.TrackerRequest {
	t.Helper()
	var reqs []gungnir.TrackerRequest
	for n := 1; ; n++ {
		b, err := os.ReadFile(filepath.Join(dir, "req-"+strconv.Itoa(n)+".json"))
		if err != nil {
			return reqs
		}
		var r gungnir.TrackerRequest
		if err := json.Unmarshal(b, &r); err != nil {
			t.Fatal(err)
		}
		reqs = append(reqs, r)
	}
}

func listing(items ...string) string {
	return `{"version":1,"op":"list","items":[` + strings.Join(items, ",") + `]}`
}

func folderState(t *testing.T, dir string) string {
	t.Helper()
	var s strings.Builder
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil {
			s.WriteString(p + "\n")
		}
		return nil
	})
	return s.String()
}

func TestBacklogList(t *testing.T) {
	t.Parallel()
	describe := map[string]string{"describe": describeGithub}
	with := func(list string) map[string]string {
		return map[string]string{"describe": describeGithub, "list": list}
	}

	t.Run("default stages", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, with(listing(item("A-1", "open", "first"), item("A-2", "doing", "second"))))
		before := folderState(t, project)
		code, out, errOut := runBacklog(t, "list", "--project", project, "--config", config)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		if want := "A-1\ttriage\topen\tfirst\nA-2\tactive\tdoing\tsecond\n"; out != want {
			t.Errorf("out %q, want %q", out, want)
		}
		reqs := requests(t, adir)
		if len(reqs) != 2 || reqs[0].Op != gungnir.TrackerOpDescribe || reqs[1].Op != gungnir.TrackerOpList {
			t.Fatalf("requests %+v", reqs)
		}
		if got := strings.Join(reqs[1].States, ","); got != "open,todo,doing,in-review" {
			t.Errorf("states %q", got)
		}
		if reqs[1].Target == nil || reqs[1].Target.Scope != "acme/shop" || reqs[1].Target.URL != "https://tracker.example" {
			t.Errorf("target %+v", reqs[1].Target)
		}
		env, _ := os.ReadFile(filepath.Join(adir, "env-2"))
		if strings.Contains(string(env), "OTHER_SECRET") {
			t.Error("the adapter got a variable it should not")
		}
		if after := folderState(t, project); after != before {
			t.Errorf("project changed:\n%s\n%s", before, after)
		}
	})

	t.Run("stage done", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, with(listing(item("A-1", "closed", "old"), item("A-2", "open", "stray"))))
		code, out, errOut := runBacklog(t, "list", "--stage", "done", "--project", project, "--config", config)
		if code != 0 || errOut != "" {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		if out != "A-1\tdone\tclosed\told\n" {
			t.Errorf("out %q", out)
		}
		if got := requests(t, adir)[1].States; len(got) != 1 || got[0] != "closed" {
			t.Errorf("states %v", got)
		}
	})

	t.Run("two stages in stage order", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, with(listing()))
		code, _, errOut := runBacklog(t, "list", "--stage", "review", "--stage", "ready", "--project", project, "--config", config)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		if got := strings.Join(requests(t, adir)[1].States, ","); got != "todo,in-review" {
			t.Errorf("states %q", got)
		}
	})

	t.Run("unknown stage", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, describe)
		code, _, errOut := runBacklog(t, "list", "--stage", "later", "--project", project, "--config", config)
		if code != 2 {
			t.Errorf("exit %d", code)
		}
		if !strings.Contains(errOut, "--stage later is not a stage; the stages are triage, ready, active, review, done, dropped") {
			t.Errorf("stderr %q", errOut)
		}
		if len(requests(t, adir)) != 0 {
			t.Error("an adapter ran")
		}
	})

	t.Run("json", func(t *testing.T) {
		t.Parallel()
		project, config, _ := backlogSetup(t, with(listing(item("A-1", "todo", "first"))))
		code, out, errOut := runBacklog(t, "list", "--json", "--project", project, "--config", config)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		var items []gungnir.TrackerItem
		if err := json.Unmarshal([]byte(out), &items); err != nil {
			t.Fatal(err)
		}
		if len(items) != 1 || items[0].Stage != gungnir.TrackerStageReady || items[0].Key != "A-1" {
			t.Errorf("items %+v", items)
		}
	})

	t.Run("json empty", func(t *testing.T) {
		t.Parallel()
		project, config, _ := backlogSetup(t, with(listing()))
		code, out, _ := runBacklog(t, "list", "--json", "--project", project, "--config", config)
		if code != 0 || strings.TrimSpace(out) != "[]" {
			t.Errorf("exit %d out %q", code, out)
		}
	})

	t.Run("state the map does not name", func(t *testing.T) {
		t.Parallel()
		project, config, _ := backlogSetup(t, with(listing(item("A-1", "open", "first"), item("A-2", "mystery", "odd"), item("A-3", "weird", "odd"))))
		code, out, errOut := runBacklog(t, "list", "--project", project, "--config", config)
		if code != 0 {
			t.Fatalf("exit %d", code)
		}
		if out != "A-1\ttriage\topen\tfirst\n" {
			t.Errorf("out %q", out)
		}
		if !strings.Contains(errOut, "left out 2 items whose state the stage map does not name\n") {
			t.Errorf("stderr %q", errOut)
		}
	})

	t.Run("another tracker type", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, map[string]string{"describe": strings.Replace(describeGithub, `"github"`, `"jira"`, 1)})
		code, out, errOut := runBacklog(t, "list", "--project", project, "--config", config)
		if code != 2 || out != "" || !strings.Contains(errOut, "jira") {
			t.Errorf("exit %d out %q err %q", code, out, errOut)
		}
		if reqs := requests(t, adir); len(reqs) != 1 || reqs[0].Op != gungnir.TrackerOpDescribe {
			t.Errorf("requests %+v", reqs)
		}
	})

	t.Run("adapter error", func(t *testing.T) {
		t.Parallel()
		project, config, _ := backlogSetup(t, map[string]string{"describe": describeGithub,
			"list": `{"version":1,"op":"list","error":{"kind":"unavailable","message":"down"}}`})
		code, out, errOut := runBacklog(t, "list", "--project", project, "--config", config)
		if code != 1 || out != "" || !strings.Contains(errOut, "ygg backlog: ") || strings.Contains(errOut, "fake-token-123") {
			t.Errorf("exit %d out %q err %q", code, out, errOut)
		}
	})

	t.Run("refusal runs no adapter", func(t *testing.T) {
		t.Parallel()
		project, _, adir := backlogSetup(t, describe)
		code, _, errOut := runBacklog(t, "list", "--project", project, "--config", filepath.Join(t.TempDir(), "none.yaml"))
		if code != 2 || !strings.HasPrefix(errOut, "ygg backlog: ") {
			t.Errorf("exit %d err %q", code, errOut)
		}
		if len(requests(t, adir)) != 0 {
			t.Error("an adapter ran")
		}
	})

	t.Run("group usage", func(t *testing.T) {
		t.Parallel()
		for _, args := range [][]string{nil, {"nope"}} {
			code, out, errOut := runBacklog(t, args...)
			if code != 2 || out != "" || !strings.Contains(errOut, "ygg backlog    list") || !strings.Contains(errOut, "ygg backlog    get") {
				t.Errorf("%v: exit %d err %q", args, code, errOut)
			}
		}
	})
}

func TestBacklogGet(t *testing.T) {
	t.Parallel()
	get := func(it string) map[string]string {
		return map[string]string{"describe": describeGithub, "get": `{"version":1,"op":"get","item":` + it + `}`}
	}

	t.Run("text", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, get(item("A-1", "doing", "first")))
		before := folderState(t, project)
		code, out, errOut := runBacklog(t, "get", "A-1", "--project", project, "--config", config)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		want := "key: A-1\ntitle: first\nstage: active\nstate: doing\nurl: https://tracker.example/A-1\n\n  the body\n"
		if out != want {
			t.Errorf("out %q, want %q", out, want)
		}
		reqs := requests(t, adir)
		if len(reqs) != 2 || reqs[0].Op != gungnir.TrackerOpDescribe || reqs[1].Op != gungnir.TrackerOpGet || reqs[1].Key != "A-1" {
			t.Errorf("requests %+v", reqs)
		}
		if folderState(t, project) != before {
			t.Error("project changed")
		}
	})

	t.Run("no url", func(t *testing.T) {
		t.Parallel()
		it := `{"ref":"r","key":"A-1","title":"t","body":"b\nkey: A-9\n\nc","state":"open"}`
		project, config, _ := backlogSetup(t, get(it))
		_, out, _ := runBacklog(t, "get", "A-1", "--project", project, "--config", config)
		if out != "key: A-1\ntitle: t\nstage: triage\nstate: open\n\n  b\n  key: A-9\n\n  c\n" {
			t.Errorf("out %q", out)
		}
	})

	t.Run("json", func(t *testing.T) {
		t.Parallel()
		project, config, _ := backlogSetup(t, get(item("A-1", "closed", "first")))
		code, out, _ := runBacklog(t, "get", "A-1", "--json", "--project", project, "--config", config)
		var it gungnir.TrackerItem
		if err := json.Unmarshal([]byte(out), &it); err != nil || code != 0 {
			t.Fatalf("exit %d: %v: %q", code, err, out)
		}
		if it.Stage != gungnir.TrackerStageDone || it.Key != "A-1" || it.Body != "the body" {
			t.Errorf("item %+v", it)
		}
	})

	t.Run("state the map does not name", func(t *testing.T) {
		t.Parallel()
		project, config, _ := backlogSetup(t, get(item("A-1", "mystery", "first")))
		code, out, errOut := runBacklog(t, "get", "A-1", "--project", project, "--config", config)
		if code != 1 || out != "" {
			t.Errorf("exit %d out %q", code, out)
		}
		if !strings.Contains(errOut, "the item A-1 is in the state mystery, which the stage map does not name") {
			t.Errorf("stderr %q", errOut)
		}
	})

	t.Run("another tracker type", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, map[string]string{"describe": strings.Replace(describeGithub, `"github"`, `"jira"`, 1)})
		code, _, _ := runBacklog(t, "get", "A-1", "--project", project, "--config", config)
		if reqs := requests(t, adir); code != 2 || len(reqs) != 1 {
			t.Errorf("exit %d requests %+v", code, reqs)
		}
	})

	t.Run("adapter error", func(t *testing.T) {
		t.Parallel()
		project, config, _ := backlogSetup(t, map[string]string{"describe": describeGithub,
			"get": `{"version":1,"op":"get","error":{"kind":"not_found","message":"no such item"}}`})
		code, out, errOut := runBacklog(t, "get", "A-1", "--project", project, "--config", config)
		if code != 1 || out != "" || !strings.Contains(errOut, "no such item") {
			t.Errorf("exit %d out %q err %q", code, out, errOut)
		}
	})

	t.Run("refusal runs no adapter", func(t *testing.T) {
		t.Parallel()
		project, _, adir := backlogSetup(t, nil)
		code, _, _ := runBacklog(t, "get", "A-1", "--project", project, "--config", filepath.Join(t.TempDir(), "none.yaml"))
		if code != 2 || len(requests(t, adir)) != 0 {
			t.Errorf("exit %d", code)
		}
	})

	t.Run("wrong argument count", func(t *testing.T) {
		t.Parallel()
		code, _, _ := runBacklog(t, "get")
		if code != 2 {
			t.Errorf("exit %d", code)
		}
	})
}

const describeCan = `{"version":1,"op":"describe","tracker":"github","versions":[1],"fields":["blocked_by","type"],"can":{"comment":true,"edit":true,"state":true,"add":true,"delete":true},"public":"unknown"}`

func addAnswers() map[string]string {
	return map[string]string{"describe": describeCan, "add": `{"version":1,"op":"add","item":` + item("A-9", "open", "new") + `}`,
		"update": `{"version":1,"op":"update"}`}
}

func TestBacklogAdd(t *testing.T) {
	t.Parallel()

	t.Run("sends describe then add", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, addAnswers())
		code, out, errOut := runBacklog(t, "add", "--title", "new thing", "--project", project, "--config", config)
		if code != 0 || out != "A-9\n" {
			t.Fatalf("exit %d out %q err %q", code, out, errOut)
		}
		reqs := requests(t, adir)
		if len(reqs) != 2 || reqs[0].Op != gungnir.TrackerOpDescribe || reqs[1].Op != gungnir.TrackerOpAdd {
			t.Fatalf("requests %+v", reqs)
		}
		a := reqs[1]
		if a.Title != "new thing" || a.State != "open" || a.Body == nil || *a.Body != "" || !strings.HasPrefix(a.ID, "ygg-") || len(a.ID) != 20 {
			t.Errorf("add %+v", a)
		}
	})

	t.Run("two adds, two ids", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, addAnswers())
		for range 2 {
			if code, _, e := runBacklog(t, "add", "--title", "x", "--project", project, "--config", config); code != 0 {
				t.Fatal(e)
			}
		}
		reqs := requests(t, adir)
		if len(reqs) != 4 || reqs[1].ID == reqs[3].ID {
			t.Errorf("requests %+v", reqs)
		}
	})

	t.Run("body file", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, addAnswers())
		bf := filepath.Join(t.TempDir(), "body.md")
		if err := os.WriteFile(bf, []byte("from file"), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, _, e := runBacklog(t, "add", "--title", "x", "--body-file", bf, "--project", project, "--config", config); code != 0 {
			t.Fatal(e)
		}
		if b := requests(t, adir)[1].Body; b == nil || *b != "from file" {
			t.Errorf("body %v", b)
		}
	})

	t.Run("body from stdin", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, addAnswers())
		var o, e bytes.Buffer
		c := &command{ctx: context.Background(), in: strings.NewReader("piped"), out: &o, err: &e,
			environ: func() []string { return []string{"PATH=" + os.Getenv("PATH"), "MY_TOKEN=fake-token-123"} }}
		if code := c.backlogGroup([]string{"add", "--title", "x", "--body-file", "-", "--project", project, "--config", config}); code != 0 {
			t.Fatal(e.String())
		}
		if b := requests(t, adir)[1].Body; b == nil || *b != "piped" {
			t.Errorf("body %v", b)
		}
	})

	for name, args := range map[string][]string{
		"no title":    {"add"},
		"empty title": {"add", "--title", "  "},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			project, config, adir := backlogSetup(t, addAnswers())
			code, _, _ := runBacklog(t, append(args, "--project", project, "--config", config)...)
			if code != 2 || len(requests(t, adir)) != 0 {
				t.Errorf("exit %d", code)
			}
		})
	}

	t.Run("unreadable body file", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, addAnswers())
		missing := filepath.Join(t.TempDir(), "nope.md")
		code, _, errOut := runBacklog(t, "add", "--title", "x", "--body-file", missing, "--project", project, "--config", config)
		if code != 2 || !strings.Contains(errOut, missing) || len(requests(t, adir)) != 0 {
			t.Errorf("exit %d err %q", code, errOut)
		}
	})

	t.Run("no triage state", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, addAnswers())
		u := strings.Replace(backlogUmbrella, "triage: [open]\n", "", 1)
		if err := os.WriteFile(filepath.Join(project, "umbrella.yaml"), []byte(u), 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, _ := runBacklog(t, "add", "--title", "x", "--project", project, "--config", config)
		for _, r := range requests(t, adir) {
			if r.Op == gungnir.TrackerOpAdd {
				t.Error("add sent")
			}
		}
		if code != 2 {
			t.Errorf("exit %d", code)
		}
	})

	t.Run("cannot add", func(t *testing.T) {
		t.Parallel()
		for _, can := range []string{``, `,"can":{"add":false}`} {
			a := addAnswers()
			a["describe"] = describeWith(can)
			project, config, adir := backlogSetup(t, a)
			code, _, errOut := runBacklog(t, "add", "--title", "x", "--project", project, "--config", config)
			reqs := requests(t, adir)
			if code != 2 || len(reqs) != 1 || !strings.Contains(errOut, "the adapter cannot add (describe says can.add is false)") {
				t.Errorf("exit %d err %q reqs %d", code, errOut, len(reqs))
			}
		}
	})

	t.Run("answer without item", func(t *testing.T) {
		t.Parallel()
		a := addAnswers()
		a["add"] = `{"version":1,"op":"add"}`
		project, config, _ := backlogSetup(t, a)
		code, out, _ := runBacklog(t, "add", "--title", "x", "--project", project, "--config", config)
		if code != 1 || out != "" {
			t.Errorf("exit %d out %q", code, out)
		}
	})
}

func TestBacklogUpdate(t *testing.T) {
	t.Parallel()

	t.Run("stage sends first state, no expected", func(t *testing.T) {
		t.Parallel()
		for _, moves := range []string{"", "moves: false\n"} {
			project, config, adir := backlogSetup(t, addAnswers())
			u := strings.Replace(backlogUmbrella, "tracker:\n", "tracker:\n  "+moves, 1)
			if moves == "" {
				u = backlogUmbrella
			}
			if err := os.WriteFile(filepath.Join(project, "umbrella.yaml"), []byte(u), 0o600); err != nil {
				t.Fatal(err)
			}
			code, out, errOut := runBacklog(t, "update", "A-1", "--stage", "ready", "--project", project, "--config", config)
			if code != 0 || out != "updated A-1\n" {
				t.Fatalf("exit %d out %q err %q", code, out, errOut)
			}
			reqs := requests(t, adir)
			if len(reqs) != 2 || reqs[1].Op != gungnir.TrackerOpUpdate || reqs[1].Key != "A-1" || reqs[1].State != "todo" || reqs[1].Expected != "" || reqs[1].Title != "" || reqs[1].Body != nil || reqs[1].Comment != "" {
				t.Errorf("requests %+v", reqs)
			}
			b, _ := os.ReadFile(filepath.Join(adir, "req-2.json"))
			if strings.Contains(string(b), "expected") {
				t.Errorf("request %s", b)
			}
		}
	})

	t.Run("state as given", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, addAnswers())
		if code, _, e := runBacklog(t, "update", "A-1", "--state", "Whatever", "--project", project, "--config", config); code != 0 {
			t.Fatal(e)
		}
		if r := requests(t, adir)[1]; r.State != "Whatever" {
			t.Errorf("%+v", r)
		}
	})

	t.Run("title, body and comment", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, addAnswers())
		bf := filepath.Join(t.TempDir(), "b.md")
		if err := os.WriteFile(bf, []byte("nb"), 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, e := runBacklog(t, "update", "A-1", "--title", "nt", "--body-file", bf, "--comment", "hello", "--project", project, "--config", config)
		if code != 0 {
			t.Fatal(e)
		}
		r := requests(t, adir)[1]
		if r.Title != "nt" || r.Body == nil || *r.Body != "nb" || r.Comment != "hello" || !strings.HasPrefix(r.ID, "ygg-") || r.State != "" {
			t.Errorf("%+v", r)
		}
	})

	t.Run("refusals run no adapter", func(t *testing.T) {
		t.Parallel()
		for name, args := range map[string][]string{
			"both":          {"--state", "a", "--stage", "ready"},
			"nothing":       {},
			"unknown stage": {"--stage", "bogus"},
			"missing body":  {"--body-file", "/nonexistent/body"},
			"empty title":   {"--title", ""},
			"blank comment": {"--comment", "  "},
			"empty state":   {"--state", ""},
		} {
			project, config, adir := backlogSetup(t, addAnswers())
			code, _, errOut := runBacklog(t, append([]string{"update", "A-1", "--project", project, "--config", config}, args...)...)
			if code != 2 || len(requests(t, adir)) != 0 {
				t.Errorf("%s: exit %d err %q", name, code, errOut)
			}
		}
	})

	t.Run("stage with no state", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, addAnswers())
		u := strings.Replace(backlogUmbrella, "ready: [todo]\n", "", 1)
		if err := os.WriteFile(filepath.Join(project, "umbrella.yaml"), []byte(u), 0o600); err != nil {
			t.Fatal(err)
		}
		code, _, _ := runBacklog(t, "update", "A-1", "--stage", "ready", "--project", project, "--config", config)
		if code != 2 || len(requests(t, adir)) > 1 {
			t.Errorf("exit %d", code)
		}
	})

	t.Run("abilities", func(t *testing.T) {
		t.Parallel()
		for ability, args := range map[string][]string{
			"comment": {"--comment", "c"},
			"edit":    {"--title", "t"},
			"state":   {"--state", "s"},
		} {
			extra := map[string][][]string{"edit": {{"--title", "t"}, {"--body-file", "-"}}, "state": {{"--state", "s"}, {"--stage", "ready"}}, "comment": {args}}[ability]
			for _, a := range extra {
				for _, can := range []string{``, `,"can":{"comment":true,"edit":true,"state":true,"add":true,"delete":true}`} {
					an := addAnswers()
					an["describe"] = describeWith(can)
					if can != "" {
						// only the asked ability is off
						an["describe"] = strings.Replace(an["describe"], `"`+ability+`":true`, `"`+ability+`":false`, 1)
					}
					project, config, adir := backlogSetup(t, an)
					code, _, errOut := runBacklog(t, append([]string{"update", "A-1", "--project", project, "--config", config}, a...)...)
					want := "the adapter cannot " + ability + " (describe says can." + ability + " is false)"
					if code != 2 || len(requests(t, adir)) != 1 || !strings.Contains(errOut, want) {
						t.Errorf("%s %v: exit %d err %q", ability, a, code, errOut)
					}
				}
			}
		}
	})
}

// termReader is standard input that says it is a terminal.
type termReader struct{ *strings.Reader }

func (termReader) IsTerminal() bool { return true }

func runDelete(t *testing.T, in io.Reader, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	c := &command{ctx: context.Background(), in: in, out: &o, err: &e,
		environ: func() []string {
			return []string{"PATH=" + os.Getenv("PATH"), "MY_TOKEN=fake-token-123"}
		}}
	code = c.backlogGroup(append([]string{"delete"}, args...))
	return code, o.String(), e.String()
}

func deleteAnswers() map[string]string {
	return map[string]string{"describe": describeCan, "delete": `{"version":1,"op":"delete"}`}
}

func TestBacklogDelete(t *testing.T) {
	t.Parallel()

	t.Run("yes asks nothing", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, deleteAnswers())
		code, out, e := runDelete(t, termReader{strings.NewReader("")}, "K-1", "--yes", "--project", project, "--config", config)
		reqs := requests(t, adir)
		if code != 0 || out != "deleted K-1\n" || len(reqs) != 2 || reqs[0].Op != gungnir.TrackerOpDescribe || reqs[1].Op != gungnir.TrackerOpDelete || reqs[1].Key != "K-1" {
			t.Fatalf("exit %d out %q err %q reqs %+v", code, out, e, reqs)
		}
	})

	t.Run("terminal confirms with yes", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, deleteAnswers())
		code, out, e := runDelete(t, termReader{strings.NewReader("yes\n")}, "K-1", "--project", project, "--config", config)
		reqs := requests(t, adir)
		if code != 0 || out != "delete K-1 from the tracker? type yes to confirm: deleted K-1\n" || len(reqs) != 2 || reqs[1].Op != gungnir.TrackerOpDelete {
			t.Fatalf("exit %d out %q err %q reqs %+v", code, out, e, reqs)
		}
	})

	t.Run("terminal without yes deletes nothing", func(t *testing.T) {
		t.Parallel()
		for _, in := range []string{"no\n", "", "yes please\n", "YES\n"} {
			project, config, adir := backlogSetup(t, deleteAnswers())
			code, out, _ := runDelete(t, termReader{strings.NewReader(in)}, "K-1", "--project", project, "--config", config)
			if code != 2 || out != "delete K-1 from the tracker? type yes to confirm: not deleted\n" || len(requests(t, adir)) != 0 {
				t.Errorf("%q: exit %d out %q", in, code, out)
			}
		}
	})

	t.Run("not a terminal", func(t *testing.T) {
		t.Parallel()
		project, config, adir := backlogSetup(t, deleteAnswers())
		code, out, e := runDelete(t, strings.NewReader("yes\n"), "K-1", "--project", project, "--config", config)
		if code != 2 || out != "" || len(requests(t, adir)) != 0 || !strings.Contains(e, "give --yes") {
			t.Fatalf("exit %d out %q err %q", code, out, e)
		}
	})

	t.Run("can.delete false", func(t *testing.T) {
		t.Parallel()
		an := deleteAnswers()
		an["describe"] = strings.Replace(describeCan, `"delete":true`, `"delete":false`, 1)
		project, config, adir := backlogSetup(t, an)
		code, _, e := runDelete(t, strings.NewReader(""), "K-1", "--yes", "--project", project, "--config", config)
		reqs := requests(t, adir)
		if code != 2 || len(reqs) != 1 || !strings.Contains(e, "the adapter cannot delete (describe says can.delete is false)") {
			t.Fatalf("exit %d err %q reqs %+v", code, e, reqs)
		}
	})

	t.Run("unsupported answer", func(t *testing.T) {
		t.Parallel()
		an := deleteAnswers()
		an["delete"] = `{"version":1,"op":"delete","error":{"kind":"unsupported","message":"no rights"}}`
		project, config, adir := backlogSetup(t, an)
		code, out, e := runDelete(t, strings.NewReader(""), "K-1", "--yes", "--project", project, "--config", config)
		if code != 1 || out != "" || len(requests(t, adir)) != 2 || !strings.Contains(e, "the tracker answered unsupported: no rights") {
			t.Fatalf("exit %d out %q err %q", code, out, e)
		}
	})
}

func TestBacklogListLeftOut(t *testing.T) {
	t.Parallel()
	run := func(t *testing.T, list string, extra ...string) (int, string, string) {
		t.Helper()
		project, config, _ := backlogSetup(t, map[string]string{"describe": describeGithub, "list": list})
		args := append([]string{"list", "--project", project, "--config", config}, extra...)
		return runBacklog(t, args...)
	}
	answer := func(leftOut string, items ...string) string {
		return `{"version":1,"op":"list","items":[` + strings.Join(items, ",") + `]` + leftOut + `}`
	}

	t.Run("left_out 3", func(t *testing.T) {
		t.Parallel()
		code, out, errOut := run(t, answer(`,"left_out":3`))
		if code != 0 || out != "" || !strings.Contains(errOut, "the adapter left out 3 items\n") {
			t.Errorf("exit %d out %q err %q", code, out, errOut)
		}
	})

	t.Run("both lines", func(t *testing.T) {
		t.Parallel()
		code, out, errOut := run(t, answer(`,"left_out":2`, item("A-1", "open", "first"), item("A-2", "mystery", "odd")))
		if code != 0 || out != "A-1\ttriage\topen\tfirst\n" {
			t.Errorf("exit %d out %q", code, out)
		}
		for _, want := range []string{"the adapter left out 2 items\n", "left out 1 items whose state the stage map does not name\n"} {
			if !strings.Contains(errOut, want) {
				t.Errorf("stderr %q lacks %q", errOut, want)
			}
		}
	})

	t.Run("json", func(t *testing.T) {
		t.Parallel()
		_, plain, _ := run(t, answer("", item("A-1", "todo", "first")), "--json")
		code, out, errOut := run(t, answer(`,"left_out":3`, item("A-1", "todo", "first")), "--json")
		if code != 0 || out != plain || strings.Contains(out, "left out") || !strings.Contains(errOut, "the adapter left out 3 items") {
			t.Errorf("exit %d out %q plain %q err %q", code, out, plain, errOut)
		}
	})

	for name, extra := range map[string]string{"absent": "", "zero": `,"left_out":0`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			code, _, errOut := run(t, answer(extra, item("A-1", "open", "first")))
			if code != 0 || errOut != "" {
				t.Errorf("exit %d err %q", code, errOut)
			}
		})
	}
}

func TestBacklogMappedStates(t *testing.T) {
	t.Parallel()
	answers := map[string]string{
		"describe": describeCan,
		"list":     listing(item("A-1", "open", "first")),
		"get":      `{"version":1,"op":"get","item":` + item("A-1", "open", "first") + `}`,
		"add":      `{"version":1,"op":"add","item":` + item("A-9", "open", "new") + `}`,
		"update":   `{"version":1,"op":"update"}`,
		"delete":   `{"version":1,"op":"delete"}`,
	}
	project, config, adir := backlogSetup(t, answers)
	um := "owner: acme\nvisibility: private\ntracker:\n  type: github\n  stages:\n    triage: [open]\n    ready: [\"ygg:ready\"]\n    done: [closed]\n"
	if err := os.WriteFile(filepath.Join(project, "umbrella.yaml"), []byte(um), 0o600); err != nil {
		t.Fatal(err)
	}
	proj := []string{"--project", project, "--config", config}
	steps := []struct {
		args []string
		out  string
	}{
		{[]string{"list"}, "A-1\ttriage\topen\tfirst\n"},
		{[]string{"get", "A-1"}, ""},
		{[]string{"add", "--title", "new thing"}, "A-9\n"},
		{[]string{"update", "A-1", "--state", "closed"}, "updated A-1\n"},
		{[]string{"delete", "A-1", "--yes"}, "deleted A-1\n"},
	}
	for _, s := range steps {
		code, out, errOut := runBacklog(t, append(append([]string{}, s.args...), proj...)...)
		if code != 0 || errOut != "" || (s.out != "" && out != s.out) {
			t.Fatalf("%v: exit %d out %q err %q", s.args, code, out, errOut)
		}
	}
	reqs := requests(t, adir)
	ops := map[gungnir.TrackerOp]bool{}
	want := []string{"open", "ygg:ready", "closed"}
	for _, r := range reqs {
		ops[r.Op] = true
		if !slices.Equal(r.MappedStates, want) {
			t.Errorf("%s: mapped_states %v", r.Op, r.MappedStates)
		}
	}
	for _, op := range []gungnir.TrackerOp{"describe", "list", "get", "add", "update", "delete"} {
		if !ops[op] {
			t.Errorf("no %s request in %+v", op, reqs)
		}
	}
}

func TestBacklogListTakesTheTokenFromACommand(t *testing.T) {
	t.Parallel()
	project, config, adir := backlogSetup(t, map[string]string{"describe": describeGithub, "list": listing()})
	command, runs := printer(t, "made-up-token-from-command", "")
	body := strings.Replace(read(t, config), "token_env: MY_TOKEN", "token: { command: "+command+" }", 1)
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runBacklog(t, "list", "--project", project, "--config", config)
	if code != ExitDone {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	for _, env := range []string{"env-1", "env-2"} {
		if got := read(t, filepath.Join(adir, env)); !strings.Contains(got, "YGG_TRACKER_TOKEN=made-up-token-from-command\n") {
			t.Errorf("%s: the adapter's environment has no token from the command", env)
		}
	}
	// Two requests to the adapter, one run of the command.
	if got := read(t, runs); got != "run\n" {
		t.Errorf("the command's runs: %q", got)
	}
	if strings.Contains(out+errOut, "made-up-token-from-command") {
		t.Error("the token is in an output stream")
	}
}

const describeBoth = `{"version":1,"op":"describe","tracker":"github","versions":[1,2],"fields":["blocked_by","type"],"can":{"comment":true,"edit":true,"state":true,"add":true,"delete":true},"public":"no"}`

// withSettings gives the tracker entry of config settings.
func withSettings(t *testing.T, config, settings string) {
	t.Helper()
	b, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(b), "    scope: acme/shop\n", "    scope: acme/shop\n    settings: "+settings+"\n", 1)
	if err := os.WriteFile(config, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

// v2 is answer in version 2, with the fields of news.
func v2(answer, news string) string {
	return strings.TrimSuffix(strings.Replace(answer, `"version":1`, `"version":2`, 1), "}") + news + "}"
}

func TestBacklogPrintsTheNewsOfTheCopy(t *testing.T) {
	t.Parallel()
	const notSent = `,"not_sent":"the push failed"`
	const read = notSent + `,"stale":"no agent","as_of":"2026-01-01T00:00:00Z"`
	it := item("A-1", "open", "first")
	answers := map[string]string{
		"list":   listing(it),
		"get":    `{"version":1,"op":"get","item":` + it + `}`,
		"add":    `{"version":1,"op":"add","item":` + it + `}`,
		"update": `{"version":1,"op":"update"}`,
		"delete": `{"version":1,"op":"delete"}`,
	}
	commands := map[string][]string{
		"list":   {"list"},
		"list j": {"list", "--json"},
		"get":    {"get", "A-1"},
		"get j":  {"get", "A-1", "--json"},
		"add":    {"add", "--title", "t"},
		"update": {"update", "A-1", "--title", "t"},
		"delete": {"delete", "A-1", "--yes"},
	}
	run := func(t *testing.T, args []string, news, describe string) (int, string, string, []gungnir.TrackerRequest) {
		t.Helper()
		op := args[0]
		project, config, adir := backlogSetup(t, map[string]string{"describe": describe, op: v2(answers[op], news)})
		withSettings(t, config, "{sync: yes}")
		code, out, errOut := runBacklog(t, append(slices.Clone(args), "--project", project, "--config", config)...)
		return code, out, errOut, requests(t, adir)
	}
	for name, args := range commands {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			isRead := args[0] == "list" || args[0] == "get"
			news := notSent
			if isRead {
				news = read
			}
			quietCode, quietOut, quietErr, _ := run(t, args, "", describeBoth)
			code, out, errOut, reqs := run(t, args, news, describeBoth)
			if quietCode != 0 || quietErr != "" {
				t.Fatalf("without news: exit %d: %s", quietCode, quietErr)
			}
			if code != quietCode || out != quietOut {
				t.Errorf("exit %d, out %q; without news %d, %q", code, out, quietCode, quietOut)
			}
			want := []string{"ygg backlog: warning: a change is not sent to the tracker: the push failed"}
			if isRead {
				want = append(want, "ygg backlog: warning: the tracker's copy is not up to date: no agent",
					"ygg backlog: the answer is from the tracker's copy, last pulled ")
			}
			lines := strings.Split(strings.TrimSpace(errOut), "\n")
			if len(lines) != len(want) {
				t.Fatalf("standard error: %q", errOut)
			}
			for i, w := range want {
				if !strings.HasPrefix(lines[i], w) {
					t.Errorf("line %q, want %q", lines[i], w)
				}
			}
			if last := reqs[len(reqs)-1]; last.Version != 2 || last.Target.Settings["sync"] != "yes" {
				t.Errorf("request %+v", last)
			}

			// An error answer says it too, and keeps its exit code.
			project, config, _ := backlogSetup(t, map[string]string{"describe": describeBoth,
				args[0]: `{"version":2,"op":"` + args[0] + `","error":{"kind":"unreachable","message":"down"}` + notSent + `}`})
			withSettings(t, config, "{sync: yes}")
			code, _, errOut = runBacklog(t, append(slices.Clone(args), "--project", project, "--config", config)...)
			if code != ExitFailed || !strings.Contains(errOut, "the push failed") || !strings.Contains(errOut, "unreachable") {
				t.Errorf("error with news: exit %d: %s", code, errOut)
			}

			// An adapter of version 1 is refused and was asked to describe itself alone.
			code, _, errOut, reqs = run(t, args, "", describeCan)
			if code != ExitRefused || !strings.Contains(errOut, "does not speak version 2 of the tracker protocol, which settings need") {
				t.Errorf("version 1 adapter: exit %d: %s", code, errOut)
			}
			if len(reqs) != 1 || reqs[0].Op != gungnir.TrackerOpDescribe {
				t.Errorf("version 1 adapter was asked %+v", reqs)
			}
		})
	}
}
