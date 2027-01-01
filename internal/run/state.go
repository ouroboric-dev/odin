// Package run holds a run's directory, its run.json, its lock, and the checks that a run may start
// or continue (spec §4.1, §4.3, §12).
package run

import (
	"bytes"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ouroboric-dev/gleipnir/skills"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/budget"
	"github.com/ouroboric-dev/odin/internal/ledger"
	"github.com/ouroboric-dev/odin/internal/lock"
)

// StateSchema names the run.json format.
const StateSchema = "ygg.run/v3" // v2: runs live in the instance tree (Phase 2); v3: a graph pack leads, not a realm (Voluspa)

// stateSchemaV2 is the format of a run that a realm led. It can't be resumed: its positions and prompts came
// from that realm, which is no longer the graph.
const stateSchemaV2 = "ygg.run/v2"

// Status is where a run stands.
type Status string

const (
	StatusRunning Status = "running" // a process is walking the graph, or died while it was
	StatusStopped Status = "stopped" // waiting at an approval point
	StatusFailed  Status = "failed"  // a node failed; resume re-runs it
	StatusPaused  Status = "paused"  // the provider takes no more requests for now; resume re-runs the node once it does
	StatusDone    Status = "done"
)

// RealmRecord is a realm leaf as the run loaded it.
type RealmRecord struct {
	Version string `json:"version"`
	Dir     string `json:"dir"`
	SHA256  string `json:"sha256"`           // of every file a run could read; a resume refuses a realm whose hash changed
	Commit  string `json:"commit,omitempty"` // of the git repository that dir is in, at the time of the copy: what puts the realm back (kept.go)
}

// RoleRecord is the agent and model a role used.
type RoleRecord struct {
	Agent string `json:"agent"`
	Model string `json:"model"`
}

// StepRecord is who does a step of the run from now on and where, as its line in the table says (Row). What each session
// used is in the ledger. The effort is as it is sent.
type StepRecord struct {
	Role string `json:"role"`
	schema.StepChoice
	Context int      `json:"context,omitempty"`
	Output  int      `json:"output,omitempty"`
	Private bool     `json:"private,omitempty"` // the operator's word on the endpoint
	Remarks []string `json:"remarks,omitempty"`
}

// ServeRecord is which endpoints may serve the steps of a run, and By what said so: --serve, or serve of a config, by its path.
type ServeRecord struct {
	By      string            `json:"by"`
	Default []string          `json:"default,omitempty"`
	Steps   map[string]string `json:"steps,omitempty"`
}

