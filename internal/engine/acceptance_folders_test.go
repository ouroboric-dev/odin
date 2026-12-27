package engine

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/sandboxfake"
)

const webShaped = "    commands: { accept: [\"true\", standalone] }\n"

// websiteRealms are a website's realm, which keeps a copy of an API's contract and has a standalone shape with the
// commands given, the realm of an API that owns one, and a realm of neither. Each has an acceptance check.
func websiteRealms(commands string) []realmFiles {
	leaf := func(name, more string) realmFiles {
		r := acceptanceRealm(name, `["true"]`, true, "registry.npmjs.org", "")
		r.pack += "leaf:\n  description: a leaf\n  template: templates/leaf\n  first_commit: [LICENSE]\n  implementer: p.md\n  checks: [unit]\n" + more
		r.files["templates/leaf/LICENSE"] = "licence\n"
		return r
	}
	web := leaf("web-toy", "  contract_copy: { path: contracts/api.openapi.yaml, check: unit }\n  standalone:\n    template: templates/leaf\n"+commands)
	web.files["templates/leaf/contracts/api.openapi.yaml"] = "openapi: 3.1.0\n"
	api := leaf("api-toy", "  contract: openapi.yaml\n")
	api.files["templates/leaf/openapi.yaml"] = "openapi: 3.1.0\n"
	return []realmFiles{web, api, leaf("tool-toy", "")}
}

// folderNodes build the leaf and move its pointer with the acceptance check.
func folderNodes(leaf string) string {
	return "  - { id: a, kind: agent, role: planner, prompt: p.md, repo: " + leaf + ", input: [rejection], output: ygg.implement/v1 }\n" +
		"  - { id: merge, kind: merge, repo: " + leaf + ", checks: [unit] }\n" +
		"  - { id: move, kind: pointer, repo: " + leaf + ", checks: [unit], acceptance: [accept] }\n"
}

// An accepted is one acceptance check that ran: its command, the folders it was given and the sandbox it ran in.
type accepted struct{ argv, web, api, sandbox string }

// acceptedIn are the acceptance checks that ran in the fake, in order.
func acceptedIn(fake *sandboxfake.Sandbox) (out []accepted) {
	for i, c := range fake.Execs {
		if strings.HasPrefix(fake.ExecEnvs[i], "snapshot/") {
			out = append(out, accepted{strings.Join(c.Argv, " "), c.Env["YGG_WEB_DIR"], c.Env["YGG_API_DIR"], fake.ExecEnvs[i]})
		}
	}
	return out
}

func startWebsites(t *testing.T, commands, moved string, leaves map[string]string, consumes map[string][]string, fake *sandboxfake.Sandbox) (*run.Run, error) {
	t.Helper()
	return tryRealms(t, realmsSetup{mode: "unattended", nodes: folderNodes(moved), script: buildScript, realms: websiteRealms(commands),
		leaves: leaves, consumes: consumes, sandbox: fake, built: func(project string) {
			if _, err := git.Run(bg, project, "-c", "protocol.file.allow=always", "submodule", "update", "-q", "--init"); err != nil {
				t.Fatal(err)
			}
		}})
}

func moves(t *testing.T, moved string, leaves map[string]string, consumes map[string][]string) ([]accepted, *run.Run) {
	t.Helper()
	return movesOn(t, &sandboxfake.Sandbox{}, moved, leaves, consumes)
}

func movesOn(t *testing.T, fake *sandboxfake.Sandbox, moved string, leaves map[string]string, consumes map[string][]string) ([]accepted, *run.Run) {
	t.Helper()
	r, err := startWebsites(t, webShaped, moved, leaves, consumes, fake)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v\n%s", out, err, ledgerText(t, r))
	}
	return acceptedIn(fake), r
}

func TestAWebsiteAtAnotherPath(t *testing.T) {
	t.Parallel()
	got, r := moves(t, "products/site", map[string]string{"products/site": "web-toy"}, nil)
	if want := []accepted{{"true standalone", "products/site", "", "snapshot/move/web-toy"}}; !slices.Equal(got, want) {
		t.Errorf("the checks that ran are %+v, want %+v", got, want)
	}
	if lines := acceptanceLines(t, r); len(lines) != 1 || lines[0] != [2]string{"web-toy", "accept: exit 0"} {
		t.Errorf("acceptance lines = %v", lines)
	}
}

