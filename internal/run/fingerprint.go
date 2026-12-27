package run

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
)

// ReadPrompt reads the prompt file of a session from the realm called realm, or from the graph pack for "", and
// keeps its hash in run.json if the run has none for it yet (ruling R55): a realm's prompt is known only when a
// task's loop expands. A prompt whose bytes do not hash as the run kept is refused with a *ChangedError (ruling
// R56). A file outside the pack or the realm is refused.
func (r *Run) ReadPrompt(realm, file string) ([]byte, error) {
	b, err := r.Setup.readPrompt(realm, file)
	if err != nil {
		return nil, err
	}
	if r.State.PromptSHA256 == nil {
		r.State.PromptSHA256 = map[string]string{}
	}
	if err := r.State.keep(r.State.PromptSHA256, "prompt", promptKey(realm, file), sum(b)); err != nil {
		return nil, err
	}
	return b, nil
}

// promptKey names a prompt in run.json: its path in the graph pack, or <realm>:<path> for a realm's.
func promptKey(realm, file string) string {
	if realm == "" {
		return file
	}
	return realm + ":" + file
}

// readPrompt reads a prompt file inside the graph pack or a realm.
func (s *Setup) readPrompt(realm, file string) ([]byte, error) {
	if p := filepath.FromSlash(file); !filepath.IsLocal(p) || filepath.Clean(p) != p {
		return nil, fmt.Errorf("the prompt %q is not inside its pack", file)
	}
	path, err := s.promptFile(realm, file)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// fingerprints are the hash of every prompt the graph pack gives a session (a node's own, where the pack supplies
// it, and every reviewer's) and of every skill the run may load, as the run reads them when it starts.
func fingerprints(setup *Setup) (prompts, skillHashes map[string]string, err error) {
	prompts = map[string]string{}
	for _, file := range PackPrompts(setup.Graph) {
		b, err := setup.readPrompt("", file)
		if err != nil {
			return nil, nil, err
		}
		prompts[file] = sum(b)
	}
	skillHashes = map[string]string{}
	for _, k := range setup.skills {
		skillHashes[k.Name] = k.SHA256
	}
	return prompts, skillHashes, nil
}

// changedSkills names the skills that are not the ones the run s began with.
func (s *Setup) changedSkills(st *State) string {
	var out []string
	for _, k := range s.skills {
		if was := st.SkillSHA256[k.Name]; was != "" && was != k.SHA256 {
			out = append(out, k.Name)
		}
	}
	if len(out) == 0 {
		return "one of " + strings.Join(st.Skills.Skills, ", ")
	}
	return strings.Join(out, ", ")
}

// PackPrompts are the prompts the graph pack gives the sessions of g, by their path in the pack: a node's own, where
// the pack supplies it, and every reviewer's, each once, in the graph's order. A run keeps the hash of each when it
// starts.
func PackPrompts(g *schema.Graph) []string {
	var out []string
	add := func(file string) {
		if file != "" && !slices.Contains(out, file) {
			out = append(out, file)
		}
	}
	for _, n := range g.All() {
		if n.RealmFrom != schema.RealmLeaf {
			add(n.Prompt)
		}
		for _, rv := range n.Reviewers {
			add(rv.Prompt)
		}
	}
	return out
}

// ChangedError is a prompt, a skill or a realm's rules file (RealmRules) whose bytes are not the ones the run kept the
// hash of (ruling R56): a run uses one set of instructions, or its numbers compare with nothing. The session that
// would read it does not start.
type ChangedError struct {
	Kind, Name    string // "prompt", "skill" or "rules file", and its key in run.json
	Recorded, Now string // the sha256 the run kept, and the one read now
}

func (e *ChangedError) Error() string {
	return fmt.Sprintf("the %s %s changed during the run (recorded sha256 %.12s…, now %.12s…); start a new run", e.Kind, e.Name, e.Recorded, e.Now)
}

// LoadSkills is the skills section of a session's prompt, for the skills it names, as the run began with them: neither ygg's library nor
// the operator's private folder is read again (kept.go). A skill whose files do not hash as the run recorded is refused with a
// *ChangedError; one with no hash in run.json yet gets it now.
func (r *Run) LoadSkills(names []string) (string, error) {
	if len(names) == 0 {
		return "", nil
	}
	var all []keptSkill
	for i, name := range names {
		at := slices.IndexFunc(r.Setup.skills, func(k keptSkill) bool { return k.Name == name })
		if at < 0 {
			return "", fmt.Errorf("the run has no skill %q: its graph does not name it", name)
		}
		if slices.Contains(names[:i], name) {
			return "", fmt.Errorf("skill %q is named twice", name)
		}
		all = append(all, r.Setup.skills[at])
	}
	if r.State.SkillSHA256 == nil {
		r.State.SkillSHA256 = map[string]string{}
	}
	for _, k := range all {
		if err := r.State.keep(r.State.SkillSHA256, "skill", k.Name, k.SHA256); err != nil {
			return "", err
		}
	}
	return joinSkills(all), nil
}

// keep keeps hash under name in kept if there is none, and refuses one that differs from what is kept.
func (s *State) keep(kept map[string]string, kind, name, hash string) error {
	switch was := kept[name]; {
	case was == "":
		kept[name] = hash
	case was != hash:
		return &ChangedError{Kind: kind, Name: name, Recorded: was, Now: hash}
	}
	return nil
}
