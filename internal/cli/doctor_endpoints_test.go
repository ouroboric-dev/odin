package cli

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gleipnir "github.com/ouroboric-dev/gleipnir/gateway"
)

// endpointLines are the lines of doctor's output about the endpoints, less those about where a credential comes from.
func endpointLines(out string) []string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if _, what, _ := strings.Cut(l, " "); strings.HasPrefix(strings.TrimSpace(what), "endpoints.") && !strings.Contains(what, ".credential: from ") {
			lines = append(lines, l)
		}
	}
	return lines
}

// closedAt is a server that wants a credential for its list.
func closedAt(t *testing.T) string {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(s.Close)
	return s.URL + "/v1"
}

func TestDoctorWarnsOfAnEndpoint(t *testing.T) {
	t.Parallel()
	command, mark := marking(t)
	home := listAt(t, `{"data": [{"id": "a", "meta": {"n_ctx": 4096}}, {"id": "b", "context_length": 8192}, {"id": "c", "context_length": 8192}, {"id": "d"}]}`)
	closed := closedAt(t)
	gone := listAt(t, "<html>")
	elsewhere := listOn(t, "127.0.0.2", `{"data": [{"id": "a", "meta": {"n_ctx": 8192}}]}`)
	model := func(name, more string) string { return name + ": { context: 8192, output: 1024" + more + " }" }
	path := func(model string) string {
		return "WARN  endpoints.home.models." + model + ".as: it looks like the path of a file, which the ledger and the views of a run then show: " +
			"give the model a name of its own at the server (--alias of llama-server, --served-model-name of vLLM), and write that"
	}
	folders := func(model string) string {
		return "OK    endpoints.home.models." + model + ".as: it has the form of a file's path, so a redacted report hides it. If it is the server's own name for the model, nothing is to be done. " +
			"If it is a path: give the model a name of its own at the server (--alias of llama-server, --served-model-name of vLLM), and write that"
	}
	for _, c := range []struct {
		name, entry string
		want        []string
	}{
		{"as it is", "home: { url: '" + home + "', paid: false, models: { " + strings.Replace(model("a", ""), "8192", "4096", 1) + " } }",
			[]string{"OK    endpoints.home: its list has the models of its entry (1)"}},
		{"no models yet", "home: { url: '" + home + "', paid: false }",
			[]string{"OK    endpoints.home: it answers, and its entry has no models: ygg endpoint models home --config CONFIG prints them"}},
		{"the context", "home: { url: '" + home + "', paid: false, models: { " + strings.Join([]string{model("a", ""), model("b", ""), strings.Replace(model("c", ""), "8192", "9000", 1), model("d", ""), model("e", "")}, ", ") + " } }",
			[]string{
				"WARN  endpoints.home.models.a: its context is 8192, and the server runs with 4096: write that, or start the server with more",
				"SKIP  endpoints.home.models.b: its context is not checked: the list does not say what the server runs with",
				"WARN  endpoints.home.models.c: its context is 9000, and the list has 8192, for what the server runs with or for the most that the weights allow",
				"SKIP  endpoints.home.models.d: its context is not checked: the list does not say what the server runs with",
				"WARN  endpoints.home.models.e: the list of the endpoint does not have it, so nothing of it is checked: its as must be the name in the list, which ygg endpoint models home --config CONFIG prints",
				"OK    endpoints.home: its list has 4 of the 5 models of its entry",
			}},
		{"no list", "home: { url: '" + gone + "', paid: false, models: { " + model("a", "") + " } }",
			[]string{"WARN  endpoints.home: its models are not checked: its answer is no list of models: is its url that of a server which speaks openai?"}},
		{"a name that leads here", "home: { url: '" + elsewhere + "', paid: false, models: { " + model("a", "") + " } }",
			[]string{
				"WARN  endpoints.home: a run refuses its url, which leads to this machine by another name: write localhost or 127.0.0.1 as its host",
				"OK    endpoints.home: its list has the models of its entry (1)",
			}},
		{"names that are paths", "home: { url: '" + gone + "', paid: false, models: { " + strings.Join([]string{model("a", ", as: /srv/made-up/a.gguf"), model("b", ", as: weights/b.GGUF"),
			model("c", `, as: 'C:\\made-up\\c'`), model("d", ", as: ./d"), model("e", ", as: made-up/e"), model("f", ", as: f.gguf"), model("g", ", as: ~/g"),
			model("i", ", as: 'C:/made-up/i'"), model("j", ", as: models/made-up/j-safetensors"),
			model("k", ", as: '@cf/made-up/k'"), model("l", ", as: models/made-up/l.gguf:latest")}, ", ") + " } }",
			[]string{path("a"), path("b"), path("c"), path("d"), path("g"), path("i"), folders("j"), folders("k"), path("l"),
				"WARN  endpoints.home: its models are not checked: its answer is no list of models: is its url that of a server which speaks openai?"}},
		{"a name of openrouter's that looks like one", "openrouter: { models: { " + model("a", ", as: made-up/a.gguf, price: { input: 1, output: 2 }") + " } }",
			[]string{"WARN  endpoints.openrouter.models.a: the list of the endpoint does not have it, so nothing of it is checked: its as must be the name in the list, which ygg endpoint models openrouter --config CONFIG prints"}},
		{"claude", "claude: {}",
			[]string{"SKIP  endpoints.claude: its models are not checked: it gives its list only with a credential, and ygg sends none for a list"}},
		{"one that wants a credential, and has none", "home: { url: '" + closed + "', paid: false }",
			[]string{"WARN  endpoints.home: its models are not checked: it gives its list only with a credential, and ygg sends none for a list. Its entry names no credential, so it would most likely refuse the sessions of a run too"}},
		{"one that wants a credential, and has one", "home: { url: '" + closed + "', paid: false, credential: { command: [" + command + "] } }",
			[]string{"SKIP  endpoints.home: its models are not checked: it gives its list only with a credential, and ygg sends none for a list"}},
		{"a credential for a paid server elsewhere", "far: { url: 'https://models.example/v1', paid: true, credential: { command: [" + command + "] } }",
			[]string{"WARN  endpoints.far: its models are not checked: made up: a test asks no server but its own"}},
		{"openrouter's prices", "openrouter: { models: { " +
			model("w", ", as: made-up/model, price: { input: 1, output: 2, cache_write: 3 }") + ", " + model("z", ", as: openrouter/auto, price: { input: 1, output: 2 }") + ", " +
			model("r", ", as: made-up/model, price: { input: 1.0000000001, output: 2 }") + " } }",
			[]string{
				"WARN  endpoints.openrouter.models.z.as: lets the endpoint pick the model, so the run would not know which one answers: name the model itself. A run that takes the model there is refused",
				"WARN  endpoints.openrouter.models.w: its price differs from the public list, so its cost and the caps would be wrong (dollars for a million tokens): cache_write is 3, and 1 in the list",
				"SKIP  endpoints.openrouter.models.z: its price is not checked: the public list has none above 0",
				"OK    endpoints.openrouter: its list has the models of its entry (3)",
			}},
		{"openrouter", "openrouter: { models: { " +
			model("a", ", as: made-up/model, price: { input: 1, output: 2 }") + ", " + model("b", ", as: made-up/model, price: { input: 1, output: 1.5, cache_read: 0.1 }") + ", " +
			model("c", ", as: made-up/thinker, efforts: [low, off], price: { input: 1, output: 2 }") + " } }",
			[]string{
				"WARN  endpoints.openrouter.models.b: its price differs from the public list, so its cost and the caps would be wrong (dollars for a million tokens): output is 1.5, and 2 in the list; cache_read is 0.1, and 1 in the list",
				"WARN  endpoints.openrouter.models.c: its efforts have off, and the public list says that the model always reasons, so a request with off is refused: take it out",
				"OK    endpoints.openrouter: its list has the models of its entry (3)",
			}},
		{"a credential for an unpaid server elsewhere", "far: { url: 'https://models.example/v1', paid: false, credential: { command: [" + command + "] } }",
			[]string{
				"WARN  endpoints.far: it has a credential for another machine, and says paid: false, so its sessions count towards no cap in dollars: if you are billed for them, write paid: true and the price of each model",
				"WARN  endpoints.far: its models are not checked: made up: a test asks no server but its own",
			}},
		{"a plain address", "rack: { url: 'http://rack.example:8080/v1', paid: false }",
			[]string{
				"WARN  endpoints.rack: its url is http, and it is on another machine: whoever is on the network between can read the prompts and the answers",
				"WARN  endpoints.rack: its models are not checked: made up: a test asks no server but its own",
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir, config := project(t, "script.yaml", paid)
			put(t, config, "endpoints:\n  "+c.entry+"\n"+read(t, config))
			out := doctorWith(t, nil, "--project", dir, "--config", config)
			if got := endpointLines(strings.ReplaceAll(out, "--config "+config, "--config CONFIG")); !slices.Equal(got, c.want) {
				t.Errorf("lines\n%s\nwant\n%s\nin\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"), out)
			}
			if strings.Contains(out, "models.example") || strings.Contains(out, "rack.example") || strings.Contains(out, "127.0.0.2") || strings.Contains(out, "/srv/made-up") {
				t.Errorf("an address or a path is in\n%s", out)
			}
		})
	}
	t.Cleanup(func() {
		if !missing(mark) {
			t.Error("the credential's command ran")
		}
	})
}

