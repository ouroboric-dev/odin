package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ouroboric-dev/odin/internal/credentials"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/runcopy"
	"github.com/ouroboric-dev/odin/internal/runindex"
)

const redacted = "[REDACTED]"

// evidenceEvents are the ledger events ygg run report --redact keeps, whole. None may hold the login name of a person who
// answered: gate_approved, part_merged and part_live do.
var evidenceEvents = map[string]bool{
	"run_started": true, "run_resumed": true, "run_finished": true, "run_failed": true, "run_paused": true,
	"node_finished": true, "node_failed": true, "loop_attempt": true, "finding_raised": true,
	"finding_closed": true, "finding_reopened": true, "retry": true, "escalation": true,
	"policy_violation": true, "budget_warning": true, "sandbox_up": true, "sandbox_down": true,
	"realm_loaded": true, "repo_created": true, "docs_published": true, "tasks_ready": true,
	"node_returned": true, "small_request": true, "task_started": true, "task_done": true, "task_blocked": true,
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`sk-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{16,}`),
}

// redact replaces the values of secret-looking environment variables and the values in hidden, then the shapes of
// known tokens, with [REDACTED].
func redact(text string, environ, hidden []string) string {
	var values []string
	for _, kv := range environ {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || len(strings.TrimSpace(value)) < 8 {
			continue
		}
		if credentials.SecretName(name) {
			values = append(values, value)
		}
	}
	values = forms(append(values, hidden...))
	slices.SortFunc(values, func(a, b string) int { return len(b) - len(a) })
	for _, v := range values {
		text = strings.ReplaceAll(text, v, redacted)
	}
	for _, re := range secretPatterns {
		text = re.ReplaceAllString(text, redacted)
	}
	return text
}

// forms is every way a value may stand in a text: as it is, without the white space around it, each line of it of
// eight characters or more when it has several, and each of those as a JSON string writes it, the ledger's form. A
// value of less than two characters that are not white space is left out: hiding it would spoil the report.
func forms(values []string) []string {
	var out []string
	for _, v := range values {
		trimmed := strings.TrimSpace(v)
		if utf8.RuneCountInString(trimmed) < 2 {
			continue
		}
		found := []string{v, trimmed}
		if strings.Contains(trimmed, "\n") {
			for _, line := range strings.Split(trimmed, "\n") {
				if line = strings.TrimSpace(line); utf8.RuneCountInString(line) >= 8 {
					found = append(found, line)
				}
			}
		}
		for _, f := range found {
			out = append(append(out, f), inJSONString(f)...)
		}
	}
	return out
}

// inJSONString is v as it stands inside a JSON string, with <, > and & escaped and as they are.
func inJSONString(v string) []string {
	var forms []string
	for _, escapeHTML := range []bool{true, false} {
		var b bytes.Buffer
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(escapeHTML)
		if e.Encode(v) == nil {
			forms = append(forms, strings.TrimSuffix(strings.TrimPrefix(b.String(), `"`), "\"\n"))
		}
	}
	return forms
}

// newestRun is the run of project, in place or in a copy, whose run.json was modified last.
func (c *command) newestRun(project string) (newest runcopy.Run, err error) {
	runs, err := c.projectRuns(project)
	if err != nil {
		return newest, err
	}
	best := int64(0)
	for _, r := range runs { // in the order of their ids: of two equal times the later id wins
		info, err := os.Stat(filepath.Join(r.Records(), "run.json"))
		if err != nil {
			continue
		}
		if t := info.ModTime().UnixNano(); newest.ID == "" || t >= best {
			best, newest = t, r
		}
	}
	if newest.ID == "" {
		return newest, fmt.Errorf("project %s has no run", project)
	}
	return newest, nil
}

// captured runs one command with its output in a buffer.
func (c *command) captured(f func(*command) int) string {
	var b bytes.Buffer
	f(c.sub(c.ctx, &b))
	return b.String()
}

// cutFolders puts [REDACTED] in the place of each of folders in text, also as it is named without its symbolic links, where a path begins with
// it and its name ends there.
func cutFolders(text string, folders []string) string {
	var names []string
	for _, folder := range folders {
		if !filepath.IsAbs(folder) {
			continue
		}
		names = append(names, filepath.Clean(folder))
		if to, err := filepath.EvalSymlinks(folder); err == nil {
			names = append(names, to)
		}
	}
	names = slices.DeleteFunc(names, func(n string) bool { return n == "/" })
	names = forms(names)
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })
	for _, name := range names {
		var out strings.Builder
		for rest := text; ; {
			at := strings.Index(rest, name)
			if at < 0 {
				out.WriteString(rest)
				break
			}
			before, after := text[:len(text)-len(rest)+at], rest[at+len(name):]
			out.WriteString(rest[:at])
			// After a folder that is cut comes a path below it, and that is no other folder.
			if beginsAPath(before) && !strings.HasSuffix(before, redacted) && endsAName(after) {
				out.WriteString(redacted)
			} else {
				out.WriteString(name)
			}
			rest = after
		}
		text = out.String()
	}
	return text
}

