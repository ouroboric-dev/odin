package metrics

import (
	"bufio"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/ledger"
)

// maxLine bounds one ledger line; the ledger schema keeps lines far below it.
const maxLine = 4 << 20

// Collect reads the run in dir (a folder of .factory/runs) and measures it. The ledger's hash chain is checked
// first, against the anchor in run.json: a ledger that was changed or cut short is an error and gives no numbers.
func Collect(dir string) (*Run, error) {
	state, err := loadRecord(dir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "ledger.jsonl")
	head, err := ledger.Verify(path, state.Ledger)
	if err != nil {
		return nil, fmt.Errorf("the ledger of run %s can't be trusted: %w", state.ID, err)
	}
	events, err := readEvents(path)
	if err != nil {
		return nil, err
	}
	// A line appended after Verify read the file was never verified: only the verified lines count.
	if int64(len(events)) > head.Seq {
		events = events[:head.Seq]
	}
	r := &Run{ID: state.ID, Status: string(state.Status), Mode: string(state.Mode), Graph: state.Graph, GraphVersion: state.GraphVersion,
		ConfigSHA256: state.ConfigSHA256, BriefSHA256: state.BriefSHA256, ResourcesSHA256: state.ResourcesSHA256, Roles: map[string]Setting{}, Realms: map[string]string{},
		ByRole: map[string]Usage{}, Leaves: map[string]Group{}, Tasks: []Task{}, BlockedTasks: []BlockedTask{}, Factory: []string{}, Warnings: []string{},
		Setup: newSetup(), Harness: newHarness(), RepairPath: RepairPath(events)}
	r.choices(state, events)
	for name, rr := range state.Roles {
		r.Roles[name] = Setting(rr)
	}
	for name, rl := range state.Realms {
		r.Realms[name] = rl.Version
	}
	if len(events) == 0 {
		r.experiment(dir, state, events)
		return r, nil
	}
	r.Time = Clock(events)
	taskUsage := map[string]Usage{}
	slugs := taskSlugs(state.Features)
	for _, e := range events {
		switch e.Name {
		case gungnir.EventRunStarted, gungnir.EventRunResumed:
			if e.FactoryVersion != "" && !slices.Contains(r.Factory, e.FactoryVersion) {
				r.Factory = append(r.Factory, e.FactoryVersion)
			}
		case gungnir.EventRetry:
			r.Retries++
		}
		if e.Name == gungnir.EventSmallRequest {
			u := smallUsage(e)
			if r.SmallRequests == nil {
				r.SmallRequests = &Usage{}
			}
			r.SmallRequests.add(u)
			r.Usage.add(u)
			continue
		}
		u, ok := sessionUsage(e)
		if !ok {
			continue
		}
		r.Usage.add(u)
		key := sessionKey(e)
		by := r.ByRole[key]
		by.add(u)
		r.ByRole[key] = by
		task := e.Task
		if task == "" {
			task = taskOf(e.Node, slugs)
		}
		if task != "" {
			tu := taskUsage[task]
			tu.add(u)
			taskUsage[task] = tu
		}
	}
	r.tasks(state, taskUsage)
	r.crossCheck(state)
	if err := r.measure(state, events); err != nil {
		return nil, err
	}
	r.scopedRefused(state, events)
	r.routing(events)
	if err := r.grade(dir, state, events); err != nil {
		return nil, err
	}
	r.experiment(dir, state, events)
	return r, nil
}

// choices puts who did each step into r, and into state in the place of what run.json said, so that all which is read from
// it afterwards tells of the past.
func (r *Run) choices(state *record, events []gungnir.Event) {
	if state.Steps == nil {
		return
	}
	said := map[string]schema.StepChoice{}
	for name, st := range state.Steps {
		said[name] = st.StepChoice
	}
	r.did = Choices(events, state.Features, said)
	r.Steps = Last(r.did)
	roles, differ := map[string]roleRecord{}, map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(r.did)) {
		st := state.Steps[name]
		st.StepChoice = r.Steps[name]
		state.Steps[name] = st
		for _, c := range r.did[name] {
			rr := roleRecord{Agent: c.Agent, Model: c.Model}
			if was, ok := roles[st.Role]; ok && was != rr {
				differ[st.Role] = true
			}
			roles[st.Role] = rr
		}
		if len(r.did[name]) > 1 {
			r.Warnings = append(r.Warnings, fmt.Sprintf("the step %s was done by %s: the record's steps has the last", name, texts(r.did[name], choiceText)))
		}
	}
	maps.DeleteFunc(roles, func(role string, _ roleRecord) bool { return differ[role] })
	state.Roles = roles
}

