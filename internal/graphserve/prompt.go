package graphserve

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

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
	root, rel := dir, ""
	switch {
	case rev != nil:
		rel = rev.Prompt
	case n.Prompt != "":
		rel = n.Prompt
	case n.Kind == schema.KindLoop && n.RealmFrom == "leaf":
		if realmName == "" {
			fail(w, http.StatusNotFound, fmt.Errorf("node %s takes its prompt from a realm: name one", n.ID))
			return
		}
		if implementer == "" {
			fail(w, http.StatusNotFound, fmt.Errorf("the realm %s has no implementer prompt", realmName))
			return
		}
		root, rel = realmDir, implementer
	default:
		fail(w, http.StatusNotFound, fmt.Errorf("node %s has no prompt", n.ID))
		return
	}
	text, err := readInside(root, rel)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write(text)
}

// parsedGraph is the graph of the pack in dir as the contract parses it. The view's text is the graph file as
// graphmap read it (a regular file of the pack, within its limit). A pack whose files the view refuses before the
// graph, or whose graph does not parse, has no nodes: the status is 404, with the refusal's words. CheckPrompts is
// not run: a prompt that cannot be read is for readInside to say, with a status of its own.
func parsedGraph(dir string) (*schema.Graph, int, error) {
	v, err := graphmap.Build(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, http.StatusNotFound, err
	case err != nil:
		return nil, http.StatusUnprocessableEntity, err
	case v.Text == "":
		return nil, http.StatusNotFound, errors.New(v.Verdict.Contract.Refusal)
	}
	pack, err := schema.LoadPack(v.Pack.Dir)
	if err != nil {
		return nil, http.StatusNotFound, err
	}
	g, err := schema.ParseGraph(filepath.Join(v.Pack.Dir, pack.Graph), []byte(v.Text))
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

// readInside reads the file rel of the folder dir as the graph editor reads a file of a pack: a path that stays
// inside dir, whose every part is a real folder or, last, a regular file (Lstat, so a link is refused and nothing
// behind it is read), of at most graphmap.MaxGraph bytes. The read goes through an os.Root of dir as well.
func readInside(dir, rel string) ([]byte, error) {
	file := filepath.Join(dir, rel)
	if !filepath.IsLocal(rel) {
		return nil, fmt.Errorf("%s is not a path inside %s", rel, dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	parts := strings.Split(filepath.Clean(rel), string(filepath.Separator))
	for i := range parts {
		at := filepath.Join(parts[:i+1]...)
		info, err := root.Lstat(at)
		if err != nil {
			return nil, err
		}
		last := i == len(parts)-1
		switch mode := info.Mode(); {
		case mode&fs.ModeSymlink != 0:
			return nil, fmt.Errorf("%s is a symbolic link: the graph editor reads only a regular file of the pack", filepath.Join(dir, at))
		case !last && !mode.IsDir():
			return nil, fmt.Errorf("%s is not a folder", filepath.Join(dir, at))
		case last && mode.IsDir():
			return nil, fmt.Errorf("%s is a folder: the graph editor reads only a regular file of the pack", file)
		case last && !mode.IsRegular():
			return nil, fmt.Errorf("%s is not a regular file: the graph editor reads only a regular file of the pack", file)
		case last && info.Size() > graphmap.MaxGraph:
			return nil, fmt.Errorf("%s is over %d bytes, the most the graph editor reads of a file", file, graphmap.MaxGraph)
		}
	}
	f, err := root.Open(filepath.Clean(rel))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	text, err := io.ReadAll(io.LimitReader(f, graphmap.MaxGraph+1))
	if err != nil {
		return nil, err
	}
	if len(text) > graphmap.MaxGraph {
		return nil, fmt.Errorf("%s is over %d bytes, the most the graph editor reads of a file", file, graphmap.MaxGraph)
	}
	return text, nil
}
