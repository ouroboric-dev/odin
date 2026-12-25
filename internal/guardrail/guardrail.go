// Package guardrail decides whether a change touches a path that a repo's guardrails.yaml guards (spec §7.1,
// design §10), or a factory.yaml, which is guarded in every repo with no list to say so. It is pure: it reads git and writes nothing, so merge.Land and pointer.Move can call it under their
// locks. The list that applies is the one at the task's start commit, never the task's own.
package guardrail

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/git"
)

// selfWhy is the reason the list gives for guarding itself, when no entry names it.
const selfWhy = "the list of guarded paths"

// FactoryPattern is the built-in entry: a file named factory.yaml in any folder of any repo of a run. ygg run reads the
// one in the current folder by default, so an agent's change of it would set up a person's next run. No guardrails.yaml
// has to name it, and none can take the guard away.
const FactoryPattern = "**/" + factoryFile

const factoryFile = "factory.yaml"

const factoryWhy = "built in: this file sets the roles, the caps and the sandbox of the runs started here"

// BuiltIn is the reason of the built-in entry when it guards p, else "". The case of the name does not count: on some
// file systems ygg run opens Factory.yaml as factory.yaml.
func BuiltIn(p string) string {
	if strings.EqualFold(path.Base(p), factoryFile) {
		return factoryWhy
	}
	return ""
}

// Hit is one changed path that the list guards, with the reason of each entry that matched it.
type Hit struct {
	Path string
	Why  []string
}

// Git is the repo that Check reads: a folder (Dir), or a leaf whose git dir Odin chose (a *leaf.Leaf through an
// adapter), so that the check never reads a .git file a check or an agent could have rewritten.
type Git interface {
	Run(ctx context.Context, args ...string) (string, error)
	Output(ctx context.Context, args ...string) ([]byte, error)
}

// Dir is the repo of a plain folder.
type Dir string

func (d Dir) Run(ctx context.Context, args ...string) (string, error) {
	return git.Run(ctx, string(d), args...)
}
func (d Dir) Output(ctx context.Context, args ...string) ([]byte, error) {
	return git.Output(ctx, string(d), args...)
}

// Error is a change to guarded paths: the stop guardrail-change.
type Error struct{ Hits []Hit }

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("the change touches guarded paths:")
	for _, h := range e.Hits {
		fmt.Fprintf(&b, "\n  %s (%s)", shown(h.Path), plain(strings.Join(h.Why, "; ")))
	}
	return b.String()
}

// printable says whether p is text that a terminal shows as it is: valid, with no control or formatting character.
func printable(p string) bool {
	return utf8.ValidString(p) && !strings.ContainsFunc(p, func(r rune) bool { return !unicode.IsPrint(r) })
}

// shown is the path p, quoted when it is not printable, so that it stays one path on one line.
func shown(p string) string {
	if printable(p) {
		return p
	}
	return strconv.QuoteToASCII(p)
}

// plain is a reason on one line, with a space for each character that does not print.
func plain(why string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, why)), " ")
}

// Check compares the paths that differ between start and to in the repo at dir with the list at start, and with the
// built-in entry, which needs no list. It returns
// nil when none is guarded, a *Error when some are, and any other error when it could not tell: a list that cannot
// be read is never a pass. pins holds the commits that Odin made to pin a graph or a library; a commit that
// touches umbrella.yaml is exempt only when it is one of them and changes nothing but its pin keys.
func Check(ctx context.Context, g Git, start, to string, pins map[string]bool) error {
	list, err := listAt(ctx, g, start)
	if err != nil {
		return err
	}
	changed, err := changedPaths(ctx, g, start, to)
	if err != nil {
		return err
	}
	var hits []Hit
	for _, p := range changed {
		why := whyGuarded(list, p)
		if len(why) == 0 {
			continue
		}
		if p == schema.UmbrellaFile {
			if ok, err := onlyPins(ctx, g, start, to, pins); err != nil {
				return err
			} else if ok {
				continue
			}
		}
		hits = append(hits, Hit{Path: p, Why: why})
	}
	if len(hits) > 0 {
		return &Error{Hits: hits}
	}
	return nil
}

// CheckPaths is Check for a change that is not a commit yet: the paths a pointer move is about to commit. It reads
// the list at the commit at, and applies the same rules; it has no pins, since a move changes no umbrella.yaml.
func CheckPaths(ctx context.Context, g Git, at string, paths []string) error {
	list, err := listAt(ctx, g, at)
	if err != nil {
		return err
	}
	return stopAt(list, paths)
}

// CheckBuiltIn is Check with the built-in entry alone: for what a run puts on a branch in a node that no guardrails.yaml
// applies to, such as the template of a repo it creates.
func CheckBuiltIn(ctx context.Context, g Git, start, to string) error {
	changed, err := changedPaths(ctx, g, start, to)
	if err != nil {
		return err
	}
	return CheckBuiltInPaths(changed)
}

