package cli

import (
	"crypto/rand"
	"slices"
	"strings"
	"testing"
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

func TestDoctorWarnsOfAnEndpoint(t *testing.T) {
	t.Parallel()
	command, mark := marking(t)
	home := listAt(t, `{"data": [{"id": "a", "meta": {"n_ctx": 4096}}, {"id": "b", "context_length": 8192}, {"id": "c", "context_length": 8192}, {"id": "d"}]}`)
	gone := listAt(t, "<html>")
	elsewhere := listOn(t, "127.0.0.2", `{"data": [{"id": "a", "meta": {"n_ctx": 8192}}]}`)
	model := func(name, more string) string { return name + ": { context: 8192, output: 1024" + more + " }" }
	for _, c := range []struct {
		name, entry string
		want        []string
	}{
		{"as it is", "home: { url: '" + home + "', paid: false, models: { " + strings.Replace(model("a", ""), "8192", "4096", 1) + " } }",
			[]string{"OK    endpoints.home: its list has the models of its entry (1)"}},
		{"no models yet", "home: { url: '" + home + "', paid: false }",
			[]string{"OK    endpoints.home: it answers, and its entry has no models: ygg endpoint models home prints them"}},
		{"the context", "home: { url: '" + home + "', paid: false, models: { " + strings.Join([]string{model("a", ""), model("b", ""), strings.Replace(model("c", ""), "8192", "9000", 1), model("d", ""), model("e", "")}, ", ") + " } }",
			[]string{
				"WARN  endpoints.home.models.a: its context is 8192, and the server runs with 4096: write that, or start the server with more",
				"SKIP  endpoints.home.models.b: its context is not checked: the list does not say what the server runs with",
				"WARN  endpoints.home.models.c: its context is 9000, and the list has 8192, for what the server runs with or for the most that the weights allow",
				"SKIP  endpoints.home.models.d: its context is not checked: the list does not say what the server runs with",
				"WARN  endpoints.home.models.e: the list of the endpoint does not have it, so nothing of it is checked: its as must be the name in the list, which ygg endpoint models home prints",
				"OK    endpoints.home: its list has 4 of the 5 models of its entry",
			}},
		{"no list", "home: { url: '" + gone + "', paid: false, models: { " + model("a", "") + " } }",
			[]string{"WARN  endpoints.home: its models are not checked: its answer is no list of models: is its url that of a server which speaks openai?"}},
		{"a name that leads here", "home: { url: '" + elsewhere + "', paid: false, models: { " + model("a", "") + " } }",
			[]string{
				"WARN  endpoints.home: a run refuses its url, which leads to this machine by another name: write localhost or 127.0.0.1 as its host",
				"OK    endpoints.home: its list has the models of its entry (1)",
			}},
		{"claude", "claude: {}",
			[]string{"SKIP  endpoints.claude: its models are not checked: it gives its list only with a credential, and ygg sends none for a list"}},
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
			if got := endpointLines(out); !slices.Equal(got, c.want) {
				t.Errorf("lines\n%s\nwant\n%s\nin\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"), out)
			}
			if strings.Contains(out, "models.example") || strings.Contains(out, "rack.example") || strings.Contains(out, "127.0.0.2") {
				t.Errorf("an address is in\n%s", out)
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
