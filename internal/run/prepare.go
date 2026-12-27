package run

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/ouroboric-dev/gleipnir/sandbox"
	"github.com/ouroboric-dev/gleipnir/skills"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/havamal"
	"github.com/ouroboric-dev/odin/internal/agents"
	"github.com/ouroboric-dev/odin/internal/realm"
	"github.com/ouroboric-dev/odin/internal/services"
)

// SandboxSetup is what Prepare works out for a run whose leaves run in sandboxes (spec §6): where
// the engine is and how it sees the host's files, and the hosts the firewall opens. It is nil when
// the config has no sandbox section: only scripted roles then, and leaf commands run on the host.
// Config.Images are the factory layer's: a sandbox that names no stack, such as a scratch session's,
// starts on them.
type SandboxSetup struct {
	Engine string
	Config sandbox.Config
	Hosts  []string // the model APIs of the roles the graph uses: every sandbox of the run opens them, and a scratch session opens nothing else
	// Models is the shared model server, when a role the graph uses runs a local model: a leaf's and a scratch
	// session's sandbox join its network. A snapshot's, the grader's and ygg project deps bump's never do (local-models spec §3.9).
	Models *gungnir.ModelServer
}

// prepareSandbox sets up the sandbox of a run, and refuses a graph that would run outside it. With initAhead, a
// need with no provider is init's to refuse: the runtime realm it pins may provide it, and it refuses before
// any leaf sandbox starts.
func (s *Setup) prepareSandbox(initAhead bool) error {
	if s.Config.Sandbox == nil {
		return nil
	}
	uid, gid := os.Getuid(), os.Getgid()
	if uid == 0 {
		return fmt.Errorf("ygg must not run as root: the sandbox's user is the operator's own")
	}
	cfg := sandbox.Config{Images: sandbox.FactoryImages(), UID: uid, GID: gid}
	for _, m := range s.Config.Sandbox.Mounts {
		cfg.Mounts = append(cfg.Mounts, sandbox.PathMap{Host: m.Host, Engine: m.Engine})
	}
	var hosts []string
	for _, n := range s.Graph.All() {
		for _, role := range nodeRoles(n) {
			hosts = append(hosts, agents.Hosts(s.Config.Roles[role].Agent, s.Config.Roles[role].Model)...)
		}
	}
	hosts = sortedUnique(hosts)
	s.Sandbox = &SandboxSetup{Engine: s.Config.Sandbox.Engine, Config: cfg, Hosts: hosts}
	if s.LocalModel != "" {
		srv := s.Models.Server
		s.Sandbox.Models = &gungnir.ModelServer{Network: srv.Network, Name: srv.Name, Port: srv.Port}
	}
	// A leaf of another realm starts on that realm's stack, so every leaf of the run must have one
	// before anything starts, not when its sandbox comes up.
	for _, p := range s.Leaves() {
		var unmet *services.Unmet // with init ahead, an unmet need is init's to refuse: it may pin the provider (T07)
		if _, _, _, err := s.SandboxFor(p); err != nil && !(initAhead && errors.As(err, &unmet)) {
			return err
		}
	}
	return nil
}