// UsedConfig is a config that a run used, as its bytes were then.
type UsedConfig struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// State is run.json. Odin is its only writer.
type State struct {
	// CommandProject is the folder that a printed command for the run names with --project: that of a run in place which
	// this command was given with --project. "" is a run that its id finds from where the person stands. It is not kept.
	CommandProject string `json:"-"`

	Schema          string                    `json:"schema"`
	ID              string                    `json:"id"`
	Status          Status                    `json:"status"`
	Mode            gungnir.Mode              `json:"mode"`
	Graph           string                    `json:"graph"`                     // the graph pack's name
	GraphVersion    string                    `json:"graph_version"`             // the graph pack's version
	GraphCommit     string                    `json:"graph_commit,omitempty"`    // of a plain graph, as RealmRecord.Commit
	GraphDir        string                    `json:"graph_dir"`                 // the graph pack's folder, absolute: a resume loads it from there
	GraphNamed      *bool                     `json:"graph_named,omitempty"`     // it was named, and found in the config's store: what a new run takes is looked for there. nil in a run of an older ygg
	Set             []string                  `json:"set,omitempty"`             // a library graph: each --set as given
	LocalLibraries  map[string]string         `json:"local_libraries,omitempty"` // a library graph: the folder of each --library, absolute
	GraphPackSHA256 string                    `json:"graph_pack_sha256"`         // of every file of the graph pack a run could read
	GraphSHA256     string                    `json:"graph_sha256"`              // of graph.yaml
	Realms          map[string]RealmRecord    `json:"realms,omitempty"`          // every realm of the run, by name
	Factory         string                    `json:"factory,omitempty"`         // the build of ygg that started the run (version.Factory)
	ConfigPath      string                    `json:"config_path"`
	ConfigSHA256    string                    `json:"config_sha256"`
	EarlierConfigs  []UsedConfig              `json:"earlier_configs,omitempty"` // each other config the run used before that one, or that a command read after its end, such as ygg run grade
	Brief           string                    `json:"brief,omitempty"`
	BriefSHA256     string                    `json:"brief_sha256,omitempty"`
	Reference       string                    `json:"reference,omitempty"`         // the brief's reference (a ticket id), from the factory config's run_name pattern
	Title           string                    `json:"title,omitempty"`             // the run's title, when one is given
	Name            string                    `json:"name,omitempty"`              // the name the run was given
	Item            string                    `json:"item,omitempty"`              // the tracker item the run started from (--item)
	ItemSHA256      string                    `json:"item_sha256,omitempty"`       // of item.json
	ItemRevision    string                    `json:"item_revision,omitempty"`     // gungnir.TrackerRevision of the item as the tracker answered
	ItemState       string                    `json:"item_state,omitempty"`        // the item's state in the copy
	ItemSent        string                    `json:"item_sent,omitempty"`         // the last stop or end sent to the tracker: moment, status, gate or node, position
	DesignSHA256    string                    `json:"design_sha256,omitempty"`     // of the design input copied to .factory/design (spec §4.1)
	ResourcesSHA256 string                    `json:"resources_sha256,omitempty"`  // of the resource files copied to .factory/resources
	EarlierUISHA256 string                    `json:"earlier_ui_sha256,omitempty"` // of earlier-ui.json, what the run read of the earlier UI designs (spec §4.2)
	Roles           map[string]RoleRecord     `json:"roles"`                       // for a reader from before Steps: a role whose steps have not the same agent and model is left out
	Steps           map[string]StepRecord     `json:"steps,omitempty"`             // by the step's name; none for a run that an older ygg started
	Serve           *ServeRecord              `json:"serve,omitempty"`             // nil when neither --serve nor the config said it, and for an older run
	Endpoints       map[string]EndpointRecord `json:"endpoints,omitempty"`         // those that serve the steps, by name; none for an older run
	SinceEndpoints  bool                      `json:"since_endpoints,omitempty"`   // the ygg that started the run knew endpoints: written at the start alone, so a run from before them never has it, also when it is taken up again
	Root            string                    `json:"root"`                        // the tree's root: the project, or an umbrella above it
	ProjectPath     string                    `json:"project"`                     // the project's path from the root
	Leaves          map[string]LeafRecord     `json:"leaves"`                      // leaf path from the project: the run's branch and checkpoint in it
	Position        int                       `json:"position"`                    // index of the next node to run
	Attempts        map[string]int            `json:"attempts"`                    // node id: attempts started
	Pending         string                    `json:"pending,omitempty"`           // the node waiting for a decision
	PendingGate     gungnir.Gate              `json:"pending_gate,omitempty"`      // the approval point it waits at
	Reviewing       string                    `json:"reviewing,omitempty"`         // at the ui approval point: the node whose UI design waits there for review
	Reasons         map[string]string         `json:"reasons,omitempty"`           // node id: rejection reason for its next attempt
	Rulings         map[string]string         `json:"rulings,omitempty"`           // loop id: the note of an approval at its escalation, which its sessions read as the operator's ruling when it runs again
	ReasonsGiven    map[string]int            `json:"reasons_given,omitempty"`     // key of Reasons, for a loop's sessions: the loop's attempt before which the person gave the reason (change review-loop, §7.2); none for a node that is no loop, or in a state written before the field, and the reason then reads as it did
	RulingsGiven    map[string]int            `json:"rulings_given,omitempty"`     // loop id: the loop's attempt before which the person gave the note in Rulings; a later attempt reads either text as an earlier ruling
	Summaries       map[string]string         `json:"summaries,omitempty"`         // node id: its last result
	Waived          map[string]bool           `json:"waived,omitempty"`            // pointer node id: shrink-guard approved for its next move
	GuardWaived     map[string]bool           `json:"guard_waived,omitempty"`      // node id: guardrail-change approved for its next land, move, publication or change of init
	GuardShown      map[string]string         `json:"guard_shown,omitempty"`       // node id: the guarded change its last stop at guardrail-change showed, by hash; an approval covers that change alone
	Judged          map[string]string         `json:"judged,omitempty"`            // pointer node id: the commit the pointer-contract gate judged, which the move must be to
	Skills          skills.Record             `json:"skills"`                      // every skill the graph names, with the set's hash (spec §5.1)
	PromptSHA256    map[string]string         `json:"prompt_sha256,omitempty"`     // a prompt (its path in the graph pack, or <realm>:<path>): the sha256 of the bytes the run read (ruling R55)
	SkillSHA256     map[string]string         `json:"skill_sha256,omitempty"`      // a skill the run may load: the sha256 of its files, havamal.SetHash of the one skill
	// KeptSkillsSHA256 is the sha256 of the run's copy of its skills (kept/skills.json); empty before there is one.
	KeptSkillsSHA256 string                   `json:"kept_skills_sha256,omitempty"`
	Sandboxes        map[string]gungnir.Env   `json:"sandboxes,omitempty"` // leaf path: its sandbox, while one is up, so a leftover can be stopped
	Usage            gungnir.Usage            `json:"usage"`
	PendingSpend     []budget.Entry           `json:"pending_spend,omitempty"` // spends in Usage the journal couldn't take yet, oldest first
	Paused           *Pause                   `json:"paused,omitempty"`        // why the run is paused
	Warned           map[string]bool          `json:"warned,omitempty"`        // the budget warnings already given, so each comes once
	Loops            map[string]*LoopRecord   `json:"loops,omitempty"`         // loop node id: where its loop stands
	Dispute          *Dispute                 `json:"dispute,omitempty"`       // a ruling on a disputed contract, while it runs the contract and scenarios steps again
	Features         []schema.FeatureRecord   `json:"features,omitempty"`      // the plan's tasks in the order they are built, once the tasks node has run
	Parts            []PartRecord             `json:"parts,omitempty"`         // the parts of a plan of several repositories, in the order they are built; none for another plan
	PlanSource       string                   `json:"plan_source,omitempty"`   // the plan's kept output they came from (outputs/<node>.json), relative to the project
	PlanSHA256       string                   `json:"plan_sha256,omitempty"`   // that output's SHA-256, as Odin kept it
	Expanded         map[string]bool          `json:"expanded,omitempty"`      // foreach node ids already expanded into the nodes of each task
	NewLeaves        map[string]bool          `json:"new_leaves,omitempty"`    // leaf paths this run's init creates: only these get the realm's template
	Returns          map[string]int           `json:"returns,omitempty"`       // node id: how many times its refusal went back into an earlier node; a spec node: how many times Odin's checks sent it back
	Refusals         map[string]string        `json:"refusals,omitempty"`      // node id: what a later step refused, for the node's next attempt
	Private          map[string][]string      `json:"private,omitempty"`       // node id: what goes from a private repository to a public one there, in sentences; nil when nothing does
	Decisions        []GateDecisions          `json:"decisions,omitempty"`     // what people gave at the gates, in the order given: every later session reads it
	Outputs          map[string]OutputRef     `json:"outputs"`                 // session key: its last typed output, kept in outputs/ (change typed-boundaries)
	Fanouts          map[string]*FanoutRecord `json:"fanouts,omitempty"`       // fanout node id: the items whose answers it keeps, while it runs (change ui-design-per-screen)
	Measured         map[string]OpenFindings  `json:"measured,omitempty"`      // fanout node id: the open findings of the measured check on the design it joined, which the UI gate shows (change ui-design-quality)
	// MeasuredShells is, by fanout node id and then by shell name, the open findings of the measured check on the
	// shells of the node's outline, each drawn alone, which the UI gate shows once (change ui-design-quality). A run
	// record written before it has none, and loads as it is.
	MeasuredShells map[string]OpenFindings `json:"measured_shells,omitempty"`
	// Stop is the record of the stop that the run waits at, and Published, by publish node id, the files that the node
	// wrote (change a-run-that-waits).
	Stop      *StopRecord                `json:"stop,omitempty"`
	Published map[string][]PublishedFile `json:"published,omitempty"`
	Ledger    ledger.Anchor              `json:"ledger"`
	Error     string                     `json:"error,omitempty"`
	Exec      *ExecProcess               `json:"exec,omitempty"` // the exec node running now, if any
	Created   time.Time                  `json:"created"`
	Updated   time.Time                  `json:"updated"`
	// ProcessSHA256 and Fingerprint belong to a library run (spec §3.9): the sha256 of its process pack's process.json,
	// which a resume refuses to differ, and its process's fingerprint (spec §3.8). A run of a graph pack has neither.
	ProcessSHA256 string `json:"process_sha256,omitempty"`
	Fingerprint   string `json:"fingerprint,omitempty"`
	// Unknown is, when a reader read run.json (LoadStateToRead), the names of the fields in it that this build does
	// not know, sorted: a newer ygg wrote them. It is never written.
	Unknown []string `json:"-"`
	// GatewayWarnings are what the gateway refused, or counted badly, that decided nothing, no two alike and 50 at most;
	// a run that is done ends with them.
	GatewayWarnings     []string `json:"gateway_warnings,omitempty"`
	GatewayWarningsLeft int      `json:"gateway_warnings_left,omitempty"` // refusals and failed requests past those, which may repeat one
	// UnseenUSD is the part of the billed dollars that is an estimate for requests that may have been open when a gateway ended.
	UnseenUSD float64 `json:"unseen_usd,omitempty"`
}

