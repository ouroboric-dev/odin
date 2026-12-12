package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/jormungandr"
	"github.com/ouroboric-dev/odin/internal/mdsafe"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// The inputs of a session (change typed-boundaries, design §2): each input a node declares is one section of its
// prompt, "## Input: <name>", rendered from its typed value. Data is never prose the session could mistake for
// Odin's: every line of a field's text that could start a heading, front matter or a fence of its own is
// indented, and structure that prose would lose is a JSON block. Instructions (the role's prompt, its skills and
// the brief) pass as they are.

// none is the section of an input that may be empty and is.
const none = "None.\n"

// emptyAllowed are the built-in sources that may hold nothing, as on a first attempt: their section says so. Every
// other input must have a value, or the session does not start.
var emptyAllowed = []string{schema.SourceDecisions, schema.SourceOpenFindings, schema.SourceCheckResults, schema.SourceRejection, schema.SourceRefusal}

// missingInput is a declared input that nothing has provided: the session does not start.
func missingInput(who, name string) error {
	return &nodeFailure{fmt.Errorf("node %s needs %s, and nothing has provided it", who, name)}
}

// inputBody is the section of input name for session who of node n: a built-in source, a value the caller
// computed (extra), or the output an earlier node kept.
func inputBody(r *run.Run, n schema.Node, who, name string, extra map[string]string) (string, error) {
	s := r.State
	switch name {
	case schema.SourceBrief:
		if strings.TrimSpace(r.Setup.BriefText) == "" {
			return "", missingInput(who, name)
		}
		// The brief is an instruction: it passes as it is, but for a code fence it leaves open, which is closed.
		return withNewline(mdsafe.CloseFences(r.Setup.BriefText)), nil
	case schema.SourceDecisions:
		return decisionsBody(r)
	case schema.SourceTask:
		block := taskInput(r, n)
		if block == "" {
			return "", missingInput(who, name)
		}
		return block, nil
	case schema.SourceRejection:
		return rejectionBody(s, n, who), nil
	case schema.SourceRefusal:
		return reasonBody("A later step of the factory refused the last attempt's work. Fix what it says; do not say it is fixed: the step looks again after your work and decides.", s.Refusals[n.ID]), nil
	case schema.SourceDate:
		return dateOf(r.Setup) + "\n", nil
	case schema.SourceRecord:
		return recordBody(r, who)
	case schema.SourceDesignInput:
		if r.Setup.Design == nil {
			return "", missingInput(who, name)
		}
		return designInputBody(r)
	case schema.SourceRealmRules:
		return realmRulesBody(r, n, who)
	case schema.SourceScenarioSteps:
		return scenarioStepsInput(r, n)
	case schema.SourceChange, schema.SourceOpenFindings, schema.SourceCheckResults, schema.SourceProject:
		// The project's section comes from the copy seedScratch wrote, with its commits (projectBody).
		v, ok := extra[name]
		switch {
		case !ok, v == "" && !slices.Contains(emptyAllowed, name):
			return "", missingInput(who, name)
		case v == "":
			return none, nil
		}
		return withNewline(v), nil
	}
	if skipped(r, name) {
		return "None: " + noUIRealm + ", so there is none.\n", nil
	}
	c, v, err := keptInput(r, name)
	if err != nil {
		return "", &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, name, err)}
	}
	if v == nil {
		return "", missingInput(who, name)
	}
	if ac, ok := v.(schema.APIContract); ok {
		return apiContractInput(c, ac)
	}
	u, isUI := v.(schema.UI)
	if isUI && schema.Contract(n.Output) == schema.ContractPlan {
		u = failuresOnly(u)
		v = u
	}
	body, err := renderContract(c, v)
	if err != nil || !isUI {
		return body, err
	}
	compared, err := comparedSection(r, u)
	if err != nil {
		return "", &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, name, err)}
	}
	return body + compared, nil
}