// nameRune reports whether r can stand in the name of a file with no quote marks around it. More of them than these would hide less.
func nameRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' }

// beginsAPath reports whether a path can begin after before: not in the middle of one, but after the :// of an address, after one more
// slash, and after what pathStart names.
func beginsAPath(before string) bool {
	last, size := utf8.DecodeLastRuneInString(before)
	if before == "" || strings.HasSuffix(before, "://") || pathStart.MatchString(before[max(0, len(before)-64):]) {
		return true
	}
	if last == '/' && !strings.HasSuffix(before, ":/") { // of https://home/ada, home is a host
		return beginsAPath(before[:len(before)-size])
	}
	return !nameRune(last) && last != '.' && last != '/' && last != '~'
}

// pathStart is what ends in a letter or a digit and is no name: a character as a JSON string escapes it, the code of a colour, raw or in
// JSON, and a flag of one letter that begins a word.
var pathStart = regexp.MustCompile(`(^|[^\\])(\\\\)*\\([nrt]|u[0-9a-fA-F]{4})$` +
	`|(\x1b|\\u001[bB]|\\x1[bB])\[[0-9;]*[A-Za-z]$` +
	`|(^|[\s"'=(\[{,;:]|\\[nrt])-[A-Za-z]$`)

// endsAName reports whether the name of a folder ends before after. A full stop ends it only at the end of a sentence.
func endsAName(after string) bool {
	next, size := utf8.DecodeRuneInString(after)
	if next == '.' {
		next, _ = utf8.DecodeRuneInString(after[size:])
	}
	return !nameRune(next)
}

// foldersOf are the folders of this machine that an error of the run in dir, or doctor of the config, can name: that of the run, the project's and the person's own, and
// those that the run, its config and that other one have of the config itself, the realms, the graphs, the libraries, the scripts of scripted roles and the private skills. Of each that a
// command can put back also the folder it is in: the command names a folder beside it.
func (c *command) foldersOf(dir, config string) []string {
	folders := []string{runindex.ProjectOf(dir)}
	if place, err := placeOf(dir); err == nil {
		folders = append(folders, place.Dir, place.Project)
	}
	for _, kv := range c.env() {
		if home, ok := strings.CutPrefix(kv, "HOME="); ok {
			folders = append(folders, home)
		}
	}
	var named, configs []string
	if s, err := run.LoadStateToRead(dir); err == nil {
		named = append(slices.Collect(maps.Values(s.LocalLibraries)), s.GraphDir)
		for _, r := range s.Realms {
			named = append(named, r.Dir)
		}
		configs = append(configs, s.ConfigPath)
	}
	if abs, err := filepath.Abs(config); config != "" && err == nil {
		configs = append(configs, abs)
	}
	for _, path := range configs {
		named = append(named, path)
		cfg, err := loadOldFactory(path)
		if err != nil {
			continue
		}
		for _, l := range cfg.Libraries {
			named = append(named, l.Dir)
		}
		for _, r := range cfg.Roles {
			if script, _ := r.Options["script"].(string); script != "" {
				if !filepath.IsAbs(script) { // as its adapter reads it
					script = filepath.Join(filepath.Dir(path), script)
				}
				named = append(named, script)
			}
		}
		folders = append(folders, cfg.Skills.PrivateDir, cfg.Budget.Journal)
		if cfg.Realms != nil {
			folders = append(folders, cfg.Realms.Dir)
		}
		if cfg.Graphs != nil {
			folders = append(folders, cfg.Graphs.Dir)
		}
		if cfg.Grader != nil {
			folders = append(folders, cfg.Grader.TasksDir, cfg.Grader.SuiteDir)
		}
	}
	for _, folder := range named {
		if folder != "" {
			folders = append(folders, folder, filepath.Dir(folder))
		}
	}
	return slices.DeleteFunc(folders, func(folder string) bool { return folder == "" })
}