// prepareLocal finds the one local model the roles the graph uses name, and refuses two, or one the model list
// lacks (local-models spec §3.9, §5.2): the allow file names one model, and the server holds one loaded for the
// run (design §5.5). A role the graph does not use counts for nothing. A resume runs it again, so a model gone
// from the list since the run started refuses the resume.
func (s *Setup) prepareLocal() error {
	byModel := map[string][]string{} // a model: the roles that name it, in the graph's order
	for _, n := range s.Graph.All() {
		for _, role := range nodeRoles(n) {
			name, ok := schema.LocalModel(s.Config.Roles[role].Model)
			if !ok || slices.Contains(byModel[name], role) {
				continue
			}
			if s.Config.Models == nil {
				return fmt.Errorf("role %s names local/%s, and %s names no model list (models: file:)", role, name, s.ConfigPath)
			}
			if s.Models == nil { // read for the first local role only: a config with no local role needs no list
				var err error
				if s.Models, err = agents.LoadModels(s.Config.Models); err != nil {
					return err
				}
			}
			if _, ok := s.Models.Models[name]; !ok {
				return fmt.Errorf("role %s names local/%s, which the model list %s does not hold", role, name, s.Config.Models.File)
			}
			byModel[name] = append(byModel[name], role)
		}
	}
	names := slices.Sorted(maps.Keys(byModel))
	if len(names) > 1 {
		parts := make([]string, len(names))
		for i, name := range names {
			parts[i] = fmt.Sprintf("local/%s (%s)", name, strings.Join(byModel[name], ", "))
		}
		return fmt.Errorf("the graph's local roles name %d models, %s; a run uses one local model, so give those roles the same one", len(names), strings.Join(parts, " and "))
	}
	if len(names) == 1 {
		s.LocalModel = names[0]
	}
	return nil
}

func sortedUnique(in []string) []string {
	out := slices.Clone(in)
	sort.Strings(out)
	return slices.Compact(out)
}

// SandboxFor says what the sandbox of the leaf at repo starts: the stack layer and the registries of the
// realm that provides the leaf, and the services services.For gives the leaf: the runtime realm's provider of
// each need of that realm and of the realm of each leaf it consumes (spec §6.1, §9.2, §9.4, change
// realm-leaf-naming). The model APIs of the run's roles are open in every sandbox.
func (s *Setup) SandboxFor(repo string) (stack string, egress []string, svcs []gungnir.Service, err error) {
	r, err := s.RealmOf(repo)
	if err != nil {
		return "", nil, nil, err
	}
	if r.Pack.Sandbox == nil || r.Stack == "" {
		return "", nil, nil, fmt.Errorf("the leaf %s is provided by the realm %s, which names no sandbox stack in its pack.yaml, and %s has a sandbox section", repo, r.Name, s.ConfigPath)
	}
	if svcs, err = s.servicesOf([]string{repo}); err != nil {
		return "", nil, nil, err
	}
	return r.Stack, sortedUnique(slices.Concat(r.Pack.Sandbox.Egress, s.Sandbox.Hosts)), svcs, nil
}

// projectLeaves are the leaves the sandbox of a snapshot holds: those the run works in and those that the
// umbrellas of the project's tree record, sorted.
func (s *Setup) projectLeaves() []string {
	paths := s.Leaves()
	for _, u := range s.umbrellas() {
		for p, c := range u.node.Umbrella.Children {
			if c.Kind == schema.ChildLeaf {
				paths = append(paths, u.from(p))
			}
		}
	}
	return sortedUnique(paths)
}

// ProjectLeaves are the project's leaves, as the copy of the input project and the snapshot hold them
// (projectLeaves): a delta names only these (change graph spec §3.5).
func (s *Setup) ProjectLeaves() []string { return s.projectLeaves() }

// VisibilityOf says who can read the repository at repo, by its umbrella; "" for one that no umbrella lists.
func (s *Setup) VisibilityOf(repo string) gungnir.Visibility {
	_, _, c, _ := s.UmbrellaOf(repo)
	return c.Visibility
}

