package credentials_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
)

const (
	inRepository = "endpoints or a credential's command may only be named in a config outside every repository: move the file out of the repository, and name it with --config"
	noPlace      = "endpoints or a credential's command may only be named in a config file whose place can be checked"
)

// naming is a config that names a credential's command.
func naming() *schema.Factory {
	return &schema.Factory{Endpoints: map[string]schema.Endpoint{schema.EndpointClaude: {Credential: &schema.CredentialSource{Command: []string{"op"}}}}}
}

// outsideDir is a temporary folder that lies in no git work tree. TMPDIR may point into one, and then nothing here
// can be "outside": the test is skipped, and says so.
func outsideDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			t.Skipf("the temporary folder %s lies in a git work tree (%s): set TMPDIR outside every repository", dir, d)
		}
		if d == filepath.Dir(d) {
			return dir
		}
	}
}

func mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func file(t *testing.T, path string) string {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func link(t *testing.T, target, path string) string {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	return path
}

// refused asserts CheckPlace's refusal of path, word for word.
func refused(t *testing.T, path string, f *schema.Factory) {
	t.Helper()
	err := credentials.CheckPlace(path, f)
	want := path + ": " + inRepository
	if err == nil || err.Error() != want {
		t.Errorf("CheckPlace(%s) = %v, want %q", path, err, want)
	}
	if !errors.Is(err, credentials.ErrInRepository) {
		t.Errorf("CheckPlace(%s) = %v, which is not ErrInRepository", path, err)
	}
}

func TestCheckPlace(t *testing.T) {
	t.Parallel()

	t.Run("outside", func(t *testing.T) {
		t.Parallel()
		base := outsideDir(t)
		mkdir(t, filepath.Join(base, "sibling", ".git")) // a repository beside the config holds nothing of it
		config := file(t, filepath.Join(base, "work", "factory.yaml"))
		if err := credentials.CheckPlace(config, naming()); err != nil {
			t.Errorf("CheckPlace = %v, want nil", err)
		}
	})

	t.Run("inside a repository", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		mkdir(t, filepath.Join(repo, ".git"))
		refused(t, file(t, filepath.Join(repo, "factory.yaml")), naming())
		refused(t, file(t, filepath.Join(repo, "a", "b", "factory.yaml")), naming())
		token := &schema.Factory{Trackers: []schema.FactoryTracker{{Project: "p", Token: &schema.CredentialSource{Command: []string{"op"}}}}}
		refused(t, filepath.Join(repo, "factory.yaml"), token)
	})

	// An endpoint says where the prompts and a credential go, also one that names no command.
	t.Run("endpoints with no command", func(t *testing.T) {
		t.Parallel()
		base, repo := outsideDir(t), t.TempDir()
		mkdir(t, filepath.Join(repo, ".git"))
		inside, out := file(t, filepath.Join(repo, "factory.yaml")), file(t, filepath.Join(base, "factory.yaml"))
		for _, f := range []*schema.Factory{
			{Endpoints: map[string]schema.Endpoint{schema.EndpointClaude: {}}},
			{Endpoints: map[string]schema.Endpoint{"home": {URL: "http://127.0.0.1:8080/v1"}}},
		} {
			refused(t, inside, f)
			refused(t, link(t, inside, filepath.Join(t.TempDir(), "to-repo.yaml")), f)
			refused(t, link(t, out, filepath.Join(mkdir(t, filepath.Join(repo, fmt.Sprint(len(f.Endpoints["home"].URL)))), "in-repo.yaml")), f)
			if err := credentials.CheckPlace(out, f); err != nil {
				t.Errorf("CheckPlace outside = %v, want nil", err)
			}
		}
	})

	t.Run("inside a linked work tree", func(t *testing.T) {
		t.Parallel()
		tree := t.TempDir()
		file(t, filepath.Join(tree, ".git")) // a linked work tree and a submodule have a .git file
		refused(t, file(t, filepath.Join(tree, "sub", "factory.yaml")), naming())
	})

	t.Run("through a link", func(t *testing.T) {
		t.Parallel()
		base, repo := outsideDir(t), t.TempDir()
		mkdir(t, filepath.Join(repo, ".git"))
		inside := file(t, filepath.Join(repo, "conf", "factory.yaml"))
		refused(t, link(t, inside, filepath.Join(base, "file-link.yaml")), naming())
		folder := link(t, filepath.Join(repo, "conf"), filepath.Join(base, "folder-link"))
		refused(t, filepath.Join(folder, "factory.yaml"), naming())
		// ".." after a link goes up from the link's target, not from the link: this is the file in the repository.
		file(t, filepath.Join(repo, "factory.yaml"))
		file(t, filepath.Join(base, "factory.yaml"))
		refused(t, folder+"/../factory.yaml", naming())
	})

	// Who can edit a link chooses the file it names: a link in a repository is refused wherever it points.
	t.Run("a link in a repository to an outside file", func(t *testing.T) {
		t.Parallel()
		base, repo := outsideDir(t), t.TempDir()
		mkdir(t, filepath.Join(repo, ".git"))
		out := file(t, filepath.Join(base, "out", "factory.yaml"))
		inLink := link(t, out, filepath.Join(repo, "factory.yaml"))
		refused(t, inLink, naming())
		// The same when the path as given is outside and a link on its way is not.
		refused(t, link(t, inLink, filepath.Join(base, "to-repo.yaml")), naming())
		folder := link(t, filepath.Dir(out), filepath.Join(mkdir(t, filepath.Join(repo, "sub")), "conf"))
		refused(t, filepath.Join(folder, "factory.yaml"), naming())
	})

	t.Run("a chain with the middle link in a repository", func(t *testing.T) {
		t.Parallel()
		base, repo := outsideDir(t), t.TempDir()
		mkdir(t, filepath.Join(repo, ".git"))
		out := file(t, filepath.Join(base, "factory.yaml"))
		middle := link(t, out, filepath.Join(repo, "middle.yaml"))
		refused(t, link(t, middle, filepath.Join(base, "first.yaml")), naming())
	})

	t.Run("links that are all outside", func(t *testing.T) {
		t.Parallel()
		base := outsideDir(t)
		file(t, filepath.Join(base, "real", "factory.yaml"))
		link(t, "real", filepath.Join(base, "folder"))                                                       // a relative folder link
		second := link(t, filepath.Join(base, "folder", "factory.yaml"), filepath.Join(base, "second.yaml")) // through it
		first := link(t, "second.yaml", filepath.Join(base, "first.yaml"))
		for _, path := range []string{first, second, base + "/folder/../real/factory.yaml"} {
			if err := credentials.CheckPlace(path, naming()); err != nil {
				t.Errorf("CheckPlace(%s) = %v, want nil", path, err)
			}
		}
	})

	t.Run("a link loop", func(t *testing.T) {
		t.Parallel()
		base := outsideDir(t)
		a := link(t, "b.yaml", filepath.Join(base, "a.yaml"))
		link(t, "a.yaml", filepath.Join(base, "b.yaml"))
		if err := credentials.CheckPlace(a, naming()); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("CheckPlace = %v, want a link loop", err)
		}
		if _, _, err := credentials.Load(a, adapters.All); !errors.Is(err, syscall.ELOOP) {
			t.Errorf("Load = %v, want a link loop", err)
		}
	})

	t.Run("no command", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		mkdir(t, filepath.Join(repo, ".git"))
		config := file(t, filepath.Join(repo, "factory.yaml"))
		plain := &schema.Factory{Trackers: []schema.FactoryTracker{{Project: "p", TokenEnv: "ACME_TOKEN"}}}
		for _, f := range []*schema.Factory{{}, plain} {
			if err := credentials.CheckPlace(config, f); err != nil {
				t.Errorf("CheckPlace = %v, want nil", err)
			}
		}
		if err := credentials.CheckPlace(filepath.Join(repo, "gone.yaml"), &schema.Factory{}); err != nil {
			t.Errorf("a file that is not there: CheckPlace = %v, want nil", err)
		}
	})

	t.Run("a file that is not there", func(t *testing.T) {
		t.Parallel()
		if err := credentials.CheckPlace(filepath.Join(t.TempDir(), "gone.yaml"), naming()); err == nil {
			t.Error("CheckPlace = nil for a file whose place cannot be told")
		}
	})
}