// pathOfModel reports whether an endpoint's own name of a model is the path of a file, by which llama-server and vLLM call
// one that got no name. It can name a person. acme/model is no path; more folders than one are taken for one. The report hides such a
// name, and doctor speaks of it.
func pathOfModel(name string) bool {
	return clearlyPath(name) || strings.Count(name, "/") > 1
}

// clearlyPath is pathOfModel without a name that has folders and nothing else of a path: some providers name their models so.
func clearlyPath(name string) bool {
	return pathForm.MatchString(name) || strings.Contains(name, "/") && strings.Contains(strings.ToLower(name), ".gguf")
}

// pathForm is what a path has and no name: how it begins, with a drive too, or a backslash.
var pathForm = regexp.MustCompile(`^(/|\./|\.\./|~|\$|[A-Za-z]:/)|\\`)

// reportRedact runs ygg run report --redact: evidence of a run, safe to paste. It writes no file.
func (c *command) reportRedact(project, id, config, output string) int {
	if st, err := os.Stat(project); err != nil || !st.IsDir() {
		return c.refuse(fmt.Errorf("project %s is not a folder", project))
	}
	newest := id == ""
	if newest {
		r, err := c.newestRun(project)
		if err != nil {
			return c.refuse(err)
		}
		id, project = r.ID, r.Dir
	} else if _, err := oneRun(project, id); err != nil {
		return c.refuse(err)
	}
	if !run.ValidID(id) {
		return c.refuse(fmt.Errorf("%q is not a run id", id))
	}
	ledger, err := os.Open(filepath.Join(run.Dir(project, id), "ledger.jsonl"))
	if err != nil {
		return c.refuse(fmt.Errorf("run %s has no ledger: %w", id, err))
	}
	defer ledger.Close()
	// Learnt before anything is read for the report: one that could not learn what to hide is not written.
	hidden, err := c.hiddenValues(project, id, config, func() {
		if !newest {
			c.sendPending(project, id)
		}
	})
	if err != nil {
		return c.refuse(err)
	}

	var models, urls []string // the endpoints' own names of them, and where the endpoints are
	configs := []string{config}
	if s, err := run.LoadStateToRead(run.Dir(project, id)); err == nil {
		configs = append(configs, s.ConfigPath)
		for _, st := range s.Steps {
			models = append(models, st.EndpointModel)
		}
	}
	for _, path := range configs {
		if cfg, err := loadOldFactory(path); path != "" && err == nil {
			for _, e := range cfg.Endpoints {
				urls = append(urls, e.URL)
				for _, m := range e.Models {
					models = append(models, m.As)
				}
			}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "# ygg evidence: run %s\n\n## status\n\n", id)
	b.WriteString(c.captured(func(s *command) int {
		s.noFolders = true
		return s.status([]string{id, "--project", project})
	}))
	if config != "" {
		b.WriteString("\n## doctor\n\n")
		b.WriteString(c.captured(func(s *command) int {
			s.noFolders = true
			return s.doctor([]string{"--project", project, "--config", config})
		}))
	}
	b.WriteString("\n## ledger\n\n")
	sc := bufio.NewScanner(ledger)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	n := 0
	for sc.Scan() {
		var ev struct {
			Event string `json:"event"`
			Model string `json:"ygg.endpoint.model"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) == nil && evidenceEvents[ev.Event] {
			models = append(models, ev.Model)
			b.Write(sc.Bytes())
			b.WriteByte('\n')
			n++
		}
	}
	if err := sc.Err(); err != nil {
		return c.refuse(err)
	}
	if n == 0 {
		b.WriteString("(no matching ledger lines)\n")
	}
	if output != "" {
		data, err := os.ReadFile(output) //nolint:gosec // the operator names this file
		if err != nil {
			return c.refuse(err)
		}
		lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
		if len(lines) > 80 {
			lines = lines[len(lines)-80:]
		}
		b.WriteString("\n## run output (last 80 lines)\n\n")
		b.WriteString(strings.Join(lines, "\n"))
		b.WriteByte('\n')
	}
	for _, m := range models {
		if pathOfModel(m) {
			hidden = append(hidden, m)
		}
	}
	folders := c.foldersOf(run.Dir(project, id), config)
	// The addresses last: a path of the others can hold a host's name, and would not be found without it.
	text := cutAddresses(cutFolders(redact(b.String(), c.env(), hidden), folders), urls)
	b.Reset()
	b.WriteString(text)
	// The one print of this command that a test allows. It cuts what is cut already, and finds nothing more.
	fmt.Fprint(c.out, cutFolders(redact(b.String(), c.env(), hidden), folders))
	return ExitDone
}