// A made-up token stands in a command of the config and in the environment. Neither is printed.
func TestDoctorPrintsTheNewLines(t *testing.T) {
	t.Parallel()
	token := "ghp_" + strings.ToLower(rand.Text())
	dir, config := project(t, "script.yaml", "")
	old := read(t, config)
	put(t, config, "credentials:\n  claude: { command: [op, read, "+token+"] }\nmodels:\n  file: /srv/models.yaml\n"+old)
	if !strings.Contains(read(t, config), token) {
		t.Fatal("the token is not where it is looked for")
	}
	out := doctorWith(t, []string{"CLAUDE_CODE_OAUTH_TOKEN=" + token}, "--project", dir, "--config", config)
	for _, want := range []string{"ERROR config: ", "endpoints:", "  claude:", "models:", "context:"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, token) {
		t.Error("the token is printed for an old config")
	}
	// And in a new config, with the endpoint checked and its credential's source named.
	put(t, config, paid+"endpoints:\n  claude: { credential: { command: [cat, "+token+"] } }\n  openrouter: { credential: { env: "+token+"_secret }, models: { made-up: { context: 8192, output: 1024, price: { input: 1, output: 2 } } } }\n"+
		"replace:\n  software: { planner: { agent: claude-code, model: opus }, reviewer: { agent: opencode, model: made-up } }\n")
	out = doctorWith(t, []string{"CLAUDE_CODE_OAUTH_TOKEN=" + token}, "--project", dir, "--config", config)
	if !strings.Contains(out, "endpoints.claude.credential: from the command cat\n") || !strings.Contains(out, "a variable whose name is not shown") {
		t.Errorf("no source in\n%s", out)
	}
	if strings.Contains(out, token) {
		t.Error("the token is printed")
	}
}