// PartRecord is a part of the plan and how far it is with the others (change changes-across-repositories, R11). It is the one record
// of what is merged, of what is live and of where a part started: the ledger and delivery.json are never asked. A merge is for all that
// need this part. It counts while the default branch has the work, as last fetched. The words and the tries belong to the stop before this part.
type PartRecord struct {
	schema.Part
	Start  string     `json:"start,omitempty"`      // the commit it started from; empty before it began
	From   string     `json:"from,omitempty"`       // the branch that it was the head of, as last fetched: origin/main; written with Start
	Reads  []PartRead `json:"reads,omitempty"`      // where the files of its needs are read; written with Start
	Merged string     `json:"merged,omitempty"`     // the merged commit, found or named
	Words  []LiveWord `json:"live_words,omitempty"` // what a person said is live of the parts that this one needs
	On     []string   `json:"on,omitempty"`         // the parts on whose landed commit it was built; written with Start
	Waits  []PartWait `json:"waits,omitempty"`      // what it waits for, as last looked at, while the run stands before it
	Tries  []PartTry  `json:"tries,omitempty"`      // the approvals and resumes that left the run at the stop, when they say something new
}

// PartRead is the commit at which a part reads the files that it needs of a repository. It does not change once the part has started,
// whatever becomes of the merge.
type PartRead struct {
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
}

// PartWait is one thing that a person does in a repository before the next part starts. Do is the whole of it, and Short the shortest form
// with the same command, "" when there is none that is shorter.
type PartWait struct {
	Repository string `json:"repository"`
	Do         string `json:"do"`
	Short      string `json:"short,omitempty"`
}

// Line is the wait on one line, whole: the gate file, the terminal and the views all have it so.
func (w PartWait) Line() string { return fmt.Sprintf("%q: %s", w.Repository, w.Do) }

// ShortLine is its shortest form.
func (w PartWait) ShortLine() string {
	return fmt.Sprintf("%q: %s", w.Repository, cmp.Or(w.Short, w.Do))
}

// LiveWord is a person's word on what one need asks to be live. It answers that need, and no need of another part.
type LiveWord struct {
	Repository string    `json:"repository"`
	Asked      string    `json:"asked"` // the live text of the need: another text is asked again
	At         time.Time `json:"at"`
}

// PartTry is an approval at part-done after which something was still missing, with what the person gave, or a resume there that found a merge. Looked are
// the delivered parts whose merge it looked for: an approval did not find it, and a resume did.
type PartTry struct {
	At     time.Time `json:"at"`
	Looked []string  `json:"looked,omitempty"`
	Note   string    `json:"note,omitempty"`
}

// HasLooked reports whether an approval or a resume at the stop before this part looked for the merge of repository, and left the run there.
func (p PartRecord) HasLooked(repository string) bool {
	return slices.ContainsFunc(p.Tries, func(t PartTry) bool { return slices.Contains(t.Looked, repository) })
}

// WaitsAt is what a person names to answer the stop at which the run waits: the gate's node, and for a wait between two parts,
// which no node of the graph makes, part-done.
func (s *State) WaitsAt() string {
	if s.PendingGate == gungnir.GatePartDone {
		return string(gungnir.GatePartDone)
	}
	return s.Pending
}