// CheckBuiltInPaths is CheckBuiltIn for paths that are not in a commit yet.
func CheckBuiltInPaths(paths []string) error { return stopAt(nil, paths) }

func stopAt(list *schema.Guardrails, paths []string) error {
	var hits []Hit
	for _, p := range paths {
		if why := whyGuarded(list, p); len(why) > 0 {
			hits = append(hits, Hit{Path: p, Why: why})
		}
	}
	if len(hits) > 0 {
		return &Error{Hits: hits}
	}
	return nil
}

// whyGuarded is the reason of each entry of the list that matches p, the list's own for guardrails.yaml, which is
// guarded whether or not an entry names it, and the built-in one. A nil list is a repo with none.
func whyGuarded(list *schema.Guardrails, p string) []string {
	builtIn := BuiltIn(p)
	if list == nil {
		if builtIn != "" {
			return []string{builtIn}
		}
		return nil
	}
	var why []string
	for _, g := range list.Guarded {
		if schema.MatchGlob(g.Path, p) {
			why = append(why, g.Why)
		}
	}
	if p == schema.GuardrailsFile && len(why) == 0 {
		why = append(why, selfWhy)
	}
	if builtIn != "" {
		why = append(why, builtIn)
	}
	return why
}

// listAt reads guardrails.yaml as it stood at commit. A repo with none has no list: it returns nil, nil.
func listAt(ctx context.Context, g Git, commit string) (*schema.Guardrails, error) {
	if _, err := g.Run(ctx, "cat-file", "-e", commit+":"+schema.GuardrailsFile); err != nil {
		return nil, nil
	}
	data, err := g.Output(ctx, "show", commit+":"+schema.GuardrailsFile)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "guardrails-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	if err := os.WriteFile(filepath.Join(tmp, schema.GuardrailsFile), data, 0o600); err != nil {
		return nil, err
	}
	return schema.LoadGuardrails(tmp)
}

// changedPaths lists the paths that differ between start and to: added, changed and deleted ones, and both sides of
// a rename or a copy. A submodule counts whatever .gitmodules says about it. Two commits of one tree differ in none.
func changedPaths(ctx context.Context, g Git, start, to string) ([]string, error) {
	out, err := g.Output(ctx, "diff", "--name-status", "-z", "-M", "-C", "--ignore-submodules=none", start, to)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	fields := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	seen := map[string]bool{}
	var paths []string
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	for i := 0; i < len(fields); {
		status := fields[i]
		n := 2
		if strings.HasPrefix(status, "R") || strings.HasPrefix(status, "C") {
			n = 3
		}
		if i+n > len(fields) {
			return nil, fmt.Errorf("git diff --name-status: unexpected output %q", out)
		}
		for _, p := range fields[i+1 : i+n] {
			add(p)
		}
		i += n
	}
	sort.Strings(paths)
	return paths, nil
}

// onlyPins reports whether every commit in start..to that touches umbrella.yaml is one of Odin's pins, and each
// changes that file alone and only its pin keys.
func onlyPins(ctx context.Context, g Git, start, to string, pins map[string]bool) (bool, error) {
	out, err := g.Run(ctx, "rev-list", start+".."+to, "--", schema.UmbrellaFile)
	if err != nil {
		return false, err
	}
	if out == "" {
		return false, nil
	}
	for _, c := range strings.Split(out, "\n") {
		if !pins[c] {
			return false, nil
		}
		ok, err := isPinShape(ctx, g, c)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// isPinShape reports whether commit changes umbrella.yaml alone, and in it only the graph, the graph version and the
// library pins. It compares the parsed files, so a change of layout or comments is not a change.
func isPinShape(ctx context.Context, g Git, commit string) (bool, error) {
	names, err := g.Run(ctx, "diff-tree", "--no-commit-id", "--name-only", "-r", "-z", commit+"^", commit)
	if err != nil {
		return false, nil // a root commit has no parent: not a pin
	}
	if strings.TrimSuffix(names, "\x00") != schema.UmbrellaFile {
		return false, nil
	}
	before, err := parseAt(ctx, g, commit+"^")
	if err != nil {
		return false, nil
	}
	after, err := parseAt(ctx, g, commit)
	if err != nil {
		return false, nil
	}
	for _, u := range []*schema.Umbrella{before, after} {
		u.Graph, u.GraphVersion, u.Libraries = "", "", nil
	}
	return reflect.DeepEqual(before, after), nil
}

func parseAt(ctx context.Context, g Git, rev string) (*schema.Umbrella, error) {
	data, err := g.Output(ctx, "show", rev+":"+schema.UmbrellaFile)
	if err != nil {
		return nil, err
	}
	return schema.ParseUmbrella(schema.UmbrellaFile, bytes.TrimSpace(data))
}