// The command of its shape tells the check that this website has no API, also beside one at the default place.
func TestAWebsiteThatConsumesNothingBesideAnAPI(t *testing.T) {
	t.Parallel()
	got, _ := moves(t, "apps/site", map[string]string{"apps/site": "web-toy", "repos/api": "api-toy"}, nil)
	want := []accepted{{"true", "", "", "snapshot/move/api-toy"}, {"true standalone", "apps/site", "", "snapshot/move/web-toy"}}
	if !slices.Equal(got, want) {
		t.Errorf("the checks that ran are %+v, want %+v", got, want)
	}
}

// One website and its API are checked once, in the sandbox and with the log and the line of the ledger that they had.
func TestAWebsiteWithItsAPIIsCheckedAsBefore(t *testing.T) {
	t.Parallel()
	got, r := moves(t, "repos/api", map[string]string{"repos/api": "api-toy", "repos/web": "web-toy"}, map[string][]string{"repos/web": {"repos/api"}})
	want := []accepted{{"true", "", "", "snapshot/move/api-toy"}, {"true", "repos/web", "repos/api", "snapshot/move/web-toy"}}
	if !slices.Equal(got, want) {
		t.Errorf("the checks that ran are %+v, want %+v", got, want)
	}
	if lines := acceptanceLines(t, r); len(lines) != 2 || lines[1] != [2]string{"web-toy", "accept: exit 0"} || strings.Contains(ledgerText(t, r), "the website") {
		t.Errorf("acceptance lines = %v", lines)
	}
	if _, err := os.Stat(filepath.Join(r.Dir, "logs", "move-1-accept-web-toy.log")); err != nil {
		t.Error(err)
	}
}

var (
	twoSites     = map[string]string{"services/api": "api-toy", "apps/shop": "web-toy", "apps/site": "web-toy"}
	shopConsumes = map[string][]string{"apps/shop": {"services/api"}}
)

// Whatever leaf of the umbrella moves, both websites are checked, each by the command of its shape, with its own folders
// and in a snapshot of its own, which is stopped before the next one starts.
func TestTwoWebsitesInOneUmbrella(t *testing.T) {
	t.Parallel()
	for _, moved := range slices.Sorted(maps.Keys(twoSites)) {
		t.Run(moved, func(t *testing.T) {
			t.Parallel()
			fake := &sandboxfake.Sandbox{}
			held := map[string]bool{} // whether each website's snapshot had the commit that moves when its check ran
			dirs := map[string]string{}
			fake.BeforeUp = func(s gungnir.SandboxSpec) error { dirs[s.Name] = s.Leaf; return nil }
			fake.Intercept = func(c gungnir.Cmd) (gungnir.ExecResult, bool) {
				if site := c.Env["YGG_WEB_DIR"]; site != "" {
					_, err := os.Stat(filepath.Join(dirs["snapshot/move/sites/"+site], moved, "build.txt"))
					held[site] = err == nil
				}
				return gungnir.ExecResult{}, false
			}
			got, r := movesOn(t, fake, moved, twoSites, shopConsumes)
			want := []accepted{{"true", "", "", "snapshot/move/api-toy"}, {"true", "apps/shop", "services/api", "snapshot/move/sites/apps/shop"},
				{"true standalone", "apps/site", "", "snapshot/move/sites/apps/site"}}
			if !slices.Equal(got, want) {
				t.Errorf("the checks that ran are %+v, want %+v", got, want)
			}
			for _, site := range []string{"apps/shop", "apps/site"} {
				if !strings.Contains(ledgerText(t, r), "the website "+site) {
					t.Errorf("the ledger does not name %s", site)
				}
				if !held[site] {
					t.Errorf("the snapshot of %s had not the commit that moves", site)
				}
				if _, err := os.Stat(dirs["snapshot/move/sites/"+site]); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the snapshot of %s is still there after it passed: %v", site, err)
				}
			}
		})
	}
}

