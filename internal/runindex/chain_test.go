package runindex

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func umbrella(t *testing.T, dir, owner, origin string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "umbrella.yaml"), []byte("owner: "+owner+"\nvisibility: private\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q")
	if origin != "" {
		gitIn(t, dir, "remote", "add", "origin", origin)
	}
}

func TestChain(t *testing.T) {
	t.Parallel()
	top := filepath.Join(t.TempDir(), "company")
	umbrella(t, top, "example-org", "https://example.com/example-org/example-company.git")
	project := filepath.Join(top, "products", "studio")
	umbrella(t, project, "example-org", "git@example.com:example-org/example-studio.git")
	org, umb, product := Chain(project)
	if org != "example-org" || umb != "example-company" || product != "example-studio" {
		t.Errorf("Chain: %q %q %q; want example-org example-company example-studio", org, umb, product)
	}

	alone := filepath.Join(t.TempDir(), "alone")
	umbrella(t, alone, "example-org", "")
	if org, umb, product := Chain(alone); org != "example-org" || umb != "" || product != "" {
		t.Errorf("no origin, no parent: %q %q %q", org, umb, product)
	}

	// A folder with no git of its own takes no origin from a repo around it, and no umbrella.yaml gives no org.
	inner := filepath.Join(project, "plain")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	if org, umb, product := Chain(inner); org != "" || product != "" || umb != "example-studio" {
		t.Errorf("a plain folder: %q %q %q", org, umb, product)
	}
	if org, umb, product := Chain(filepath.Join(t.TempDir(), "missing")); org != "" || umb != "" || product != "" {
		t.Errorf("a missing folder: %q %q %q", org, umb, product)
	}
}

func TestBaseName(t *testing.T) {
	t.Parallel()
	for url, want := range map[string]string{
		"git@example.com:example-org/example-studio.git":  "example-studio",
		"https://example.com/example-org/example-studio":  "example-studio",
		"https://example.com/example-org/example-studio/": "example-studio",
		"/srv/git/example-studio.git":                     "example-studio",
		"example-studio.git":                              "example-studio",
		"":                                                "",
		".git":                                            "",
	} {
		if got := baseName(url); got != want {
			t.Errorf("baseName(%q) = %q, want %q", url, got, want)
		}
	}
}
