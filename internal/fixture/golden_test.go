package fixture

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// goldenRoot is the text written for @@ROOT@@ in the golden generations.
const goldenRoot = "/fixture-root"

// fixturesDir is the folder of Impeccable's fixtures, <id>/<version> in it, from this package's folder.
const fixturesDir = "../../testdata/impeccable/fixtures"

// committedFixtures is the folder of every fixture in fixturesDir. It fails the test when there is none.
func committedFixtures(t *testing.T) []string {
	t.Helper()
	dirs, err := filepath.Glob(filepath.Join(fixturesDir, "*", "*", "fixture.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Fatalf("no fixture in %s", fixturesDir)
	}
	for i := range dirs {
		dirs[i] = filepath.Dir(dirs[i])
	}
	return dirs
}

// TestGolden generates each state of every fixture with a fixed clock and the state's default since, and compares
// its Digest with the fixture.yaml's golden.
//
// A merged version and its golden never change (design §9.1). Before the version is merged, store the digest this
// test logs. After it is merged, never change it: a change that moves a digest, of the template or of odin's run
// format, makes a new version, <id>/<n+1>.
//
// The output folder's path would be written into the files and hashed into others (@@ROOT@@, @@SHA256:...@@), so
// the generation is given a fixed text for @@ROOT@@: the digest does not depend on the machine or the temp folder.
func TestGolden(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, dir := range committedFixtures(t) {
		tpl, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.ToSlash(filepath.Join(filepath.Base(filepath.Dir(dir)), filepath.Base(dir)))
		for state := range tpl.States {
			t.Run(name+"/"+state, func(t *testing.T) {
				out := filepath.Join(t.TempDir(), "out")
				if err := tpl.generate(state, -1, now, out, goldenRoot); err != nil {
					t.Fatal(err)
				}
				got, err := Digest(out)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("digest of %s: %s", state, got)
				switch want := tpl.Golden[state]; {
				case want == "":
					t.Errorf("%s/fixture.yaml stores no golden for %s; before the version is merged, store %s", dir, state, got)
				case got != want:
					t.Errorf("digest %s, %s/fixture.yaml's golden %s. A merged version and its golden never change: "+
						"make %s/%d with the change, and leave %s as it is", got, dir, want, tpl.ID, tpl.Version+1, name)
				}
			})
		}
	}
}

// TestStatesAreNamed checks that every state of every fixture is a name of states.yaml, the shared list (design
// §9.3).
func TestStatesAreNamed(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(fixturesDir, "..", "states.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var shared map[string]string
	if err := yaml.Unmarshal(data, &shared); err != nil {
		t.Fatal(err)
	}
	for _, dir := range committedFixtures(t) {
		tpl, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		for state := range tpl.States {
			if shared[state] == "" {
				t.Errorf("%s: the state %s is not in states.yaml; add it there with what it means", dir, state)
			}
		}
	}
}
