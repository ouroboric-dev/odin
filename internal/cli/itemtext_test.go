package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The title as the adapter's JSON writes it, the same as it is, and as a person is shown it: a joiner stays.
const (
	rawTitleJSON = `Add\u0007 \u202elog\u200bin \u001b[31m ‍x`
	rawTitle     = "Add\a \u202elog\u200bin \x1b[31m \u200dx"
	shownTitle   = "Add  login  [31m \u200dx"
)

func TestBacklogShowsItemTextClean(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("y", 600)
	it := `{"ref":"r","key":"K\u001b1","title":"` + rawTitleJSON + `","body":"one\r\ntwo\u001b\u202e\n` + long +
		`","state":"todo","url":"https://tracker.example/\u001bx"}`
	answers := map[string]string{"describe": describeGithub, "list": listing(it), "get": `{"version":1,"op":"get","item":` + it + `}`}

	t.Run("list", func(t *testing.T) {
		t.Parallel()
		project, config, _ := backlogSetup(t, answers)
		code, out, errOut := runBacklog(t, "list", "--project", project, "--config", config)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		if want := "K 1\tready\ttodo\t" + shownTitle + "\n"; out != want {
			t.Errorf("out %q, want %q", out, want)
		}
		_, out, _ = runBacklog(t, "list", "--json", "--project", project, "--config", config)
		var got []map[string]any
		if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 1 || got[0]["title"] != rawTitle {
			t.Errorf("--json does not hold the exact text (%v): %q", err, out)
		}
	})
	t.Run("get", func(t *testing.T) {
		t.Parallel()
		project, config, _ := backlogSetup(t, answers)
		code, out, errOut := runBacklog(t, "get", "K-1", "--project", project, "--config", config)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		want := "key: K 1\ntitle: " + shownTitle + "\nstage: ready\nstate: todo\nurl: https://tracker.example/ x\n\n  one\n  two \n  " + long + "\n"
		if out != want {
			t.Errorf("out %q\nwant %q", out, want)
		}
	})
	t.Run("add", func(t *testing.T) {
		t.Parallel()
		a := addAnswers()
		a["add"] = `{"version":1,"op":"add","item":` + it + `}`
		project, config, _ := backlogSetup(t, a)
		code, out, errOut := runBacklog(t, "add", "--title", "t", "--project", project, "--config", config)
		if code != 0 || out != "K 1\n" {
			t.Errorf("exit %d, out %q, err %q", code, out, errOut)
		}
	})
	t.Run("a state the map does not name", func(t *testing.T) {
		t.Parallel()
		odd := strings.Replace(it, `"state":"todo"`, `"state":"od\u001b\u202ed"`, 1)
		project, config, _ := backlogSetup(t, map[string]string{"describe": describeGithub, "get": `{"version":1,"op":"get","item":` + odd + `}`})
		_, _, errOut := runBacklog(t, "get", "K-1", "--project", project, "--config", config)
		if want := "ygg backlog: the item K 1 is in the state od d, which the stage map does not name\n"; !strings.Contains(errOut, want) {
			t.Errorf("err %q", errOut)
		}
		dir, cfg := itemProject(t, map[string]string{"describe": describeGithub, "get": `{"version":1,"op":"get","item":` + odd + `}`})
		_, _, errOut = runItem(t, "start", "--disposable-clone", "--project", dir, "--config", cfg, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "K-1")
		if want := "item K-1 is in the state od d, which the stage map does not name"; !strings.Contains(errOut, want) {
			t.Errorf("err %q", errOut)
		}
	})
}

