// Package startertest builds Example Studio for the starter's tests: a realm store with fixture copies of the runtime
// realm niflheim-local and the build realms helheim-go and midgard-react, a factory.yaml that names the store, and a
// product umbrella with an API leaf and a web leaf that consumes it, each a git repo with its dev container committed.
package startertest

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ouroboric-dev/odin/internal/git"
)

// Fixture is Example Studio, built in temporary folders.
type Fixture struct {
	Umbrella string // the product umbrella, a git repo: <tmp>/example-studio
	Config   string // a factory.yaml whose realms.dir is Store
	Store    string // the realm store
}

// Umbrella is Example Studio's umbrella.yaml, in the client gallery's shape.
const Umbrella = `root: true
owner: example-studio
visibility: private
graph: software
graph_version: 0.1.0
runtime: niflheim-local
runtime_version: 0.2.0
children:
  repos/api:
    kind: leaf
    owner: example-studio
    visibility: private
    realm: helheim-go
    realm_version: 0.2.0
  repos/web:
    kind: leaf
    owner: example-studio
    visibility: private
    realm: midgard-react
    realm_version: 0.2.0
    consumes:
      - repos/api
`

// The leaves' dev container images (made-up digests).
const (
	APIImage = "docker.io/library/golang:1.26@sha256:3333333333333333333333333333333333333333333333333333333333333333"
	WebImage = "mcr.microsoft.com/devcontainers/javascript-node:24@sha256:4444444444444444444444444444444444444444444444444444444444444444"
)

// Testdata is the folder of the fixture realms and the golden files: internal/starter/testdata.
func Testdata() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "testdata")
}

// DevContainer is the body of a leaf's .devcontainer/devcontainer.json, named name, in image.
func DevContainer(name, image string) string {
	return "{\n  \"name\": \"" + name + "\",\n  \"image\": \"" + image + "\"\n}\n"
}

// Realm returns the files of the fixture realm name (one of internal/starter/testdata/realms), by slash path from
// the realm's folder, for a test that writes its own realm store.
func Realm(t testing.TB, name string) map[string]string {
	t.Helper()
	dir := os.DirFS(filepath.Join(Testdata(), "realms", name))
	files := map[string]string{}
	err := fs.WalkDir(dir, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(dir, p)
		files[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Build makes Example Studio with umbrella.yaml as given (Umbrella for the standard one).
func Build(t testing.TB, umbrella string) Fixture {
	t.Helper()
	base := t.TempDir()
	f := Fixture{Umbrella: filepath.Join(base, "example-studio"), Config: filepath.Join(base, "factory.yaml"), Store: filepath.Join(base, "realms")}
	if err := os.CopyFS(f.Store, os.DirFS(filepath.Join(Testdata(), "realms"))); err != nil {
		t.Fatal(err)
	}
	Write(t, f.Config, "roles:\n  planner: { agent: scripted, model: none, options: { script: none } }\n"+
		"budget:\n  per_run: { tokens: 1, turns: 1 }\n  per_day: { tokens: 1, turns: 1 }\n"+
		"realms:\n  dir: "+f.Store+"\n")
	Repo(t, f.Umbrella, map[string]string{"umbrella.yaml": umbrella, "README.md": "# Example Studio\n"})
	Repo(t, filepath.Join(f.Umbrella, "repos", "api"), map[string]string{"README.md": "# api\n",
		".devcontainer/devcontainer.json": DevContainer("api", APIImage)})
	Repo(t, filepath.Join(f.Umbrella, "repos", "web"), map[string]string{"README.md": "# web\n",
		".devcontainer/devcontainer.json": DevContainer("web", WebImage)})
	return f
}

// Repo makes dir a git repo with files committed, by path.
func Repo(t testing.TB, dir string, files map[string]string) {
	t.Helper()
	Git(t, filepath.Dir(dir), "init", "-q", dir)
	for p, body := range files {
		Write(t, filepath.Join(dir, filepath.FromSlash(p)), body)
		Git(t, dir, "add", "--", p)
	}
	Git(t, dir, "commit", "-q", "-m", "fixture")
}

// Git runs git in dir.
func Git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	out, err := git.Run(context.Background(), dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Write writes a file, making its folders.
func Write(t testing.TB, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