// siteLibrary is a library whose graph site has the step web-eye, of the role reviewer, which may get pictures. roles is
// what the graph itself chooses.
func siteLibrary(t *testing.T, roles string) string {
	t.Helper()
	dir := t.TempDir()
	libRepo(t, dir, map[string]string{"library.yaml": "name: flows\nlevels: [graphs]\n", "graphs/site/prompts/p.md": "Build.\n",
		"graphs/site/graph.yaml": "name: site\nversion: 1.0.0\nschema: 3\nserves: [toy]\n" + roles + "nodes:\n" +
			"  - { id: spec, kind: agent, role: planner, prompt: prompts/p.md, scratch: true, input: [decisions, refusal], output: ygg.spec/v1 }\n" +
			"  - { id: ui-design, kind: agent, role: planner, prompt: prompts/p.md, scratch: true, when: ui-realm, input: [spec, design_input, rejection], output: ygg.ui/v1 }\n" +
			"  - { id: web, kind: loop, repo: repos/app, role: implementer, prompt: prompts/p.md, attempts: 1, input: [ui-design, rejection, open_findings, check_results], output: ygg.implement/v1, reviewers: [ " +
			"{ id: eye, role: reviewer, prompt: prompts/p.md, input: [ui-design, screens], output: ygg.review/v1 } ] }\n"})
	return dir
}

