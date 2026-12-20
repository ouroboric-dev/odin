package graphserve

import (
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The run view as it is served loads only its own files and holds no script, style or handler of its own, which the
// page's policy refuses (a fault only a browser shows).
func TestRunPageLoadsOwnFilesOnly(t *testing.T) {
	page, err := fs.ReadFile(pageFS, "runpage/page.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range loadFaults(string(page), Assets()) {
		t.Error("page.html: " + f)
	}
	for _, f := range inlineFaults(string(page)) {
		t.Error("page.html: " + f)
	}
}

type htmlTag struct {
	name  string
	attrs map[string]string
}

var (
	htmlOpenTag  = regexp.MustCompile(`(?s)<([a-zA-Z][a-zA-Z0-9]*)((?:\s+[^\s=<>/"']+(?:\s*=\s*(?:"[^"<>]*"|'[^'<>]*'|[^\s"'=<>` + "`" + `]+))?)*)\s*/?>`)
	htmlAttr     = regexp.MustCompile(`(?s)([^\s=<>/"']+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+)))?`)
	htmlCloseTag = regexp.MustCompile(`</[a-zA-Z][a-zA-Z0-9]*\s*>`)
	htmlComment  = regexp.MustCompile(`(?s)<!--.*?-->`)
	htmlDoctype  = regexp.MustCompile(`(?i)^\s*<!doctype html>`)
)

// scanHTML reads the tags of a page. It reads the plain markup page.html is written in, and gives an error for
// anything else that opens with "<": a tag it cannot read is a tag it cannot check.
func scanHTML(page string) ([]htmlTag, error) {
	var tags []htmlTag
	for _, m := range htmlOpenTag.FindAllStringSubmatch(page, -1) {
		tag := htmlTag{name: strings.ToLower(m[1]), attrs: map[string]string{}}
		for _, a := range htmlAttr.FindAllStringSubmatch(m[2], -1) {
			name := strings.ToLower(a[1])
			if _, twice := tag.attrs[name]; twice {
				return nil, fmt.Errorf("<%s> has the attribute %s twice", tag.name, name)
			}
			tag.attrs[name] = a[2] + a[3] + a[4]
		}
		tags = append(tags, tag)
	}
	rest := htmlDoctype.ReplaceAllString(page, "")
	for _, re := range []*regexp.Regexp{htmlComment, htmlOpenTag, htmlCloseTag} {
		rest = re.ReplaceAllString(rest, "")
	}
	if i := strings.IndexByte(rest, '<'); i >= 0 {
		return nil, fmt.Errorf("the scanner cannot read the markup at %.60q", rest[i:])
	}
	return tags, nil
}

// The attributes of a page that name something to load or to go to.
var loadAttrs = []string{"src", "href", "srcset", "imagesrcset", "action", "formaction", "data", "poster", "ping", "manifest", "background", "xlink:href"}

// ownFile says why ref is not a file of the page under base ("a/" for the page, "" for a stylesheet beside its files).
func ownFile(ref, base string, assets fs.FS) string {
	if strings.HasPrefix(ref, "#") { // a place in the page itself loads nothing
		return ""
	}
	name, ok := strings.CutPrefix(ref, base)
	switch {
	case !ok:
		return "is not a relative path under " + base
	case !fs.ValidPath(name) || name == ".":
		return "is not a plain path under " + base
	}
	if info, err := fs.Stat(assets, name); err != nil || !info.Mode().IsRegular() {
		return "names no file of the page"
	}
	return ""
}

// loadFaults says where a page loads, or links to, anything but its own files: every src and href is a relative path
// under a/ that names a file the a/ route serves.
func loadFaults(page string, assets fs.FS) []string {
	tags, err := scanHTML(page)
	if err != nil {
		return []string{err.Error()}
	}
	var faults []string
	for _, tag := range tags {
		if tag.name == "base" {
			faults = append(faults, "<base> changes where every path leads")
		}
		if _, ok := tag.attrs["http-equiv"]; ok {
			faults = append(faults, "<meta http-equiv> can send the page elsewhere")
		}
		for _, a := range loadAttrs {
			if ref, ok := tag.attrs[a]; ok {
				if why := ownFile(ref, "a/", assets); why != "" {
					faults = append(faults, fmt.Sprintf("<%s %s=%q> %s", tag.name, a, ref, why))
				}
			}
		}
	}
	return faults
}

// Every src and href of page.html is a relative path under a/, and what the page's files name in turn is theirs too

var (
	htmlScript    = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script\s*>`)
	htmlScriptTag = regexp.MustCompile(`(?i)<script\b`)
)

// inlineFaults says where a page holds script or style of its own, which the policy refuses: a script with no src or
// with a body, a <style>, a style attribute, an on… attribute, a javascript: address.
func inlineFaults(page string) []string {
	tags, err := scanHTML(page)
	if err != nil {
		return []string{err.Error()}
	}
	var faults []string
	scripts := htmlScript.FindAllStringSubmatch(page, -1)
	if n := len(htmlScriptTag.FindAllString(page, -1)); n != len(scripts) {
		faults = append(faults, fmt.Sprintf("%d <script> tags and %d that close", n, len(scripts)))
	}
	for _, m := range scripts {
		if strings.TrimSpace(m[2]) != "" {
			faults = append(faults, fmt.Sprintf("an inline script: %.40q", strings.TrimSpace(m[2])))
		}
	}
	for _, tag := range tags {
		if tag.name == "script" && tag.attrs["src"] == "" {
			faults = append(faults, "a <script> with no src")
		}
		if tag.name == "style" {
			faults = append(faults, "a <style>")
		}
		for name, value := range tag.attrs {
			switch {
			case name == "style":
				faults = append(faults, fmt.Sprintf("<%s style=%q>", tag.name, value))
			case strings.HasPrefix(name, "on"):
				faults = append(faults, fmt.Sprintf("<%s %s=%q>", tag.name, name, value))
			case strings.Contains(strings.ToLower(value), "javascript:"):
				faults = append(faults, fmt.Sprintf("<%s %s=%q>", tag.name, name, value))
			}
		}
	}
	slices.Sort(faults)
	return faults
}

// The scripts of the run list and the delete write text only: no markup is parsed from what the server says (a reason,
// a log), and the delete's confirm is a button of the page's own dialog, never the browser's confirm.
func TestRunPageListAndDeleteWriteTextOnly(t *testing.T) {
	for _, name := range []string{"page.js", "runs.js", "clean.js"} {
		src := runPageFile(t, name)
		for _, banned := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "Function(",
			"DOMParser", "createContextualFragment", "confirm(", "alert(", "prompt(", ".style"} {
			if strings.Contains(src, banned) {
				t.Errorf("%s uses %s", name, banned)
			}
		}
	}
	if !strings.Contains(runPageFile(t, "page.js"), "showModal") {
		t.Error("page.js opens no dialog for the delete")
	}
}

// deleteCSS is the delete's part of page.css, between its two marks.
func deleteCSS(t *testing.T) string {
	t.Helper()
	css := runPageFile(t, "page.css")
	_, rest, ok := strings.Cut(css, "/* delete:start")
	part, _, ok2 := strings.Cut(rest, "/* delete:end */")
	if !ok || !ok2 {
		t.Fatal("page.css has no part between /* delete:start and /* delete:end */")
	}
	_, part, _ = strings.Cut(part, "*/") // the rest of the opening comment
	return part
}

// The delete's rules keep the brand's tokens and the Named Ground Rule: each colour names its ground with --on, and each
// pair passes WCAG AA in both modes.
func TestRunPageDeleteKeepsTheBrand(t *testing.T) {
	css := deleteCSS(t)
	if len(cssRules(css)) < 5 {
		t.Fatalf("the delete's part of page.css holds %d rules", len(cssRules(css)))
	}
	for _, f := range styleFaults(css, Assets()) {
		t.Error("page.css, the delete: " + f)
	}
	light, dark := tokenColours(t, runPageFile(t, "tokens.css"))
	for _, f := range pairFaults(css, light, dark) {
		t.Error("page.css, the delete: " + f)
	}
	for _, want := range []string{".del", ".choice", ".discard", ".clean-log", ":disabled"} {
		if !strings.Contains(css, want) {
			t.Errorf("the delete's part of page.css lacks %s", want)
		}
	}
}

// The design file says what the delete does and which routes it uses.
func TestDesignSaysTheDelete(t *testing.T) {
	b, err := os.ReadFile("../../DESIGN.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"api/clean-plan", "api/clean-log", "POST api/clean", "discard_unpushed", "trash"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("DESIGN.md does not name %q", want)
		}
	}
}