// GateDecisions is what a person gave at a gate node, approving or rejecting it (spec §7.2, change typed-boundaries):
// the product owner's decisions and answers, which every later session reads and the spec must cite. A rejection's
// reason is not kept here: it goes to the node the gate runs again. Questions holds, by question id, the text of the
// question each answer answered, as the design asked it when the answer was given: a later design may renumber its
// questions (ruling R51).
type GateDecisions struct {
	Gate      string            `json:"gate"`
	Decisions schema.Decisions  `json:"decisions"`
	Questions map[string]string `json:"questions,omitempty"`
}

// OutputRef is where a session's typed output is kept: the document, as the session handed it back and Odin
// validated it, in the run folder at Path, with its contract, its hash and the session's attempt.
type OutputRef struct {
	Contract string `json:"contract"`
	Path     string `json:"path"` // relative to the run folder: outputs/<key>.json
	SHA256   string `json:"sha256"`
	Attempt  int    `json:"attempt"`
	View     string `json:"view,omitempty"` // where a publish node put its view in the project, from the project; a later view links to it
}

// FanoutRecord is where one fanout node stands while it runs (change ui-design-per-screen): which of its items have an
// accepted answer, so that a resume asks only the others. The answers themselves are kept as outputs of the sessions,
// under the session key (outputs/<key>.json). The record goes when the node finishes, so a later run of the node, such
// as the one a rejection at a gate asks for, starts with none: the open findings of the screens it kept go to
// State.Measured then. A record written before Answered and Measured has neither, and loads as it is.
type FanoutRecord struct {
	Basis   string            `json:"basis"`             // what the items came from: the hashes of the outputs the node read; a record of another basis is not used
	Done    map[string]bool   `json:"done,omitempty"`    // item id: its answer is kept and was not refused
	Blocked string            `json:"blocked,omitempty"` // the item whose session answered blocked and waits for a person
	Why     map[string]string `json:"why,omitempty"`     // item id: why its last answer was refused, for its next session
	// Answered is, by item id, an answer that is kept and passed the structure check, whose measured check did not
	// end: its drawing failed, or the process stopped. A resume draws it and asks no session for it.
	Answered map[string]bool `json:"answered,omitempty"`
	// Measured is, by item id, what the measured check found of the item's last answer (change ui-design-quality).
	// For an item that is not done, its next session is told. For one that is done, they are its open findings: the
	// item was kept with them on the node's last attempt. An answer that passes has none.
	Measured OpenFindings `json:"measured,omitempty"`
}

// Measured is the faults the measured check found of one screen's answer, or of one shell drawn alone, and where the
// pictures of that drawing are kept (change ui-design-quality, spec §4.2 and §7.1).
type Measured struct {
	Reasons  []string `json:"reasons"`  // one line for each fault of the screen or the shell, as its session reads it
	Pictures string   `json:"pictures"` // the folder of the kept pictures and their manifest, from the run folder: renders/<session key>/<attempt>
}

// OpenFindings is, by screen id, what the measured check found of the screens of one fanout node; or, by shell name,
// what it found of the shells of the node's outline, each drawn alone (State.MeasuredShells).
type OpenFindings map[string]Measured

// LoopRecord is where one loop node stands (spec §4.2): Jormungandr's state, which holds the attempt,
// the phase and every finding, and why the loop waits for a person, if it does.
type LoopRecord struct {
	State      jormungandr.State `json:"state"`
	Escalation *Escalation       `json:"escalation,omitempty"`
	// Base is the leaf's commit when the loop started, before its first attempt: the task's diff starts there.
	// A state written before this field has none, and the loop records the leaf's commit when it next runs.
	Base string `json:"base,omitempty"`
	// Commits is, for each attempt whose work was committed, the commit it left in the leaf. With the attempt each
	// reviewer last looked at (State.Looked) it gives the commit each reviewer last looked at: a later look is shown
	// what changed since (spec §4.6). A state written before this field has none, and so has a leaf the run does not
	// track; a reviewer's look is then shown as a first look.
	Commits map[int]string `json:"commits,omitempty"`
	// Checks are how the checks of the ladder ended the last time they ran, in attempt ChecksAttempt, read from their
	// typed results: the check_results of the sessions after them. They are kept here, so a resumed session is told
	// what it was told before the stop.
	Checks        []CheckView `json:"checks,omitempty"`
	ChecksAttempt int         `json:"checks_attempt,omitempty"`
	// CheckRan is, for each check of the ladder, the attempt it last ran in. The ladder stops at the first check that
	// fails, so a check after it keeps its findings of an earlier attempt: the gate file of a loop that gave up says
	// which attempt each finding's source last saw (spec §7.3). A state written before this field has none.
	CheckRan map[string]int `json:"check_ran,omitempty"`
	// FullRan is the checks of the ladder whose extra full run a full: task loop has already done, once per
	// loop. A state written before this field has none, and the loop runs it again.
	FullRan []string `json:"full_ran,omitempty"`
}

// CheckView is how one check of a loop's ladder ended, as its typed result (ygg.check/v1) says, for the sessions of
// the loop to read. The lists are empty for a check with no valid typed result: the exit code alone decided it.
type CheckView struct {
	Check       string   `json:"check"`
	Passed      bool     `json:"passed"`
	TimedOut    bool     `json:"timed_out,omitempty"`
	FailedTests []string `json:"failed_tests,omitempty"`
	PassedTests []string `json:"passed_tests,omitempty"`
}

// Escalation is why a loop gave up (spec §7.3): see the Reason constants of Jormungandr. Reviewer is the reviewer
// that could not answer, for reviewer-blocked and reviewer-unreadable: a person's rejection answers it (ruling R52).
// Check and Service are the check that could not run and the service that did not answer, in the check's words,
// for check-unavailable.
type Escalation struct {
	Reason   string `json:"reason"`
	Detail   string `json:"detail"`
	Reviewer string `json:"reviewer,omitempty"`
	Check    string `json:"check,omitempty"`
	Service  string `json:"service,omitempty"`
}