// serial: it changes the process's working folder
func TestCheckPlaceFromALinkedFolder(t *testing.T) {
	base, repo := outsideDir(t), t.TempDir()
	mkdir(t, filepath.Join(repo, ".git"))
	file(t, filepath.Join(repo, "conf", "factory.yaml"))
	t.Chdir(link(t, filepath.Join(repo, "conf"), filepath.Join(base, "cwd"))) // $PWD now names the link
	refused(t, "factory.yaml", naming())
}

const factory = "roles:\n  planner: { agent: scripted, model: none, options: { script: s.yaml } }\n" +
	"budget:\n  per_run: { tokens: 1, turns: 1 }\n  per_day: { tokens: 1, turns: 1 }\n"

const withCommand = "endpoints:\n  claude:\n    credential: {command: [op]}\n" + factory

func TestLoad(t *testing.T) {
	t.Parallel()
	base, repo := outsideDir(t), t.TempDir()
	mkdir(t, filepath.Join(repo, ".git"))
	write := func(path, text string) string {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	out := write(filepath.Join(base, "factory.yaml"), withCommand)
	inLink := link(t, out, filepath.Join(repo, "link.yaml"))
	plain := write(filepath.Join(repo, "plain.yaml"), factory)

	f, data, err := credentials.Load(out, adapters.All)
	if err != nil || !f.NamesCredentialCommand() || string(data) != withCommand {
		t.Errorf("Load outside = %v, %q, %v", f, data, err)
	}
	if f, _, err := credentials.Load(plain, adapters.All); err != nil || f == nil {
		t.Errorf("Load of a config with no command in a repository = %v, %v", f, err)
	}
	// The refusal names the path as it was given; the bytes come back, so a caller can still tell what it read.
	f, data, err = credentials.Load(inLink, adapters.All)
	want := inLink + ": " + inRepository
	if f != nil || string(data) != withCommand || err == nil || err.Error() != want {
		t.Errorf("Load through a link in a repository = %v, %q, %v; want %q", f, data, err, want)
	}
	// A file that is not there, or whose link leads nowhere, gives the error a plain read would give.
	for _, path := range []string{filepath.Join(base, "gone.yaml"), link(t, "gone.yaml", filepath.Join(base, "dangling.yaml"))} {
		_, wantErr := os.ReadFile(path)
		if _, _, err := credentials.Load(path, adapters.All); !errors.Is(err, fs.ErrNotExist) || err.Error() != wantErr.Error() {
			t.Errorf("Load(%s) = %v, want %v", path, err, wantErr)
		}
	}
	// A refusal of the config itself names the path as given, not the file a link leads to.
	bad := link(t, write(filepath.Join(base, "bad.yaml"), "nonsense: 1\n"), filepath.Join(base, "bad-link.yaml"))
	if _, _, err := credentials.Load(bad, adapters.All); err == nil || !strings.Contains(err.Error(), "bad-link.yaml") {
		t.Errorf("Load of a bad config = %v, want one that names bad-link.yaml", err)
	}
}

// pipe is a path to a pipe that holds text, as --config <(...) and /dev/stdin give one.
func pipe(t *testing.T, text string) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Skipf("no pipe: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if _, err := w.WriteString(text); err != nil { // far less than a pipe holds
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/proc/self/fd/%d", r.Fd())
	if _, err := os.Stat(path); err != nil {
		t.Skipf("this platform names no open file under /proc/self/fd: %v", err)
	}
	return path
}

// A pipe has no place to judge: its config loads when it names no command, and is refused when it names one.
func TestLoadFromAPipe(t *testing.T) {
	t.Parallel()

	t.Run("no command", func(t *testing.T) {
		t.Parallel()
		f, data, err := credentials.Load(pipe(t, factory), adapters.All)
		if err != nil || f == nil || string(data) != factory {
			t.Errorf("Load = %v, %q, %v; want the config", f, data, err)
		}
	})

	t.Run("a command", func(t *testing.T) {
		t.Parallel()
		path := pipe(t, withCommand)
		f, _, err := credentials.Load(path, adapters.All)
		want := path + ": " + noPlace
		if f != nil || err == nil || err.Error() != want || !errors.Is(err, credentials.ErrPlaceUnknown) {
			t.Errorf("Load = %v, %v; want %q", f, err, want)
		}
		again := pipe(t, withCommand)
		if err := credentials.CheckPlace(again, naming()); !errors.Is(err, credentials.ErrPlaceUnknown) {
			t.Errorf("CheckPlace = %v, want ErrPlaceUnknown", err)
		}
	})

	t.Run("endpoints with no command", func(t *testing.T) {
		t.Parallel()
		path := pipe(t, "endpoints: { claude: {} }\n"+factory)
		if f, _, err := credentials.Load(path, adapters.All); f != nil || err == nil || err.Error() != path+": "+noPlace {
			t.Errorf("Load = %v, %v; want %q", f, err, noPlace)
		}
	})

	t.Run("a bad config", func(t *testing.T) {
		t.Parallel()
		f, _, err := credentials.Load(pipe(t, "nonsense: 1\n"), adapters.All)
		if f != nil || err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Load = %v, %v; want the config's own refusal", f, err)
		}
	})
}