// recordBody is the section of the record input: the view of the run's record that the retrospective has
// (metrics.Run.Objective), with no judgement, no answer of its own, and the hidden suite's score as its totals only.
// Odin writes the whole record to record.json first (ruling R54), as far as it can: a record that does not validate
// or can't be written is a warning for the operator, and the view stands without it. Only a node after the grade may
// declare the input.
func recordBody(r *run.Run, who string) (string, error) {
	if err := r.Save(); err != nil { // the record reads run.json, which must hold the ledger's last line
		return "", err
	}
	rec, err := metrics.Collect(r.Dir)
	if err != nil {
		return "", &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, schema.SourceRecord, err)}
	}
	if _, err := metrics.Write(r.Dir, rec); err != nil {
		r.Warn = append(r.Warn, recordWarning(r, err))
	}
	b, err := metrics.Encode(rec.Objective())
	if err != nil {
		return "", &nodeFailure{fmt.Errorf("node %s needs %s: %w", who, schema.SourceRecord, err)}
	}
	return renderContractWith(schema.ContractRecord, json.RawMessage(b), map[string]fieldRenderer{"scenarios_not_run": scenariosNotRunBody(rec.Status)})
}

// scenariosNotRunBody renders the record's scenarios that never ran (change binding-contract-and-scenarios, CS-T16) for
// the retrospective of a run whose status is status: one item for each, with its reason in the schema's words and its
// task, in the record's order. A given-up scenario never runs, but a not-reached one may still run while the run is not
// done: a list that holds one says so then. The retrospective runs while the run is running, so the note is keyed on
// the not-reached items, and an empty list or one of given-up items alone reads as final.
func scenariosNotRunBody(status string) fieldRenderer {
	return func(raw json.RawMessage) (string, error) {
		var list []schema.ScenarioNotRun
		if err := json.Unmarshal(raw, &list); err != nil {
			return "", err
		}
		body := "No scenario is waiting or given up.\n"
		if len(list) > 0 {
			items := make([]string, 0, len(list))
			for _, s := range list {
				task := mdsafe.Line(s.Task)
				switch s.Reason {
				case schema.ScenarioGivenUp:
					items = append(items, fmt.Sprintf("%s, %s: task %s, which names it, was given up, so it must not run.", s.ID, s.Reason, task))
				default:
					items = append(items, fmt.Sprintf("%s, %s: the loop of task %s, its last naming task, had not run when the record was built.", s.ID, s.Reason, task))
				}
			}
			body = mdsafe.Bullets(items)
		}
		waiting := slices.ContainsFunc(list, func(s schema.ScenarioNotRun) bool { return s.Reason == schema.ScenarioNotReached })
		if waiting && status != string(run.StatusDone) {
			body += fmt.Sprintf("\nThe run is %s, so this list is not final: a run that is not done can resume, and a scenario it has not reached may still run.\n", mdsafe.Line(status))
		}
		return body, nil
	}
}

// projectBody is the section of the input project (change graph spec §3.3), in the spec's words: the copy in project/,
// at the umbrella's commit, then each leaf, by its path, at the commit the umbrella records, as the copy holds them.
func projectBody(umbrella string, leaves map[string]string) string {
	text := "A copy of the project's committed files is in `project/`, at commit `" + umbrella + "`. It is a copy: " +
		"what you write there is thrown away. Read it; do not edit it.\n\n"
	if len(leaves) == 0 {
		return text + "The project has no leaves.\n"
	}
	items := make([]string, 0, len(leaves))
	for _, path := range slices.Sorted(maps.Keys(leaves)) {
		items = append(items, "`"+path+"` at `"+leaves[path]+"`")
	}
	return text + "Its leaves, each at the commit the project records:\n\n" + mdsafe.Bullets(items)
}

// dateOf is the date of the date input: Odin's clock, in UTC.
func dateOf(s *run.Setup) string {
	now := time.Now
	if s.Clock != nil {
		now = s.Clock
	}
	return now().UTC().Format("2006-01-02")
}

// rulingHeading is the heading, in the rejection input of a loop's sessions, of what a person ruled on the loop's work.
const rulingHeading = "### The operator's ruling\n\n"

// earlierHeading is the heading of a session's own rejection in an attempt after the first one that read it.
const earlierHeading = "### An earlier ruling\n\n"