// Dispute is a person's ruling on a contract that a task's implementer disputed (escalation contract-disputed, spec
// §7.1), from the rejection that gave it until the task starts again: the walk runs the contract and scenarios steps
// again, and stops at the scenarios gate. Loop and Task are the loop that escalated and its task's slug. Before holds
// what the two steps had written before the ruling, by node id, copied into the run folder, for the gate to show the
// change.
type Dispute struct {
	Loop   string               `json:"loop"`
	Task   string               `json:"task"`
	Detail string               `json:"detail"` // what the implementer said is wrong
	Ruling string               `json:"ruling"` // the person's ruling, rendered as a rejection
	Before map[string]OutputRef `json:"before,omitempty"`
	// Unready is what readiness finds wrong with the kept plan against the contract and scenarios written again, at the
	// scenarios gate: while it is not empty, the gate stops in every mode and takes no approval.
	Unready string `json:"unready,omitempty"`
	// In a graph with no scenarios gate, the ruling stops at the loop again once the contract is written again: Page is
	// the last such stop's page, and Approved says a person approved the ruling there.
	Page     string `json:"page,omitempty"`
	Approved bool   `json:"approved,omitempty"`
	// Back is the ref that keeps the task's work once its leaf is put back, so a ruling resumed after a failure does
	// not put it back again.
	Back string `json:"back,omitempty"`
}

// Pause is why a run waits for the provider (spec §12).
type Pause struct {
	Node   string    `json:"node"`
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
}

// LeafRecord is where a run stands in one leaf (spec §4.3).
type LeafRecord struct {
	Branch     string `json:"branch"`     // the run's branch: ygg/<run id>
	Base       string `json:"base"`       // the leaf's main when the run started
	Checkpoint string `json:"checkpoint"` // the last checkpoint commit; resume resets the leaf to it
	// DesignSHA256 is the hash of the leaf's own design/ at Base, which its checks compare design/ with: of a leaf of a
	// realm with leaf.ui, in a run with no design input, when design/ is a sound one there; else empty. It is taken once,
	// with Base, so nothing that a session commits changes it.
	DesignSHA256 string `json:"design_sha256,omitempty"`
	// DesignCopied is the commit that holds init's copy of the run's design input, for a leaf of a realm with leaf.ui:
	// DesignMoved compares design/ of main with that one, since Base is from before the copy. A run saved before the
	// field has none.
	DesignCopied string `json:"design_copied,omitempty"`
	// TaskBase is the leaf's main when the task working in it now started: a task given up after its merge landed puts main
	// back to what it was before its lands (spec §7.3).
	TaskBase string `json:"task_base,omitempty"`
	// TaskLands is what the lands do to main, in order: of the task working in it, and of merge nodes outside one.
	// Each is recorded before main moves, so a land that was stopped is known: it moved main when its commits are on
	// main. A run saved before the field was there has none.
	TaskLands []TaskLand `json:"task_lands,omitempty"`
	// LandedBefore is Landed when that task started: Landed goes back to it when the task is taken back. Nil when no
	// task works in the leaf, and in a run saved before the field was there.
	LandedBefore *string `json:"landed_before,omitempty"`
	// Realm and RealmVersion are the realm leaf that provides this leaf, as the run used it, from the leaf's
	// own pin.
	Realm        string `json:"realm,omitempty"`
	RealmVersion string `json:"realm_version,omitempty"`
	// Checked is the passed checks of the leaf, in the order they passed (change checks-run-once): the records of its
	// last checked commit, one a check, and the full records of earlier commits, which stay with their commit. The
	// loop's check step writes them: KeepPassed when a check passes, DropPassed or DropPassedOn when it does not. A
	// run saved before the change has none.
	Checked []CheckRecord `json:"checked,omitempty"`
	// Landed is the commit that the leaf's last land checked and landed on its main (change checks-run-once). A run
	// saved before the change has none.
	Landed string `json:"landed,omitempty"`
}

// TaskLand is a land of a task on its leaf's main, which moves main from Base to Head.
type TaskLand struct {
	Base string `json:"base"`
	Head string `json:"head"`
	// Found is true when the run did not move main so: the land found the task's work, up to Head, on main already.
	Found bool `json:"found,omitempty"`
}

// CheckRecord is a check of a loop's ladder that passed on a leaf commit, with what the check read besides the
// commit (change checks-run-once): the leaf's main, which the checks compare with; the realm whose script and sandbox
// ran it; the design input; the contract of the API leaf it consumes; and, in a run with a binding contract, its hash
// and the operations built (change binding-contract-and-scenarios). A record belongs to its run.
type CheckRecord struct {
	Form         string    `json:"form,omitempty"` // the form the check ran in; empty means full
	Check        string    `json:"check"`
	Commit       string    `json:"commit"`                  // the leaf commit it ran on
	Main         string    `json:"main"`                    // the commit of the leaf's main when it ran
	RealmSHA256  string    `json:"realm_sha256"`            // the realm's files, as the run loaded it (RealmRecord.SHA256)
	DesignSHA256 string    `json:"design_sha256,omitempty"` // the design hash that the check was given (State.DesignHash); none without one
	Contract     string    `json:"contract,omitempty"`      // the commit the project records for the API leaf whose contract the leaf's copy follows; none when there is none
	Bound        string    `json:"bound,omitempty"`         // the binding contract's hash and the operations the check was given, as "<hash> <ids>"; none in a run with none
	Loop         string    `json:"loop"`                    // the loop node whose ladder ran it
	Attempt      int       `json:"attempt"`                 // that loop's attempt
	Ended        time.Time `json:"ended"`                   // when it ended
}