// What a graph or replace chooses is checked as what roles chooses: its place, the credential of its endpoint, and
// whether it reads the pictures that its step may get. Of a library, doctor knows the graphs that the config names.
func TestDoctorChecksWhatAGraphAndReplaceChoose(t *testing.T) {
	t.Parallel()
	url := listAt(t, `{"data": [{"id": "blind", "meta": {"n_ctx": 8192}}, {"id": "seer", "meta": {"n_ctx": 8192}}]}`)
	top := "endpoints:\n  home: { url: '" + url + "', paid: false, credential: { env: HOME_TOKEN }, models: { blind: { context: 8192, output: 1024 }, seer: { context: 8192, output: 1024, images: true } } }\n"
	const (
		unread = "WARN  graphs: flows/site: the step web-eye: it may get pictures, and its model reads none at home."
		source = "endpoints.home.credential: from the environment (HOME_TOKEN)"
		named  = "default_graph: flows/site\n"
		looked = "SKIP  graphs: of the graphs of libraries, doctor looks at flows/site, which the config names. To see who does the steps of another: ygg run --dry-run --graph '<library>/<graph>' --project "
		blind  = "roles:\n  reviewer: { agent: opencode, model: blind }\n"
		seer   = "roles:\n  reviewer: { agent: opencode, model: seer }\n"
	)
	for _, c := range []struct {
		name, graph, config string
		want, not           []string
	}{
		{"the graph chooses one that reads none", blind, named, []string{unread, source, looked}, nil},
		{"named by its parameters alone", blind, "params: { flows/site: {} }\n", []string{unread, source, looked}, nil},
		{"the graph chooses one that reads them", seer, named, []string{source, looked}, []string{unread}},
		{"replace chooses another for the graph's", seer, "replace: { flows/site: { reviewer: { agent: opencode, model: blind } } }\n", []string{unread, source, looked}, nil},
		{"replace chooses what nobody serves", "", "replace: { flows/site: { reviewer: { agent: opencode, model: nowhere } } }\n",
			[]string{"ERROR replace.flows/site.reviewer: opencode with nowhere. No endpoint of ", "change replace.flows/site.reviewer.model"}, []string{unread, source}},
		{"nobody chooses", "", named, []string{"WARN  graphs: flows/site: a run of it is refused as the config stands: these steps of the graph flows/site have no agent and no model: web-eye (role reviewer)"}, []string{unread, source}},
		{"the config names no graph", blind, "", []string{"SKIP  graphs: of the graphs of libraries, doctor looks at none, since the config names none. "}, []string{unread, source}},
		{"a graph that is not there", blind, "default_graph: flows/gone\n", []string{"WARN  graphs: flows/gone: not looked at: "}, []string{unread, source}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir, config := project(t, "script.yaml", paid)
			put(t, config, top+c.config+"libraries: { flows: { dir: "+siteLibrary(t, c.graph)+" } }\n"+read(t, config))
			out := doctorWith(t, nil, "--project", dir, "--config", config)
			for _, want := range c.want {
				if !strings.Contains(out, want) {
					t.Errorf("no %q in\n%s", want, out)
				}
			}
			for _, not := range c.not {
				if strings.Contains(out, not) {
					t.Errorf("%q in\n%s", not, out)
				}
			}
		})
	}
}

