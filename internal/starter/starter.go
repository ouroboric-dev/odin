// Package starter renders a product's starter files into its umbrella (change product-starter-files): the runtime
// realm's templates/starter/ at the umbrella's root (compose.yaml, Makefile, .env.example, .gitignore, the dev
// container), and each leaf realm's Containerfile and .dockerignore into the leaf. It builds Gungnir's starter.Model
// from umbrella.yaml, the packs and each leaf's dev container, renders with Gungnir's starter.Render, and writes only
// a file that is missing unless told to replace; the umbrella's .gitignore is merged by lines instead (MergeLines),
// never replaced. It stages and commits nothing. `ygg project init` runs it: Load, Plan,
// Write. init can call the same three, or Plan alone on a Product it fills from the realms it has loaded.
package starter

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	gstarter "github.com/ouroboric-dev/gungnir/starter"
	"github.com/ouroboric-dev/odin/internal/realm"
)

// TemplatesDir is the runtime realm's folder of starter templates, relative to the realm.
const TemplatesDir = "templates/starter"

// DevContainer is a leaf's dev container file, relative to the leaf: its image is where `make lint` and `make test`
// run.
const DevContainer = ".devcontainer/devcontainer.json"

// LeafFiles are the files a leaf takes from its realm's leaf template, as they are. The Containerfile is required;
// a template with no .dockerignore gives none.
var LeafFiles = []string{"Containerfile", ".dockerignore"}

// Product is what Plan reads: an umbrella and the realms it pins, loaded.
type Product struct {
	Dir      string                  // the umbrella's folder, absolute
	Umbrella *schema.Umbrella        // its umbrella.yaml
	Runtime  *realm.Realm            // the runtime realm it pins; nil when it pins none, which Plan refuses
	Realms   map[string]*realm.Realm // the realms its leaves pin, by name
}

// File is one starter file to write.
type File struct {
	Path string // from the umbrella, slash-separated, such as "compose.yaml" or "repos/api/Containerfile"
	Repo string // the git repo that holds it, from the umbrella: "" for the umbrella, the leaf's folder for a leaf's file
	Data []byte
}

// Load reads dir's umbrella.yaml and loads the realms it pins from store, at the versions it pins: the runtime realm
// and each leaf's realm. It refuses an umbrella with no runtime realm: there are no starter files without one.
func Load(dir string, store *realm.Store) (*Product, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	u, err := schema.LoadUmbrella(abs)
	if err != nil {
		return nil, err
	}
	rpin, ok := u.RuntimePin()
	if !ok {
		return nil, errNoRuntime(abs)
	}
	loaded := map[string]*realm.Realm{}
	get := func(p schema.Pin) (*realm.Realm, error) {
		r := loaded[p.Realm]
		if r == nil {
			d, err := store.Find(p.Realm)
			if err != nil {
				return nil, err
			}
			if r, err = realm.Load(d); err != nil {
				return nil, err
			}
			loaded[p.Realm] = r
		}
		if r.Version != p.Version {
			return nil, fmt.Errorf("the realm store holds %s %s, but %s in %s pins %s", r.Name, r.Version, p.Where, schema.UmbrellaFile, p.Version)
		}
		return r, nil
	}
	p := &Product{Dir: abs, Umbrella: u, Realms: map[string]*realm.Realm{}}
	if p.Runtime, err = get(rpin); err != nil {
		return nil, err
	}
	for _, pin := range u.Pins() {
		r, err := get(pin)
		if err != nil {
			return nil, err
		}
		p.Realms[r.Name] = r
	}
	return p, nil
}

func errNoRuntime(dir string) error {
	return fmt.Errorf("%s pins no runtime realm (runtime and runtime_version in %s), and the starter files are the runtime realm's: there is nothing to render",
		dir, schema.UmbrellaFile)
}

// leaf is what Model knows of one leaf before it resolves the leaf's settings.
type leaf struct {
	dir   string
	child schema.Child
	realm *realm.Realm
	port  int // its PORT setting; 0, none
}

// Model builds the starter model of the product: the runtime realm's services; and for each leaf of the umbrella,
// its compose service (the folder's last element), its realm's make commands, its dev container's image, the
// services its realm needs (the runtime realm's providers), the leaves it consumes, and its settings resolved. A
// setting wired from a need takes the providing service's name and its first port; one wired from a consumed leaf
// takes that leaf's service name and its PORT. A leaf whose realm has a user interface publishes its PORT on the same
// host port; no other leaf publishes one. Every list is sorted, as Check wants. Model does not run Check: Render
// does.
func (p *Product) Model() (gstarter.Model, error) {
	rt := p.Runtime
	if rt == nil {
		return gstarter.Model{}, errNoRuntime(p.Dir)
	}
	m := gstarter.Model{Project: filepath.Base(p.Dir), ComposeVersion: rt.Pack.ComposeVersion}
	secrets := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(rt.Pack.Services)) {
		s := gstarter.NewService(name, rt.Pack.Services[name])
		m.Services = append(m.Services, s)
		for _, x := range s.Secrets {
			secrets[x] = true
		}
	}
	leaves := map[string]*leaf{}
	var dirs []string
	for _, dir := range slices.Sorted(maps.Keys(p.Umbrella.Children)) {
		c := p.Umbrella.Children[dir]
		if c.Kind != schema.ChildLeaf {
			continue
		}
		l, err := p.leaf(dir, c)
		if err != nil {
			return gstarter.Model{}, err
		}
		leaves[dir] = l
		dirs = append(dirs, dir)
	}
	for _, dir := range dirs {
		l := leaves[dir]
		out, err := p.modelLeaf(l, leaves, secrets)
		if err != nil {
			return gstarter.Model{}, err
		}
		m.Leaves = append(m.Leaves, out)
	}
	m.Secrets = slices.Sorted(maps.Keys(secrets))
	return m, nil
}

