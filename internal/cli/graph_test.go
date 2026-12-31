package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/graphserve"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/runview/runviewtest"
	"github.com/ouroboric-dev/odin/internal/tree/treetest"
)

// graphConfig writes a factory.yaml for the toy realms, with the graphs section when graphs is true.
func graphConfig(t *testing.T, graphs bool) string {
	t.Helper()
	s := filepath.Join(t.TempDir(), "script.yaml")
	if err := os.WriteFile(s, []byte("steps: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := "roles:\n  planner: { agent: scripted, model: none, options: { script: " + s + " } }\n  implementer: { agent: scripted, model: none, options: { script: " + s + " } }\n" +
		"budget:\n  per_run: { tokens: 1000000, turns: 1000 }\n  per_day: { tokens: 2000000, turns: 2000 }\nrealms:\n  dir: " + realmsDir(t) + "\n"
	if graphs {
		body += "graphs:\n  dir: " + realmsDir(t) + "\n"
	}
	return writeFile(t, "factory.yaml", withJournal(t, body))
}

func TestGraphRefusals(t *testing.T) {
	t.Parallel()
	with, without := graphConfig(t, true), graphConfig(t, false)
	noGraph := filepath.Join(realmsDir(t), "helheim-toy")
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"a port outside the range":     {[]string{"graph", "--config", with, "--port", "70000"}, "--port 70000 is no port"},
		"a negative port":              {[]string{"graph", "--config", with, "--port", "-1"}, "is no port"},
		"a name and no graphs section": {[]string{"graph", "--config", without, "midgard-toy"}, "no graphs section"},
		"a folder whose pack has none": {[]string{"graph", "--config", with, noGraph}, "the pack helheim-toy holds no graph; --graph names a graph pack, such as software in Voluspa"},
		"no argument, no section, no runs": {[]string{"graph", "--config", without, "--project", t.TempDir()},
			"ygg graph needs a graph or a run: name a pack folder, add a graphs section to " + without + ", or start it in a project with runs"},
		"a name the store lacks":     {[]string{"graph", "--config", with, "nowhere"}, "nowhere"},
		"a config that is not there": {[]string{"graph", "--config", filepath.Join(t.TempDir(), "none.yaml")}, "none.yaml"},
		"two arguments":              {[]string{"graph", "--config", with, "a", "b"}, "argument"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		var out, errOut strings.Builder
		code := Main(ctx, c.args, &out, &errOut)
		cancel()
		if code != ExitRefused || !strings.Contains(errOut.String(), c.want) || strings.Contains(out.String(), "127.0.0.1") {
			t.Errorf("%s: exit %d, want %d with %q:\n%s%s", name, code, ExitRefused, c.want, out.String(), errOut.String())
		}
	}
}

// The flags of the runs (watch spec §3.1): --run names a run of --project, and the address then opens on it. With no
// argument and no graphs section, a project with runs is served.
func TestGraphRuns(t *testing.T) {
	t.Parallel()
	gate := runviewtest.Gate(t)
	without := graphConfig(t, false)
	empty := t.TempDir()
	// A file where the run's folder, or the runs folder, should be is no run (spec §3.1 says the folder).
	fileRun, fileRuns := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(fileRun, ".factory", "runs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fileRun, ".factory", "runs", gate.ID), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(fileRuns, ".factory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fileRuns, ".factory", "runs"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"a value that is not a run id": {[]string{"graph", "--config", without, "--project", gate.Project, "--run", "42"}, `"42" is not a run id`},
		"a run that is not there": {[]string{"graph", "--config", without, "--project", gate.Project, "--run", "20261209-000000-000000"},
			"no run 20261209-000000-000000 in " + gate.Project},
		"a run of another project": {[]string{"graph", "--config", without, "--project", empty, "--run", gate.ID}, "no run " + gate.ID + " in " + empty},
		"no argument, no section, a project with no runs": {[]string{"graph", "--config", without, "--project", empty},
			"ygg graph needs a graph or a run: name a pack folder, add a graphs section to " + without + ", or start it in a project with runs"},
		"a run that is a file": {[]string{"graph", "--config", without, "--project", fileRun, "--run", gate.ID}, "no run " + gate.ID + " in " + fileRun},
		"no argument, no section, runs that are a file": {[]string{"graph", "--config", without, "--project", fileRuns},
			"ygg graph needs a graph or a run: name a pack folder, add a graphs section to " + without + ", or start it in a project with runs"},
	} {
		code, out, errOut := ygg(t, c.args...)
		if code != ExitRefused || errOut != "ygg: "+c.want+"\n" || strings.Contains(out, "127.0.0.1") {
			t.Errorf("%s: exit %d, want %d with %q:\n%s%s", name, code, ExitRefused, c.want, out, errOut)
		}
	}

	// A symbolic link passes the command, at the run's folder and at the runs folder: the server refuses it, as it
	// refuses a link at any part of a run's path.
	linked := t.TempDir()
	if err := os.MkdirAll(filepath.Join(linked, ".factory"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(gate.Project, ".factory", "runs"), filepath.Join(linked, ".factory", "runs")); err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"a run folder behind a link":   {"graph", "--config", without, "--project", linked, "--run", gate.ID},
		"a runs folder that is a link": {"graph", "--config", without, "--project", linked},
	} {
		address, stop := graphServing(t, args...)
		res, err := http.Get(address + "api/runs")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("%s: the runs = %d, want 422", name, res.StatusCode)
		}
		if code, printed := stop(); code != ExitDone {
			t.Errorf("%s: exit %d:\n%s", name, code, printed)
		}
	}

	// The project is made absolute: a relative --project names the same runs.
	rel, err := filepath.Rel(mustGetwd(t), gate.Project)
	if err != nil {
		t.Fatal(err)
	}
	for name, args := range map[string][]string{
		"--run":                     {"graph", "--config", without, "--project", rel, "--run", gate.ID},
		"no argument, with runs":    {"graph", "--config", without, "--project", gate.Project},
		"--run with a pack by path": {"graph", "--config", without, "--project", gate.Project, "--run", gate.ID, filepath.Join(realmsDir(t), "midgard-toy")},
	} {
		address, stop := graphServing(t, args...)
		res, err := http.Get(address + "api/runs")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		list, err := schema.Decode[schema.RunList](schema.ContractRunList, body)
		if res.StatusCode != http.StatusOK || err != nil || list.Project != gate.Project || len(list.Runs) != 1 || list.Runs[0].ID != gate.ID {
			t.Errorf("%s: the runs = %d, %v: %s", name, res.StatusCode, err, body)
		}
		res, err = http.Get(address + "api/run?id=" + gate.ID)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s: the run = %d", name, res.StatusCode)
		}
		code, printed := stop()
		line := regexp.MustCompile(`(?m)^  (http://127\.0\.0\.1:[0-9]+/g/[0-9a-f]+/\S*)$`).FindStringSubmatch(printed)
		want := address
		if slices.Contains(args, "--run") {
			want += "#run=" + gate.ID
		}
		if code != ExitDone || line == nil || line[1] != want {
			t.Errorf("%s: exit %d, want the address %s; printed:\n%s", name, code, want, printed)
		}
	}
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}

