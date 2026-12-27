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
	Path      string   // as Node.Path
	Addresses []string // as SameAddress compares them: of .gitmodules, and of the origin of its git folder when it is checked out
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
				r.Addresses = append(r.Addresses, plainAddress(a))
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

// plainAddress is address in the one form that every address of the same repository has: the host and the path, with no scheme, user, password,
// port, letter case, .git or slash at the end. One host can serve one repository at a port for https and at another for ssh, so a port
// tells nothing. A folder of this machine is its real path. What an ssh config or insteadOf calls a host is not known here.
func plainAddress(address string) string {
	scheme, rest, ok := strings.Cut(address, "://")
	host, at := "", ""
	switch {
	case ok && strings.EqualFold(scheme, "file"):
		if i := strings.Index(rest, "/"); i > 0 { // file://localhost/a
			rest = rest[i:]
		}
		if p, err := url.PathUnescape(rest); err == nil {
			rest = p
		}
		return plainFolder(rest)
	case ok:
		host, at, _ = strings.Cut(rest, "/")
		at, _, _ = strings.Cut(at, "?")
		at, _, _ = strings.Cut(at, "#")
		if p, err := url.PathUnescape(at); err == nil {
			at = p
		}
		host = host[strings.LastIndex(host, "@")+1:]
		if i := strings.LastIndex(host, ":"); i > strings.LastIndex(host, "]") {
			host = host[:i]
		}
	default:
		if host, at, ok = strings.Cut(address, ":"); !ok || strings.Contains(host, "/") {
			return plainFolder(address)
		}
		host = host[strings.LastIndex(host, "@")+1:]
	}
	host = strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(host), "."), "www.")
	if name := otherNames[host]; name != "" {
		host = name
	}
	at = strings.ToLower(path.Clean("/" + at))
	return host + strings.TrimRight(strings.TrimSuffix(at, ".git"), "/")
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
