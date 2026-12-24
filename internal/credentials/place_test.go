package credentials_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
)

// naming is a config that names a credential's command.
func naming() *schema.Factory {
	return &schema.Factory{Credentials: map[string]schema.CredentialSource{schema.CredentialClaude: {Command: []string{"op"}}}}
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
	want := path + ": a credential's command may only be named in a config outside every repository"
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
		// The link lies in the repository, the file it names does not.
		out := file(t, filepath.Join(base, "out.yaml"))
		if err := credentials.CheckPlace(link(t, out, filepath.Join(repo, "out-link.yaml")), naming()); err != nil {
			t.Errorf("a link out of a repository: CheckPlace = %v, want nil", err)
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