func TestTheFirstOfTwoWebsitesThatFailsStopsTheMove(t *testing.T) {
	t.Parallel()
	for failing, says := range map[string]string{
		"apps/shop": "1 other website was not checked yet",
		"apps/site": "every other website passed",
	} {
		t.Run(failing, func(t *testing.T) {
			t.Parallel()
			fake := &sandboxfake.Sandbox{Intercept: func(c gungnir.Cmd) (gungnir.ExecResult, bool) {
				return gungnir.ExecResult{ExitCode: 1}, c.Env["YGG_WEB_DIR"] == failing
			}}
			r, err := startWebsites(t, webShaped, "services/api", twoSites, shopConsumes, fake)
			if err != nil {
				t.Fatal(err)
			}
			out, err := Advance(bg, r)
			if err != nil || out.Status != run.StatusFailed || !strings.Contains(out.Err.Error(), "check accept of the website "+failing+" failed") || !strings.Contains(out.Err.Error(), says) {
				t.Fatalf("Advance() = %+v, %v; want the move refused on %s, and %q", out, err, failing, says)
			}
			if strings.Contains(ledgerText(t, r), `"event":"pointer_moved"`) {
				t.Error("the pointer moved")
			}
			var ran []string
			for _, a := range acceptedIn(fake) {
				ran = append(ran, a.web)
			}
			for _, site := range []string{"apps/shop", "apps/site"} { // the snapshot of the failure alone stays, to look at
				_, err := os.Stat(filepath.Join(r.Dir, "snapshot", "move", "sites", site, "services", "api"))
				if there := err == nil; there != (site == failing) {
					t.Errorf("the snapshot of %s is there: %v", site, there)
				}
			}
			if failing == "apps/shop" && slices.Contains(ran, "apps/site") {
				t.Errorf("a website was checked after the first failure: %q", ran)
			}
		})
	}
}

func TestOtherRealmsGetNoFolder(t *testing.T) {
	t.Parallel()
	got, _ := moves(t, "tools/a", map[string]string{"tools/a": "tool-toy", "tools/b": "tool-toy"}, nil)
	if want := []accepted{{"true", "", "", "snapshot/move/tool-toy"}}; !slices.Equal(got, want) {
		t.Errorf("the checks that ran are %+v, want one with no folder", got)
	}
}

// A realm from before the standalone command takes a website for one with an API when the project has a folder at repos/api,
// whatever is in it. Only such a project is refused, before anything runs.
func TestAnOlderRealmOfAStandaloneWebsite(t *testing.T) {
	t.Parallel()
	for _, realm := range []string{"api-toy", "tool-toy"} {
		fake := &sandboxfake.Sandbox{}
		_, err := startWebsites(t, "", "apps/site", map[string]string{"apps/site": "web-toy", "repos/api": realm}, nil, fake)
		if err == nil || len(fake.Ups) != 0 {
			t.Fatalf("Start() beside a leaf of %s = %v with %d sandboxes, want a refusal before any", realm, err, len(fake.Ups))
		}
		for _, want := range []string{"apps/site", "repos/api", "web-toy 0.1.0", "realm_version", "umbrella.yaml"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("the refusal does not say %q: %v", want, err)
			}
		}
	}
	for name, c := range map[string]struct {
		moved    string
		leaves   map[string]string
		consumes map[string][]string
		want     []accepted
	}{
		"no API": {"apps/site", map[string]string{"apps/site": "web-toy"}, nil, []accepted{{"true", "apps/site", "", "snapshot/move/web-toy"}}},
		"an API at another path": {"repos/web", map[string]string{"repos/web": "web-toy", "services/api": "api-toy"}, nil,
			[]accepted{{"true", "", "", "snapshot/move/api-toy"}, {"true", "repos/web", "", "snapshot/move/web-toy"}}},
		"beside a website with that API": {"services/api", twoSites, shopConsumes, []accepted{{"true", "", "", "snapshot/move/api-toy"},
			{"true", "apps/shop", "services/api", "snapshot/move/sites/apps/shop"}, {"true", "apps/site", "", "snapshot/move/sites/apps/site"}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &sandboxfake.Sandbox{}
			r, err := startWebsites(t, "", c.moved, c.leaves, c.consumes, fake)
			if err != nil {
				t.Fatal(err)
			}
			if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
				t.Fatalf("Advance() = %+v, %v", out, err)
			}
			if got := acceptedIn(fake); !slices.Equal(got, c.want) {
				t.Errorf("the checks that ran are %+v, want %+v", got, c.want)
			}
		})
	}
}