// leafRealms are the distinct realms of the leaves of the part p, sorted by name: the realm each leaf
// provides, and the graph pack when Start creates a leaf from it. extra are realms of leaves that
// init is about to create.
// A leaf whose realm does not resolve is an error, never a leaf that adds nothing. Realms are told apart
// by name: init's planned realms are not the pointers the run loaded.
func (s *Setup) leafRealms(p part, extra []*realm.Realm) ([]*realm.Realm, error) {
	var out []*realm.Realm
	add := func(r *realm.Realm) {
		if r != nil && !slices.ContainsFunc(out, func(x *realm.Realm) bool { return x.Name == r.Name }) {
			out = append(out, r)
		}
	}
	for _, leaf := range s.leavesOf(p) {
		r, err := s.RealmOf(leaf)
		if err != nil {
			return nil, err
		}
		add(r)
	}
	if p.in("") && len(s.Create) > 0 {
		add(s.GraphPack)
	}
	for _, r := range extra {
		add(r)
	}
	slices.SortFunc(out, func(a, b *realm.Realm) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// leafShapes are the realms of leaves as each leaf's shape holds them, the graph pack when Start
// creates a leaf from it, and extra: one entry per realm name and shape, sorted by name, the shape with an API
// first. The needs of a realm are asked of each shape its leaves hold.
func (s *Setup) leafShapes(leaves []string, extra []*realm.Realm, creates bool) ([]*realm.Realm, error) {
	var out []*realm.Realm
	add := func(r *realm.Realm) {
		if r != nil && !slices.ContainsFunc(out, func(x *realm.Realm) bool { return x.Name == r.Name && x.Standalone == r.Standalone }) {
			out = append(out, r)
		}
	}
	for _, p := range leaves {
		r, err := s.RealmOf(p)
		if err != nil {
			return nil, err
		}
		add(r)
	}
	if creates {
		add(s.GraphPack)
	}
	for _, r := range extra {
		add(r)
	}
	slices.SortStableFunc(out, func(a, b *realm.Realm) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		switch {
		case a.Standalone == b.Standalone:
			return 0
		case a.Standalone:
			return 1
		}
		return -1
	})
	return out, nil
}

// AcceptanceRealms are the realms of the project's leaves, and of the leaves Start creates, that define the
// acceptance check (DefinesAcceptance), sorted by name: a pointer move runs the check of each, in this order (change voluspa).
// A leaf whose realm does not resolve is an error.
func (s *Setup) AcceptanceRealms(check string) ([]*realm.Realm, error) {
	return s.acceptanceRealms(wholeTree, check, nil)
}

// ScenariosRealm is the realm of the project's leaves that runs the scenarios (pack.yaml scenarios, change
// binding-contract-and-scenarios): the scenarios of every task run on its acceptance stack, whatever the task's leaf.
// None, or more than one, is an error: a run's scenarios run in one place.
func (s *Setup) ScenariosRealm() (*realm.Realm, error) {
	all, err := s.leafRealms(wholeTree, nil)
	if err != nil {
		return nil, err
	}
	var runs []*realm.Realm
	var names []string
	for _, r := range all {
		if r.Pack.Scenarios != nil {
			runs, names = append(runs, r), append(names, r.Name)
		}
	}
	switch len(runs) {
	case 0:
		return nil, errors.New("no realm of the project's leaves runs scenarios (scenarios in its pack.yaml)")
	case 1:
		return runs[0], nil
	}
	return nil, fmt.Errorf("the realms %s each run scenarios, and a run's scenarios run in one", strings.Join(names, ", "))
}

// ScenariosCheck is the name of the scenarios check: the rung of a loop with scenarios: true, and the acceptance check
// a pointer node names to run the scenarios that are due at its move. A realm defines it with its scenarios block, not
// with an entry of its checks (change binding-contract-and-scenarios).
const ScenariosCheck = "scenarios"

// DefinesAcceptance reports whether realm r defines the acceptance check called check: the scenarios check through its
// scenarios block, any other through its checks.
func DefinesAcceptance(r *realm.Realm, check string) bool {
	if check == ScenariosCheck {
		return r.Pack.Scenarios != nil
	}
	return len(r.Pack.Checks[check]) > 0
}

func (s *Setup) acceptanceRealms(p part, check string, extra []*realm.Realm) ([]*realm.Realm, error) {
	all, err := s.leafRealms(p, extra)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(r *realm.Realm) bool { return !DefinesAcceptance(r, check) }), nil
}

