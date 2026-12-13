package fixture

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// sumOf is the SHA-256 of data, in hex.
func sumOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// moveConfig makes the run in out name another world's factory.yaml, as a copied run does: config_path is world's
// factory.yaml, which holds other bytes than the run's own, and run.json and the ledger hold hash. It returns the
// world's factory.yaml and the hash of its bytes.
func moveConfig(t *testing.T, out string, hash func(own, world []byte) string) (string, []byte) {
	t.Helper()
	own, err := os.ReadFile(filepath.Join(out, "factory.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	world := filepath.Join(t.TempDir(), "smoke", "factory.yaml")
	if err := os.MkdirAll(filepath.Dir(world), 0o755); err != nil {
		t.Fatal(err)
	}
	data := append([]byte("# the smoke run's, with its engine and its umbrella\n"), own...)
	if err := os.WriteFile(world, data, 0o644); err != nil {
		t.Fatal(err)
	}
	h := hash(own, data)
	dir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	s := mustState(t, out)
	s.ConfigPath, s.ConfigSHA256 = world, h
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	// The ledger's run_started names the hash too. Its chain no longer holds; capture warns, and the generator
	// writes it again.
	p := filepath.Join(dir, "ledger.jsonl")
	l, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(l, []byte(sumOf(own))) {
		t.Fatalf("the ledger does not hold the config's hash %s:\n%s", sumOf(own), l)
	}
	if err := os.WriteFile(p, bytes.ReplaceAll(l, []byte(sumOf(own)), []byte(h)), 0o644); err != nil {
		t.Fatal(err)
	}
	return world, data
}

// captureWarned captures tiny's run from out with o into a new folder, and returns the folder and the warnings.
func captureWarned(t *testing.T, out string, o Options) (string, string) {
	t.Helper()
	fixture := filepath.Join(t.TempDir(), "tiny", "1")
	var warnings bytes.Buffer
	o.Warn = &warnings
	if err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), fixture, o); err != nil {
		t.Fatalf("Capture = %v", err)
	}
	return fixture, warnings.String()
}

// TestCaptureConfig captures a run that names another world's factory.yaml with the fixture's own (--config): the
// fixture carries the given file, config_path is the fixture's, and a hash of the world's file is the hash of the
// fixture's, so the fixture is tiny's, byte for byte.
func TestCaptureConfig(t *testing.T) {
	t.Run("the run's config is there", func(t *testing.T) {
		out := generated(t)
		moveConfig(t, out, func(_, world []byte) string { return sumOf(world) })
		o := tinyOptions(t)
		o.Config = filepath.Join(out, "factory.yaml")
		fixture, warnings := captureWarned(t, out, o)
		sameFiles(t, fixtureFiles(t, tiny), fixtureFiles(t, fixture))
		if strings.Contains(warnings, "config_sha256") {
			t.Errorf("capture warned of the config's hash:\n%s", warnings)
		}
	})
	t.Run("the run's config is gone and the hash is the given file's", func(t *testing.T) {
		out := generated(t)
		world, _ := moveConfig(t, out, func(own, _ []byte) string { return sumOf(own) })
		if err := os.Remove(world); err != nil {
			t.Fatal(err)
		}
		o := tinyOptions(t)
		o.Config = filepath.Join(out, "factory.yaml")
		fixture, _ := captureWarned(t, out, o)
		sameFiles(t, fixtureFiles(t, tiny), fixtureFiles(t, fixture))
	})
	t.Run("the run's config is gone and the hash is its", func(t *testing.T) {
		out := generated(t)
		world, data := moveConfig(t, out, func(_, world []byte) string { return sumOf(world) })
		if err := os.Remove(world); err != nil {
			t.Fatal(err)
		}
		o := tinyOptions(t)
		o.Config = filepath.Join(out, "factory.yaml")
		fixture, warnings := captureWarned(t, out, o)
		runJSON, err := os.ReadFile(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "run.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(runJSON), `"config_sha256": "`+sumOf(data)+`"`) {
			t.Errorf("run.json does not keep the hash it cannot place:\n%s", runJSON)
		}
		if !strings.Contains(warnings, "config_sha256") {
			t.Errorf("capture did not warn of the config's hash; warnings:\n%s", warnings)
		}
	})
	t.Run("no such file", func(t *testing.T) {
		out := generated(t)
		o := tinyOptions(t)
		o.Config = filepath.Join(out, "nothing.yaml")
		dst := filepath.Join(t.TempDir(), "1")
		if err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), dst, o); err == nil {
			t.Error("--config of no file: no error")
		}
		if _, err := os.Stat(dst); !os.IsNotExist(err) {
			t.Errorf("the refusal left %s: %v", dst, err)
		}
	})
}