// A run with no sandbox runs the check of a realm once, on the host, as before.
func TestAHostRunChecksNoFolder(t *testing.T) {
	t.Parallel()
	r, err := startWebsites(t, webShaped, "services/api", twoSites, shopConsumes, nil)
	if err != nil {
		t.Fatal(err)
	}
	move := schema.Node{ID: "move", Kind: schema.KindPointer, Repo: "services/api", Acceptance: []string{"accept"}}
	if err := runAcceptance(bg, r, move, 1, r.Project, "services/api", ""); err != nil {
		t.Fatal(err)
	}
	if lines := acceptanceLines(t, r); len(lines) != 2 {
		t.Errorf("acceptance lines = %v, want one for each realm", lines)
	}
}

// Each website's sandbox holds the services of the whole product, so the first is stopped before the second starts.
func TestTheSandboxOfAWebsiteStopsBeforeTheNextStarts(t *testing.T) {
	t.Parallel()
	fake := &sandboxfake.Sandbox{}
	started, stoppedFirst := false, false
	fake.BeforeUp = func(s gungnir.SandboxSpec) error {
		if s.Name == "snapshot/move/sites/apps/site" {
			started = true
			stoppedFirst = slices.ContainsFunc(fake.Downs, func(e gungnir.Env) bool { return e.Name == "snapshot/move/sites/apps/shop" })
		}
		return nil
	}
	r, err := startWebsites(t, webShaped, "services/api", twoSites, shopConsumes, fake)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := Advance(bg, r); err != nil || out.Status != run.StatusDone {
		t.Fatalf("Advance() = %+v, %v", out, err)
	}
	if !started || !stoppedFirst {
		t.Errorf("the second website's sandbox started: %v, after the first one stopped: %v", started, stoppedFirst)
	}
}

// A sandbox that does not stop still holds the services, so the next website is not checked beside it, and the move fails.
// Its record stays, for doctor, and its snapshot with it.
func TestAWebsitesSandboxThatDoesNotStopFailsTheMove(t *testing.T) {
	t.Parallel()
	const shop = "snapshot/move/sites/apps/shop"
	fake := &sandboxfake.Sandbox{DownErr: func(e gungnir.Env) error {
		if e.Name == shop {
			return errors.New("it does not stop")
		}
		return nil
	}}
	r, err := startWebsites(t, webShaped, "services/api", twoSites, shopConsumes, fake)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Advance(bg, r)
	if err = errors.Join(err, out.Err); err == nil || !strings.Contains(err.Error(), "stopping the sandbox of "+shop) || out.Status == run.StatusDone {
		t.Fatalf("Advance() = %+v, %v; want a failure that names the sandbox", out, err)
	}
	if strings.Contains(ledgerText(t, r), `"event":"pointer_moved"`) {
		t.Error("the pointer moved")
	}
	for _, a := range acceptedIn(fake) {
		if a.web == "apps/site" {
			t.Error("the next website was checked beside the sandbox that did not stop")
		}
	}
	if _, recorded := r.State.Sandboxes[shop]; !recorded {
		t.Error("the sandbox that did not stop is no longer recorded")
	}
	if _, err := os.Stat(filepath.Join(r.Dir, filepath.FromSlash(shop), "services", "api")); err != nil {
		t.Errorf("the snapshot that the sandbox holds is gone: %v", err)
	}
}

// The scenarios are the product's, not a website's: their check runs once for the realm.
func TestTheScenariosCheckRunsOnceForTheRealmOfWebsites(t *testing.T) {
	t.Parallel()
	r, err := startWebsites(t, webShaped, "services/api", twoSites, shopConsumes, &sandboxfake.Sandbox{})
	if err != nil {
		t.Fatal(err)
	}
	r.Setup.Realms.Realms["web-toy"].Pack.Scenarios = &schema.PackScenarios{Check: []string{"true"}}
	runs, err := r.Setup.MoveRuns("services/api", run.ScenariosCheck)
	if err != nil || len(runs) != 1 || runs[0].Leaf != "" || runs[0].Realm.Name != "web-toy" {
		t.Errorf("MoveRuns(scenarios) = %+v, %v; want one, for no website", runs, err)
	}
}