// AcceptanceRun is one run of an acceptance check at a pointer move: the check of Realm on the whole product, or, with
// Leaf, on that website (change changes-across-repositories, R20). Realm then has the shape of the leaf.
type AcceptanceRun struct {
	Realm *realm.Realm
	Leaf  string // the path of the website from the project; "" when the check is about none
	Dir   string // the path of Leaf from its umbrella, which is at the top of the snapshot
	API   string // the path from there of the API that Leaf consumes; "" for none, or when it is not one
}

// MoveRuns are the runs of the acceptance check at a move of the leaf at repo. It judges the umbrella that lists the leaf, with
// its direct leaves: one run for each realm of those that defines the check, but one for each leaf of a realm whose leaves
// keep a copy of an API's contract, in the order of their paths. The scenarios check, and every check of a run with no sandbox, run once for each realm. It is an error when the realm's check cannot
// be told that a leaf consumes no API, and the umbrella has one that the check would take for the leaf's. In a project below
// the scenarios check is an error: the scenarios stand in the documents of the project itself, which its snapshot does not hold.
func (s *Setup) MoveRuns(repo, check string) ([]AcceptanceRun, error) {
	return s.acceptanceRuns(s.productOf(repo), check)
}

// AcceptanceRuns are the runs of the acceptance check on the whole tree.
func (s *Setup) AcceptanceRuns(check string) ([]AcceptanceRun, error) {
	return s.acceptanceRuns(wholeTree, check)
}

func (s *Setup) acceptanceRuns(p part, check string) ([]AcceptanceRun, error) {
	if check == ScenariosCheck && !p.in("") {
		return nil, fmt.Errorf("the acceptance check %s cannot run for %s: the scenarios stand in the documents of the project of the run, and a snapshot of %s does not hold them", check, p.at, p.at)
	}
	realms, err := s.acceptanceRealms(p, check, nil)
	if err != nil {
		return nil, err
	}
	var runs []AcceptanceRun
	for _, rl := range realms {
		var websites []AcceptanceRun
		if s.Config.Sandbox != nil && check != ScenariosCheck && rl.Pack.Leaf != nil && rl.Pack.Leaf.ContractCopy != nil {
			if websites, err = s.websites(p, rl.Name, check); err != nil {
				return nil, err
			}
		}
		if len(websites) == 0 {
			websites = []AcceptanceRun{{Realm: rl}}
		}
		runs = append(runs, websites...)
	}
	return runs, nil
}

// websites are the runs of the check on each leaf of the realm in the part p.
func (s *Setup) websites(p part, realmName, check string) ([]AcceptanceRun, error) {
	var runs []AcceptanceRun
	for _, leaf := range s.leavesOf(p) {
		rl, err := s.RealmOf(leaf)
		if err != nil {
			return nil, err
		}
		if rl.Name != realmName || !DefinesAcceptance(rl, check) {
			continue
		}
		if rl.Standalone {
			if err := s.checkStandaloneCommand(rl, leaf, check); err != nil {
				return nil, err
			}
		}
		owners, err := s.ContractOwners(leaf)
		if err != nil {
			return nil, err
		}
		one := AcceptanceRun{Realm: rl, Leaf: leaf, Dir: p.from(leaf)}
		if len(owners) == 1 {
			one.API = p.from(owners[0])
		} else if err := s.checkConsumesAnAPI(rl, leaf, check, owners); err != nil {
			return nil, err
		}
		runs = append(runs, one)
	}
	return runs, nil
}

// defaultAPI is where the check of a website looks for an API, in the umbrella that lists the website, when it is given no folder of one.
const defaultAPI = "repos/api"

// checkStandaloneCommand refuses the check on the standalone leaf when its realm rl runs the same command as for a leaf
// with an API, and the project has a leaf at the default place of one: a realm from before the command looks there, and
// nowhere else, to tell the two apart, whatever that leaf is.
func (s *Setup) checkStandaloneCommand(rl *realm.Realm, leaf, check string) error {
	u, _, _, _ := s.listing(leaf)
	api := u.from(defaultAPI)
	if s.standaloneCommand(rl.Name, check) || !s.lists(api) {
		return nil
	}
	return fmt.Errorf("the realm %s %s has no command of its acceptance check %s for a website that consumes nothing, as %s, and would take %s for its API: pin a newer version of that realm (realm_version of each of its leaves in %s)",
		rl.Name, rl.Version, check, leaf, api, u.from(schema.UmbrellaFile))
}

