package graphserve

import (
	"fmt"
	"io/fs"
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