// runPaths is what a template's run.json says of the run's folders.
type runPaths struct {
	ConfigPath string                     `json:"config_path"`
	Root       string                     `json:"root"`
	Brief      string                     `json:"brief"`
	Realms     map[string]run.RealmRecord `json:"realms"`
}

func readRunPaths(t *testing.T, fixture string) runPaths {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var p runPaths
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// farRun makes the run in out a copy's: its root, its brief and a realm of its own are in folders outside the
// project and the store, which need not exist, and a file of the run names them.
func farRun(t *testing.T, out string) {
	t.Helper()
	dir := run.Dir(filepath.Join(out, "proj"), tinyRun)
	s := mustState(t, out)
	s.Root = "/srv/smoke/proj"
	s.Brief = "/srv/umbrella/odin/brief.md"
	s.Realms["far"] = run.RealmRecord{Version: "1.0.0", Dir: "/srv/umbrella/far", SHA256: strings.Repeat("0", 64)}
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	notes := "/srv/smoke/proj/src/a.go\n/srv/smoke/projects/b\n"
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte(notes), 0o644); err != nil {
		t.Fatal(err)
	}
}

// realmStore gives the store of the generation in out a realm store beside its graphs, store/realms, with one realm
// in it, as the practice fixture's store has.
func realmStore(t *testing.T, out string) {
	t.Helper()
	bare := filepath.Join(out, "store", "realms", "bare")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bare, "pack.yaml"), []byte("name: bare\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestCaptureMap writes the folders a copied run names outside the project and the store (--map) as folders of the
// fixture, and copies nothing from them: a realm under a mapped folder stays out of the fixture's store.
func TestCaptureMap(t *testing.T) {
	out := generated(t)
	farRun(t, out)
	realmStore(t, out)
	o := tinyOptions(t)
	o.Map = []Map{{Old: "/srv/smoke/proj", New: "proj"}, {Old: "/srv/umbrella", New: "store/realms"}}
	fixture, warnings := captureWarned(t, out, o)
	p := readRunPaths(t, fixture)
	if p.Root != "@@ROOT@@/proj" {
		t.Errorf("root %q; want @@ROOT@@/proj", p.Root)
	}
	if p.Brief != "@@ROOT@@/store/realms/odin/brief.md" {
		t.Errorf("brief %q; want @@ROOT@@/store/realms/odin/brief.md", p.Brief)
	}
	if got := p.Realms["far"].Dir; got != "@@ROOT@@/store/realms/far" {
		t.Errorf("the realm far's dir %q; want @@ROOT@@/store/realms/far", got)
	}
	if got := p.Realms["tiny"].Dir; got != "@@ROOT@@/store/graphs/tiny" {
		t.Errorf("the realm tiny's dir %q; want @@ROOT@@/store/graphs/tiny", got)
	}
	notes, err := os.ReadFile(filepath.Join(fixture, "template", "proj", ".factory", "runs", tinyRun, "notes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	// A folder matches on its name's boundary: /srv/smoke/projects is not /srv/smoke/proj.
	if want := "@@ROOT@@/proj/src/a.go\n/srv/smoke/projects/b\n"; string(notes) != want {
		t.Errorf("notes.txt = %q; want %q", notes, want)
	}
	for _, in := range []string{"graphs", "realms"} {
		if _, err := os.Lstat(filepath.Join(fixture, "template", "store", in, "far")); !os.IsNotExist(err) {
			t.Errorf("the mapped realm is in the fixture's store/%s: %v", in, err)
		}
	}
	if strings.Contains(warnings, "/srv/umbrella/far") {
		t.Errorf("capture read the mapped realm:\n%s", warnings)
	}
	// The fixture generates, and the generated run names the generated project as its root.
	tpl, err := Load(fixture)
	if err != nil {
		t.Fatal(err)
	}
	gen := filepath.Join(t.TempDir(), "gen")
	if err := Generate(tpl, tinyState, -1, clock, gen); err != nil {
		t.Fatal(err)
	}
	if s := mustState(t, gen); s.Root != filepath.Join(gen, "proj") || s.Realms["far"].Dir != filepath.Join(gen, "store", "realms", "far") {
		t.Errorf("the generated run's root %s and realm dir %s", s.Root, s.Realms["far"].Dir)
	}
	// The fixture's own folder is a place too: . is @@ROOT@@.
	o.Map = []Map{{Old: "/srv/smoke", New: "."}, {Old: "/srv/umbrella", New: "store"}}
	fixture, _ = captureWarned(t, out, o)
	if p := readRunPaths(t, fixture); p.Root != "@@ROOT@@/proj" || p.Realms["far"].Dir != "@@ROOT@@/store/far" {
		t.Errorf("root %q, realm dir %q; want @@ROOT@@/proj and @@ROOT@@/store/far", p.Root, p.Realms["far"].Dir)
	}
}

// TestCaptureRealmInStore captures a run whose realm is a folder of the store that is not there, as a generated
// fixture's realms are when its store holds no copy of them: the viewer never reads a realm, so capture says nothing
// of its hash.
func TestCaptureRealmInStore(t *testing.T) {
	out := generated(t)
	s := mustState(t, out)
	s.Realms["near"] = run.RealmRecord{Version: "1.0.0", Dir: filepath.Join(out, "store", "realms", "near"), SHA256: strings.Repeat("0", 64)}
	if err := s.Save(run.Dir(filepath.Join(out, "proj"), tinyRun)); err != nil {
		t.Fatal(err)
	}
	fixture, warnings := captureWarned(t, out, tinyOptions(t))
	if strings.Contains(warnings, "near") || strings.Contains(warnings, "hashes to") {
		t.Errorf("capture warned of the realm:\n%s", warnings)
	}
	if got := readRunPaths(t, fixture).Realms["near"].Dir; got != "@@ROOT@@/store/realms/near" {
		t.Errorf("the realm near's dir %q; want @@ROOT@@/store/realms/near", got)
	}
}

// TestCaptureRealmOutside refuses a realm outside the store that is not the graph pack and is not mapped, whether
// its folder is there or not, and says to map it: a realm is no graph pack, so a copy in the store's graphs would
// make ygg doctor report an error the run never had. Nothing is written.
func TestCaptureRealmOutside(t *testing.T) {
	there := filepath.Join(t.TempDir(), "umbrella", "far")
	if err := os.MkdirAll(there, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(there, "pack.yaml"), []byte("name: far\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"not there": "/srv/umbrella/far", "there": there} {
		t.Run(name, func(t *testing.T) {
			out := generated(t)
			farRun(t, out)
			s := mustState(t, out)
			s.Realms["far"] = run.RealmRecord{Version: "1.0.0", Dir: dir, SHA256: strings.Repeat("0", 64)}
			if err := s.Save(run.Dir(filepath.Join(out, "proj"), tinyRun)); err != nil {
				t.Fatal(err)
			}
			o := tinyOptions(t)
			o.Map = []Map{{Old: "/srv/smoke/proj", New: "proj"}}
			dst := filepath.Join(t.TempDir(), "1")
			err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), dst, o)
			if err == nil || !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), "--map") {
				t.Errorf("Capture = %v; want a refusal that names %s and --map", err, dir)
			}
			if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Errorf("the refusal left %s: %v", dst, err)
			}
		})
	}
}