// standaloneCommand says whether the realm runs the check with a command of its own on a leaf that consumes nothing.
func (s *Setup) standaloneCommand(realmName, check string) bool {
	pinned := s.Realms.Realms[realmName]
	if pinned == nil {
		pinned = s.GraphPack
	}
	return !slices.Equal(pinned.Pack.Checks[check], pinned.ForLeaf(nil).Pack.Checks[check])
}

// checkConsumesAnAPI refuses the check on the website leaf, of realm rl, when it consumes leaves and not one API that
// the check can start: owners are those that own a contract. An API at the default place is found there, as before. A
// realm from before the standalone command runs the website against a mock when that place is empty, which hides several
// APIs. With one leaf that names no contract it goes on as before, since its realm may be older than that key.
func (s *Setup) checkConsumesAnAPI(rl *realm.Realm, leaf, check string, owners []string) error {
	u, _, _, _ := s.listing(leaf)
	consumes, file := s.Consumes(leaf), u.from(schema.UmbrellaFile)
	if len(consumes) == 0 || slices.Contains(consumes, u.from(defaultAPI)) {
		return nil
	}
	if len(owners) > 1 {
		return fmt.Errorf("the website %s consumes %d APIs (%s), and its acceptance check %s starts one: leave one of them in its consumes in %s",
			leaf, len(owners), strings.Join(owners, ", "), check, file)
	}
	if !s.standaloneCommand(rl.Name, check) {
		return nil
	}
	return fmt.Errorf("the website %s consumes %s, and no realm of those names the contract of an API (leaf.contract in its pack.yaml), so its acceptance check %s has no API to start. "+
		"If one of them is its API, pin a newer version of that leaf's realm (realm_version in %s). If none is, take consumes out of %s there: a website that calls no API of the project consumes nothing",
		leaf, strings.Join(consumes, ", "), check, file, leaf)
}

// ContractOwners are the leaves that the leaf at repo consumes and whose realm owns an API's contract.
func (s *Setup) ContractOwners(repo string) ([]string, error) {
	var owners []string
	for _, q := range s.Consumes(repo) {
		rl, err := s.RealmOf(q)
		if err != nil {
			return nil, err
		}
		if rl.Pack.Leaf != nil && rl.Pack.Leaf.Contract != "" {
			owners = append(owners, q)
		}
	}
	return owners, nil
}