// A graph that the project's own pin refuses is not found good (review of T016): a library graph where a graph pack is
// pinned, and the packs of the store where libraries are. A run ends with 2 for both, with the same words.
func TestDoctorKnowsThePinsOfTheProject(t *testing.T) {
	t.Parallel()
	const graphPin = "the project pins the graph software 1.0.0 "
	const libraryPin = "the project pins the libraries flows 1234567890ab "
	for _, c := range []struct {
		name, pin, graph string
		want, not        []string
	}{
		{"no pin", "", "flows/site", nil, []string{graphPin, libraryPin}},
		{"a graph is pinned", "graph: software\ngraph_version: 1.0.0\n", "flows/site", []string{"WARN  graphs: flows/site: not looked at: " + graphPin, "doctor looks at none. To see"}, []string{"doctor looks at flows/site", "names none"}},
		{"libraries are pinned", "libraries: { flows: 1234567890abcdef1234567890abcdef12345678 }\n", "toy-graph", []string{"WARN  graphs: toy-graph: a run of it is refused: " + libraryPin}, nil},
		{"another graph is pinned", "graph: other\ngraph_version: 1.0.0\n", "toy-graph", []string{"SKIP  graphs: toy-graph: a run of it is refused: the project is built with the graph other 1.0.0, not toy-graph "}, []string{"WARN  graphs: toy-graph: a run"}},
		{"its graph is pinned at another version", "graph: toy-graph\ngraph_version: 9.9.9\n", "toy-graph", []string{"WARN  graphs: toy-graph: a run of it is refused: the project is built with the graph toy-graph 9.9.9, not toy-graph "}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir, config := project(t, "script.yaml", "")
			store := t.TempDir()
			if err := os.Mkdir(filepath.Join(store, "toy-graph"), 0o755); err != nil {
				t.Fatal(err)
			}
			put(t, filepath.Join(store, "toy-graph", "pack.yaml"), "name: toy-graph\nversion: 0.1.0\ngraph: graph.yaml\n")
			put(t, filepath.Join(store, "toy-graph", "graph.yaml"), "name: toy-graph\nversion: 0.1.0\nschema: 2\nnodes:\n  - { id: a, kind: agent, role: planner, prompt: p.md, scratch: true, input: [rejection], output: ygg.implement/v1 }\n")
			put(t, filepath.Join(store, "toy-graph", "p.md"), "Build.\n")
			put(t, config, "default_graph: flows/site\nlibraries: { flows: { dir: "+siteLibrary(t, "")+" } }\ngraphs: { dir: "+store+" }\n"+read(t, config))
			file := filepath.Join(dir, "umbrella.yaml")
			put(t, file, read(t, file)+c.pin)
			if c.pin != "" {
				gitIn(t, dir, "commit", "-qam", "pin")
			}
			out := doctorWith(t, nil, "--project", dir, "--config", config)
			for _, want := range c.want {
				if !strings.Contains(out, want) {
					t.Errorf("no %q in\n%s", want, out)
				}
			}
			for _, not := range c.not {
				if strings.Contains(out, not) {
					t.Errorf("%q in\n%s", not, out)
				}
			}
			if len(c.want) == 0 {
				return
			}
			// The same words as the run's.
			code, _, errOut := ygg(t, "run", "--dry-run", "--project", dir, "--config", config, "--graph", c.graph, "--disposable-clone")
			_, why, _ := strings.Cut(c.want[0], ": the project ")
			if code != ExitRefused || !strings.Contains(errOut, why) {
				t.Errorf("the run: exit %d, %s; want 2 with %q", code, errOut, why)
			}
		})
	}
}

