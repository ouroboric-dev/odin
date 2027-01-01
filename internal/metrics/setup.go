package metrics

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/run"
)

// RoleSetup is one role's agent, model, CLI version and reasoning. A role whose steps have not the same agent and model has
// none: Run.Steps has them.
type RoleSetup struct {
	Agent      string `json:"agent"`
	Model      string `json:"model"`
	CLIVersion string `json:"cli_version,omitempty"` // what the role's sessions reported; none for an adapter that reports none
	Reasoning  string `json:"reasoning,omitempty"`   // the effort its steps were sent, none when they differ; of a run of an older ygg, as factory.yaml set it
}

// Setup is what a run was set up with: each role, and a fingerprint of each thing its agents were given. Two runs
// with the same setup ran the same factory on the same task, so their numbers compare.
type Setup struct {
	Roles       map[string]RoleSetup `json:"roles"`
	Graph       map[string]string    `json:"graph"`   // graph name: the sha256 of its pack's files, as the run recorded it
	Prompts     map[string]string    `json:"prompts"` // a prompt's path in the graph pack, or <realm>:<path>: the sha256 the run read
	Skills      map[string]string    `json:"skills"`  // skill name: the sha256 of its files (havamal.SetHash of the one skill)
	Realms      map[string]string    `json:"realms"`  // realm name: the sha256 of its files, as the run recorded it
	Task        string               `json:"task,omitempty"`
	TaskVersion string               `json:"task_version,omitempty"`
	Factory     string               `json:"factory,omitempty"` // the build of ygg that started the run
}

func newSetup() Setup {
	return Setup{Roles: map[string]RoleSetup{}, Graph: map[string]string{}, Prompts: map[string]string{}, Skills: map[string]string{},
		Realms: map[string]string{}}
}

// setup fills the record's setup, from what run.json kept when the run started: the graph's and the realms' hashes,
// which a resume checks, and the hash of each prompt and skill the run read. Only the roles' reasoning of a run of an
// older ygg is read from factory.yaml, and only while the file is the one the run last used.
func (r *Run) setup(state *record, events []gungnir.Event) {
	s := newSetup()
	cli := map[string]string{}
	for _, e := range events {
		if e.Role != "" && e.CLIVersion != "" {
			cli[e.Role] = e.CLIVersion
		}
	}
	reasoning := r.reasoning(state)
	for name, rr := range state.Roles {
		s.Roles[name] = RoleSetup{Agent: rr.Agent, Model: rr.Model, CLIVersion: cli[name], Reasoning: reasoning[name]}
	}
	if state.Graph != "" && state.GraphPackSHA256 != "" {
		s.Graph[state.Graph] = state.GraphPackSHA256
	}
	for name, rl := range state.Realms {
		if rl.SHA256 != "" {
			s.Realms[name] = rl.SHA256
		}
	}
	r.fingerprints(state, &s)
	if r.Grade != nil {
		s.Task, s.TaskVersion = r.Grade.Task, r.Grade.TaskVersion
	}
	s.Factory = state.Factory
	if s.Factory == "" && len(r.Factory) > 0 {
		s.Factory = r.Factory[0]
	}
	r.Setup = s
}

// reasoning is each role's reasoning: the effort that all its steps were sent, or, for a run of an older ygg, what
// factory.yaml says, if the file is still the one the run last used.
func (r *Run) reasoning(state *record) map[string]string {
	out := map[string]string{}
	if state.Steps != nil {
		differ := map[string]bool{}
		for _, st := range state.Steps {
			was, ok := out[st.Role]
			differ[st.Role] = differ[st.Role] || ok && was != st.Effort
			out[st.Role] = st.Effort
		}
		maps.DeleteFunc(out, func(role, _ string) bool { return differ[role] })
		return out
	}
	if state.ConfigPath == "" {
		return out
	}
	f, data, err := credentials.LoadOld(state.ConfigPath, adapters.All)
	if data == nil {
		r.Warnings = append(r.Warnings, fmt.Sprintf("the roles' reasoning is left out: %v", err))
		return out
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != state.ConfigSHA256 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("the roles' reasoning is left out: %s changed since the run last used it", state.ConfigPath))
		return out
	}
	if err != nil {
		r.Warnings = append(r.Warnings, fmt.Sprintf("the roles' reasoning is left out: %v", err))
		return out
	}
	for name, role := range f.Roles {
		if role.Reasoning != "" {
			out[name] = role.Reasoning
		}
	}
	return out
}