// TestCaptureMapRefuses refuses a map whose folder is not absolute, is one capture writes already, or is given twice,
// and one whose place is not a clean path of the fixture or is not in it. Nothing is written.
func TestCaptureMapRefuses(t *testing.T) {
	out := generated(t)
	farRun(t, out)
	for name, maps := range map[string][]Map{
		"a place the fixture lacks":   {{"/srv/smoke/proj", "store/nope"}},
		"a relative folder":           {{"srv/smoke/proj", "proj"}},
		"the root folder":             {{"/", "proj"}},
		"an absolute place":           {{"/srv/smoke/proj", "/proj"}},
		"a place above the fixture":   {{"/srv/smoke/proj", "../x"}},
		"an unclean place":            {{"/srv/smoke/proj", "proj/../store"}},
		"a placeholder":               {{"/srv/smoke/proj", "@@ROOT@@"}},
		"no place":                    {{"/srv/smoke/proj", ""}},
		"one folder twice":            {{"/srv/smoke/proj", "proj"}, {"/srv/smoke/proj", "store"}},
		"a folder of the project":     {{filepath.Join(out, "proj", "sub"), "store"}},
		"the store":                   {{filepath.Join(out, "store"), "proj"}},
		"a folder of the store":       {{filepath.Join(out, "store", "graphs"), "proj"}},
		"the config":                  {{filepath.Join(out, "factory.yaml"), "proj"}},
		"a folder of the pinned pack": {{filepath.Join(out, "store", "graphs", "tiny", "prompts"), "proj"}},
	} {
		t.Run(name, func(t *testing.T) {
			o := tinyOptions(t)
			o.Map = append(maps, Map{Old: "/srv/umbrella", New: "store"})
			dst := filepath.Join(t.TempDir(), "1")
			err := Capture(filepath.Join(out, "proj"), tinyRun, filepath.Join(out, "store"), dst, o)
			if err == nil {
				t.Fatal("no error")
			}
			if !strings.Contains(err.Error(), "--map") {
				t.Errorf("the refusal does not name --map: %v", err)
			}
			if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Errorf("the refusal left %s: %v", dst, err)
			}
			t.Log(err)
		})
	}
}
