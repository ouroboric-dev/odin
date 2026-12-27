package tree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/odin/internal/git"
)

// AgainstOrigin is the relative address of a submodule against origin, by the rule of git submodule init. ok is false when it has more ../
// than origin has parts.
func AgainstOrigin(origin, address string) (_ string, ok bool) {
	origin = strings.TrimSuffix(origin, "/")
	between := "/"
	for {
		if rest, is := strings.CutPrefix(address, "./"); is {
			address = rest
			continue
		}
		rest, is := strings.CutPrefix(address, "../")
		if !is {
			return strings.TrimSuffix(origin+between+address, "/"), true
		}
		address = rest
		i := strings.LastIndex(origin, "/")
		if i < 0 {
			if i = strings.LastIndex(origin, ":"); i < 0 { // git@host:name.git
				return "", false
			}
			between = ":"
		}
		origin = origin[:i]
	}
}

// A Repository is a child of an umbrella, and the addresses that the tree has for it.
type Repository struct {
	Path      string    // as Node.Path
	Addresses []Address // of .gitmodules, and of the origin of its git folder when it is checked out
}

// Repositories are the children of the umbrella n that its .gitmodules names. It reads what the umbrella and its git folder hold, and runs nothing in a child.
func Repositories(ctx context.Context, n Node) ([]Repository, error) {
	if n.Umbrella == nil || len(n.Umbrella.Children) == 0 {
		return nil, nil
	}
	origin, err := originOf(ctx, n.GitDir)
	if err != nil {
		return nil, err
	}
	if origin == "" {
		origin = n.Dir // as git takes it
	}
	var out []Repository
	for _, p := range n.Umbrella.Paths() {
		_, address, err := submodule(ctx, n.Dir, p)
		if none := (noSubmodule{}); errors.As(err, &none) {
			continue // it has no address yet, and a run refuses it when it needs it
		}
		if err != nil {
			return nil, err
		}
		r := Repository{Path: filepath.ToSlash(filepath.Join(n.Path, p))}
		if strings.HasPrefix(address, "./") || strings.HasPrefix(address, "../") {
			address, _ = AgainstOrigin(origin, address)
		}
		c, err := child(ctx, n, p, false)
		if err != nil {
			return nil, err
		}
		own := ""
		if c.Present {
			if own, err = originOf(ctx, c.GitDir); err != nil {
				return nil, err
			}
		}
		for _, a := range []string{address, own} {
			if a != "" {
				r.Addresses = append(r.Addresses, ParseAddress(a))
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// originOf is the address that the repository of gitDir fetches from, "" for none.
func originOf(ctx context.Context, gitDir string) (string, error) {
	file := filepath.Join(gitDir, "config")
	if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	urls, err := git.Run(ctx, gitDir, "config", "-f", file, "--get-all", "remote.origin.url")
	if err != nil && !strings.Contains(err.Error(), "exit status 1") { // exit 1: it has none
		return "", fmt.Errorf("the origin of %s: %w", gitDir, err)
	}
	first, _, _ := strings.Cut(urls, "\n")
	return first, nil
}

// otherNames are hosts that serve ssh at the port of https for another host.
var otherNames = map[string]string{"ssh.github.com": "github.com", "altssh.gitlab.com": "gitlab.com", "altssh.bitbucket.org": "bitbucket.org"}

// An Address is where a repository is, in the one form that the addresses of the same repository share, and what can still tell two apart.
// What an ssh config or insteadOf calls a host is not known here.
type Address struct {
	at     string // the host and the path, or the real path of a folder: no letter case, .git or slash at the end
	query  string // of an address that has one: some hosts name the repository there
	scheme string
	port   string // "" for none given
	user   string // the ssh user whose home the path starts from, "" when it starts elsewhere or the user is git
	home   bool   // the path is from the home of an ssh user
}

// Same reports whether a and b are one repository. One host can serve one repository at a port for https and at another for ssh, so two ports
// tell something only in one scheme, and only when both are given. A user tells something only where the path is from the user's home: elsewhere it is who asks.
func (a Address) Same(b Address) bool {
	switch {
	case a.at != b.at || a.query != b.query:
		return false
	case a.scheme == b.scheme && a.port != "" && b.port != "" && a.port != b.port:
		return false
	}
	return !a.home || !b.home || a.user == b.user
}

// ParseAddress reads the address of a submodule or an origin. It keeps no password.
func ParseAddress(address string) Address {
	scheme, rest, ok := strings.Cut(address, "://")
	var a Address
	var host, at string
	switch {
	case ok && strings.EqualFold(scheme, "file"):
		if i := strings.Index(rest, "/"); i > 0 { // file://localhost/a
			rest = rest[i:]
		}
		if p, err := url.PathUnescape(rest); err == nil {
			rest = p
		}
		return Address{at: plainFolder(rest)}
	case ok:
		a.scheme = strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(scheme), "git+"), "+git")
		host, at, _ = strings.Cut(rest, "/")
		at, _, _ = strings.Cut(at, "#")
		at, a.query, _ = strings.Cut(at, "?")
		if p, err := url.PathUnescape(at); err == nil {
			at = p
		}
		a.home = a.scheme == "ssh" && strings.HasPrefix(at, "~/")
	default:
		if host, at, ok = strings.Cut(address, ":"); !ok || strings.Contains(host, "/") {
			return Address{at: plainFolder(address)}
		}
		a.scheme, a.home = "ssh", !strings.HasPrefix(at, "/")
	}
	if i := strings.LastIndex(host, "@"); i >= 0 {
		a.user, _, _ = strings.Cut(host[:i], ":")
		host = host[i+1:]
	}
	if !a.home || a.user == "git" {
		a.user = ""
	}
	if i := strings.LastIndex(host, ":"); i > strings.LastIndex(host, "]") {
		host, a.port = host[:i], host[i+1:]
	}
	if a.home {
		at = strings.TrimPrefix(at, "~/")
	}
	host = strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(host), "."), "www.")
	if name := otherNames[host]; name != "" {
		host, a.port = name, ""
	}
	for _, shared := range otherNames { // such a host has no homes: each user gets the same path
		if host == shared {
			a.home, a.user = false, ""
		}
	}
	at = strings.ToLower(path.Clean("/" + at))
	a.at = host + strings.TrimRight(strings.TrimSuffix(at, ".git"), "/")
	return a
}

// plainFolder is the real path of the git folder that git finds for the folder p, p itself when there is none.
func plainFolder(p string) string {
	p = filepath.Clean(p)
	for _, q := range []string{filepath.Join(p, ".git"), p, p + ".git"} {
		if _, err := os.Stat(filepath.Join(q, "HEAD")); err != nil {
			continue
		}
		if real, err := filepath.EvalSymlinks(q); err == nil {
			return real
		}
	}
	return p
}
