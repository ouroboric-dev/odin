package graphserve

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/graphmap"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/run"
)

// Store lists what the operator of the graph editor can pick from (spec §3.3): the graph packs of graphs.dir, the
// roles of factory.yaml (each with the reasoning, images and inactivity it sets, and nothing it does not) and the
// realms of realms.dir, and the words of the graph contract (schema.About). A section factory.yaml lacks gives an empty list, never a null.
//
// A folder of graphs.dir is a pack as `ygg doctor` takes it: it holds a pack.yaml. One that does not load, or that
// holds another pack than its own name, is listed with its error; one that loads and holds no graph is a realm
// and is left out. A realm that does not load is left out of the realms: the store has no place for its error,
// and `ygg doctor` reports it. The error is for a folder that cannot be listed.
func Store(cfg *schema.Factory) (*schema.GraphStore, error) {
	s := &schema.GraphStore{
		Packs:  []schema.GraphStorePack{},
		Roles:  []schema.GraphStoreRole{},
		Realms: []schema.GraphStoreRealm{},
		About:  schema.About(),
	}
	if cfg.Graphs != nil {
		s.GraphsDir = cfg.Graphs.Dir
		packs, err := listPacks(cfg)
		if err != nil {
			return nil, err
		}
		s.Packs = packs
	}
	for name, r := range cfg.Roles {
		s.Roles = append(s.Roles, schema.GraphStoreRole{Name: name, Agent: r.Agent, Model: r.Model,
			Reasoning: r.Reasoning, Inactivity: r.Inactivity, Options: r.Options})
	}
	slices.SortFunc(s.Roles, func(a, b schema.GraphStoreRole) int { return strings.Compare(a.Name, b.Name) })
	if cfg.Realms != nil {
		realms, err := listRealms(cfg.Realms.Dir)
		if err != nil {
			return nil, err
		}
		s.Realms = realms
	}
	return s, nil
}

// listPacks reads the folders of graphs.dir by the rule of checkGraphs in `ygg doctor` (internal/cli), in the order
// of the folder's names, each with who does the steps of its graph.
func listPacks(cfg *schema.Factory) ([]schema.GraphStorePack, error) {
	graphsDir := cfg.Graphs.Dir
	entries, err := os.ReadDir(graphsDir)
	if err != nil {
		return nil, err
	}
	packs := []schema.GraphStorePack{}
	for _, e := range entries {
		dir := filepath.Join(graphsDir, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "pack.yaml")); err != nil {
			continue // not a pack
		}
		r, err := realm.Load(dir)
		switch {
		case err != nil:
			packs = append(packs, schema.GraphStorePack{Name: e.Name(), Error: err.Error()})
		case r.Name != e.Name():
			packs = append(packs, schema.GraphStorePack{Name: e.Name(),
				Error: fmt.Sprintf("%s holds the graph %s, so --graph %s can't find it", dir, r.Name, e.Name())})
		case r.Pack.Graph == "":
			// a realm, or a pack with no graph: a run named for it would refuse, and doctor says so
		default:
			p := schema.GraphStorePack{Name: r.Name, Version: r.Version, Dir: r.Dir}
			if g, err := schema.LoadGraph(filepath.Join(r.Dir, r.Pack.Graph)); err == nil { // else the view of the pack says why
				p.Steps = run.StepChoices(cfg, r.Name, g)
			}
			packs = append(packs, p)
		}
	}
	return packs, nil
}

// listRealms reads the folders of realms.dir by the rule of checkRealms in `ygg doctor`: those that hold a pack.yaml
// and load as the realm of their own name. Each realm's checks are its recipe's ladder, as a run reads it (realm.Pack.Leaf).
func listRealms(realmsDir string) ([]schema.GraphStoreRealm, error) {
	entries, err := os.ReadDir(realmsDir)
	if err != nil {
		return nil, err
	}
	realms := []schema.GraphStoreRealm{}
	for _, e := range entries {
		dir := filepath.Join(realmsDir, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "pack.yaml")); err != nil {
			continue // not a realm leaf
		}
		r, err := realm.Load(dir)
		if err != nil || r.Name != e.Name() {
			continue
		}
		checks := []string{}
		if r.Pack.Leaf != nil {
			checks = append(checks, r.Pack.Leaf.Checks...)
		}
		realms = append(realms, schema.GraphStoreRealm{Name: r.Name, Version: r.Version, Checks: checks})
	}
	return realms, nil
}

// View is graphmap.Build's view of the pack in dir with the machine part of the verdict (spec §3.4): the checks a
// run makes before it starts that need no project, in the words of a run. The machine part runs only when the
// contract part passed, and stops at the first refusal: realm.Load, run.GraphChecks, and, with a preview realm,
// run.RealmChecks. Verdict.Realm is the preview's name whenever the machine part ran. cfgPath is made absolute, as
// a run does with --config, since a refusal names factory.yaml by it. The error is Build's, unchanged, or the
// failure to make cfgPath absolute.
func View(cfg *schema.Factory, cfgPath, dir string, preview *realm.Realm) (*schema.GraphView, error) {
	v, err := graphmap.Build(dir)
	if err != nil {
		return nil, err
	}
	if !v.Verdict.Contract.OK {
		return v, nil
	}
	if cfgPath, err = filepath.Abs(cfgPath); err != nil {
		return nil, err
	}
	if preview != nil {
		v.Verdict.Realm = preview.Name
	}
	machine := &schema.GraphVerdictPart{OK: true}
	if err := machineChecks(cfg, cfgPath, v, preview); err != nil {
		machine = &schema.GraphVerdictPart{Refusal: err.Error()}
	}
	v.Verdict.Machine = machine
	return v, nil
}

// machineChecks is the machine part. The pack is loaded and its graph parsed as Prepare does, from the path of the
// view's pack, so a refusal has a run's words.
func machineChecks(cfg *schema.Factory, cfgPath string, v *schema.GraphView, preview *realm.Realm) error {
	pack, err := realm.Load(v.Pack.Dir)
	if err != nil {
		return err
	}
	// Build read the pack at the path it gives as the view's folder, and parsed the graph from these bytes.
	graphPath := filepath.Join(pack.Dir, pack.Pack.Graph)
	g, err := schema.ParseGraph(graphPath, []byte(v.Text))
	if err != nil {
		return err
	}
	if err := run.GraphChecks(cfg, cfgPath, pack, g); err != nil {
		return err
	}
	if preview != nil {
		return run.RealmChecks(g, preview)
	}
	return nil
}