// What only a role chooses is held to the rules of its place too, and a name whose library the config lacks is told.
func TestDoctorChecksThePlaceOfARole(t *testing.T) {
	t.Parallel()
	const url = "http://127.0.0.1:1/v1"
	for _, c := range []struct{ name, config, want string }{
		{"a strict config and an endpoint that is not private", "privacy: strict\nendpoints: { home: { url: '" + url + "', paid: false, models: { blind: { context: 8192, output: 1024 } } } }\n",
			"ERROR role reviewer: opencode with blind: endpoints.home: privacy is strict, and the endpoint does not say private: true"},
		{"a name that has the endpoint choose", "endpoints: { home: { url: '" + url + "', paid: false, models: { blind: { as: 'acme-merger/hush:online', context: 8192, output: 1024 } } } }\n",
			"ERROR role reviewer: opencode with blind: endpoints.home.models.blind.as: has :online"},
		{"a second endpoint that can", "privacy: strict\nendpoints: { home: { url: '" + url + "', paid: false, models: { blind: { context: 8192, output: 1024 } } }, own: { url: '" + url + "', paid: false, private: true, models: { blind: { context: 8192, output: 1024 } } } }\n",
			""},
		{"a library that the config lacks", "endpoints: { home: { url: '" + url + "', paid: false, models: { blind: { context: 8192, output: 1024 } } } }\ndefault_graph: flow/site\nlibraries: { flows: { dir: /none } }\n",
			"WARN  graphs: flow/site: not looked at: the config has no library flow, only flows"},
		{"with no libraries at all", "endpoints: { home: { url: '" + url + "', paid: false, models: { blind: { context: 8192, output: 1024 } } } }\nreplace: { flow/site: { reviewer: { agent: opencode, model: blind } } }\n",
			"WARN  graphs: flow/site: not looked at: the config has no library flow\n"},
		{"a name that is one byte too long", "endpoints: { home: { url: '" + url + "', paid: false, models: { blind: { as: 'acme-merger" + strings.Repeat("x", 190) + "', context: 8192, output: 1024 } } } }\n",
			"ERROR role reviewer: opencode with blind: endpoints.home.models.blind.as: the name has 201 bytes, and a gateway takes at most 200: "},
		{"such a name, and a second endpoint that serves the model", "endpoints: { home: { url: '" + url + "', paid: false, models: { blind: { as: 'acme-merger" + strings.Repeat("x", 190) + "', context: 8192, output: 1024 } } }, own: { url: '" + url + "', paid: false, models: { blind: { context: 8192, output: 1024 } } } }\n",
			"WARN  endpoints.home.models.blind.as: the name has 201 bytes, and a gateway takes at most 200: give the model a shorter name at the server. A run that takes the model there is refused\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir, config := project(t, "script.yaml", paid)
			put(t, config, c.config+strings.Replace(read(t, config), "roles:\n", "roles:\n  reviewer: { agent: opencode, model: blind }\n", 1))
			out := doctorWith(t, nil, "--project", dir, "--config", config)
			if !strings.Contains(out, c.want) || c.want == "" && strings.Contains(out, "role reviewer") {
				t.Errorf("no %q in\n%s", c.want, out)
			}
			if strings.Contains(out, "acme-merger") {
				t.Errorf("the endpoint's own name of a model in\n%s", out)
			}
		})
	}
}

// The command that doctor prints asks about the same project and the same config, also for --root alone.
func TestDoctorPrintsTheProjectAndTheConfigItWasAskedAbout(t *testing.T) {
	t.Parallel()
	dir, config := project(t, "script.yaml", "")
	put(t, config, "default_graph: flows/site\nlibraries: { flows: { dir: "+siteLibrary(t, "")+" } }\n"+read(t, config))
	for _, flag := range []string{"--project", "--root"} {
		out := doctorWith(t, nil, flag, dir, "--config", config)
		if want := "ygg run --dry-run --graph '<library>/<graph>' --project " + dir + " --config " + config + "\n"; !strings.Contains(out, want) {
			t.Errorf("%s: no %q in\n%s", flag, want, out)
		}
	}
}

// The image is looked for as soon as an endpoint of any kind could serve a role, and for no config whose roles need none.
//
// serial: stubEngine sets YGG_HOME and PATH.
func TestDoctorAsksForTheGatewaysImage(t *testing.T) {
	log := stubEngine(t)
	stubSays(t, log, "no-gateway-image", "x")
	dir, _ := project(t, "script.yaml", "")
	config := filepath.Join(t.TempDir(), "factory.yaml")
	model := "models: { made-up: { context: 8192, output: 1024"
	for name, c := range map[string]struct {
		endpoint, role string
		wanted         bool
	}{
		"claude":                   {"claude: {}", "{ agent: claude-code, model: sonnet }", true},
		"openrouter":               {"openrouter: { " + model + ", price: { input: 1, output: 2 } } } }", "{ agent: opencode, model: made-up }", true},
		"a server elsewhere":       {"home: { url: 'https://models.example/v1', paid: false, " + model + " } } }", "{ agent: pi, model: made-up }", true},
		"a server of this machine": {"home: { url: 'http://127.0.0.1:1/v1', paid: false, " + model + " } } }", "{ agent: opencode, model: made-up }", true},
		"no role that needs one":   {"home: { url: 'http://127.0.0.1:1/v1', paid: false, " + model + " } } }", "{ agent: scripted, model: none }", false},
	} {
		put(t, config, "endpoints:\n  "+c.endpoint+"\nroles:\n  builder: "+c.role+"\n"+strings.Replace(paid, "unix:///run/ygg-no-engine.sock", cleanEngine, 1))
		_, out, _ := ygg(t, "doctor", "--project", dir, "--config", config)
		if got := strings.Contains(out, "ERROR gateway: the image "+gleipnir.Image()+" is missing; build it: ygg sandbox build "); got != c.wanted {
			t.Errorf("%s: asked for: %v, want %v\n%s", name, got, c.wanted, out)
		}
	}
}