// The refusal of a pack with no graph has the words of ygg run.
func TestGraphRefusesAPackWithNoGraphAsRunDoes(t *testing.T) {
	t.Parallel()
	config := graphConfig(t, true)
	noGraph := filepath.Join(realmsDir(t), "helheim-toy")
	code, _, runErr := ygg(t, "run", "--disposable-clone", "--project", treetest.Project(t), "--config", config, "--graph", noGraph, "--brief", writeFile(t, "brief.md", "x\n"))
	if code != ExitRefused {
		t.Fatalf("run: exit %d: %s", code, runErr)
	}
	code, _, graphErr := ygg(t, "graph", "--config", config, noGraph)
	if code != ExitRefused || graphErr != runErr {
		t.Errorf("ygg graph refused with %q (exit %d); ygg run with %q", graphErr, code, runErr)
	}
}

// graphServing runs ygg graph with args until the test ends the command, and gives the address it printed.
func graphServing(t *testing.T, args ...string) (address string, stop func() (int, string)) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	read, write := io.Pipe()
	var errOut strings.Builder
	exit := make(chan int, 1)
	go func() {
		code := Main(ctx, args, write, &errOut)
		write.Close()
		exit <- code
	}()
	lines := make(chan string, 1)
	var printed strings.Builder
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(read)
		for sc.Scan() {
			printed.WriteString(sc.Text() + "\n")
			if m := regexp.MustCompile(`http://127\.0\.0\.1:[0-9]+/g/[0-9a-f]+/`).FindString(sc.Text()); m != "" {
				lines <- m
			}
		}
	}()
	select {
	case address = <-lines:
	case <-time.After(30 * time.Second):
		t.Fatal("ygg graph printed no address")
	}
	if address == "" {
		t.Fatalf("ygg graph: exit %d: %s", <-exit, errOut.String())
	}
	return address, func() (int, string) {
		cancel()
		select {
		case code := <-exit:
			// The writer is closed before the code is sent: the scanner ends, and lines closes, once it has read
			// everything. Only then is printed read.
			for range lines {
			}
			return code, printed.String() + errOut.String()
		case <-time.After(30 * time.Second):
			t.Fatal("ygg graph did not stop")
			return 0, ""
		}
	}
}

