package cli

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/odin/internal/run"
)

// The folders that are cut are those of the config as it is now, and those that the run recorded.
func TestTheFoldersThatAnErrorCanName(t *testing.T) {
	t.Parallel()
	_, _, runDir, _, _ := givenUpGallery(t)
	s, err := run.LoadState(runDir)
	if err != nil {
		t.Fatal(err)
	}
	recorded := filepath.Dir(s.Realms["helheim-toy"].Dir)
	other := t.TempDir()
	at := func(name string) string { return filepath.Join(other, name) }
	config := strings.ReplaceAll(read(t, s.ConfigPath), recorded, at("realms"))
	config += "libraries:\n  flow: { dir: " + at("flows/flow") + " }\nskills:\n  private_dir: " + at("skills") + "\n"
	if strings.Contains(config, "\ngraphs:\n") {
		config = strings.Replace(config, "\ngraphs:\n  dir: "+at("realms"), "\ngraphs:\n  dir: "+at("graphs"), 1)
	} else {
		config += "graphs:\n  dir: " + at("graphs") + "\n"
	}
	put(t, s.ConfigPath, config)
	if cfg, err := loadFactory(s.ConfigPath); err != nil || cfg.Graphs.Dir != at("graphs") {
		t.Fatalf("the config: %v\n%s", err, config)
	}
	s.LocalLibraries = map[string]string{"mine": at("own/mine")} // --library
	if err := s.Save(runDir); err != nil {
		t.Fatal(err)
	}
	c := &command{ctx: t.Context(), environ: func() []string { return nil }}
	folders := c.foldersOf(runDir, "")
	for _, want := range []string{at("realms"), at("graphs"), at("flows/flow"), at("flows"), at("skills"), at("own/mine"), at("own"), recorded, filepath.Dir(s.ConfigPath)} {
		if !slices.Contains(folders, want) {
			t.Errorf("no %s in %q", want, folders)
		}
	}
}
