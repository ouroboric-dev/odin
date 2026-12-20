// Package graphserve serves the graph editor's page: its files, embedded, and the routes that use them.
package graphserve

import (
	"embed"
	"io"
	"io/fs"
	"slices"
)

//go:embed runpage dashboardpage
var pageFS embed.FS

// Assets are the page's files, by the name the a/ route serves them under (page.html is not one of them).
func Assets() fs.FS {
	sub, err := fs.Sub(pageFS, "runpage")
	if err != nil {
		panic(err) // the folder is embedded above
	}
	return hide(sub, "page.html")
}

// DashboardAssets are the files of the dashboard's landing page, by the name its a/ route serves them under (its
// page.html is not one of them).
func DashboardAssets() fs.FS {
	sub, err := fs.Sub(pageFS, "dashboardpage")
	if err != nil {
		panic(err) // the folder is embedded above
	}
	return hide(sub, "page.html")
}

// hide is fsys without the file called name in its root: it cannot be opened, read, statted, listed or found.
func hide(fsys fs.FS, name string) fs.FS { return hidden{fsys, name} }

type hidden struct {
	fs.FS
	name string
}

func (h hidden) Open(name string) (fs.File, error) {
	switch name {
	case h.name:
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	case ".":
		entries, err := fs.ReadDir(h.FS, ".")
		if err != nil {
			return nil, err
		}
		f, err := h.FS.Open(".")
		if err != nil {
			return nil, err
		}
		return &root{File: f, entries: slices.DeleteFunc(entries, func(e fs.DirEntry) bool { return e.Name() == h.name })}, nil
	}
	return h.FS.Open(name)
}

// root is the root folder, listing only the entries it was given.
type root struct {
	fs.File
	entries []fs.DirEntry
}

func (r *root) ReadDir(n int) ([]fs.DirEntry, error) {
	if n <= 0 {
		out := r.entries
		r.entries = nil
		return out, nil
	}
	if len(r.entries) == 0 {
		return nil, io.EOF
	}
	n = min(n, len(r.entries))
	out := r.entries[:n]
	r.entries = r.entries[n:]
	return out, nil
}