func TestGraphServes(t *testing.T) {
	t.Parallel()
	config := graphConfig(t, true)
	for name, args := range map[string][]string{
		"a pack folder": {"graph", "--config", config, filepath.Join(realmsDir(t), "midgard-toy")},
		"a name":        {"graph", "--config", config, "midgard-toy"},
		"no argument":   {"graph", "--config", config},
	} {
		address, stop := graphServing(t, args...)
		res, err := http.Get(address)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s: GET %s = %d", name, address, res.StatusCode)
		}
		res, err = http.Get(address + "api/store")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s: the store = %d", name, res.StatusCode)
		}
		code, printed := stop()
		if code != ExitDone || !strings.Contains(printed, "this machine only") || !strings.Contains(printed, "give it to nobody") {
			t.Errorf("%s: exit %d, printed:\n%s", name, code, printed)
		}
	}
}

// graphsDir builds one graphs.dir with every kind of entry.
func graphsDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	copyPack := func(as string) string {
		p := filepath.Join(dir, as)
		if err := os.CopyFS(p, os.DirFS(filepath.Join(realmsDir(t), "midgard-toy"))); err != nil {
			t.Fatal(err)
		}
		if as != "renamed-pack" { // that one keeps the name midgard-toy
			b, err := os.ReadFile(filepath.Join(p, "pack.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(p, "pack.yaml"), []byte(strings.Replace(string(b), "name: midgard-toy", "name: "+as, 1)), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}
	rewrite := func(p, name, text string) {
		if err := os.WriteFile(filepath.Join(p, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	copyPack("good-pack")
	rewrite(copyPack("broken-pack"), "pack.yaml", "name: [not, a, name\n")
	copyPack("renamed-pack") // its pack.yaml says midgard-toy
	nograph := copyPack("no-graph-pack")
	rewrite(nograph, "pack.yaml", "name: no-graph-pack\nversion: 0.1.0\n")
	if err := os.MkdirAll(filepath.Join(dir, "no-pack-yaml"), 0o755); err != nil {
		t.Fatal(err)
	}
	rewrite(dir, "a-plain-file", "text\n")
	return dir
}

// ygg doctor and the graph editor's store each hold the rule "which folder of graphs.dir is a graph pack, and what
// is wrong with it". They must agree. The one difference: with realms.dir another folder, a pack with no graph is an
// error for doctor, and the store leaves it out (spec §3.3).
func TestTheStoreListsWhatDoctorChecks(t *testing.T) {
	t.Parallel()
	dir := graphsDir(t)
	target := filepath.Join(t.TempDir(), "linked")
	if err := os.CopyFS(target, os.DirFS(filepath.Join(realmsDir(t), "midgard-toy"))); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "a-link")); err != nil {
		t.Fatal(err)
	}
	cfg := graphConfig(t, false)
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	f, err := schema.ParseFactory(cfg, data, adapters.All)
	if err != nil {
		t.Fatal(err)
	}
	f.Graphs = &schema.Graphs{Dir: dir}

	good := map[string]bool{}
	problems := map[string]string{}
	checkGraphs("factory.yaml", f, nil, "", func(level, what, msg string) {
		switch {
		case level == "OK":
			for _, p := range strings.Split(msg[strings.LastIndex(msg, "(")+1:len(msg)-1], ", ") {
				good[strings.Fields(p)[0]] = true
			}
		case level == "ERROR":
			// doctor's text for a folder is "NAME: TEXT", or, for a pack of another name, TEXT alone, which starts with the
			// folder's path.
			name, text, ok := strings.Cut(msg, ": ")
			if !ok || strings.Contains(name, "/") {
				name, text = filepath.Base(strings.Fields(msg)[0]), msg
			}
			problems[name] = text
		}
	})
	store, err := graphserve.Store(f)
	if err != nil {
		t.Fatal(err)
	}
	storeGood := map[string]bool{}
	storeBad := map[string]string{}
	for _, p := range store.Packs {
		if p.Error == "" {
			storeGood[p.Name] = true
		} else {
			storeBad[p.Name] = p.Error
		}
	}
	// What each entry kind of the folder must come to, by name: a good pack; a problem whose text holds these words; or
	// left out by both (not a pack, or, with realms.dir another folder, a pack with no graph in the store).
	for name, want := range map[string]string{
		"good-pack":     "good",
		"broken-pack":   "problem:pack.yaml",
		"renamed-pack":  "problem:holds the graph midgard-toy",
		"a-link":        "problem:is a symlink",
		"no-graph-pack": "doctor:the pack holds no graph",
		"no-pack-yaml":  "out",
		"a-plain-file":  "out",
	} {
		kind, words, _ := strings.Cut(want, ":")
		_, doctorBad := problems[name]
		_, storeIsBad := storeBad[name]
		switch kind {
		case "good":
			if !good[name] || !storeGood[name] || doctorBad || storeIsBad {
				t.Errorf("%s: want good in both", name)
			}
		case "problem":
			if good[name] || storeGood[name] || !strings.Contains(problems[name], words) || !strings.Contains(storeBad[name], words) {
				t.Errorf("%s: want a problem with %q in both: doctor %q, store %q", name, words, problems[name], storeBad[name])
			}
		case "doctor": // doctor's error; the store leaves it out
			if !strings.Contains(problems[name], words) || storeGood[name] || storeIsBad {
				t.Errorf("%s: want doctor's error %q and nothing in the store", name, words)
			}
		case "out":
			if good[name] || storeGood[name] || doctorBad || storeIsBad {
				t.Errorf("%s: want it left out by both", name)
			}
		}
	}
	if len(good) == 0 || len(storeGood) != len(good) {
		t.Errorf("good packs: doctor %v, store %v", good, storeGood)
	}
	for n := range good {
		if !storeGood[n] {
			t.Errorf("doctor takes %s as good, the store does not", n)
		}
	}
	if len(problems) == 0 {
		t.Fatal("doctor found nothing wrong: the test's folder is not broken")
	}
	for n, text := range problems {
		if n == "no-graph-pack" {
			if _, ok := storeBad[n]; ok || storeGood[n] {
				t.Errorf("the store lists the pack with no graph, which the spec leaves out")
			}
			continue
		}
		if storeBad[n] == "" {
			t.Errorf("doctor reports %s: %s; the store has no error for it", n, text)
		} else if storeBad[n] != text {
			t.Errorf("%s: doctor says %q, the store says %q", n, text, storeBad[n])
		}
	}
	for n := range storeBad {
		if _, ok := problems[n]; !ok {
			t.Errorf("the store has an error for %s that doctor does not report: %s", n, storeBad[n])
		}
	}
	t.Logf("good %v; problems %v", good, problems)
}

// gitPackStore makes a repo in a temporary folder with graphs/midgard-toy committed in it, and a factory.yaml whose
// graphs.dir is the repo's graphs folder. It gives the config, graphs.dir and the pack's folder.
func gitPackStore(t *testing.T) (config, graphs, pack string) {
	t.Helper()
	repo := t.TempDir()
	graphs = filepath.Join(repo, "graphs")
	pack = filepath.Join(graphs, "midgard-toy")
	if err := os.CopyFS(pack, os.DirFS(filepath.Join(realmsDir(t), "midgard-toy"))); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "--", "graphs"}, {"commit", "-q", "-m", "pack"}} {
		if _, err := git.Run(context.Background(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	s := filepath.Join(t.TempDir(), "script.yaml")
	if err := os.WriteFile(s, []byte("steps: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	body := "roles:\n  planner: { agent: scripted, model: none, options: { script: " + s + " } }\n  implementer: { agent: scripted, model: none, options: { script: " + s + " } }\n" +
		"budget:\n  per_run: { tokens: 1000000, turns: 1000 }\n  per_day: { tokens: 2000000, turns: 2000 }\n" +
		"realms:\n  dir: " + realmsDir(t) + "\ngraphs:\n  dir: " + graphs + "\n"
	return writeFile(t, "factory.yaml", withJournal(t, body)), graphs, pack
}

// openView asks a running command for the view of the pack it was named with.
func openView(t *testing.T, address string) *schema.GraphView {
	t.Helper()
	res, err := http.Get(address + "api/view?pack=@open")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("api/view?pack=@open = %d: %s", res.StatusCode, body)
	}
	var v schema.GraphView
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

// Spec §3.5: the page shows a pack a run would refuse, and the machine part says so. The command must not refuse it
// first: a change that is not committed, named by folder and by name.
func TestGraphServesAPackWithAChangeNotCommitted(t *testing.T) {
	t.Parallel()
	config, _, pack := gitPackStore(t)
	p := filepath.Join(pack, "prompts", "design.md")
	text, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append([]byte("A line nobody committed.\n\n"), text...), 0o644); err != nil {
		t.Fatal(err)
	}
	_, loadErr := realm.Load(pack)
	if loadErr == nil {
		t.Fatal("realm.Load accepts the changed pack; the test needs it refused")
	}
	for name, ref := range map[string]string{"a folder": pack, "a name": "midgard-toy"} {
		address, stop := graphServing(t, "graph", "--config", config, ref)
		v := openView(t, address)
		if !v.Verdict.Contract.OK || v.Verdict.Machine == nil || v.Verdict.Machine.OK || v.Verdict.Machine.Refusal != loadErr.Error() {
			t.Errorf("%s: verdict = %+v, machine %+v; want contract ok and the refusal %q", name, v.Verdict, v.Verdict.Machine, loadErr)
		}
		if code, printed := stop(); code != ExitDone {
			t.Errorf("%s: exit %d: %s", name, code, printed)
		}
	}
}

// A pack folder in a repo with nothing committed is shown too.
func TestGraphServesAPackNothingOfWhichIsCommitted(t *testing.T) {
	t.Parallel()
	config, _, _ := gitPackStore(t)
	repo := t.TempDir()
	pack := filepath.Join(repo, "midgard-toy")
	if err := os.CopyFS(pack, os.DirFS(filepath.Join(realmsDir(t), "midgard-toy"))); err != nil {
		t.Fatal(err)
	}
	if _, err := git.Run(context.Background(), repo, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	_, loadErr := realm.Load(pack)
	if loadErr == nil {
		t.Fatal("realm.Load accepts a pack with nothing committed; the test needs it refused")
	}
	address, stop := graphServing(t, "graph", "--config", config, pack)
	v := openView(t, address)
	if !v.Verdict.Contract.OK || v.Verdict.Machine == nil || v.Verdict.Machine.OK || v.Verdict.Machine.Refusal != loadErr.Error() {
		t.Errorf("verdict = %+v, machine %+v; want contract ok and the refusal %q", v.Verdict, v.Verdict.Machine, loadErr)
	}
	if code, printed := stop(); code != ExitDone {
		t.Errorf("exit %d: %s", code, printed)
	}
}

// Ruling 22: an entry of graphs.dir that is a link is never opened by name. The server would answer for it, so the
// command refuses and serves nothing.
func TestGraphRefusesALinkedEntryOfGraphsDirByName(t *testing.T) {
	t.Parallel()
	config, graphs, pack := gitPackStore(t)
	// The link's target is a pack of the same name as the entry, so the store finds it and only the check of the
	// entry itself can refuse.
	target := filepath.Join(t.TempDir(), "stored")
	if err := os.CopyFS(target, os.DirFS(pack)); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(target, "pack.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	renamed := strings.Replace(string(b), "name: midgard-toy", "name: shared-pack", 1)
	if renamed == string(b) {
		t.Fatal("pack.yaml has no name to change")
	}
	if err := os.WriteFile(filepath.Join(target, "pack.yaml"), []byte(renamed), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(graphs, "shared-pack")); err != nil {
		t.Fatal(err)
	}
	// Without the refusal the command would serve until it is stopped: a short deadline turns that into a failure.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var outBuf, errBuf strings.Builder
	code := Main(ctx, []string{"graph", "--config", config, "shared-pack"}, &outBuf, &errBuf)
	out, errOut := outBuf.String(), errBuf.String()
	if code != ExitRefused || !strings.Contains(errOut, "is a symlink") || strings.Contains(out, "http://") {
		t.Errorf("exit %d, out %q, err %q; want ExitRefused, \"is a symlink\" and no address", code, out, errOut)
	}
}

// A folder named by path may be a link: the operator chose it, and the machine part says a run refuses it.
func TestGraphServesALinkedFolderNamedByPath(t *testing.T) {
	t.Parallel()
	config, _, pack := gitPackStore(t)
	link := filepath.Join(t.TempDir(), "linked-pack")
	if err := os.Symlink(pack, link); err != nil {
		t.Fatal(err)
	}
	address, stop := graphServing(t, "graph", "--config", config, link)
	v := openView(t, address)
	if !v.Verdict.Contract.OK || v.Verdict.Machine == nil || v.Verdict.Machine.OK {
		t.Errorf("verdict = %+v, machine %+v; want contract ok and machine refused", v.Verdict, v.Verdict.Machine)
	}
	if code, printed := stop(); code != ExitDone {
		t.Errorf("exit %d: %s", code, printed)
	}
}