// leaf finds the realm of the leaf at dir and its port.
func (p *Product) leaf(dir string, c schema.Child) (*leaf, error) {
	if c.Realm == "" {
		return nil, fmt.Errorf("leaf %s pins no realm in %s, so it has no Containerfile, make commands or settings to render", dir, schema.UmbrellaFile)
	}
	r := p.Realms[c.Realm]
	if r == nil {
		return nil, fmt.Errorf("leaf %s pins the realm %s, which is not loaded", dir, c.Realm)
	}
	if r.Pack.Leaf == nil {
		return nil, fmt.Errorf("leaf %s pins the realm %s, whose pack has no leaf recipe", dir, r.Name)
	}
	r = r.ForLeaf(c.Consumes)
	l := &leaf{dir: dir, child: c, realm: r}
	if s, ok := r.Pack.Settings["PORT"]; ok {
		if s.Form() != schema.SettingValue {
			return nil, fmt.Errorf("leaf %s: the realm %s's setting PORT is not a fixed value, so the leaf's port is unknown", dir, r.Name)
		}
		port, err := strconv.Atoi(s.Value)
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("leaf %s: the realm %s's setting PORT is %q, not a port", dir, r.Name, s.Value)
		}
		l.port = port
	}
	return l, nil
}

func (p *Product) modelLeaf(l *leaf, leaves map[string]*leaf, secrets map[string]bool) (gstarter.Leaf, error) {
	r, rt := l.realm, p.Runtime
	out := gstarter.Leaf{Dir: l.dir, Service: path.Base(l.dir), Realm: r.Name, Port: l.port}
	if mk := r.Pack.Leaf.Make; mk != nil {
		out.Lint, out.Test = mk.Lint, mk.Test
	} else {
		return out, fmt.Errorf("leaf %s: the realm %s names no make commands (leaf.make in its pack)", l.dir, r.Name)
	}
	if r.Pack.Leaf.UI {
		if l.port == 0 {
			return out, fmt.Errorf("leaf %s has a user interface (the realm %s), and the realm gives it no PORT setting to publish", l.dir, r.Name)
		}
		out.HostPort = l.port
	}
	image, err := devImage(p.Dir, l.dir)
	if err != nil {
		return out, err
	}
	out.Image = image
	for _, need := range r.Pack.Needs {
		svc, err := p.provider(need)
		if err != nil {
			return out, fmt.Errorf("leaf %s: the realm %s needs %s: %w", l.dir, r.Name, need, err)
		}
		out.Needs = append(out.Needs, svc)
	}
	slices.Sort(out.Needs)
	out.Needs = slices.Compact(out.Needs)
	for _, q := range l.child.Consumes {
		if leaves[q] == nil {
			return out, fmt.Errorf("leaf %s consumes %s, which is no leaf of %s", l.dir, q, schema.UmbrellaFile)
		}
		out.Consumes = append(out.Consumes, gstarter.LeafRef{Dir: q, Service: path.Base(q)})
	}
	slices.SortFunc(out.Consumes, func(a, b gstarter.LeafRef) int { return cmp.Compare(a.Dir, b.Dir) })
	for _, name := range slices.Sorted(maps.Keys(r.Pack.Settings)) {
		s := r.Pack.Settings[name]
		var host string
		var port int
		switch s.Form() {
		case schema.SettingNeed:
			svc, err := p.provider(s.Need)
			if err != nil {
				return out, fmt.Errorf("leaf %s: setting %s is wired from the need %s: %w", l.dir, name, s.Need, err)
			}
			ports := rt.Pack.Services[svc].Ports
			if len(ports) == 0 {
				return out, fmt.Errorf("leaf %s: setting %s is wired from the service %s of the runtime realm %s, which names no port", l.dir, name, svc, rt.Name)
			}
			host, port = svc, ports[0]
		case schema.SettingConsumes:
			var from *leaf
			for _, q := range l.child.Consumes {
				if path.Base(q) != s.Consumes {
					continue
				}
				if from != nil {
					return out, fmt.Errorf("leaf %s: setting %s is wired from the leaf %s it consumes, and it consumes two of that name: %s and %s", l.dir, name, s.Consumes, from.dir, q)
				}
				from = leaves[q]
			}
			if from == nil {
				return out, fmt.Errorf("leaf %s: setting %s is wired from the leaf %s it consumes, and %s lists no leaf of that name in its consumes (%q)",
					l.dir, name, s.Consumes, schema.UmbrellaFile, l.child.Consumes)
			}
			if from.port == 0 {
				return out, fmt.Errorf("leaf %s: setting %s is wired from the leaf %s, whose realm %s gives it no PORT", l.dir, name, from.dir, from.realm.Name)
			}
			host, port = path.Base(from.dir), from.port
		case schema.SettingSecret:
			secrets[name] = true
		}
		out.Settings = append(out.Settings, gstarter.NewSetting(name, s, host, port))
	}
	return out, nil
}