// experiment fills what the experiment record adds to the metrics: the setup, the harness's health, each task's
// size and the scenarios that never ran. What it can't read is a warning, never an error: the metrics stand without it.
func (r *Run) experiment(dir string, state *record, events []gungnir.Event) {
	r.setup(state, events)
	r.process(state)
	r.harness(dir, state, events)
	r.sizes(state, events)
	r.scenariosNotRun(state)
	r.judgements(dir)
	r.retro(dir, state)
}

// retro reads the retrospective's answer (ygg.retro/v1), as Odin kept and validated it in outputs/, into the record.
// A run whose retro has not answered has none. The record holds one: of two retro nodes, the first by id is kept,
// and the other is a warning.
func (r *Run) retro(dir string, state *record) {
	var keys []string
	for k, ref := range state.Outputs {
		if schema.Contract(ref.Contract) == schema.ContractRetro {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		if r.Retro != nil {
			r.Warnings = append(r.Warnings, fmt.Sprintf("the retro of %s is left out: the record holds one retrospective", k))
			continue
		}
		ref := state.Outputs[k]
		data, err := readKept(dir, k, ref.Path, ref.SHA256, schema.ContractRetro)
		if err != nil {
			r.Warnings = append(r.Warnings, fmt.Sprintf("the retro of %s is left out: %v", k, err))
			continue
		}
		r.Retro = json.RawMessage(data)
	}
}

func readEvents(path string) ([]gungnir.Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), maxLine)
	var out []gungnir.Event
	for n := 1; sc.Scan(); n++ {
		var e gungnir.Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", path, n, err)
		}
		out = append(out, e)
	}
	return out, sc.Err()
}

// SessionUsage is the usage of a ledger line that records one session, and whether it records one: the same rule
// that adds a run's usage up, for the run view to place by session.
func SessionUsage(e gungnir.Event) (Usage, bool) { return sessionUsage(e) }

// sessionUsage is the usage of a ledger line that records one session. The run's own totals (run_finished,
// run_paused, run_failed) repeat the sessions and are left out, and a small request is no session (smallUsage).
func sessionUsage(e gungnir.Event) (Usage, bool) {
	switch e.Name {
	case gungnir.EventRunFinished, gungnir.EventRunPaused, gungnir.EventRunFailed, gungnir.EventSmallRequest:
		return Usage{}, false
	}
	if e.InputTokens == 0 && e.OutputTokens == 0 && e.Turns == 0 && e.Compactions == 0 && e.CostUSD == 0 {
		return Usage{}, false
	}
	u := Usage{InTok: e.InputTokens, OutTok: e.OutputTokens, CacheTok: e.CacheReadTokens, Turns: e.Turns, Compactions: e.Compactions, CostUSD: e.CostUSD, Sessions: 1}
	if e.CostEstimated {
		u.EstimatedUSD = e.CostUSD
	}
	paid, local := olderPaid(e.Adapter, e.Model), olderLocal(e.Model) || e.Provider == "local"
	if e.Paid != nil {
		paid = *e.Paid
		local = !paid && e.Endpoint != schema.EndpointClaude
	}
	if paid {
		u.BilledUSD, u.BilledEstimated = e.CostUSD, e.CostEstimated
	}
	if local {
		u.LocalSessions = 1
	}
	if e.CostUSD == 0 && (e.InputTokens > 0 || e.OutputTokens > 0) && e.Adapter != "scripted" {
		u.Unpriced = 1
	}
	return u, true
}

// smallUsage is what the line of a small request says that it used. It counts as no session.
func smallUsage(e gungnir.Event) Usage {
	e.Name = gungnir.EventNodeFinished
	u, _ := sessionUsage(e)
	u.Sessions, u.LocalSessions, u.Unpriced = 0, 0, 0
	return u
}

// crossCheck compares what the ledger's sessions add up to with the totals run.json keeps. They are written
// apart, so a difference means one of them is wrong or the run was edited.
func (r *Run) crossCheck(state *record) {
	u := state.Usage
	if more := u.CostUSD - r.Usage.CostUSD; r.Steps != nil && more > 1e-6 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("run.json has $%.4f more than the lines of the ledger cost", more))
	}
	if u.InTok+u.OutTok+u.Turns == 0 {
		return
	}
	if r.Usage.InTok != u.InTok || r.Usage.OutTok != u.OutTok || r.Usage.Turns != u.Turns {
		r.Warnings = append(r.Warnings, fmt.Sprintf("the ledger's sessions add up to %d tokens in, %d out and %d turns, but run.json says %d, %d and %d",
			r.Usage.InTok, r.Usage.OutTok, r.Usage.Turns, u.InTok, u.OutTok, u.Turns))
	}
}