// rejectionBody is the section of the rejection input of session who of node n. Odin wrote every text safe already
// (rejectionText): the person's fields, or its own words.
//
// First the session's own rejection: a loop's implementer's under the loop's id, a reviewer's (the answer to its
// block) under its session key (ruling R52). Then, for the sessions of a loop, the operator's ruling (change
// given-up-tasks, §7.2 Decide): what a person said of the loop's work reaches its reviewers as well as its
// implementer. A reviewer reads there the reason that sent the work back to the implementer, at the task's gate or at
// the loop that gave up; and every session of the loop reads the note of an approval at the loop that gave up, when
// the loop runs again. Both go when the loop passes (dropLoopReasons); the note goes too when the run goes back past
// the loop, to a node before it (runAgainFrom, sendBack).
//
// In a loop each text says when it was given (change review-loop, §7.2 Decide; backlog B-262): the attempt before which
// the person gave it. The first attempt after the decision reads it as a rejection of the last attempt. A later
// attempt reads it as an earlier ruling, so that an implementer does not take a reason that an attempt has answered
// for the fault of the last one, and leave the open findings: they are its work. A text with no attempt (a state
// written before the field) reads as the first attempt after it, in the words it had.
func rejectionBody(s *run.State, n schema.Node, who string) string {
	loop := n.Kind == schema.KindLoop
	now := 1 // the loop's attempt in progress; a loop with no record yet is in its first
	if rec := s.Loops[n.ID]; loop && rec != nil {
		now = rec.State.Attempt
	}
	var parts []string
	if strings.TrimSpace(s.Reasons[who]) != "" {
		given := 0
		if loop {
			given = s.ReasonsGiven[who]
		}
		switch {
		case given == 0:
			parts = append(parts, "A person sent the last attempt back at an approval point, and this is why:\n\n"+s.Reasons[who])
		case now <= given && who == n.ID:
			parts = append(parts, fmt.Sprintf("A person sent the last attempt back at an approval point, before this attempt (attempt %d), and this is why:\n\n", given)+s.Reasons[who])
		case now <= given: // a reviewer, answered at its block: it is asked again in the attempt it could not judge
			parts = append(parts, fmt.Sprintf("A person sent the last attempt back at an approval point, in attempt %d of this loop, and this is why:\n\n", given)+s.Reasons[who])
		case who == n.ID:
			parts = append(parts, earlierHeading+fmt.Sprintf("Before attempt %d a person sent the work back at an approval point. This is attempt %d: earlier attempts may have answered the person already. "+
				"Repair every finding that is open now, and do what the person asked only where the work does not do it yet. The person's reason:\n\n", given, now)+s.Reasons[who])
		default: // the reviewer again, in a later attempt: the work has changed since the person answered it
			parts = append(parts, earlierHeading+fmt.Sprintf("In attempt %d a person answered you at an approval point. This is attempt %d: judge the work as it is now. What the person said:\n\n", given, now)+s.Reasons[who])
		}
	}
	if loop {
		var ruling []string
		if who != n.ID && strings.TrimSpace(s.Reasons[n.ID]) != "" {
			switch given := s.ReasonsGiven[n.ID]; {
			case given == 0:
				ruling = append(ruling, "A person sent the work back to the implementer at an approval point, and this is why:\n\n"+s.Reasons[n.ID])
			case now <= given:
				ruling = append(ruling, fmt.Sprintf("A person sent the work back to the implementer at an approval point, before this attempt (attempt %d), and this is why:\n\n", given)+s.Reasons[n.ID])
			default:
				ruling = append(ruling, fmt.Sprintf("This is an earlier ruling. Before attempt %d a person sent the work back to the implementer at an approval point. This is attempt %d: "+
					"judge the work as it is now, by the ruling where it speaks of what you review. The person's reason:\n\n", given, now)+s.Reasons[n.ID])
			}
		}
		if strings.TrimSpace(s.Rulings[n.ID]) != "" {
			switch given := s.RulingsGiven[n.ID]; {
			case given == 0:
				ruling = append(ruling, "A person accepted the work as it was when this loop gave up, and said this of it:\n\n"+s.Rulings[n.ID])
			case now <= given:
				ruling = append(ruling, fmt.Sprintf("A person accepted the work as it was when this loop gave up, before this attempt (attempt %d), and said this of it:\n\n", given)+s.Rulings[n.ID])
			default:
				ruling = append(ruling, fmt.Sprintf("This is an earlier ruling. Before attempt %d a person accepted the work as it was when this loop gave up. This is attempt %d: "+
					"the work has changed since. What the person said of it:\n\n", given, now)+s.Rulings[n.ID])
			}
		}
		if len(ruling) > 0 {
			parts = append(parts, rulingHeading+strings.Join(ruling, "\n\n"))
		}
	}
	if len(parts) == 0 {
		return none
	}
	return withNewline(strings.Join(parts, "\n\n"))
}