// CheckAcceptance refuses, before any leaf exists or any sandbox starts, a graph whose nodes ask for an
// acceptance check that no leaf's realm defines, and, with a sandbox, a realm that defines one and names no
// acceptance stack to run it on. extra are the realms of the leaves init is about to create. A project with
// no leaf yet is not refused here: init calls this again once the leaves file names the leaves.
func (s *Setup) CheckAcceptance(extra []*realm.Realm) error {
	if len(s.projectLeaves()) == 0 && len(s.Create) == 0 && len(extra) == 0 {
		return nil
	}
	for _, n := range s.Graph.All() {
		for _, c := range n.Acceptance {
			realms, err := s.acceptanceRealms(wholeTree, c, extra)
			if err != nil {
				return err
			}
			if len(realms) == 0 {
				return fmt.Errorf("node %s runs the acceptance check %s, and no realm of this project has an acceptance check %s: a move would check less than it does today", n.ID, c, c)
			}
			if s.Config.Sandbox == nil {
				continue
			}
			for _, r := range realms {
				if r.Acceptance == "" {
					return fmt.Errorf("node %s runs acceptance checks, which need a sandbox that holds a snapshot of the project; the realm %s defines the check %s and names no acceptance stack (sandbox.acceptance in its pack.yaml)", n.ID, r.Name, c)
				}
			}
			for _, u := range s.umbrellas() {
				if c == ScenariosCheck && u.at != "" {
					continue // a task there is refused once a plan has one (CheckMove)
				}
				if _, err := s.acceptanceRuns(part{at: u.at}, c); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// CheckNewLeaves is CheckAcceptance on the project as it will be with the leaves that init is about to create, of the
// realms in set, so that a website whose check could not judge it is refused before any leaf is made. The project itself
// is not changed.
func (s *Setup) CheckNewLeaves(set *realm.Set, leaves map[string]schema.LeafSpec) error {
	planned := *s
	umbrella := *s.Project.Umbrella
	umbrella.Children = maps.Clone(umbrella.Children)
	if umbrella.Children == nil {
		umbrella.Children = map[string]schema.Child{}
	}
	for p, l := range leaves {
		if _, had := umbrella.Children[p]; !had {
			umbrella.Children[p] = schema.Child{Kind: schema.ChildLeaf, Realm: l.Realm, RealmVersion: l.RealmVersion, Consumes: l.Consumes}
		}
	}
	planned.Project.Umbrella, planned.Realms = &umbrella, set
	if err := planned.CheckAcceptance(nil); err != nil {
		return err
	}
	if s.Config.Sandbox == nil || len(s.below) == 0 {
		return nil
	}
	for _, n := range s.Graph.All() { // a project below can have the check, and the project itself, which gets the leaves, not
		for _, c := range n.Acceptance {
			for _, p := range slices.Sorted(maps.Keys(leaves)) {
				if err := planned.CheckMove(p, c); err != nil {
					return fmt.Errorf("node %s: %w", n.ID, err)
				}
			}
		}
	}
	return nil
}

// CheckMove refuses the acceptance check of the pointer move of the leaf at repo that nothing could judge: no realm of its umbrella
// defines the check, whatever the others in the tree do, or the check cannot run there.
func (s *Setup) CheckMove(repo, check string) error {
	runs, err := s.MoveRuns(repo, check)
	if err == nil && len(runs) == 0 {
		of := "the project"
		if p := s.productOf(repo); p.at != "" {
			of = p.at
		}
		err = fmt.Errorf("no realm of the leaves of %s has an acceptance check %s", of, check)
	}
	return err
}

// snapshotSandbox says what the sandbox that holds a snapshot of the part p starts, for the acceptance
// checks of realm rl (change voluspa): rl's acceptance stack, the services services.For gives every leaf of
// the part, since the checks run the whole product, and the registries of those leaves' realms. Never
// wider than the leaves' realms and the runtime realm give.
func (s *Setup) snapshotSandbox(rl *realm.Realm, p part) (stack string, egress []string, svcs []gungnir.Service, err error) {
	if rl.Acceptance == "" {
		return "", nil, nil, fmt.Errorf("the realm %s names no acceptance stack, so there is no sandbox for a snapshot of the project (sandbox.acceptance in its pack.yaml)", rl.Name)
	}
	leaves, err := s.leafRealms(p, nil)
	if err != nil {
		return "", nil, nil, err
	}
	for _, r := range leaves {
		if r.Pack.Sandbox != nil {
			egress = append(egress, r.Pack.Sandbox.Egress...)
		}
	}
	all := s.leavesOf(p)
	if p.in("") {
		all = append(all, s.Create...)
	}
	if svcs, err = s.servicesOf(sortedUnique(all)); err != nil {
		return "", nil, nil, fmt.Errorf("the snapshot of the project: %w", err)
	}
	return rl.Acceptance, sortedUnique(egress), svcs, nil
}

// CheckNeeds refuses, before any leaf is created or any leaf sandbox starts, a need of a realm of the project's
// leaves that the runtime realm of their umbrella does not provide, or any need in a project that pins no runtime realm
// (spec §6.1, §9.4). extra are the realms of the leaves init is about to create. Every unmet need is listed, on one line with the first problem leading, since a stage failure shows the first line only.
func (s *Setup) CheckNeeds(extra []*realm.Realm) error { return s.CheckNeedsWith(s.Runtime, extra) }

// CheckNeedsWith is CheckNeeds with runtime as the project's runtime realm: the one a leaves file pins, before
// init records it. runtime is nil when there is none.
func (s *Setup) CheckNeedsWith(runtime *realm.Realm, extra []*realm.Realm) error {
	var problems []string
	for _, u := range s.umbrellas() {
		var leaves []string
		for _, p := range s.projectLeaves() {
			if at, _, _, _ := s.listing(p); at.at == u.at {
				leaves = append(leaves, p)
			}
		}
		provides, joining := runtime, extra // the leaves that init makes are the project's own
		if u.at != "" {
			provides, joining = s.runtimeOf(u), nil
		}
		realms, err := s.leafShapes(leaves, joining, u.at == "" && len(s.Create) > 0)
		if err != nil {
			return err
		}
		for _, r := range realms {
			for _, need := range r.Pack.Needs {
				if _, err := services.Provider(provides, r, need); err != nil {
					problems = append(problems, u.names(err).Error())
				}
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s (no leaf is created and no leaf sandbox starts)", strings.Join(problems, "; "))
	}
	return nil
}

// prepareSkills reads the skills the graph names (spec §5.1): the ones that the run in kept has a copy of, else those of the libraries.
// A node that names a skill nobody has vendored refuses the run before it starts.
func (s *Setup) prepareSkills(override *skills.Libraries, resume *State, kept string) error {
	if resume != nil && kept != "" {
		have, err := resume.readKeptSkills(kept)
		if err != nil {
			return err
		}
		if len(have) > 0 {
			s.skills, s.Skills = have, resume.Skills
			return nil
		}
	}
	libs, err := s.libraries(override)
	if err != nil {
		return err
	}
	if s.Skills, err = recordSkills(libs, s.Graph); err != nil {
		return err
	}
	s.skills, err = skillTexts(libs, s.Skills.Skills)
	return err
}

func (s *Setup) libraries(override *skills.Libraries) (skills.Libraries, error) {
	if override != nil {
		return *override, nil
	}
	return openLibraries(s.Config)
}

// openLibraries opens the libraries a config's skills come from: the pinned one, and the operator's private one
// when factory.yaml names its folder.
func openLibraries(cfg *schema.Factory) (skills.Libraries, error) {
	pinned, err := havamal.Embedded()
	if err != nil {
		return skills.Libraries{}, err
	}
	libs := skills.Libraries{Pinned: pinned}
	if dir := cfg.Skills.PrivateDir; dir != "" {
		if libs.Private, err = havamal.OpenPrivate(dir); err != nil {
			return skills.Libraries{}, err
		}
	}
	return libs, nil
}

// recordSkills records the skills g names, its nodes' and their reviewers', from libs. A skill nobody has
// vendored is refused.
func recordSkills(libs skills.Libraries, g *schema.Graph) (skills.Record, error) {
	var names []string
	for _, n := range g.All() {
		names = append(names, n.Skills...)
		for _, rv := range n.Reviewers {
			names = append(names, rv.Skills...)
		}
	}
	rec, err := libs.Record(names)
	if err != nil {
		return skills.Record{}, fmt.Errorf("the graph names a skill the library lacks: %w", err)
	}
	return rec, nil
}

// nodeRoles returns the roles a node's sessions run as: an agent node's, or a loop's implementer and
// its reviewers.
func nodeRoles(n schema.Node) []string {
	switch n.Kind {
	case schema.KindAgent:
		return []string{n.Role}
	case schema.KindLoop:
		out := []string{n.Role}
		for _, rv := range n.Reviewers {
			out = append(out, rv.Role)
		}
		return out
	}
	return nil
}
