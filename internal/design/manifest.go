package design

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// manifestName is the file at the top of a design input that lists its further stylesheets.
const manifestName = "manifest.yaml"

// manifest reads manifest.yaml of files: the slash paths of the further stylesheets it lists, in its order, each
// once, and what is wrong with it. An input with no manifest has no further stylesheet.
func manifest(files map[string][]byte) (sheets, problems []string) {
	raw, ok := files[manifestName]
	if !ok {
		return nil, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, []string{manifestName + " is not a YAML mapping; its one key is stylesheets"}
	}
	var list *yaml.Node
	m := doc.Content[0]
	for i := 0; i+1 < len(m.Content); i += 2 {
		if key := m.Content[i].Value; key != "stylesheets" {
			problems = append(problems, fmt.Sprintf("%s has the key %s; its one key is stylesheets", manifestName, key))
		} else {
			list = m.Content[i+1]
		}
	}
	if list == nil {
		return nil, problems
	}
	if list.Kind != yaml.SequenceNode {
		return nil, append(problems, manifestName+": stylesheets is not a list of texts")
	}
	for _, n := range list.Content {
		if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
			return nil, append(problems, manifestName+": stylesheets is not a list of texts")
		}
	}
	for _, n := range list.Content {
		p := n.Value
		if _, ok := files[p]; !ok || !fs.ValidPath(p) {
			problems = append(problems, fmt.Sprintf("%s lists %s, which is not a file of the input", manifestName, p))
		} else if !strings.HasSuffix(p, ".css") {
			problems = append(problems, fmt.Sprintf("%s lists %s, which is not a .css file", manifestName, p))
		} else if p != stylesheet && !slices.Contains(sheets, p) {
			sheets = append(sheets, p)
		}
	}
	for _, p := range sheets {
		text := strings.ToLower(string(files[p]))
		for _, bad := range []string{"@import", "url(", "image-set(", "src(", `\`} {
			if strings.Contains(text, bad) {
				problems = append(problems, fmt.Sprintf("%s, listed in %s, holds %s: a further stylesheet loads nothing from outside the pages' folder", p, manifestName, bad))
			}
		}
	}
	return sheets, problems
}
