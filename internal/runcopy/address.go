package runcopy

import (
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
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
