// Package graphserve serves the graph editor's page: its files, embedded, and the routes that use them.
package graphserve

import (
	"embed"
	"io/fs"
)

//go:embed page
var pageFS embed.FS

// Assets are the page's files, by the name the a/ route serves them under (page.html is not one of them).
func Assets() fs.FS {
	sub, err := fs.Sub(pageFS, "page")
	if err != nil {
		panic(err) // the folder is embedded above
	}
	return withoutPage{sub}
}

// withoutPage hides page.html, which the server renders itself, from the files it serves.
type withoutPage struct{ fs.FS }

func (w withoutPage) Open(name string) (fs.File, error) {
	if name == "page.html" {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return w.FS.Open(name)
}
