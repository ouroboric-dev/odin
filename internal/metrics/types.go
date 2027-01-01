// Package metrics reads a finished or running run's ledger, run.json and score.json, and answers the questions
// of spec §10.2: what the run cost, how long the factory worked, how often a loop passed first time, how many
// times a person had to step in, and what the hidden suite scored. It writes nothing. Every number comes from a
// ledger whose hash chain checked out, so a ledger that was changed gives no numbers at all.
package metrics

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/ouroboric-dev/gungnir/schema"
)

// Duration is a time.Duration that is written in JSON as whole milliseconds, which the field names promise.
type Duration time.Duration

// MarshalJSON writes d as milliseconds.
func (d Duration) MarshalJSON() ([]byte, error) {
	return []byte(strconv.FormatInt(time.Duration(d).Milliseconds(), 10)), nil
}

// Round is d to the second, for a table.
func (d Duration) Round() time.Duration { return time.Duration(d).Round(time.Second) }

// Usage is what sessions used. Cost is the sum of the sessions' own cost fields.
type Usage struct {
	InTok         int64   `json:"in_tokens"`
	OutTok        int64   `json:"out_tokens"`
	CacheTok      int64   `json:"cache_read_tokens"`
	Turns         int64   `json:"turns"`
	Compactions   int64   `json:"compactions,omitempty"` // how often the harness compacted a session's context; a measurement, no limit
	CostUSD       float64 `json:"cost_usd"`
	EstimatedUSD  float64 `json:"estimated_usd"` // of CostUSD: sessions whose adapter estimated the cost
	BilledUSD     float64 `json:"billed_usd"`    // of CostUSD: what a paid API billed. The rest is what subscription sessions would cost on the API
	Sessions      int     `json:"sessions"`
	LocalSessions int     `json:"local_sessions,omitempty"` // of Sessions: those a local model ran, which bill nothing
	Unpriced      int     `json:"unpriced_sessions"`        // sessions with tokens and no cost: their cost is unknown, not zero (B-107)

	BilledEstimated bool `json:"-"` // a part of BilledUSD, or all, is an estimate; printed, in no record
}

func (u *Usage) add(o Usage) {
	u.InTok += o.InTok
	u.OutTok += o.OutTok
	u.CacheTok += o.CacheTok
	u.Turns += o.Turns
	u.Compactions += o.Compactions
	u.CostUSD += o.CostUSD
	u.EstimatedUSD += o.EstimatedUSD
	u.BilledUSD += o.BilledUSD
	u.Sessions += o.Sessions
	u.LocalSessions += o.LocalSessions
	u.Unpriced += o.Unpriced
	u.BilledEstimated = u.BilledEstimated || o.BilledEstimated
}

// Time is the run's clock. Elapsed runs from the first line to the run's end, or to the last line of a run that
// has not ended. Active is what is left when the approval waits and the time the run was stopped are taken out.
type Time struct {
	Elapsed      Duration `json:"elapsed_ms"`
	Active       Duration `json:"active_ms"`
	ApprovalWait Duration `json:"approval_wait_ms"` // from gate_pending to the decision
	Stopped      Duration `json:"stopped_ms"`       // from a failure, a pause or a killed process to the resume
}

// Setting is the agent and model of a role.
type Setting struct {
	Agent string `json:"agent"`
	Model string `json:"model"`
}

// Run is everything ygg view metrics says about one run.
type Run struct {
	ID              string                       `json:"run"`
	Status          string                       `json:"status"`
	Mode            string                       `json:"mode"`
	Graph           string                       `json:"graph"`
	GraphVersion    string                       `json:"graph_version"`
	Factory         []string                     `json:"factory"` // the builds of ygg that wrote lines of the ledger, in the order they first did
	ConfigSHA256    string                       `json:"config_sha256"`
	BriefSHA256     string                       `json:"brief_sha256,omitempty"`
	ResourcesSHA256 string                       `json:"resources_sha256,omitempty"`
	Roles           map[string]Setting           `json:"roles"`
	Steps           map[string]schema.StepChoice `json:"steps,omitempty"` // who did each step last and where; none for a run of an older ygg, which has Roles alone
	Realms          map[string]string            `json:"realms"`          // realm name: version
	Time            Time                         `json:"time"`
	Usage           Usage                        `json:"usage"`
	ByRole          map[string]Usage             `json:"by_role"`                  // "role adapter model", and " at endpoint" where the ledger has it: what its sessions used
	SmallRequests   *Usage                       `json:"small_requests,omitempty"` // of Usage: what the small requests before the first session used, in no role and no session
	Tasks           []Task                       `json:"tasks"`
	Leaves          map[string]Group             `json:"leaves"`
	BlockedTasks    []BlockedTask                `json:"blocked_tasks"`
	Retries         int                          `json:"retries"`
	Warnings        []string                     `json:"warnings"` // things that do not add up, such as a ledger and run.json that disagree

	did map[string][]schema.StepChoice // every choice that a step had, the last of which is in Steps

	RepairPath RepairVerdict `json:"-"` // printed with --repair-path, in no record

	Loops         Loops         `json:"loops"`
	Review        Review        `json:"review"`
	Findings      Findings      `json:"findings"`
	Interventions Interventions `json:"interventions"`
	Grade         *Grade        `json:"grade,omitempty"`
	GradeSkipped  bool          `json:"-"` // a grade node was skipped, as factory.yaml has no grader; it is in no record
	Routing       Routing       `json:"routing"`
	ScopedRefused int           `json:"-"` // scoped passes a later full run of the same leaf refused; printed, in no record

	// The experiment record's own parts (ygg.run-record/v1, change typed-boundaries §5).
	Setup      Setup              `json:"setup"`
	Harness    Harness            `json:"harness"`
	Retro      json.RawMessage    `json:"retro,omitempty"`      // the retrospective's output, as Odin kept and validated it
	Judgements []schema.Judgement `json:"judgements,omitempty"` // the operator's, of the run and of its tasks
	Process    *Process           `json:"process,omitempty"`    // a library run's process (spec §3.9); a legacy run has none

	// ScenariosNotRun are the scenarios of the plan that had not run when the record was built, and why (change
	// binding-contract-and-scenarios, CS-T16): nil for a graph with no scenarios node, an empty list when none is
	// waiting or given up. It is final only once the run is done.
	ScenariosNotRun *[]schema.ScenarioNotRun `json:"scenarios_not_run,omitempty"`
}

// Process is what the record keeps of a library run's process: the document of its process pack
// (ygg.process/v1) without the sources, the flat graph's and the skills' hashes.
type Process struct {
	Graph       string                `json:"graph"`
	Version     string                `json:"version"`
	Fingerprint string                `json:"fingerprint"`
	Local       bool                  `json:"local"`
	Parts       []schema.ProcessPart  `json:"parts"`
	Params      []schema.ProcessParam `json:"params"`
}