// reasonBody is the section of a rejection or a refusal: what it is, then its words, or None. when there is none.
func reasonBody(what, text string) string {
	if strings.TrimSpace(text) == "" {
		return none
	}
	return what + "\n\n" + mdsafe.Text(text) + "\n"
}

// keptInput reads the output node kept in this run as the Go type of its contract, so the rules the schema can't
// say are checked again. v is nil when the run keeps none.
func keptInput(r *run.Run, node string) (schema.Contract, any, error) {
	ref, ok := r.State.Outputs[node]
	if !ok {
		return "", nil, nil
	}
	c := schema.Contract(ref.Contract)
	var v any
	var err error
	switch c {
	case schema.ContractDesign:
		v, err = loadOutput[schema.Design](r, node)
	case schema.ContractSpec:
		v, err = loadOutput[schema.Spec](r, node)
	case schema.ContractConformance:
		v, err = loadOutput[gungnir.Conformance](r, node)
	case schema.ContractPlan:
		v, err = loadOutput[schema.Plan](r, node)
	case schema.ContractReuseReview:
		v, err = loadOutput[schema.ReuseReview](r, node)
	case schema.ContractReview:
		v, err = loadOutput[schema.Review](r, node)
	case schema.ContractImplement:
		v, err = loadOutput[schema.Implement](r, node)
	case schema.ContractUIOutline:
		v, err = loadOutput[schema.UIOutline](r, node)
	case schema.ContractUIRecipes:
		v, err = loadOutput[schema.UIRecipes](r, node)
	case schema.ContractUIScreen:
		v, err = loadOutput[schema.UIScreen](r, node)
	case schema.ContractRetro:
		v, err = loadOutput[schema.Retro](r, node)
	case schema.ContractUI:
		v, err = uiForPrompt(r, node)
	case schema.ContractCheck:
		v, err = loadOutput[schema.CheckResult](r, node)
	case schema.ContractDecisions:
		v, err = loadOutput[schema.Decisions](r, node)
	case schema.ContractJudgement:
		v, err = loadOutput[schema.Judgement](r, node)
	case schema.ContractAPI:
		v, err = loadOutput[schema.APIContract](r, node)
	default:
		v, err = loadOutput[json.RawMessage](r, node)
	}
	if err != nil {
		return "", nil, err
	}
	return c, v, nil
}

// renderContract renders v, a document of contract c, as the body of its section: each top-level field the
// document holds, in the order of the contract's schema, under "### <field>". Text is a field's text, made safe
// (mdsafe.Text); a list of strings is a bullet list; a number or a boolean is its value; an object, or a list that
// holds one, is a JSON block, which keeps the structure exactly and holds no line that could start a heading. A
// document with no field is None.
func renderContract(c schema.Contract, v any) (string, error) {
	return renderContractWith(c, v, nil)
}

// fieldRenderer renders one field's value as renderField does, in words of its own.
type fieldRenderer func(json.RawMessage) (string, error)

// renderContractWith is renderContract with the fields that own names rendered by their own renderer.
func renderContractWith(c schema.Contract, v any, own map[string]fieldRenderer) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	fields := map[string]json.RawMessage{}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", fmt.Errorf("%s: a document is an object: %w", c, err)
	}
	order, err := propertyOrder(c)
	if err != nil {
		return "", err
	}
	var unlisted []string // a field the schema does not list comes last; the schema refuses one today
	for k := range fields {
		if !slices.Contains(order, k) {
			unlisted = append(unlisted, k)
		}
	}
	slices.Sort(unlisted)
	order = append(order, unlisted...)
	var b strings.Builder
	for _, name := range order {
		f, ok := fields[name]
		if !ok || string(f) == "null" {
			continue
		}
		render := renderField
		if o, ok := own[name]; ok {
			render = o
		}
		body, err := render(f)
		if err != nil {
			return "", fmt.Errorf("%s: %s: %w", c, name, err)
		}
		if body == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("### " + name + "\n\n" + body)
	}
	if b.Len() == 0 {
		return none, nil
	}
	return b.String(), nil
}

