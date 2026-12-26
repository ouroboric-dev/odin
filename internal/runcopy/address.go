package runcopy

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
)

// Address is raw, an address of a repository, as a copy and a run's records may hold it, or "" when they may not hold it
// at all. A password is taken out, and the whole user part of an address that does not go over ssh, since a token can
// stand there. What is left must have the form of an address in delivery.json, which schema.Delivery judges.
func Address(raw string) string {
	address := withoutSecret(raw)
	const run = "20000101-000000-000000"
	commit := strings.Repeat("1", 40)
	made := schema.Delivery{Version: 1, Run: run, Repositories: []schema.DeliveredRepo{{Path: projectPath, Kind: "umbrella",
		State: "pending", Branch: "ygg/" + run, Base: commit, Landed: commit, GitDir: "/", Address: address}}}
	if _, err := made.Encode(); err != nil {
		return ""
	}
	return address
}

func withoutSecret(raw string) string {
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		return raw // a folder, or git@host:path
	}
	host, path := rest, ""
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		host, path = rest[:i], rest[i:]
	}
	i := strings.LastIndex(host, "@")
	if i < 0 {
		return raw
	}
	user, _, _ := strings.Cut(host[:i], ":")
	host = host[i+1:]
	switch scheme {
	case "ssh", "git+ssh", "ssh+git":
		if user != "" {
			host = user + "@" + host
		}
	}
	return scheme + "://" + host + path
}

// lastPart is the last part of address without .git, as git names a clone's folder. The .git of a repository's own git
// folder is no part.
func lastPart(address string) string {
	address = strings.TrimRight(address, "/")
	address = strings.TrimRight(strings.TrimSuffix(address, "/.git"), "/")
	i := strings.LastIndex(address, "/")
	if i < 0 {
		i = strings.LastIndex(address, ":") // git@host:name.git
	}
	return strings.TrimSuffix(address[i+1:], ".git")
}

// LeafAddress is where the leaf at path, which is not checked out, is pushed to: its address in the .gitmodules of the run's start
// commit, read in the operator's repository, a relative one resolved against the origin there. What host git may not reach, or what
// holds a password or a token, is an error, which does not repeat it.
func (c *Copy) LeafAddress(ctx context.Context, path string) (string, error) {
	modules, err := submodules(ctx, c.GitDir, c.Start)
	if err != nil {
		return "", err
	}
	m, what := modules[path], "its address in .gitmodules"
	address := m.address
	if m.relative() {
		origin, err := originOf(ctx, c.GitDir)
		if err != nil {
			return "", err
		}
		if origin == "" {
			origin = c.Project // as git takes it
		} else {
			what = "the project's origin, which its address in .gitmodules is relative to,"
			if err := git.CheckURL(origin); err != nil {
				return "", fmt.Errorf("%s is refused: %w", what, err)
			}
		}
		var ok bool
		if address, ok = againstOrigin(origin, m.address); !ok {
			return "", errors.New("its address in .gitmodules leads out of the project's origin, which it is relative to")
		}
		if i := strings.IndexAny(address, "/:"); i < 0 || address[i] == '/' {
			if !filepath.IsAbs(address) {
				address = filepath.Join(c.Project, address)
			}
		}
	}
	if err := git.CheckURL(address); err != nil {
		return "", fmt.Errorf("%s is refused: %w", what, err)
	}
	if Address(address) != address {
		return "", fmt.Errorf("%s is refused: it holds a password or a token, or a host that git could read as an option", what)
	}
	return address, nil
}

// againstOrigin is the relative address of a submodule against origin, by the rule of git submodule init. ok is false when it has more ../
// than origin has parts.
func againstOrigin(origin, address string) (_ string, ok bool) {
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
