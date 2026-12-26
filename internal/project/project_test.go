package project

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// tree makes a company's folder with a product in it, each with a project file, and folders of no project beside them.
func tree(t *testing.T) (company, product, outside string) {
	t.Helper()
	base := t.TempDir()
	company = filepath.Join(base, "company")
	product = filepath.Join(company, "products", "shop")
	outside = filepath.Join(base, "elsewhere", "deep")
	for _, d := range []string{filepath.Join(product, "engine", "odin", "internal"), outside} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{company, product} {
		if err := os.WriteFile(filepath.Join(d, schema.UmbrellaFile), []byte("root: true\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return company, product, outside
}

func TestFind(t *testing.T) {
	t.Parallel()
	company, product, outside := tree(t)
	inside := filepath.Join(product, "engine", "odin", "internal")
	for name, c := range map[string]struct {
		find      func(string) (string, error)
		dir, want string // want is "" for a refusal
	}{
		"the project itself":                            {Find, product, product},
		"a folder deep in it":                           {Find, inside, product},
		"a folder of the company, outside its products": {Find, filepath.Dir(product), company},
		"a folder in no project":                        {Find, outside, ""},
		"a named project":                               {At, product, product},
		"a named company":                               {At, company, company},
		"a named folder in a project":                   {At, inside, ""},
		"a named folder in no project":                  {At, outside, ""},
		"a named folder that is not there":              {At, filepath.Join(product, "none"), ""},
		"a named file":                                  {At, filepath.Join(product, schema.UmbrellaFile), ""},
	} {
		got, err := c.find(c.dir)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%s: got %q, %v; want %q", name, got, err, c.want)
		}
		if c.want == "" && err != nil && (!strings.Contains(err.Error(), c.dir) || !strings.Contains(err.Error(), schema.UmbrellaFile)) {
			t.Errorf("%s: the refusal %q does not name %s and %s", name, err, c.dir, schema.UmbrellaFile)
		}
	}
}

// serial: t.Chdir changes the process's folder. A relative folder gives an absolute project.
func TestFindTakesARelativeFolder(t *testing.T) {
	_, product, _ := tree(t)
	t.Chdir(filepath.Join(product, "engine"))
	if got, err := Find("."); err != nil || got != product {
		t.Errorf("Find(.) = %q, %v; want %q", got, err, product)
	}
	if got, err := At(".."); err != nil || got != product {
		t.Errorf("At(..) = %q, %v; want %q", got, err, product)
	}
}

// A project file that is there and cannot be read is the project's, for the loader to refuse by its name. Going on
// upwards would start the run in the company.
func TestFindStopsAtWhatItCannotRead(t *testing.T) {
	t.Parallel()
	t.Run("a project file that is a link to nothing", func(t *testing.T) {
		t.Parallel()
		_, product, _ := tree(t)
		file := filepath.Join(product, schema.UmbrellaFile)
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(product, "gone.yaml"), file); err != nil {
			t.Fatal(err)
		}
		if got, err := Find(filepath.Join(product, "engine")); err != nil || got != product {
			t.Errorf("Find = %q, %v; want %q", got, err, product)
		}
		if got, err := At(product); err != nil || got != product {
			t.Errorf("At = %q, %v; want %q", got, err, product)
		}
	})
	t.Run("a folder on the way up that cannot be read", func(t *testing.T) {
		t.Parallel()
		if os.Geteuid() == 0 {
			t.Skip("root reads every folder")
		}
		_, product, _ := tree(t)
		if err := os.Chmod(product, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(product, 0o700) }) //nolint:gosec // the test's own folder, for its removal
		for name, find := range map[string]func() (string, error){
			"Find": func() (string, error) { return Find(filepath.Join(product, "engine")) },
			"At":   func() (string, error) { return At(product) },
		} {
			got, err := find()
			if err == nil || got != "" || !strings.Contains(err.Error(), product) || !strings.Contains(err.Error(), "permission denied") {
				t.Errorf("%s = %q, %v; want a refusal that names %s and says why", name, got, err, product)
			}
		}
	})
}

func TestAbove(t *testing.T) {
	t.Parallel()
	company, product, outside := tree(t)
	inside := filepath.Join(product, "engine", "odin", "internal")
	links := t.TempDir()
	link := filepath.Join(links, "link")
	if err := os.Symlink(product, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(links, schema.UmbrellaFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		dir  string
		want []string
	}{
		"a folder deep in a product": {inside, []string{product, company}},
		"the company":                {company, []string{company}},
		"in no project":              {outside, nil},
		"by a link, both ways up":    {filepath.Join(link, "engine"), []string{link, links, company}},
	} {
		if got, err := Above(c.dir); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, %v; want %q", name, got, err, c.want)
		}
	}
	if os.Geteuid() == 0 {
		return // root reads every folder
	}
	if err := os.Chmod(product, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(product, 0o700) }) //nolint:gosec // the test's own folder, for its removal
	if got, err := Above(inside); err == nil || !strings.Contains(err.Error(), product) || !slices.Equal(got, []string{company}) {
		t.Errorf("a folder on the way that cannot be read: %q, %v; want %s and an error", got, err, company)
	}
}