func TestLoadTakesOnlyTheBytesThatWereChecked(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "factory.yaml")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("mode: unattended\n")
	done := credentials.Expect(file, []byte("mode: key-points\n"))
	if _, data, err := credentials.Load(file, adapters.All); err == nil || !strings.Contains(err.Error(), "changed after ygg checked it") || data != nil {
		t.Errorf("Load() of other bytes = %q, %v; want a refusal", data, err)
	}
	write("mode: key-points\n")
	if _, data, _ := credentials.Load(file, adapters.All); string(data) != "mode: key-points\n" {
		t.Errorf("Load() of the bytes that were checked = %q", data)
	}
	credentials.Expect(file, []byte("mode: key-points\n"))() // a check within the command ends, and the first one holds
	write("mode: unattended\n")
	if _, _, err := credentials.Load(file, adapters.All); err == nil || !strings.Contains(err.Error(), "changed after ygg checked it") {
		t.Error("the end of a second check let other bytes in")
	}
	done()
	write("mode: unattended\n")
	if _, data, _ := credentials.Load(file, adapters.All); string(data) != "mode: unattended\n" {
		t.Errorf("Load() after done = %q", data)
	}
}

// LoadOld takes a config from before endpoints for a command that starts nothing from it. A tracker's token is still
// asked for with its command, so that command keeps the rule of the place.
func TestLoadOld(t *testing.T) {
	t.Parallel()
	base, repo := outsideDir(t), t.TempDir()
	mkdir(t, filepath.Join(repo, ".git"))
	old := "credentials:\n  claude: { command: [op] }\n" + factory
	tracker := old + "trackers:\n  - { project: a/b, kind: command, command: none, scope: a/b, token: { command: [op] } }\n"
	for _, c := range []struct {
		dir, text string
		refused   bool
	}{{base, old, false}, {repo, old, false}, {base, tracker, false}, {repo, tracker, true}, {repo, withCommand, true}} {
		path := filepath.Join(c.dir, "factory.yaml")
		if err := os.WriteFile(path, []byte(c.text), 0o600); err != nil {
			t.Fatal(err)
		}
		f, data, err := credentials.LoadOld(path, adapters.All)
		if c.refused != errors.Is(err, credentials.ErrInRepository) || c.refused != (f == nil) || string(data) != c.text {
			t.Errorf("LoadOld of %q in %s = %v, %v; want it refused: %v", c.text, c.dir, f, err, c.refused)
		}
	}
	path := filepath.Join(base, "factory.yaml")
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if f, _, err := credentials.Load(path, adapters.All); err == nil || f != nil {
		t.Errorf("Load of an old config = %v, %v; want it refused", f, err)
	}
}

