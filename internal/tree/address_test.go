package tree

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAddressesOfOneRepository(t *testing.T) {
	t.Parallel()
	const one = "https://example.org/studio/api"
	for _, a := range []string{
		one, one + ".git", one + "/", one + ".git/",
		"https://Example.ORG/Studio/API.git", "https://user:word@example.org/studio/api", "https://example.org:3000/studio/api", "http://example.org//studio/./api",
		"https://example.org/studio/%61pi", "https://www.example.org/studio/api", "https://example.org./studio/api", one + "#y",
		"ssh://git@example.org/studio/api.git", "ssh://git@example.org:2222/studio/api", "git+ssh://example.org/studio/api", "git://example.org/studio/api",
		"git@example.org:studio/api.git", "git@example.org:/studio/api", "example.org:Studio/api/", "alice@example.org:studio/api",
	} {
		if !ParseAddress(a).Same(ParseAddress(one)) || !ParseAddress(one).Same(ParseAddress(a)) {
			t.Errorf("%s is not taken for %s", a, one)
		}
	}
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"ssh://git@ssh.github.com:443/studio/api.git", "https://github.com/studio/api", true},
		{"ssh://git@ssh.github.com:443/studio/api.git", "ssh://git@github.com:22/studio/api.git", true},
		{one, one + "2", false},
		{one, "https://example.org/other/api", false},
		{one, "https://example.com/studio/api", false},
		{one, "git@example.org:api", false},
		{one, "/studio/api", false},
		// Two ports of one scheme are two servers. Of two schemes they are two doors of one.
		{"https://example.org:3000/studio/api", "https://example.org:4000/studio/api", false},
		{"ssh://git@example.org:22/studio/api", "ssh://git@example.org:2222/studio/api", false},
		{"https://example.org:3000/studio/api", "ssh://git@example.org:2222/studio/api", true},
		{"ssh://git@example.org:2222/studio/api", "git@example.org:studio/api", true},
		{"https://example.org/git?repo=api", "https://example.org/git?repo=web", false},
		{"https://example.org/git?repo=api", "https://user@example.org/git?repo=api", true},
		// The path is from the home of the user, so it is another folder.
		{"alice@example.org:site.git", "bob@example.org:site.git", false},
		{"alice@example.org:site.git", "git@example.org:site.git", false},
		{"alice@example.org:site.git", "alice@example.org:site", true},
		{"alice@example.org:site.git", "ssh://alice@example.org/~/site.git", true},
		{"ssh://alice@example.org/~/site.git", "ssh://bob@example.org/~/site.git", false},
		// A host that serves many people's repositories has no homes: the path is the same for each user.
		{"alice@github.com:studio/api.git", "git@github.com:studio/api", true},
		{"alice@github.com:studio/api.git", "bob@ssh.github.com:studio/api", true},
		{"ssh://alice@gitlab.com/~/studio/api", "https://gitlab.com/studio/api", true},
		{"alice@bitbucket.org:studio/api.git", "bob@bitbucket.org:studio/web.git", false},
		// Here it is who asks for the same folder.
		{"alice@example.org:/srv/site.git", "bob@example.org:/srv/site.git", true},
		{"https://alice@example.org/studio/api", "https://bob@example.org/studio/api", true},
	} {
		if got := ParseAddress(c.a).Same(ParseAddress(c.b)); got != c.same || ParseAddress(c.b).Same(ParseAddress(c.a)) != got {
			t.Errorf("%s and %s: one repository = %v, want %v", c.a, c.b, got, c.same)
		}
	}
}

func TestTheAddressOfAFolder(t *testing.T) {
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
			if got := ParseAddress(scheme + dir + "/" + a).at; got != filepath.Join(dir, want) {
				t.Errorf("ParseAddress(%s%s) = %q, want %q", scheme, a, got, want)
			}
		}
	}
}