// A realm that every run with a gateway refuses is not called good, and neither is a server of this machine that no socket
// can lead to: both by the functions of the run.
//
// serial: sets XDG_RUNTIME_DIR.
func TestDoctorSaysWhatTheGatewaysOfARunWouldRefuse(t *testing.T) {
	ownRuntime(t)
	good := os.Getenv("XDG_RUNTIME_DIR")
	store := t.TempDir()
	for name, egress := range map[string]string{"closed": "proxy.golang.org", "open": "models.example"} {
		if err := os.Mkdir(filepath.Join(store, name), 0o755); err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(store, name, "pack.yaml"), "name: "+name+"\nversion: 0.1.0\nsandbox:\n  stack: "+nodeStack+"\n  egress: ["+egress+"]\n")
	}
	if err := os.Mkdir(filepath.Join(store, "serves"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(store, "serves", "pack.yaml"), "name: serves\nversion: 0.1.0\nservices:\n  rack:\n    image: "+pgImage+"\n    ports: [5432]\n")
	const (
		service  = "WARN  realms: a run with a gateway refuses it when a sandbox has the service: the realm serves has a service with the name of the host of endpoints.rack, "
		refused  = "WARN  realms: a run with a gateway refuses it: the realm open opens the host of endpoints.far to a sandbox"
		noSocket = "WARN  endpoints.near: a run that takes a model there is refused: the socket of a model server: XDG_RUNTIME_DIR is not set"
		long     = "WARN  endpoints.near: a run that takes a model there is refused: the socket of a model server: "
		both     = " (closed 0.1.0, open 0.1.0, serves 0.1.0)"
	)
	for name, c := range map[string]struct {
		role, runtime string
		want, not     []string
	}{
		"a realm that opens a host": {"{ agent: opencode, model: made-up }", good, []string{refused, service, "OK    realms: " + store + " (closed 0.1.0)"}, []string{"a model there is refused"}},
		"no runtime folder":         {"{ agent: opencode, model: made-up }", "", []string{refused, noSocket}, []string{"endpoints.far: a run"}},
		"too long a path":           {"{ agent: opencode, model: made-up }", "/" + strings.Repeat("r", 100), []string{long}, nil},
		"no role needs a gateway":   {"", "", []string{"OK    realms: " + store + both}, []string{"is refused", "refuses it"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("XDG_RUNTIME_DIR", c.runtime)
			dir, config := project(t, "script.yaml", paid)
			server := func(url string) string {
				return "{ url: '" + url + "', paid: false, models: { made-up: { context: 8192, output: 1024 } } }\n"
			}
			if c.role != "" {
				c.role = "  reviewer: " + c.role + "\n"
			}
			put(t, config, "endpoints:\n  near: "+server("http://127.0.0.1:1/v1")+"  far: "+server("https://models.example/v1")+"  rack: "+server("http://rack:8000/v1")+"realms:\n  dir: "+store+"\n"+
				strings.Replace(read(t, config), "roles:\n", "roles:\n"+c.role, 1))
			out := doctorWith(t, nil, "--project", dir, "--config", config)
			for _, want := range c.want {
				if !strings.Contains(out, want) {
					t.Errorf("no %q in\n%s", want, out)
				}
			}
			for _, not := range append(c.not, "models.example") {
				if strings.Contains(out, not) {
					t.Errorf("%q in\n%s", not, out)
				}
			}
		})
	}
}