// fingerprints copies the hashes of the prompts and skills that run.json kept when the run started, from the bytes
// the run read (ruling R55). The record never reads the files again: they may have changed since. A run from before
// run.json kept them has none, and the record says so. One that a build keeping them resumed has the hashes of what
// it read after the resume only, and the record names each prompt and skill with none.
func (r *Run) fingerprints(state *record, s *Setup) {
	maps.Copy(s.Prompts, state.PromptSHA256)
	maps.Copy(s.Skills, state.SkillSHA256)
	if state.GraphDir != "" && len(state.PromptSHA256) == 0 {
		r.Warnings = append(r.Warnings, "the record has no prompt or skill hashes: run.json keeps no hash of its prompts, so the run started before ygg kept them")
		return
	}
	var missing []string
	for _, p := range packPrompts(state) {
		if state.PromptSHA256[p] == "" {
			missing = append(missing, "the prompt "+p)
		}
	}
	for _, name := range state.Skills.Skills {
		if state.SkillSHA256[name] == "" {
			missing = append(missing, "the skill "+name)
		}
	}
	if len(missing) > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("the record's prompt and skill hashes are partial: run.json keeps none for %s, so the run started before ygg kept them and only what it read after a resume has one", strings.Join(missing, ", ")))
	}
}

// packPrompts are the prompts the run's graph gives its sessions (runGraph). A graph that is gone or changed cannot
// say what they were, and gives none.
func packPrompts(state *record) []string {
	g := runGraph(state)
	if g == nil {
		return nil
	}
	return run.PackPrompts(g)
}

// runGraph is the run's graph, read from the graph.yaml of its pack only while that file is the one the run read (its
// sha256 in run.json); nil for a graph that is gone or changed.
func runGraph(state *record) *schema.Graph {
	if state.GraphDir == "" || state.GraphSHA256 == "" {
		return nil
	}
	p, err := schema.LoadPack(state.GraphDir)
	if err != nil || p.Graph == "" {
		return nil
	}
	file := filepath.Join(state.GraphDir, p.Graph)
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != state.GraphSHA256 {
		return nil
	}
	parse := schema.ParseGraph
	if state.ProcessSHA256 != "" { // the resolver wrote it, with a choice at each step
		parse = schema.ParseRunGraph
	}
	g, err := parse(file, data)
	if err != nil {
		return nil
	}
	return g
}

// process reads a library run's process from the process pack in its graph_dir (spec §3.9), never from the libraries,
// which a pin move may have left behind. A legacy run has no process_sha256 and gets none. A pack that is gone, or
// whose process.json no longer hashes as run.json recorded, is a warning and no process: the record says nothing it
// cannot stand behind.
func (r *Run) process(state *record) {
	if state.ProcessSHA256 == "" {
		return
	}
	file := filepath.Join(state.GraphDir, "process.json")
	data, err := os.ReadFile(file)
	if err != nil {
		r.Warnings = append(r.Warnings, fmt.Sprintf("the process is left out: %v", err))
		return
	}
	if got := sha256.Sum256(data); hex.EncodeToString(got[:]) != state.ProcessSHA256 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("the process is left out: %s changed since the run started", file))
		return
	}
	var p schema.Process
	if err := json.Unmarshal(data, &p); err != nil {
		r.Warnings = append(r.Warnings, fmt.Sprintf("the process is left out: %s: %v", file, err))
		return
	}
	r.Process = &Process{Graph: p.Graph, Version: p.Version, Fingerprint: p.Fingerprint, Local: p.Local, Parts: p.Parts, Params: p.Params}
	if r.Process.Parts == nil {
		r.Process.Parts = []schema.ProcessPart{}
	}
	if r.Process.Params == nil {
		r.Process.Params = []schema.ProcessParam{}
	}
}