// The forms of a check record.
const (
	FormFull   = "full"
	FormScoped = "scoped"
)

// Full is true when the check ran in its full form: a record with no form, as an old run.json has, is full.
func (c CheckRecord) Full() bool { return c.Form == "" || c.Form == FormFull }

// KeepPassed records c, a check that passed. An earlier record of the same check on the same commit goes first: a
// check run again keeps only its last result. So does every record of another commit that is not full; a full record
// of another commit stays with its commit.
func (l *LeafRecord) KeepPassed(c CheckRecord) {
	l.Checked = slices.DeleteFunc(l.Checked, func(k CheckRecord) bool {
		if k.Commit == c.Commit {
			return k.Check == c.Check
		}
		return !k.Full()
	})
	l.Checked = append(l.Checked, c)
}

// DropPassedOn drops the records of check that are not full or are of commit, which did not pass there. A full record
// of another commit stays.
func (l *LeafRecord) DropPassedOn(check, commit string) {
	l.Checked = slices.DeleteFunc(l.Checked, func(k CheckRecord) bool {
		return k.Check == check && (!k.Full() || k.Commit == commit)
	})
	if len(l.Checked) == 0 {
		l.Checked = nil
	}
}

// DropPassed drops the record of check, which did not pass, or whose service did not answer.
func (l *LeafRecord) DropPassed(check string) {
	l.Checked = slices.DeleteFunc(l.Checked, func(k CheckRecord) bool { return k.Check == check })
	if len(l.Checked) == 0 {
		l.Checked = nil
	}
}

var idPattern = regexp.MustCompile(`^[0-9]{8}-[0-9]{6}-[0-9a-f]{6}$`)

// NewID returns a run id: the UTC time and six random hex digits, such as 20261015-142233-a1b2c3.
func NewID(now time.Time, random io.Reader) (string, error) {
	b := make([]byte, 3)
	if _, err := io.ReadFull(random, b); err != nil {
		return "", err
	}
	return now.UTC().Format("20060102-150405") + "-" + hex.EncodeToString(b), nil
}

// NewIDNow returns a run id for the current time.
func NewIDNow() (string, error) { return NewID(time.Now(), rand.Reader) }

// ValidID reports whether id is a run id, so it can't name a path outside the runs directory.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// Dir returns the run directory of id under project.
func Dir(project, id string) string { return filepath.Join(project, ".factory", "runs", id) }

