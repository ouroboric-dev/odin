package graphserve

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/graphmap"
)

// servePrompt gives the text of the prompt a run gives the session of one node (spec §3.5): pack names a pack as in
// api/view, node is a node id or a reviewer's session key, and realm names the realm whose implementer prompt a loop
// with realm: leaf takes. The path comes from the graph the server parses, never from a value of the request.
func (s *Server) servePrompt(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	names, nodes, realms := q["pack"], q["node"], q["realm"]
	if len(names) != 1 || len(nodes) != 1 || len(realms) > 1 {
		fail(w, http.StatusNotFound, errors.New("name one pack, one node, and at most one realm"))
		return
	}
	dir, code, err := s.packDir(names[0])
	if err != nil {
		fail(w, code, err)
		return
	}
	realmName := ""
	if len(realms) == 1 {
		realmName = realms[0]
	}
	// A realm the store lacks is a 404 even when the node does not use it.
	var realmDir, implementer string
	if realmName != "" {
		loaded, code, err := s.previewRealm(realmName)
		if err != nil {
			fail(w, code, err)
			return
		}
		realmDir = loaded.Dir
		if loaded.Pack.Leaf != nil {
			implementer = loaded.Pack.Leaf.Implementer
		}
	}
	g, code, err := parsedGraph(dir)
	if err != nil {
		fail(w, code, err)
		return
	}
	n, rev, ok := findSession(g.Nodes, nodes[0])
	if !ok {
		fail(w, http.StatusNotFound, fmt.Errorf("the graph has no node or reviewer called %q", nodes[0]))
		return
	}
	root, of, rel := dir, "pack", ""
	switch {
	case rev != nil:
		rel = rev.Prompt
	case n.Prompt != "":
		rel = n.Prompt
	case n.Kind == schema.KindLoop && n.RealmFrom == schema.RealmLeaf:
		if realmName == "" {
			fail(w, http.StatusNotFound, fmt.Errorf("node %s takes its prompt from a realm: name one", n.ID))
			return
		}
		if implementer == "" {
			fail(w, http.StatusNotFound, fmt.Errorf("the realm %s has no implementer prompt", realmName))
			return
		}
		root, of, rel = realmDir, "realm", implementer
	default:
		fail(w, http.StatusNotFound, fmt.Errorf("node %s has no prompt", n.ID))
		return
	}
	text, err := graphmap.ReadFile(root, rel, of)
	if errors.Is(err, fs.ErrNotExist) {
		err = fmt.Errorf("node %s: the prompt %s is not a file of the %s", nodes[0], rel, of)
	}
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(text)
}

// parsedGraph is the graph of the pack in dir as the contract parses it, from the bytes of the graph file that
// graphmap.GraphText reads (a regular file of the pack, within its limit) and no other file of the pack: no prompt
// is opened, so a prompt that is a link is not followed, and neither CheckPrompts nor the model's mapping runs. A
// pack.yaml the contract refuses, a graph file that is not there and a graph that does not parse have no nodes: the
// status is 404, with the refusal's words. A prompt that cannot be read is for graphmap.ReadFile to say, with a
// status of its own.
func parsedGraph(dir string) (*schema.Graph, int, error) {
	pack, text, err := graphmap.GraphText(dir)
	var refusal *graphmap.Refusal
	switch {
	case errors.As(err, &refusal), errors.Is(err, fs.ErrNotExist):
		return nil, http.StatusNotFound, err
	case err != nil:
		return nil, http.StatusUnprocessableEntity, err
	}
	g, err := graphmap.Parse(dir, filepath.Join(dir, pack.Graph), text)
	if err != nil {
		return nil, http.StatusNotFound, err
	}
	return g, 0, nil
}

// findSession finds the node with the id key, at any depth, or the reviewer whose session key is key (SessionKey of
// its loop), by comparing with the names the graph holds.
func findSession(nodes []schema.Node, key string) (*schema.Node, *schema.Reviewer, bool) {
	for i := range nodes {
		n := &nodes[i]
		if n.ID == key {
			return n, nil, true
		}
		for j := range n.Reviewers {
			if n.SessionKey(n.Reviewers[j]) == key {
				return n, &n.Reviewers[j], true
			}
		}
		if f, rev, ok := findSession(n.Body, key); ok {
			return f, rev, true
		}
	}
	return nil, nil, false
}