// renderField renders one field's value, ending in a newline; "" is an empty text, which is left out.
func renderField(raw json.RawMessage) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", err
	}
	switch x := v.(type) {
	case string:
		if strings.TrimSpace(x) == "" {
			return "", nil
		}
		return mdsafe.Text(x) + "\n", nil
	case json.Number, bool:
		return fmt.Sprint(x) + "\n", nil
	case []any:
		if len(x) == 0 {
			return none, nil
		}
		items := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return jsonBlock(x)
			}
			items = append(items, s)
		}
		return mdsafe.Bullets(items), nil
	}
	return jsonBlock(v)
}

// propertyOrder lists the top-level properties of contract c's schema, in the order the schema writes them.
func propertyOrder(c schema.Contract) ([]string, error) {
	name, ok := c.SchemaFile()
	if !ok {
		return nil, fmt.Errorf("contract %s has no embedded schema", c)
	}
	data, err := fs.ReadFile(schema.SchemaFS(), name)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Properties json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var order []string
	if len(doc.Properties) == 0 {
		return order, nil
	}
	dec := json.NewDecoder(bytes.NewReader(doc.Properties))
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		order = append(order, key.(string))
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, err
		}
	}
	return order, nil
}

// jsonBlock is v as indented JSON in a code block. A JSON string holds no line break, and every line of the
// indented document starts with a space or a bracket, so no line of it can start a heading or close the fence.
func jsonBlock(v any) (string, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return "```json\n" + b.String() + "```\n", nil
}

func withNewline(s string) string {
	if strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}

// implementerFindings is the open_findings section of an implementer: the findings open against the work, the
// disputes of the last attempt that did not hold, and how the last session ended when it failed. "" is none.
func implementerFindings(in jormungandr.Input) (string, error) {
	var b strings.Builder
	if len(in.Open) > 0 {
		b.WriteString("The checks and reviewers found these problems in the work so far. Fix every one. Do not say any of them " +
			"is fixed: the check or reviewer that raised it looks again after your work and decides.\n\n")
		block, err := jsonBlock(in.Open)
		if err != nil {
			return "", err
		}
		b.WriteString(block)
	}
	if len(in.Rejected) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("### Your disputes that did not hold\n\nYou said these findings are wrong. No check settled it, so each finding " +
			"stays open. Fix it, or dispute it again with a check of this loop whose result lists the test among the tests that passed.\n\n")
		block, err := jsonBlock(in.Rejected)
		if err != nil {
			return "", err
		}
		b.WriteString(block)
	}
	if strings.TrimSpace(in.LastFailure) != "" {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString("### The last attempt failed\n\nYour last session ended with:\n\n" + mdsafe.Text(in.LastFailure) +
			"\n\nThe repository is as the last attempt that finished left it.\n")
	}
	return b.String(), nil
}

// reviewerFindings is the open_findings section of a reviewer: the findings it reported before and still holds
// open. "" is none.
func reviewerFindings(open []gungnir.Finding) (string, error) {
	if len(open) == 0 {
		return "", nil
	}
	block, err := jsonBlock(open)
	if err != nil {
		return "", err
	}
	return "These are the findings you reported before and still hold open. Report each of these again, with the same id: " +
		"as open if the problem is still there, or as fixed with proof if it is gone. One you leave out is an error.\n\n" + block, nil
}

// checkResults is the check_results section: how the checks of the ladder ended the last time they ran, in attempt,
// as their typed results say. "" is none.
func checkResults(checks []run.CheckView, attempt int) (string, error) {
	if len(checks) == 0 {
		return "", nil
	}
	block, err := jsonBlock(checks)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("How the checks of this loop ended when they last ran on the work, in attempt %d. The checks run in order "+
		"and stop at the first that fails, so a check not listed here did not run.\n\n", attempt) + block, nil
}

// apiContractInput is the section of a binding contract (ygg.contract/v1): its document in a yaml fence, whole and as
// it is, since an indented line would change what the YAML says; then its notes, as renderContract gives them.
func apiContractInput(c schema.Contract, ac schema.APIContract) (string, error) {
	if ac.Blocked != nil {
		return mdsafe.Text("None: the contract step is blocked: "+ac.Blocked.Reason) + "\n", nil
	}
	body := "### openapi\n\n" + mdsafe.Fenced("yaml", ac.OpenAPI)
	if len(ac.Notes) == 0 {
		return body, nil
	}
	notes, err := renderContract(c, schema.APIContract{Notes: ac.Notes})
	return body + "\n" + notes, err
}