// provider is the runtime realm's service that meets need.
func (p *Product) provider(need string) (string, error) {
	rt := p.Runtime
	svc, ok := rt.Pack.Provides[need]
	if !ok {
		return "", fmt.Errorf("the runtime realm %s provides no %s", rt.Name, need)
	}
	if _, ok := rt.Pack.Services[svc]; !ok {
		return "", fmt.Errorf("the runtime realm %s provides %s by the service %s, which it does not have", rt.Name, need, svc)
	}
	return svc, nil
}

// maxDevContainer is the biggest dev container file Odin reads.
const maxDevContainer = 1 << 20

// devImage reads the image of the leaf's dev container. The file is plain JSON.
func devImage(umbrella, dir string) (string, error) {
	file := filepath.Join(umbrella, filepath.FromSlash(dir), filepath.FromSlash(DevContainer))
	if err := noSymlinks(umbrella, file); err != nil {
		return "", fmt.Errorf("leaf %s: %w", dir, err)
	}
	r, err := os.OpenRoot(umbrella)
	if err != nil {
		return "", err
	}
	defer r.Close()
	f, err := r.Open(filepath.Join(filepath.FromSlash(dir), filepath.FromSlash(DevContainer)))
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("leaf %s has no dev container (%s/%s): make lint and make test run in its image; is the leaf checked out (git submodule update --init)?",
			dir, dir, DevContainer)
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxDevContainer+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxDevContainer {
		return "", fmt.Errorf("leaf %s: %s is over %d bytes", dir, DevContainer, maxDevContainer)
	}
	var dc struct {
		Image string `json:"image"`
	}
	if err := json.Unmarshal(data, &dc); err != nil {
		return "", fmt.Errorf("leaf %s: %s is not plain JSON: %w", dir, DevContainer, err)
	}
	if dc.Image == "" {
		return "", fmt.Errorf("leaf %s: its dev container (%s) names no image, and make lint and make test run in it", dir, DevContainer)
	}
	return dc.Image, nil
}

// Plan builds the model and returns the files it makes, sorted by path: the runtime realm's starter templates
// rendered at the umbrella's root, and each leaf realm's LeafFiles for the leaf. It reads the realms and the leaves'
// dev containers and writes nothing. A refusal of Gungnir's Model.Check is its error.
func (p *Product) Plan() ([]File, error) {
	m, err := p.Model()
	if err != nil {
		return nil, err
	}
	rt := p.Runtime
	tdir := filepath.Join(rt.Dir, filepath.FromSlash(TemplatesDir))
	if st, err := os.Lstat(tdir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("the runtime realm %s %s has no folder %s of starter templates", rt.Name, rt.Version, TemplatesDir)
	}
	rendered, err := gstarter.Render(os.DirFS(tdir), m)
	if err != nil {
		return nil, err
	}
	var files []File
	for target, data := range rendered {
		for _, l := range m.Leaves {
			if target == l.Dir || strings.HasPrefix(target, l.Dir+"/") {
				return nil, fmt.Errorf("the runtime realm %s's template %s would write %s, inside the leaf %s: a leaf's files come from its own realm", rt.Name, target+gstarter.Suffix, target, l.Dir)
			}
		}
		files = append(files, File{Path: target, Data: data})
	}
	for _, l := range m.Leaves {
		r := p.Realms[l.Realm].ForLeaf(p.Umbrella.Children[l.Dir].Consumes)
		tmpl, err := fs.Sub(os.DirFS(r.Dir), r.Pack.Leaf.Template)
		if err != nil {
			return nil, fmt.Errorf("the realm %s's leaf template %q: %w", r.Name, r.Pack.Leaf.Template, err)
		}
		for i, name := range LeafFiles {
			data, err := fs.ReadFile(tmpl, name)
			if errors.Is(err, fs.ErrNotExist) && i > 0 {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("the realm %s's leaf template %s has no %s to give the leaf %s: %w", r.Name, r.Pack.Leaf.Template, name, l.Dir, err)
			}
			files = append(files, File{Path: l.Dir + "/" + name, Repo: l.Dir, Data: data})
		}
	}
	slices.SortFunc(files, func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
	return files, nil
}

// noSymlinks refuses a symlink on the way from root to p, p included, as init's writers do. A part of the way that
// does not exist yet ends the walk. p must be inside root.
func noSymlinks(root, p string) error {
	rel, err := filepath.Rel(root, p)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("%s is not inside the umbrella %s", p, root)
	}
	cur := root
	for _, seg := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, seg)
		st, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symlink", cur)
		}
	}
	return nil
}