func TestRunStartItemTitleIsCleanedWhereItEnters(t *testing.T) {
	t.Parallel()
	const want = "Add  login हिन्दी"
	get := `{"version":1,"op":"get","item":{"ref":"r-B-7","key":"B-7","title":"Add\u0007 \u202elog\u200bin हिन्दी","body":"b\u200b","state":"todo"}}`
	dir, config := itemProject(t, map[string]string{"get": get, "update": updateAns,
		"describe": describeWith(canAll)})
	itemEdit(t, dir, "visibility: private\n", "visibility: public\n") // else the comment does not name the run
	code, out, errOut := runItem(t, "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7")
	if code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	if strings.Contains(out+errOut, "changed since") { // the check at the first stop
		t.Errorf("the item counts as changed:\n%s%s", out, errOut)
	}
	id := runID(t, dir)
	runDir := filepath.Join(dir, ".factory", "runs", id)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(runDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	brief := read("brief.md")
	for _, part := range []string{"# B-7 " + want + "\n", "\nTitle: " + want + "\n", "\nb\u200b\n"} {
		if !strings.Contains(brief, part) {
			t.Errorf("brief.md lacks %q:\n%s", part, brief)
		}
	}
	var st, item map[string]any
	if err := json.Unmarshal([]byte(read("run.json")), &st); err != nil {
		t.Fatal(err)
	}
	if st["title"] != want {
		t.Errorf("run.json title = %q", st["title"])
	}
	if err := json.Unmarshal([]byte(read("item.json")), &item); err != nil {
		t.Fatal(err)
	}
	if item["title"] != "Add\a \u202elog\u200bin हिन्दी" {
		t.Errorf("item.json title = %q, want the exact text", item["title"])
	}
	ups, _ := updates(t, adirOf(t, config))
	if len(ups) == 0 || !strings.Contains(ups[0].Comment, "B-7 "+want) {
		t.Errorf("the comment does not name the run by the title: %+v", ups)
	}
	_, out, errOut = ygg(t, "run", "resume", id, "--project", dir)
	if strings.Contains(out+errOut, "changed since") {
		t.Errorf("the item counts as changed:\n%s%s", out, errOut)
	}
}

func TestBacklogShowsAMappedStateClean(t *testing.T) {
	t.Parallel()
	get := `{"version":1,"op":"get","item":` + item("K-1", `to\u200bdo`, "t") + `}`
	answers := map[string]string{"describe": describeGithub, "get": get, "list": listing(item("K-1", `to\u200bdo`, "t"))}
	project, config, _ := backlogSetup(t, answers)
	um := strings.Replace(backlogUmbrella, "ready: [todo]", `ready: ["to\u200bdo"]`, 1)
	if err := os.WriteFile(filepath.Join(project, "umbrella.yaml"), []byte(um), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"list"}, "K-1\tready\ttodo\tt\n"},
		{[]string{"get", "K-1"}, "\nstate: todo\n"},
	} {
		code, out, errOut := runBacklog(t, append(c.args, "--project", project, "--config", config)...)
		if code != 0 || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, out %q, err %q", c.args[0], code, out, errOut)
		}
	}
}

// The characters a terminal would act on, which the JSON of encoding/json leaves as they are.
const rawInJSON = "\u007f\u0085\u009b\u200e\u202e\u2066\U000e0041"

func TestJSONHoldsNoControlOrFormatCharacterAsItIs(t *testing.T) {
	t.Parallel()
	title := "a" + rawInJSON + "b हिन्दी"
	it := item("B-7", "todo", title)
	answers := map[string]string{"describe": describeGithub, "get": `{"version":1,"op":"get","item":` + it + `}`, "list": listing(it)}
	check := func(what, got string, list bool) {
		t.Helper()
		if i := strings.IndexAny(got, rawInJSON); i >= 0 {
			t.Errorf("%s holds a character as it is: %q", what, got)
		}
		if !strings.Contains(got, `\u009b`) || !strings.Contains(got, `\udb40\udc41`) {
			t.Errorf("%s lacks the escapes: %q", what, got)
		}
		var v any
		if err := json.Unmarshal([]byte(got), &v); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if list {
			v = v.([]any)[0]
		}
		if v.(map[string]any)["title"] != title {
			t.Errorf("%s reads as %q", what, v.(map[string]any)["title"])
		}
	}
	project, config, _ := backlogSetup(t, answers)
	for _, args := range [][]string{{"list"}, {"get", "B-7"}} {
		code, out, errOut := runBacklog(t, append(args, "--json", "--project", project, "--config", config)...)
		if code != 0 {
			t.Fatalf("exit %d: %s", code, errOut)
		}
		check(args[0]+" --json", out, args[0] == "list")
	}
	dir, cfg := itemProject(t, answers)
	if code, out, errOut := runItem(t, "start", "--disposable-clone", "--project", dir, "--config", cfg, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7"); code != ExitStopped {
		t.Fatalf("exit %d:\n%s%s", code, out, errOut)
	}
	b, err := os.ReadFile(filepath.Join(dir, ".factory", "runs", runID(t, dir), "item.json"))
	if err != nil {
		t.Fatal(err)
	}
	check("item.json", string(b), false)
}

func TestRunStartItemTitleWithNothingSeenIsEmpty(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ title, want string }{
		"blanks":          {`  \u3000 \u00a0`, ""},
		"not seen":        {`\u200b \u3164\u2800\u200d\ufe0f\u0301`, ""},
		"blanks around a": {` \u200b Add \u3164 `, "Add"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, config := itemProject(t, map[string]string{"describe": describeGithub, "get": `{"version":1,"op":"get","item":` + item("B-7", "todo", c.title) + `}`})
			code, out, errOut := runItem(t, "start", "--disposable-clone", "--project", dir, "--config", config, "--graph", toyRealm(t), "--mode", "step-by-step", "--item", "B-7")
			if code != ExitStopped {
				t.Fatalf("exit %d:\n%s%s", code, out, errOut)
			}
			st := readState(t, dir, runID(t, dir))
			if got, _ := st["title"].(string); got != c.want {
				t.Errorf("title %q, want %q", got, c.want)
			}
		})
	}
}

func readState(t *testing.T, dir, id string) (st map[string]any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, ".factory", "runs", id, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &st); err != nil {
		t.Fatal(err)
	}
	return st
}