// A leaf that consumes a leaf has the shape of a website with an API, so its check starts one. When what it consumes names
// no one API, a run is refused at its start with what to change; at the move, the check would only miss the folder.
func TestAWebsiteWhoseConsumesNamesNoOneAPI(t *testing.T) {
	t.Parallel()
	leaves := map[string]string{"apps/site": "web-toy", "tools/a": "tool-toy", "services/one": "api-toy", "services/two": "api-toy"}
	for name, c := range map[string]struct {
		commands string
		consumes []string
		want     []string
	}{
		"no API":   {webShaped, []string{"tools/a"}, []string{"apps/site consumes tools/a", "leaf.contract", "realm_version", "take consumes out", "umbrella.yaml"}},
		"two APIs": {webShaped, []string{"services/one", "services/two"}, []string{"apps/site consumes 2 APIs (services/one, services/two)", "umbrella.yaml"}},
		// its check would find nothing at repos/api and pass against a mock
		"two APIs, an older realm": {"", []string{"services/one", "services/two"}, []string{"apps/site consumes 2 APIs (services/one, services/two)", "umbrella.yaml"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &sandboxfake.Sandbox{}
			_, err := startWebsites(t, c.commands, "apps/site", leaves, map[string][]string{"apps/site": c.consumes}, fake)
			if err == nil || len(fake.Ups) != 0 {
				t.Fatalf("Start() = %v with %d sandboxes, want a refusal before any", err, len(fake.Ups))
			}
			for _, w := range c.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("the refusal does not say %q: %v", w, err)
				}
			}
		})
	}

	// What goes on as before: a tool beside the one API, an API at the default place whose realm names no contract, and a
	// realm from before the standalone command, which looks at the project.
	for name, c := range map[string]struct {
		commands string
		leaves   map[string]string
		consumes []string
		api      string
	}{
		"a tool and an API": {webShaped, leaves, []string{"tools/a", "services/one"}, "services/one"},
		"the default place": {webShaped, map[string]string{"apps/site": "web-toy", "repos/api": "tool-toy"}, []string{"repos/api"}, ""},
		"two APIs, one at the default place": {"", map[string]string{"apps/site": "web-toy", "repos/api": "api-toy", "services/two": "api-toy"},
			[]string{"repos/api", "services/two"}, ""},
		"an older realm": {"", map[string]string{"apps/site": "web-toy", "tools/a": "tool-toy"}, []string{"tools/a"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, err := startWebsites(t, c.commands, "apps/site", c.leaves, map[string][]string{"apps/site": c.consumes}, &sandboxfake.Sandbox{})
			if err != nil {
				t.Fatal(err)
			}
			runs, err := r.Setup.MoveRuns("apps/site", "accept")
			if err != nil {
				t.Fatal(err)
			}
			if i := slices.IndexFunc(runs, func(a run.AcceptanceRun) bool { return a.Leaf == "apps/site" }); i < 0 || runs[i].API != c.api {
				t.Errorf("runs = %+v, want apps/site with the API %q", runs, c.api)
			}
		})
	}
}

// In a new product the leaves are known only at init, so the websites are looked at again there, before any leaf is made.
func TestInitRefusesAWebsiteThatNoCheckCanJudge(t *testing.T) {
	t.Parallel()
	leaf := func(path, realm, consumes string) string {
		s := "  " + path + ":\n    realm: " + realm + "\n    realm_version: 0.1.0\n    description: A leaf.\n"
		if consumes != "" {
			s += "    consumes: [" + consumes + "]\n"
		}
		return s
	}
	for name, c := range map[string]struct{ commands, leaves, want string }{
		"consumes no API": {webShaped, leaf("apps/site", "web-toy", "tools/a") + leaf("tools/a", "tool-toy", ""), "apps/site consumes tools/a"},
		"an older realm beside repos/api": {"", leaf("apps/site", "web-toy", "") + leaf("repos/api", "tool-toy", ""),
			"web-toy 0.1.0 has no command"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fake := &sandboxfake.Sandbox{}
			realms := websiteRealms(c.commands)
			for i := range realms {
				realms[i].files["p.md"] = "Build it.\n"
			}
			r := initAcceptanceRun(t, fake, realms...)
			if err := os.WriteFile(filepath.Join(r.Project, "docs", "leaves.yaml"), []byte("leaves:\n"+c.leaves), 0o644); err != nil {
				t.Fatal(err)
			}
			initRefused(t, r, c.want)
			if len(fake.Ups) != 1 { // the spec stage's own
				t.Errorf("%d sandboxes came up before the refusal, want the spec stage's alone", len(fake.Ups))
			}
		})
	}
}
