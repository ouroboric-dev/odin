package graphmap

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The model depends on Gungnir, the YAML library and the standard library, and on no package of Odin (spec §2):
// a server, or another client, can take it without the engine.
func TestImportsGungnirOnly(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("the test found no Go file of the package")
	}
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			first, _, _ := strings.Cut(path, "/")
			switch {
			case strings.HasPrefix(path, "github.com/ouroboric-dev/odin/"):
				t.Errorf("%s imports %s: the model imports no package of Odin", file, path)
			case !strings.Contains(first, "."): // the standard library
			case path == "github.com/ouroboric-dev/gungnir" || strings.HasPrefix(path, "github.com/ouroboric-dev/gungnir/"):
			case path == "go.yaml.in/yaml/v3":
			default:
				t.Errorf("%s imports %s: the model imports Gungnir, the YAML library and the standard library only", file, path)
			}
		}
	}
}
