package tree

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPlainAddress(t *testing.T) {
	t.Parallel()
	const want = "example.org/studio/api"
	for _, a := range []string{
		"https://example.org/studio/api", "https://example.org/studio/api.git", "https://example.org/studio/api/", "https://example.org/studio/api.git/",
		"https://Example.ORG/Studio/API.git", "https://user:word@example.org/studio/api", "https://example.org:3000/studio/api", "http://example.org//studio/./api",
		"https://example.org/studio/%61pi", "https://www.example.org/studio/api", "https://example.org./studio/api", "https://example.org/studio/api?x=1#y",
		"ssh://git@example.org/studio/api.git", "ssh://git@example.org:2222/studio/api", "git+ssh://example.org/studio/api", "git://example.org/studio/api",
		"git@example.org:studio/api.git", "git@example.org:/studio/api", "example.org:Studio/api/",
	} {
		if got := plainAddress(a); got != want {
			t.Errorf("plainAddress(%q) = %q, want %q", a, got, want)
		}
	}
	if a, b := plainAddress("ssh://git@ssh.github.com:443/studio/api.git"), plainAddress("https://github.com/studio/api"); a != b {
		t.Errorf("%q and %q are one repository", a, b)
	}
	for _, a := range []string{"https://example.org/studio/api2", "https://example.org/other/api", "https://example.com/studio/api", "git@example.org:api", "/studio/api"} {
		if got := plainAddress(a); got == want {
			t.Errorf("plainAddress(%q) = %q, which is another repository", a, got)
		}
	}
}

func TestPlainAddressOfAFolder(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"api.git", "web/.git", "Web/.git"} {
		if err := os.MkdirAll(filepath.Join(dir, p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, p, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(dir, "api.git"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for a, want := range map[string]string{
		"api.git": "api.git", "api": "api.git", "api.git/": "api.git", "link": "api.git", "x/../api": "api.git",
		"web": "web/.git", "web/.git": "web/.git", "Web": "Web/.git", "none": "none",
	} {
		for _, scheme := range []string{"", "file://", "file://localhost"} {
			if got := plainAddress(scheme + dir + "/" + a); got != filepath.Join(dir, want) {
				t.Errorf("plainAddress(%s%s) = %q, want %q", scheme, a, got, want)
			}
		}
	}
}