// No gateway serves these addresses, so a config that names one starts nothing. A command that only cleans takes it.
func TestLoadRefusesAnAddressThatNoGatewayServes(t *testing.T) {
	t.Parallel()
	for address, want := range map[string]string{
		"https://localhost:8443/v1": "endpoints.home.url: a server on this machine is reached with http, not https",
		"https://127.0.0.1/v1":      "endpoints.home.url: a server on this machine is reached with http, not https",
		"http://[::1]:8080/v1":      "endpoints.home.url: an IPv6 address is not served: use the server's name, or its IPv4 address",
		"https://[2001:db8::1]/v1":  "endpoints.home.url: an IPv6 address is not served: use the server's name, or its IPv4 address",
		"http://localhost:8080/v1":  "",
		"http://127.0.0.1:8080/v1":  "",
		"https://models.example/v1": "",
	} {
		path := filepath.Join(outsideDir(t), "factory.yaml")
		text := "endpoints:\n  home: { url: \"" + address + "\", paid: false, models: { made-up: { context: 32768, output: 4096 } } }\n" + factory
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		f, _, err := credentials.Load(path, adapters.All)
		if want == "" {
			if err != nil || f == nil {
				t.Errorf("%s: Load = %v, want the config", address, err)
			}
		} else if f != nil || err == nil || err.Error() != path+": "+want {
			t.Errorf("%s: Load = %v, want %q", address, err, want)
		}
		if f, _, err := credentials.LoadOld(path, adapters.All); err != nil || f == nil {
			t.Errorf("%s: LoadOld = %v, want the config", address, err)
		}
	}
}