// Save writes run.json atomically: a temporary file in the same directory, synced, then renamed
// over the old one, then the directory synced (spec §12). It refuses a state read with fields this build does not
// know (ErrNewerRun).
func (s *State) Save(dir string) error {
	if err := s.Newer(dir); err != nil {
		return err
	}
	s.Schema = StateSchema
	if s.Outputs == nil {
		s.Outputs = map[string]OutputRef{}
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeState(dir, data)
}

// writeState writes data and a newline as dir/run.json atomically, as Save does.
func writeState(dir string, data []byte) error {
	tmp, err := os.CreateTemp(dir, "run.json.tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, "run.json")); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// ErrNewerRun is the refusal of a run.json with fields this build does not know: a newer ygg wrote them, and a writer
// that saved the run would drop them.
var ErrNewerRun = errors.New("written by a newer ygg")

// newerRunError names the fields a newer ygg wrote in dir/run.json.
type newerRunError struct {
	dir    string
	fields []string
}

func (e *newerRunError) Error() string {
	return fmt.Sprintf("%s/run.json was written by a newer ygg (it has fields this ygg does not know: %s); update ygg to go on with this run", e.dir, strings.Join(e.fields, ", "))
}

func (e *newerRunError) Is(target error) bool { return target == ErrNewerRun }

// LoadState reads dir/run.json for a caller that may save it: one that resumes, decides at a gate, retries or writes
// the ledger. It refuses another schema, and a field this build does not know (ErrNewerRun): saving the state would
// drop the field, and with it what a newer ygg keeps there. A caller that only reads the run uses LoadStateToRead.
func LoadState(dir string) (*State, error) {
	data, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil {
		return nil, err
	}
	return ParseState(dir, data)
}

// ParseState is LoadState of data, the bytes of dir/run.json that the caller read: it refuses what LoadState
// refuses, with the same words.
func ParseState(dir string, data []byte) (*State, error) {
	s, err := ParseStateToRead(dir, data)
	if err != nil {
		return nil, err
	}
	if err := s.Newer(dir); err != nil {
		return nil, err
	}
	return s, nil
}

// Newer is the refusal of a writer of s, read from dir/run.json, when a newer ygg wrote it: an error that is
// ErrNewerRun and names the fields this build does not know. It is nil when s has none.
func (s *State) Newer(dir string) error {
	if len(s.Unknown) == 0 {
		return nil
	}
	return &newerRunError{dir: dir, fields: s.Unknown}
}

// LoadStateToRead reads dir/run.json for a caller that never saves it, such as ygg view status or the run's page. It
// refuses what LoadState refuses, except the fields this build does not know: it reads the others, and names those in
// State.Unknown.
func LoadStateToRead(dir string) (*State, error) {
	data, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil {
		return nil, err
	}
	return ParseStateToRead(dir, data)
}

// ParseStateToRead is LoadStateToRead of data, the bytes of dir/run.json that the caller read.
func ParseStateToRead(dir string, data []byte) (*State, error) {
	var head struct {
		Schema string `json:"schema"`
		ID     string `json:"id"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("%s/run.json: %w", dir, err)
	}
	if head.Schema == stateSchemaV2 {
		return nil, fmt.Errorf("%s/run.json: run %s was led by a realm (schema %s), from before graphs, so it can't be resumed; start a new run with --graph", dir, head.ID, stateSchemaV2)
	}
	s, err := decodeState(data)
	if err != nil {
		return nil, fmt.Errorf("%s/run.json: %w", dir, err)
	}
	if s.Schema != StateSchema {
		return nil, fmt.Errorf("%s/run.json: schema %q, want %q", dir, s.Schema, StateSchema)
	}
	if s.Exec != nil {
		if err := s.Exec.Check(); err != nil {
			return nil, fmt.Errorf("%s/run.json: %w", dir, err)
		}
	}
	// Empty maps aren't written (omitempty), so make them again: the engine writes to all three.
	if s.Attempts == nil {
		s.Attempts = map[string]int{}
	}
	if s.Reasons == nil {
		s.Reasons = map[string]string{}
	}
	if s.Rulings == nil {
		s.Rulings = map[string]string{}
	}
	if s.ReasonsGiven == nil {
		s.ReasonsGiven = map[string]int{}
	}
	if s.RulingsGiven == nil {
		s.RulingsGiven = map[string]int{}
	}
	if s.Summaries == nil {
		s.Summaries = map[string]string{}
	}
	if s.Waived == nil {
		s.Waived = map[string]bool{}
	}
	if s.GuardShown == nil {
		s.GuardShown = map[string]string{}
	}
	if s.GuardWaived == nil {
		s.GuardWaived = map[string]bool{}
	}
	if s.Judged == nil {
		s.Judged = map[string]string{}
	}
	if s.Warned == nil {
		s.Warned = map[string]bool{}
	}
	if s.Loops == nil {
		s.Loops = map[string]*LoopRecord{}
	}
	if s.Expanded == nil {
		s.Expanded = map[string]bool{}
	}
	if s.NewLeaves == nil {
		s.NewLeaves = map[string]bool{}
	}
	if s.Returns == nil {
		s.Returns = map[string]int{}
	}
	if s.Refusals == nil {
		s.Refusals = map[string]string{}
	}
	if s.Leaves == nil {
		s.Leaves = map[string]LeafRecord{}
	}
	return s, nil
}

// decodeState decodes run.json, and names in State.Unknown the fields this build does not know. Outputs is written
// even when it is empty: a run.json without it was started before typed boundaries, and is read in that run's shape,
// its gates' notes as {gate, note}, with Outputs left nil for Open to refuse (ruling R49). The read-only commands
// still read it.
func decodeState(data []byte) (*State, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if _, ok := fields["outputs"]; ok {
		var s State
		unknown, err := decodeKnown(data, &s)
		if err != nil {
			return nil, err
		}
		if s.Outputs == nil {
			s.Outputs = map[string]OutputRef{}
		}
		s.Unknown = unknown
		return &s, nil
	}
	// The outer Decisions hides State's: it takes the old shape.
	var old struct {
		State
		Decisions []legacyNote `json:"decisions,omitempty"`
	}
	unknown, err := decodeKnown(data, &old)
	if err != nil {
		return nil, err
	}
	s := old.State
	s.Unknown = unknown
	for _, n := range old.Decisions {
		s.Decisions = append(s.Decisions, GateDecisions{Gate: n.Gate, Decisions: schema.Decisions{Decisions: []schema.Decision{{ID: legacyNoteID(&s, n.Gate), Text: n.Note}}}})
	}
	return &s, nil
}

// legacyNote is a gate's note as a run started before typed boundaries kept it.
type legacyNote struct {
	Gate string `json:"gate"`
	Note string `json:"note"`
}

// legacyNoteID is the id an old note at gate reads under: the one the --note shorthand gives today, note-<gate>, then
// note-<gate>-2 and on (ruling R47).
func legacyNoteID(s *State, gate string) string {
	taken := map[string]bool{}
	for _, g := range s.Decisions {
		for _, d := range g.Decisions.Decisions {
			taken[d.ID] = true
		}
	}
	id := "note-" + gate
	for i := 2; taken[id]; i++ {
		id = fmt.Sprintf("note-%s-%d", gate, i)
	}
	return id
}

// strictDecode decodes data into v, refusing unknown fields.
func strictDecode(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// maxUnknown bounds the fields decodeKnown names: past it, a run.json is not one a newer ygg wrote, and the first
// maxUnknown names are enough to say so.
const maxUnknown = 20

// decodeKnown decodes data into v, ignoring the fields v does not know, and returns their names, sorted, once each.
// The decoder names only the first unknown field it meets, so each name found is taken out of a copy of data, at
// every depth, and the copy decoded again: a field of the same name that v knows elsewhere may go from the copy too,
// which changes no name found, as the copy is only decoded to find them.
func decodeKnown(data []byte, v any) ([]string, error) {
	err := strictDecode(data, v)
	name, ok := unknownField(err)
	if !ok {
		return nil, err
	}
	var tree any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber() // a number is kept as written, so the copy decodes as data does
	if err := dec.Decode(&tree); err != nil {
		return nil, err
	}
	var names []string
	for ok && len(names) < maxUnknown && !slices.Contains(names, name) {
		names = append(names, name)
		tree = without(tree, name)
		b, err := json.Marshal(tree)
		if err != nil {
			return nil, err
		}
		name, ok = unknownField(strictDecode(b, reflect.New(reflect.TypeOf(v).Elem()).Interface()))
	}
	slices.Sort(names)
	// The decode that keeps what v knows: of data, not of the copy, into a v that the refused decode left empty.
	reflect.ValueOf(v).Elem().SetZero()
	if err := json.Unmarshal(data, v); err != nil {
		return nil, err
	}
	return names, nil
}

// unknownField is the field that err, of a decoder that refuses unknown fields, names.
func unknownField(err error) (string, bool) {
	const prefix = "json: unknown field "
	if err == nil || !strings.HasPrefix(err.Error(), prefix) {
		return "", false
	}
	name, err := strconv.Unquote(strings.TrimPrefix(err.Error(), prefix))
	return name, err == nil
}

// without is tree, decoded JSON, with no field name at any depth.
func without(tree any, name string) any {
	switch t := tree.(type) {
	case map[string]any:
		delete(t, name)
		for k, v := range t {
			t[k] = without(v, name)
		}
	case []any:
		for i, v := range t {
			t[i] = without(v, name)
		}
	}
	return tree
}

// ExecProcess is an exec node's running command: its process group, and its leader's start time,
// so a later ygg can tell the group is still this node's after its own process died.
type ExecProcess struct {
	Node  string `json:"node"`
	PGID  int    `json:"pgid"`
	Start uint64 `json:"start"` // the leader's start time, in clock ticks since boot; 0 if unknown
}

// Check refuses an exec record whose process group could not be an exec node's: a group of 1 or less would
// make a kill signal every process the user owns (kill(-1)) or ygg's own group (kill(0)), and run.json is
// data that a person or another program may have written.
func (p *ExecProcess) Check() error {
	if p.PGID <= 1 {
		return fmt.Errorf("corrupt exec record: node %s has process group %d, which no exec node has; ygg will not signal it", p.Node, p.PGID)
	}
	return nil
}

// groupAlive reports whether any process of group pgid is still running. A zombie isn't: it has
// exited and only waits for its parent to reap it, which a container's PID 1 may never do.
func groupAlive(pgid int) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	want := strconv.Itoa(pgid)
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		// From field 3: [0] is the state, [2] the process group.
		if f := lock.ProcStat(pid); len(f) > 2 && f[0] != "Z" && f[2] == want {
			return true
		}
	}
	return false
}

// ProcStart returns when process pid started, for ExecProcess.Start.
func ProcStart(pid int) uint64 { return lock.ProcStart(pid) }

// ErrInUse means another ygg process holds the run's lock.
var ErrInUse = errors.New("another ygg process is using this run")

// Lock takes dir/lock for this process. The kernel drops the lock when the process ends, so a
// killed run never stays locked.
func Lock(dir string) (unlock func(), err error) {
	unlock, err = lock.Take(filepath.Join(dir, "lock"))
	if errors.Is(err, lock.ErrHeld) {
		return nil, ErrInUse
	}
	return unlock, err
}

// Locked reports whether a process holds dir/lock. It never takes the lock, so a status check
// can't make another process's resume fail. known is false when it cannot tell (lock.HeldOrUnknown); held is then false,
// and a caller must not read that as a run that ended: it says CannotTell, or leaves the run alone.
func Locked(dir string) (held, known bool) { return lock.HeldOrUnknown(filepath.Join(dir, "lock")) }

// CannotTell is what a command says of a run when Locked cannot tell.
const CannotTell = "cannot tell whether a ygg works on this run"

// checkRealms refuses a resume when a realm changed under the run, or the project now names a realm the run
// did not load: its graph positions and prompts would no longer mean what they meant.
func (s *State) checkRealms(setup *Setup, back newRun) error {
	for _, name := range setup.Realms.Names() {
		got := setup.Realms.Realms[name]
		want, ok := s.Realms[name]
		switch {
		case !ok:
			return fmt.Errorf("the project now names the realm %s, which this run didn't start with; start a new run", name)
		case got.Version != want.Version:
			return fmt.Errorf("the realm %s is at %s, and the run started with %s; start a new run", name, got.Version, want.Version)
		case got.Hash != want.SHA256:
			return fmt.Errorf("the realm %s changed since the run started (%s; it was %s and is now %s), and the run has no copy of it, so the run's prompts and checks are not the ones it began with. %s",
				name, want.Dir, shortHash(want.SHA256), shortHash(got.Hash), back.wayOut("Put it back as it was", ""))
		}
	}
	return nil
}

// shortHash is the first 12 characters of a hash, enough to tell two realm states apart in a message.
func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

// check refuses a run.json whose position, pending node or leaves don't fit setup's graph and
// tree. Odin wrote it, but a hand-edited file must not crash the engine.
func (s *State) check(setup *Setup) error {
	nodes, err := setup.NodesFor(s)
	if err != nil {
		return fmt.Errorf("the tasks the run expanded no longer fit the project: %w", err)
	}
	if s.Position < 0 || s.Position > len(nodes) {
		return fmt.Errorf("position %d is outside the graph's %d nodes", s.Position, len(nodes))
	}
	if s.Pending != "" && (s.Position >= len(nodes) || nodes[s.Position].ID != s.Pending) {
		return fmt.Errorf("pending %q is not the node at position %d", s.Pending, s.Position)
	}
	for p := range s.Leaves {
		if !slices.Contains(setup.Leaves(), p) {
			return fmt.Errorf("leaf %s is not one the graph works in", p)
		}
	}
	return nil
}

// BeforeGraphs says whether the run folder holds a run of schema ygg.run/v2, which a realm led and
// which can't be resumed. It reads only the run's exec node, which a v2 run.json had in the
// form v3 has, so doctor can stop a leftover process without v2's other fields.
func BeforeGraphs(dir string) (exec *ExecProcess, ok bool) {
	data, err := os.ReadFile(filepath.Join(dir, "run.json"))
	if err != nil {
		return nil, false
	}
	var head struct {
		Schema string       `json:"schema"`
		Exec   *ExecProcess `json:"exec"`
	}
	if json.Unmarshal(data, &head) != nil || head.Schema != stateSchemaV2 {
		return nil, false
	}
	return head.Exec, true
}
