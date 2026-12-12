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

// The rules of the page and its script (spec §3.5 and §3.6), read from the embedded files, so from what is served:
// page.html loads only its own files, nothing writes a pack's text as markup, and the frame has the areas the map
// is drawn in. The stylesheet's rules are in style_test.go, with the helpers both files use (expectFaults, the CSS
// reader).

// pageHTML is page.html, which Assets() leaves out.
func pageHTML(t *testing.T) string {
	t.Helper()
	b, err := fs.ReadFile(pageFS, "page/page.html")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A tag of a page and its attributes, as the scanner below reads them.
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

var (
	jsScheme   = regexp.MustCompile(`(?i)['"` + "`" + `]\s*(?:[a-z][a-z0-9+.-]*://|//|(?:javascript|vbscript)\s*:|(?:data|blob|file):\S)`)
	jsRooted   = regexp.MustCompile(`['"` + "`" + `]/[a-zA-Z0-9_.-]`)
	jsFetch    = regexp.MustCompile(`\bfetch\s*\(\s*(.{0,6})`)
	jsOther    = regexp.MustCompile(`\b(XMLHttpRequest|WebSocket|EventSource|sendBeacon|importScripts|Worker|import)\b`)
	jsFetchAPI = regexp.MustCompile(`^['"]api/`)
)

// reachFaults says where a script reaches for anything but the api/ route, by a relative path: an address with a
// scheme or a host (a text that starts with scheme://, with //, with javascript: or vbscript:, or with data:, blob: or
// file: and what they name; a text such as 'kind:agent' is no address), a path from the root, a fetch whose address
// does not start with the text 'api/, or another way to ask a server.
func reachFaults(js string) []string {
	var faults []string
	if m := jsScheme.FindString(js); m != "" {
		faults = append(faults, "an address with a scheme or a host: "+m)
	}
	if m := jsRooted.FindString(js); m != "" {
		faults = append(faults, "a path from the root: "+m)
	}
	for _, m := range jsFetch.FindAllStringSubmatch(js, -1) {
		if !jsFetchAPI.MatchString(m[1]) {
			faults = append(faults, "a fetch that does not start with the text 'api/: fetch("+m[1])
		}
	}
	if m := jsOther.FindString(js); m != "" {
		faults = append(faults, "another way to ask a server: "+m)
	}
	return faults
}

// Every src and href of page.html is a relative path under a/, and what the page's files name in turn is theirs too
// (spec §3.5: the policy lets the page read the a/ and api/ routes and nothing else).
func TestPageLoadsOwnFilesOnly(t *testing.T) {
	assets := Assets()
	page := pageHTML(t)
	for _, f := range loadFaults(page, assets) {
		t.Error("page.html: " + f)
	}
	tags, err := scanHTML(page)
	if err != nil {
		t.Fatal(err)
	}
	loaded := map[string]bool{}
	for _, tag := range tags {
		for _, a := range []string{"src", "href"} {
			if ref, ok := tag.attrs[a]; ok {
				loaded[tag.name+" "+ref] = true
			}
		}
	}
	for _, want := range []string{"link a/tokens.css", "link a/page.css", "script a/layout.js", "script a/pick.js", "script a/watch.js", "script a/page.js", "link a/logo/favicon.svg",
		"link a/logo/favicon.ico", "img a/logo/ouroboric-icon.svg", "img a/logo/ouroboric-icon-dark.svg"} {
		if !loaded[want] {
			t.Errorf("page.html does not load %s", want)
		}
	}

	// The stylesheets: every url() is a file beside them, and none imports another sheet.
	var fonts []string
	for _, name := range []string{"page.css", "tokens.css"} {
		text := cssText(t, name)
		if strings.Contains(text, "@import") {
			t.Errorf("%s imports a stylesheet", name)
		}
		for _, m := range cssURL.FindAllStringSubmatch(text, -1) {
			ref := strings.TrimSpace(m[1] + m[2] + m[3])
			if why := ownFile(ref, "", assets); why != "" {
				t.Errorf("%s: url(%s) %s", name, ref, why)
			}
			fonts = append(fonts, ref)
		}
	}
	slices.Sort(fonts)
	if want := []string{"fonts/Inter-Regular.woff2", "fonts/Inter-SemiBold.woff2", "fonts/JetBrainsMono-Regular.woff2", "fonts/JetBrainsMono-SemiBold.woff2"}; !slices.Equal(fonts, want) {
		t.Errorf("the stylesheets load %v, want the four font files %v", fonts, want)
	}

	// The scripts: they ask the api/ route only, by a relative path.
	for _, name := range pageScripts {
		for _, f := range reachFaults(string(read(t, name))) {
			t.Errorf("%s: %s", name, f)
		}
	}
	if js := string(read(t, "page.js")); !strings.Contains(js, "fetch('api/store'") || !strings.Contains(js, "fetch('api/view?'") || !strings.Contains(js, "fetch('api/prompt?'") ||
		!strings.Contains(js, "fetch('api/runs'") || !strings.Contains(js, "fetch('api/run?'") {
		t.Error("page.js does not fetch 'api/store', 'api/view?', 'api/prompt?', 'api/runs' and 'api/run?'")
	}

	for name, c := range map[string]struct{ html, want string }{
		"refuses a script of another host":   {`<script src="https://cdn.example/x.js"></script>`, "is not a relative path under a/"},
		"refuses a host with no scheme":      {`<img src="//cdn.example/x.png" alt="">`, "is not a relative path under a/"},
		"refuses a path from the root":       {`<link rel="stylesheet" href="/g/key/a/page.css">`, "is not a relative path under a/"},
		"refuses a relative path not in a/":  {`<link rel="stylesheet" href="page.css">`, "is not a relative path under a/"},
		"refuses a way out of a/":            {`<img src="a/../page.html" alt="">`, "is not a plain path under a/"},
		"refuses a file the page has not":    {`<script src="a/other.js"></script>`, "names no file of the page"},
		"refuses a folder":                   {`<a href="a/fonts">fonts</a>`, "names no file of the page"},
		"refuses a data: picture":            {`<img src="data:image/png;base64,AAAA" alt="">`, "is not a relative path under a/"},
		"refuses a link to elsewhere":        {`<a href="https://example.com/">docs</a>`, "is not a relative path under a/"},
		"refuses a srcset":                   {`<img srcset="https://cdn.example/x.png 2x" alt="">`, "is not a relative path under a/"},
		"refuses an imagesrcset":             {`<link rel="preload" as="image" imagesrcset="https://cdn.example/x.png 2x">`, "is not a relative path under a/"},
		"refuses an unquoted address":        {`<img src=https://cdn.example/x.png alt="">`, "is not a relative path under a/"},
		"refuses a base":                     {`<base href="a/tokens.css">`, "<base> changes where every path leads"},
		"refuses a refresh":                  {`<meta http-equiv="refresh" content="0; url=https://example.com/">`, "<meta http-equiv> can send the page elsewhere"},
		"refuses markup it cannot read":      {`<img src="a/tokens.css" alt="a > b" <script>`, "the scanner cannot read the markup"},
		"refuses an attribute written twice": {`<img src="a/tokens.css" src="https://cdn.example/x.png">`, "has the attribute src twice"},
	} {
		t.Run(name, func(t *testing.T) { expectFaults(t, loadFaults(c.html, assets), c.want) })
	}
	t.Run("accepts the page's own files", func(t *testing.T) {
		expectFaults(t, loadFaults(`<!doctype html><html lang="en"><!-- a note --><link rel="stylesheet" href="a/tokens.css">
			<img src='a/logo/favicon.svg' alt="" width=48><script src="a/layout.js" defer></script></html>`, assets))
	})
	for name, c := range map[string]struct {
		js   string
		want []string
	}{
		"refuses a fetch of another host": {`fetch('https://example.com/api/store')`, []string{"an address with a scheme or a host: 'https://", "a fetch that does not start"}},
		"refuses a data: address":         {`var picture = 'data:image/png;base64,AAAA';`, []string{"an address with a scheme or a host: 'data:"}},
		"refuses a vbscript: address":     {`var address = " VBScript:go";`, []string{`an address with a scheme or a host: " VBScript:`}},
		"refuses a javascript: address":   {`var address = 'JavaScript :go()';`, []string{"an address with a scheme or a host: 'JavaScript :"}},
		"refuses a fetch with no scheme":  {`fetch("//example.com/api/store")`, []string{`an address with a scheme or a host: "//`, "a fetch that does not start"}},
		"refuses a fetch from the root":   {`fetch('/g/' + key + '/api/store')`, []string{"a path from the root: '/g", "a fetch that does not start"}},
		"refuses a fetch of a built path": {`fetch(path, { cache: 'no-store' })`, []string{"a fetch that does not start with the text 'api/: fetch(path"}},
		"refuses a fetch of a page file":  {`fetch('a/tokens.css')`, []string{"a fetch that does not start with the text 'api/"}},
		"refuses a socket":                {`new WebSocket(address)`, []string{"another way to ask a server: WebSocket"}},
		"refuses a beacon":                {`navigator.sendBeacon('api/store')`, []string{"another way to ask a server: sendBeacon"}},
		"refuses an import":               {`import('a/other.js')`, []string{"another way to ask a server: import"}},
	} {
		t.Run(name, func(t *testing.T) { expectFaults(t, reachFaults(c.js), c.want...) })
	}
	t.Run("accepts the two routes by a relative path", func(t *testing.T) {
		expectFaults(t, reachFaults(`fetch('api/store', { cache: 'no-store' }); fetch("api/view?" + query); var half = a / b; // a note
			var label = 'kind:agent'; var where = "line:12"; var said = 'data: none'; var words = 'Contract: accepted';`))
	})
}

const jsQuote = `['"` + "`" + `]`

// pageScripts are the scripts page.html loads, in the order it loads them. layout.js, pick.js and watch.js know nothing
// of the browser, and page.js draws what they give.
var pageScripts = []string{"layout.js", "pick.js", "watch.js", "page.js"}

// The page loads its scripts in that order, and no other script; and the three that a test runs in Node name nothing
// of the browser.
func TestPageScripts(t *testing.T) {
	tags, err := scanHTML(pageHTML(t))
	if err != nil {
		t.Fatal(err)
	}
	var loaded []string
	for _, tag := range tags {
		if tag.name == "script" {
			loaded = append(loaded, strings.TrimPrefix(tag.attrs["src"], "a/"))
		}
	}
	if !slices.Equal(loaded, pageScripts) {
		t.Errorf("page.html loads the scripts %v, want %v in that order", loaded, pageScripts)
	}
	for _, name := range []string{"layout.js", "pick.js", "watch.js"} {
		// What a script says of itself in a comment is free: its code is held, without its line comments.
		code := jsLineComment.ReplaceAllString(string(read(t, name)), "")
		if strings.TrimSpace(code) == "" || !strings.Contains(code, "globalThis.") {
			t.Errorf("%s: no code is left without its comments: the check had nothing to hold", name)
		}
		if m := jsBrowser.FindString(code); m != "" {
			t.Errorf("%s names %q: it is run with no browser, and knows nothing of one", name, m)
		}
	}
	for name, js := range map[string]string{
		"refuses the document":         `var area = document.body;`,
		"refuses the window":           `window.YggPick = {};`,
		"refuses the page's own state": `var realms = state.store.realms;`,
		"refuses a measured style":     `var edge = getComputedStyle(el).stroke;`,
		"refuses a fetch":              `fetch('api/store');`,
		"refuses the storage":          `localStorage.getItem('mode');`,
	} {
		t.Run(name, func(t *testing.T) {
			if jsBrowser.FindString(js) == "" {
				t.Errorf("the check does not refuse %s", js)
			}
		})
	}
	t.Run("accepts a script of the view alone", func(t *testing.T) {
		if m := jsBrowser.FindString(`globalThis.YggPick = { index: index }; var statement = documented(view.nodes, restate.store);`); m != "" {
			t.Errorf("the check refuses %q", m)
		}
	})
}

// jsBrowser finds a name of the browser, or of page.js, in a script that is to know neither. jsLineComment is a line
// comment: from // at the start of a line or after a space, to the line's end.
var (
	jsBrowser     = regexp.MustCompile(`\b(document|window|navigator|localStorage|sessionStorage|fetch|getComputedStyle)\b|(^|[^.\w])state\.`)
	jsLineComment = regexp.MustCompile(`(?m)(^|\s)//.*$`)
)

// setsAttr is the pattern of a setAttribute, or a setAttributeNS after its namespace, whose name starts with one of
// names, in any case.
func setsAttr(names string) string {
	return `(?i:setAttribute\s*\(\s*` + jsQuote + `\s*(?:` + names + `)|setAttributeNS\s*\([^,()]*,\s*` + jsQuote + `\s*(?:` + names + `))`
}

// What a script may not hold: a way to write markup or code from text, and a way to set style or a handler that the
// page's policy refuses without a word. The policy lets a script set a handler as a property (el.onclick = go); what
// it refuses is a handler set as an attribute, which is text run as code. An address is not the script's to set: the
// page's files name what it loads, and loadFaults holds them.
var jsRefused = []struct {
	what string
	re   *regexp.Regexp
}{
	{"innerHTML", regexp.MustCompile(`innerHTML`)},
	{"outerHTML", regexp.MustCompile(`outerHTML`)},
	{"insertAdjacentHTML", regexp.MustCompile(`insertAdjacentHTML`)},
	{"document.write", regexp.MustCompile(`document\s*\.\s*write`)},
	{"another way to parse markup", regexp.MustCompile(`createContextualFragment|DOMParser|parseFromString|setHTMLUnsafe|parseHTMLUnsafe|srcdoc|\bsetHTML\b`)},
	{"eval(", regexp.MustCompile(`\beval\s*\(`)},
	{"new Function", regexp.MustCompile(`\bnew\s+Function\b|\bFunction\s*\(`)},
	{"a timer that runs text", regexp.MustCompile(`\bset(?:Timeout|Interval)\s*\(\s*` + jsQuote)},
	{"setAttribute('style'", regexp.MustCompile(setsAttr(`style`))},
	{"a handler set as an attribute", regexp.MustCompile(setsAttr(`on`))},
	// The attribute data only as a whole name: data-… attributes are the page's own notes.
	{"an address set from the script", regexp.MustCompile(`\.(?:href|src|srcset)\s*[-+]?=[^=]|\[\s*` + jsQuote + `(?:href|src|srcset)` + jsQuote + `\s*\]\s*[-+]?=[^=]|` +
		setsAttr(`href|src|xlink:href|action|formaction|ping|poster|data`+jsQuote))},
	{"an attribute made as a node", regexp.MustCompile(`createAttribute|setNamedItem`)},
	{"a javascript: address", regexp.MustCompile(`(?i)javascript\s*:`)},
}

// The way out of a refusal that the one who meets it may not guess, said in the fault itself.
var jsWayOut = map[string]string{
	"an address set from the script": ": name what the page loads in page.html; for an arrow's head use the attribute marker-end with url(#id), not a use element with href",
}

// The name of an attribute is the first argument of setAttribute and the second of setAttributeNS, whose first is the
// namespace: null, a text in quotes, or a name such as svgNS.
var (
	jsSetAttr = regexp.MustCompile(`setAttribute(NS)?`)
	jsName    = `(?:'[a-zA-Z][a-zA-Z0-9:_-]*'|"[a-zA-Z][a-zA-Z0-9:_-]*")\s*,`
	jsNamed   = regexp.MustCompile(`^\s*\(\s*` + jsName)
	jsNamedNS = regexp.MustCompile(`^\s*\(\s*(?:[a-zA-Z_$][a-zA-Z0-9_$.]*|'[^']*'|"[^"]*")\s*,\s*` + jsName)
)

// markupFaults says where a script could write text as markup or as code: what jsRefused lists, and an attribute whose
// name the checks above cannot read. Every setAttribute in a script is a call with its name written out as one text in
// quotes, so the name is not a value, not built from parts, and the method is not reached under another name.
func markupFaults(js string) []string {
	var faults []string
	for _, r := range jsRefused {
		if m := r.re.FindString(js); m != "" {
			faults = append(faults, fmt.Sprintf("%s: %q%s", r.what, m, jsWayOut[r.what]))
		}
	}
	for _, at := range jsSetAttr.FindAllStringSubmatchIndex(js, -1) {
		named := jsNamed
		if at[2] >= 0 {
			named = jsNamedNS
		}
		if !named.MatchString(js[at[1]:]) {
			faults = append(faults, fmt.Sprintf("an attribute whose name is not written out: %.40q: write the name as one text in quotes, as in "+
				"setAttribute('x', value) or setAttributeNS(svgNS, 'x', value), and call the method by its own name", js[at[0]:]))
			break
		}
	}
	return faults
}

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

// The scripts hold no innerHTML, outerHTML, insertAdjacentHTML or document.write, so a pack's text is written as text
// (spec §3.6, review focus 2); nor any way the policy of §3.5 refuses, which would fail in the browser without a word:
// a style attribute, eval, new Function, an on… attribute. page.html holds no script and no style of its own.
func TestPageWritesTextOnly(t *testing.T) {
	js := string(read(t, "page.js"))
	for _, name := range pageScripts {
		for _, f := range markupFaults(string(read(t, name))) {
			t.Errorf("%s: %s", name, f)
		}
	}
	if !strings.Contains(js, "textContent") {
		t.Error("page.js never writes textContent: the check had nothing to hold")
	}
	for _, f := range inlineFaults(pageHTML(t)) {
		t.Error("page.html: " + f)
	}

	for name, c := range map[string]struct{ js, want string }{
		"refuses innerHTML":                                {`el.innerHTML = view.text;`, "innerHTML"},
		"refuses outerHTML":                                {`el.outerHTML = text;`, "outerHTML"},
		"refuses insertAdjacentHTML":                       {`el.insertAdjacentHTML('beforeend', text);`, "insertAdjacentHTML"},
		"refuses document.write":                           {`document.write(text);`, "document.write"},
		"refuses document.writeln":                         {`document . writeln(text);`, "document.write"},
		"refuses a parser of markup":                       {`new DOMParser().parseFromString(text, 'text/html');`, "another way to parse markup"},
		"refuses a range that parses":                      {`range.createContextualFragment(text);`, "another way to parse markup"},
		"refuses eval":                                     {`eval(text);`, "eval("},
		"refuses new Function":                             {`var f = new Function('a', text);`, "new Function"},
		"refuses a timer that runs text":                   {`setTimeout('go()', 10);`, "a timer that runs text"},
		"refuses a style attribute":                        {`el.setAttribute('style', 'width:' + w);`, "setAttribute('style'"},
		"refuses a style attribute, any quote":             {`el.setAttribute( "STYLE", css);`, "setAttribute('style'"},
		"refuses a style attribute of a space":             {`el.setAttributeNS(null, 'style', css);`, "setAttribute('style'"},
		"refuses a handler attribute":                      {`el.setAttribute('onclick', 'go()');`, "a handler set as an attribute"},
		"refuses a handler attribute, any case":            {`el.setAttribute("OnClick", 'go()');`, "a handler set as an attribute"},
		"refuses a handler attribute of a space":           {`el.setAttributeNS(null, 'onload', 'go()');`, "a handler set as an attribute"},
		"refuses an attribute named by a value":            {`el.setAttribute(name, value);`, "an attribute whose name is not written out"},
		"refuses an attribute name that is built":          {`el.setAttribute('data-' + kind, value);`, "an attribute whose name is not written out"},
		"refuses an attribute named by a template":         {"el.setAttribute(`data-${kind}`, value);", "an attribute whose name is not written out"},
		"refuses an attribute of a space named by a value": {`el.setAttributeNS(null, name, value);`, "an attribute whose name is not written out"},
		"refuses setAttribute reached by its name":         {`el['setAttribute'](name, value);`, "an attribute whose name is not written out"},
		"refuses setAttribute under another name":          {`var set = el.setAttribute; set.call(el, name, value);`, "an attribute whose name is not written out"},
		"refuses an attribute set as a node":               {`var a = document.createAttribute(name); a.value = value; el.attributes.setNamedItem(a);`, "an attribute made as a node"},
		"refuses an attribute of a named space by a value": {`el.setAttributeNS(svgNS, name, value);`, "an attribute whose name is not written out"},
		"refuses a handler attribute of a named space":     {`el.setAttributeNS(svgNS, 'onclick', 'go()');`, "a handler set as an attribute"},
		"refuses an address of a named space":              {`use.setAttributeNS(xlinkNS, 'xlink:href', '#head');`, "an address set from the script"},
		"says how to write the name of an attribute":       {`el.setAttribute(name, value);`, "write the name as one text in quotes, as in setAttribute('x', value)"},
		"refuses an address set as an attribute":           {`link.setAttribute('href', address);`, "an address set from the script"},
		"says the way out of an address":                   {`use.setAttribute('href', '#head');`, "name what the page loads in page.html; for an arrow's head use the attribute marker-end with url(#id), not a use element with href"},
		"refuses an address set as href":                   {`link.href = address;`, "an address set from the script"},
		"refuses an address set as src":                    {`picture.src = 'a/logo/favicon.svg';`, "an address set from the script"},
		"refuses a javascript: address":                    {`var address = 'javascript:go()';`, "a javascript: address"},
		"refuses a javascript: address, spaced":            {`var address = ' JavaScript :go()';`, "a javascript: address"},
	} {
		t.Run(name, func(t *testing.T) { expectFaults(t, markupFaults(c.js), c.want) })
	}
	t.Run("accepts text, the style object and a listener", func(t *testing.T) {
		expectFaults(t, markupFaults(`el.textContent = view.text; el.style.setProperty('width', w + 'px'); el.classList.add('open');
			el.addEventListener('click', go); el.setAttribute('aria-pressed', 'true'); if (state.only === 1) { el.dataset.line = n; }
			box.setAttribute("d", path); box.setAttributeNS(null, 'x', String(x)); box.setAttribute('aria-label', 'one of ' + n);
			box.setAttributeNS(svgNS, 'y', v); box.setAttributeNS(space.svg, "width", w); box.setAttributeNS('http://www.w3.org/2000/svg', 'r', r);
			line.setAttribute('marker-end', 'url(#head)');
			if (link.href === here || picture.src == there) { state.once = true; state.only = 1; view.onMap = box; }`))
	})
	t.Run("accepts a handler set as a property, which the policy allows", func(t *testing.T) {
		expectFaults(t, markupFaults(`el.onclick = go; el['onload'] = go;`))
	})
	for name, c := range map[string]struct{ html, want string }{
		"refuses an inline script":           {`<script>start()</script>`, "a <script> with no src"},
		"refuses a script with src and body": {`<script src="a/page.js">start()</script>`, "an inline script"},
		"refuses a style element":            {`<style>p { margin: 0 }</style>`, "a <style>"},
		"refuses a style in a tag":           {`<p style="margin: 0">x</p>`, `<p style="margin: 0">`},
		"refuses a handler in a tag":         {`<button onclick="go()">x</button>`, `<button onclick="go()">`},
		"refuses a handler, any case":        {`<img src="a/tokens.css" ONERROR=go()>`, `<img onerror="go()">`},
		"refuses a javascript: link":         {`<a href="JavaScript:go()">x</a>`, `<a href="JavaScript:go()">`},
		"refuses a script that never closes": {`<script src="a/page.js">`, "1 <script> tags and 0 that close"},
	} {
		t.Run(name, func(t *testing.T) {
			got := inlineFaults(c.html)
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
	t.Run("accepts a page that loads its script and style", func(t *testing.T) {
		expectFaults(t, inlineFaults(`<!doctype html><link rel="stylesheet" href="a/page.css"><script src="a/page.js"></script>
			<button type="button" aria-pressed="false" class="one">File</button>`))
	})
}

// The frame gives the next task what it fills, drawMap(view, pack) and pick(id) in page.js and the four areas, and
// gives a person who does not see the page, or does not use a mouse, the same page: the landmarks, a name for every
// control, the state of the file toggle, and the verdict said when it changes.
func TestPageHasItsAreas(t *testing.T) {
	tags, err := scanHTML(pageHTML(t))
	if err != nil {
		t.Fatal(err)
	}
	byID, byName := map[string]htmlTag{}, map[string][]htmlTag{}
	for _, tag := range tags {
		if id, ok := tag.attrs["id"]; ok {
			if _, twice := byID[id]; twice {
				t.Errorf("the id %s is on two elements", id)
			}
			byID[id] = tag
		}
		byName[tag.name] = append(byName[tag.name], tag)
	}
	for _, id := range []string{"map", "fields", "file", "verdict"} {
		if _, ok := byID[id]; !ok {
			t.Errorf("page.html has no #%s", id)
		}
	}
	// The map's controls: zoom in, zoom out and fit, three buttons with a name each, in a group with a name, and the
	// place the script writes the scale in.
	for _, id := range []string{"zoom-out", "zoom-in"} {
		if got := byID[id]; got.name != "button" || strings.TrimSpace(got.attrs["aria-label"]) == "" {
			t.Errorf(`the map's control #%s is %v, want a <button> with an aria-label`, id, got)
		}
	}
	// Fit is a toggle: its name comes from pick.js, and TestPageFitStaysOn holds the rest.
	if got := byID["zoom-fit"]; got.name != "button" {
		t.Errorf("the map's control #zoom-fit is %v, want a <button>", got)
	}
	if got := byID["map-tools"]; got.attrs["role"] != "group" || got.attrs["aria-label"] == "" {
		t.Errorf("the map's controls are in %v, want a named group #map-tools", got)
	}
	if _, ok := byID["zoom-scale"]; !ok {
		t.Error("page.html has no #zoom-scale for the scale of the map")
	}
	// The two levels of the map: one button, #level-toggle, that says the level it moves to (TestPageMapControls).
	// The script gives each its full name from pick.js, which holds the words.
	if got := byID["level-toggle"]; got.name != "button" {
		t.Errorf("the map's control #level-toggle is %v, want a <button>", got)
	}
	// The start of the map: one empty <svg>, a named group, in a <template> the script copies. The script makes every
	// other element of the map in that element's space, so it holds no address, not even the name of SVG's space.
	if got := byID["map-start"]; got.name != "template" {
		t.Errorf("the start of the map is %v, want a <template id=\"map-start\">", got)
	}
	if svgs := byName["svg"]; len(svgs) != 1 || svgs[0].attrs["role"] != "group" || svgs[0].attrs["class"] != "map-svg" {
		t.Errorf(`page.html has the <svg> elements %v, want one <svg class="map-svg" role="group">`, svgs)
	}
	js := string(read(t, "page.js"))
	if !strings.Contains(js, "byId('map-start')") || !strings.Contains(js, ".namespaceURI") {
		t.Error("page.js does not take the map's start, and the space of its elements, from #map-start")
	}
	for _, fn := range []string{"function drawMap(view, pack)", "function pick(id)"} {
		if !strings.Contains(js, fn) {
			t.Errorf("page.js has no %s", fn)
		}
	}
	for _, call := range []string{"YggPick.levelWords()", "YggLayout.layout(view, Array.from(state.closed))"} {
		if !strings.Contains(js, call) {
			t.Errorf("page.js does not call %s: the two levels take their words from pick.js and their boxes from layout.js", call)
		}
	}
	// A map that cannot be drawn says so in #map, and is not taken for a document the page cannot read.
	if !strings.Contains(js, "The map could not be drawn.") {
		t.Error(`page.js does not say "The map could not be drawn." when drawMap throws`)
	}
	if strings.Contains(js, "import ") || strings.Contains(js, "export ") || strings.Contains(js, "require(") {
		t.Error("page.js is a plain script: no import, export or require")
	}

	if len(byName["html"]) != 1 || byName["html"][0].attrs["lang"] != "en" {
		t.Error(`page.html is not <html lang="en">`)
	}
	for _, landmark := range []string{"header", "nav", "main"} {
		if len(byName[landmark]) != 1 {
			t.Errorf("page.html has %d <%s>, want 1", len(byName[landmark]), landmark)
		}
	}
	if byID["verdict"].attrs["aria-live"] != "polite" {
		t.Error(`#verdict is not aria-live="polite"`)
	}
	if got := byID["file-toggle"]; got.name != "button" || got.attrs["aria-pressed"] == "" || got.attrs["aria-controls"] != "file" {
		t.Errorf(`the file toggle is %v, want a <button id="file-toggle"> with aria-pressed and aria-controls="file"`, got)
	}
	for _, img := range byName["img"] {
		if alt, ok := img.attrs["alt"]; !ok || alt != "" || img.attrs["width"] != "48" || img.attrs["height"] != "48" {
			t.Errorf(`the mark %v is not 48 by 48 with an empty alt`, img.attrs)
		}
	}
	var modeChoices []string
	for _, in := range byName["input"] {
		if in.attrs["type"] == "radio" && in.attrs["name"] == "mode" {
			modeChoices = append(modeChoices, in.attrs["value"])
		}
	}
	if !slices.Equal(modeChoices, []string{"light", "dark", "system"}) {
		t.Errorf("the mode control's choices are %v, want light, dark and system", modeChoices)
	}
	if got := byID["mode"]; got.attrs["role"] != "radiogroup" || got.attrs["aria-label"] == "" {
		t.Errorf("the mode control is %v, want a named group of its three choices", got)
	}
	for _, b := range byName["button"] {
		if b.attrs["type"] != "button" {
			t.Errorf("the button %v is not type=button", b.attrs)
		}
	}
	if got := byID["realm"]; got.name != "select" {
		t.Errorf("the realm picker is %v, want a <select id=\"realm\">", got)
	}
	var labelled bool
	for _, l := range byName["label"] {
		labelled = labelled || l.attrs["for"] == "realm"
	}
	if !labelled {
		t.Error("the realm picker has no <label for=\"realm\">")
	}
	if page := pageHTML(t); !strings.Contains(page, "<title>Graph editor</title>") || !regexp.MustCompile(`<h1[^>]*>Graph editor</h1>`).MatchString(page) {
		t.Error("the page's title and its visible title are not both Graph editor")
	}

	css := cssText(t, "page.css")
	for _, want := range []string{"prefers-reduced-motion", ":focus-visible", `[data-logo="light"]`, `[data-logo="dark"]`} {
		if !strings.Contains(css, want) {
			t.Errorf("page.css has no %s", want)
		}
	}

	// The live region stays on the page while it is empty, so that its first words are said: nothing takes #verdict
	// away. And the map keeps a height of its own, from a size token, when the areas under it grow.
	if _, hidden := byID["verdict"].attrs["hidden"]; hidden || strings.Contains(js, "byId('verdict').hidden") {
		t.Error("the live region #verdict is hidden, in page.html or by page.js")
	}
	var mapMin string
	for _, r := range mustCSS(t, "page.css", string(read(t, "page.css"))) {
		for _, d := range r.decls {
			gone := d.prop == "display" && d.value == "none" || d.prop == "visibility" || d.prop == "content-visibility"
			if strings.Contains(r.sel, "#verdict") && gone {
				t.Errorf("page.css: %s { %s: %s } takes the live region off the page", r, d.prop, d.value)
			}
			if r.sel == "#map" && len(r.at) == 0 && d.prop == "min-height" {
				mapMin = d.value
			}
		}
	}
	if !strings.Contains(mapMin, "var(--size-") {
		t.Errorf("page.css: #map has the min-height %q, want one from a size token", mapMin)
	}
}

// The ways a script finds an element by a text: by its id or by a selector.
var (
	jsLookup  = regexp.MustCompile(`\b(getElementById|getElementsByClassName|getElementsByName|getElementsByTagName|byId|querySelector|querySelectorAll|closest|matches)\s*\(`)
	jsLiteral = regexp.MustCompile(`^\s*(?:'[^'\\]*'|"[^"\\]*")\s*\)`)
	jsSetsID  = regexp.MustCompile(`\.id\s*=[^=]|\[\s*` + jsQuote + `id` + jsQuote + `\s*\]\s*=[^=]`)
	jsAttrID  = regexp.MustCompile(`setAttribute(?:NS)?\s*\((?:[^,()]*,)?\s*` + jsQuote + `id` + jsQuote + `\s*,`)
	jsHelper  = "function byId(id) { return document.getElementById(id); }"
)

// lookupFaults says where a script could make an element's id, or a selector, from a value: an id or a name of a pack
// is text, and a text put in a selector is read as a selector. Every element the script looks up, it looks up by one
// text in quotes, written out: getElementById, the three getElementsBy…, the helper byId, querySelector,
// querySelectorAll, closest and matches take nothing else. The one line that is free of this is the helper itself. And an element gets an id only by
// setAttribute('id', 'a text in quotes'), never by its id property. What the map keeps of a pack's ids it keeps in a
// Map, from an id to its element.
func lookupFaults(js string) []string {
	var faults []string
	if strings.Count(js, jsHelper) != 1 {
		faults = append(faults, "the helper is not written once as: "+jsHelper)
	}
	js = strings.Replace(js, jsHelper, "", 1)
	for _, at := range jsLookup.FindAllStringIndex(js, -1) {
		if !jsLiteral.MatchString(js[at[1]:]) {
			faults = append(faults, fmt.Sprintf("an element looked up by a value: %.50q: look it up by one text in quotes, or keep it in a Map", js[at[0]:]))
		}
	}
	if m := jsSetsID.FindString(js); m != "" {
		faults = append(faults, fmt.Sprintf("an element's id set as a property: %q", m))
	}
	for _, at := range jsAttrID.FindAllStringIndex(js, -1) {
		if !jsLiteral.MatchString(js[at[1]:]) {
			faults = append(faults, fmt.Sprintf("an element's id made from a value: %.50q", js[at[0]:]))
		}
	}
	return faults
}

// jsFunc gives the body of a function of a script, written from the start of a line to the brace that closes it at
// the start of a line, and whether the script has it.
func jsFunc(js, head string) (string, bool) {
	_, rest, ok := strings.Cut("\n"+js, "\nfunction "+head+" {")
	if !ok {
		_, rest, ok = strings.Cut("\n"+js, "\nasync function "+head+" {")
	}
	if !ok {
		return "", false
	}
	body, _, ok := strings.Cut(rest, "\n}")
	return body, ok
}

// startFaults says where the map does by itself what only a person does. A pick opens no panel: it marks and scrolls
// the lines of a file that is open, and a file a person closed stays closed (design §5.2 draws the fields of a pick
// beside a closed file). And a new view is not fitted by itself: it starts at its own size, where its words can be
// read, and Fit is a control. With Fit on, drawMap calls fitAgain(), the one function that fits when Fit is on.
func startFaults(js string) []string {
	var faults []string
	for _, head := range []string{"pick(id)", "mark(id)", "reveal()"} {
		body, ok := jsFunc(js, head)
		if !ok {
			faults = append(faults, "no function "+head)
		}
		for _, opens := range []string{"openFile(", "showPanel(", "togglePanel(", ".hidden = false"} {
			if strings.Contains(body, opens) {
				faults = append(faults, fmt.Sprintf("%s opens a panel: %s", head, opens))
			}
		}
	}
	body, ok := jsFunc(js, "drawMap(view, pack)")
	if !ok {
		faults = append(faults, "no function drawMap(view, pack)")
	}
	for _, fits := range []string{"fitScale(", "fitToArea("} {
		if strings.Contains(body, fits) {
			faults = append(faults, "drawMap(view, pack) fits a view by itself: "+fits)
		}
	}
	return faults
}

// packFaults says where a map could carry the name of a pack its view is not of. A person who opens another pack sets
// state.pack before the view arrives, and until then the map of the pack before is on screen and in use: a press on a
// frame, on the button that closes one, on Overview or on Details draws it again. Three decisions compare map.pack
// with state.pack: the scale and the place a view keeps, the pick it keeps, and the frames it keeps open. So what
// builds or draws a map is given the pack and does not read state.pack; redraw gives the pack of the map it draws
// again; and showView alone, which holds the view that was asked for, draws for state.pack. The fields of the pack
// that is being left ask for no prompt: the answer would be of the new pack's name and the old pack's node, and
// nothing would forget it when the view lands.
func packFaults(js string) []string {
	var faults []string
	given := []string{"buildMap(view, plan, pack)", "drawMap(view, pack)", "showMap(view, pack)", "redraw(frame)"}
	holds := map[string]string{
		"buildMap(view, plan, pack)": "pack: pack",
		"drawMap(view, pack)":        "buildMap(view, plan, pack)",
		"showMap(view, pack)":        "drawMap(view, pack)",
		"redraw(frame)":              "showMap(state.view, state.map.pack)",
		"showView(view)":             "showMap(view, state.pack)",
	}
	for _, head := range append(given, "showView(view)") {
		body, ok := jsFunc(js, head)
		if !ok {
			faults = append(faults, "no function "+head)
			continue
		}
		if head != "showView(view)" && strings.Contains(body, "state.pack") {
			faults = append(faults, head+" reads state.pack: a map has the pack of the view it is built from, which its caller gives")
		}
		if !strings.Contains(body, holds[head]) {
			faults = append(faults, fmt.Sprintf("%s does not hold %s: the pack of a map is passed on, from showView or from the map drawn again", head, holds[head]))
		}
	}
	// No other place draws a map, and so none draws one for another pack than these.
	calls := map[string][]string{
		"showMap(":  {"showMap(view, state.pack)", "showMap(state.view, state.map.pack)"},
		"drawMap(":  {"drawMap(view, pack)"},
		"buildMap(": {"buildMap(view, plan, pack)"},
	}
	for _, name := range []string{"showMap(", "drawMap(", "buildMap("} {
		for _, line := range strings.Split(js, "\n") {
			code := strings.TrimSpace(line)
			if !strings.Contains(code, name) || strings.HasPrefix(code, "//") || strings.HasPrefix(code, "function ") {
				continue
			}
			known := false
			for _, call := range calls[name] {
				known = known || strings.Contains(code, call)
			}
			if !known {
				faults = append(faults, fmt.Sprintf("a map is drawn by %q, want one of %q", code, calls[name]))
			}
		}
	}
	if n := strings.Count(js, "showMap(view, state.pack)"); n > 1 {
		faults = append(faults, fmt.Sprintf("%d places draw a map for state.pack, want showView alone", n))
	}
	body, ok := jsFunc(js, "openPrompt(row)")
	if !ok {
		return append(faults, "no function openPrompt(row)")
	}
	left, asks := strings.Index(body, "state.map.pack !== state.pack"), strings.Index(body, "askPrompt(")
	if left < 0 || asks < 0 || left > asks {
		faults = append(faults, "openPrompt(row) asks for a prompt of the fields of a pack that is being left: it does not first compare state.map.pack with state.pack")
	}
	return faults
}

// A map keeps the pack of the view it was built from, whoever builds it, and the fields of a pack that is being left
// open no prompt.
func TestPageMapKeepsItsPack(t *testing.T) {
	for _, f := range packFaults(string(read(t, "page.js"))) {
		t.Error("page.js: " + f)
	}
	const good = `function buildMap(view, plan, pack) {
  var map = { pack: pack, plan: plan };
  return map;
}
// drawMap draws a map; redraw calls showMap(state.view) no more.
function drawMap(view, pack) {
  var old = state.map && state.map.pack === pack ? state.map : null;
  state.map = buildMap(view, plan, pack);
}
function showMap(view, pack) {
  drawMap(view, pack);
}
function redraw(frame) {
  if (!state.map) return;
  showMap(state.view, state.map.pack);
}
function showView(view) {
  var before = state.map && state.map.pack === state.pack ? state.view : null;
  showMap(view, state.pack);
}
async function openPrompt(row) {
  if (!state.map || state.map.pack !== state.pack) return;
  var got = await askPrompt(state.pack, row.opens);
}
`
	t.Run("accepts a map that is given its pack", func(t *testing.T) { expectFaults(t, packFaults(good)) })
	for name, c := range map[string]struct {
		from, to string
		want     []string
	}{
		"refuses a map stamped with the open pack": {"function buildMap(view, plan, pack) {\n  var map = { pack: pack,", "function buildMap(view, plan, pack) {\n  var map = { pack: state.pack,",
			[]string{"buildMap(view, plan, pack) reads state.pack", "buildMap(view, plan, pack) does not hold pack: pack"}},
		"refuses a map that takes no pack": {"function buildMap(view, plan, pack) {", "function buildMap(view, plan) {",
			[]string{"no function buildMap(view, plan, pack)"}},
		"refuses a drawing that compares with the open pack": {"state.map.pack === pack ?", "state.map.pack === state.pack ?",
			[]string{"drawMap(view, pack) reads state.pack"}},
		"refuses a map drawn again for the open pack": {"showMap(state.view, state.map.pack);", "showMap(state.view, state.pack);",
			[]string{"redraw(frame) reads state.pack", "redraw(frame) does not hold showMap(state.view, state.map.pack)", "a map is drawn by \"showMap(state.view, state.pack);\""}},
		"refuses a map drawn again with no pack": {"showMap(state.view, state.map.pack);", "showMap(state.view);",
			[]string{"redraw(frame) does not hold showMap(state.view, state.map.pack)", "a map is drawn by \"showMap(state.view);\""}},
		"refuses a second place that draws for the open pack": {"function redraw(frame) {", "function zoomBy(by) {\n  showMap(view, state.pack);\n}\nfunction redraw(frame) {",
			[]string{"2 places draw a map for state.pack"}},
		"refuses a place that draws a map past showMap": {"function redraw(frame) {", "function zoomBy(by) {\n  drawMap(state.view, state.pack);\n}\nfunction redraw(frame) {",
			[]string{"a map is drawn by \"drawMap(state.view, state.pack);\""}},
		"refuses a prompt asked for from a pack that is being left": {"  if (!state.map || state.map.pack !== state.pack) return;\n", "",
			[]string{"openPrompt(row) asks for a prompt of the fields of a pack that is being left"}},
		"refuses a prompt that is asked for first": {"  if (!state.map || state.map.pack !== state.pack) return;\n  var got = await askPrompt(state.pack, row.opens);\n", "  var got = await askPrompt(state.pack, row.opens);\n  if (!state.map || state.map.pack !== state.pack) return;\n",
			[]string{"openPrompt(row) asks for a prompt of the fields of a pack that is being left"}},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(good, c.from) {
				t.Fatalf("the script of the test does not hold %q", c.from)
			}
			expectFaults(t, packFaults(strings.Replace(good, c.from, c.to, 1)), c.want...)
		})
	}
}

// The map is drawn from the layout (spec §3.6), and what a pack names never becomes the id of an element or a part of
// a selector: the script finds the box of a node in a Map, not by an id built from the node's.
func TestPageDrawsTheMap(t *testing.T) {
	js := string(read(t, "page.js"))
	if !strings.Contains(js, "YggLayout.layout(") {
		t.Error("page.js does not call YggLayout.layout: the map is drawn from the layout's result")
	}
	if !strings.Contains(js, "createElementNS(") || !strings.Contains(js, "new Map()") {
		t.Error("page.js makes no SVG element, or keeps no Map of its boxes: the check had nothing to hold")
	}
	for _, f := range lookupFaults(js) {
		t.Error("page.js: " + f)
	}
	for _, f := range startFaults(js) {
		t.Error("page.js: " + f)
	}
	// The page makes no key of a reviewer and no index of its own: pick.js gives both, and a test runs it in Node.
	if !strings.Contains(js, "YggPick.index(view)") || strings.Contains(js, ".startsWith(") {
		t.Error("page.js does not take its index from YggPick.index(view), or tests what an id starts with")
	}
	const steady = "function mark(id) {\n  return state.index.get(id);\n}\nfunction reveal() {\n  var first = byId('lines').querySelector('.picked');\n}\n"
	for name, c := range map[string]struct{ js, want string }{
		"refuses a pick that opens the file": {steady + "function pick(id) {\n  if (!mark(id)) return;\n  openFile();\n  reveal();\n}\nfunction drawMap(view, pack) {\n  setScale(map, 1);\n}\n",
			"pick(id) opens a panel: openFile("},
		"refuses a reveal that shows a panel": {"function mark(id) {\n}\nfunction reveal() {\n  byId('file').hidden = false;\n}\nfunction pick(id) {\n}\nfunction drawMap(view, pack) {\n}\n",
			"reveal() opens a panel: .hidden = false"},
		"refuses a view that starts fitted": {steady + "function pick(id) {\n  if (mark(id)) reveal();\n}\nfunction drawMap(view, pack) {\n  setScale(map, wide ? fitScale(map) : 1);\n}\n",
			"drawMap(view, pack) fits a view by itself: fitScale("},
		"refuses a script with no pick": {steady + "function drawMap(view, pack) {\n}\n", "no function pick(id)"},
	} {
		t.Run(name, func(t *testing.T) { expectFaults(t, startFaults(c.js), c.want) })
	}
	t.Run("accepts a pick that marks and a view at its own size", func(t *testing.T) {
		expectFaults(t, startFaults(steady+"function pick(id) {\n  if (mark(id)) reveal();\n}\nfunction drawMap(view, pack) {\n  setScale(map, kept ? kept.scale : 1);\n}\nfunction fitToArea() {\n  setScale(state.map, fitScale(state.map));\n}\n"))
	})

	for name, c := range map[string]struct{ js, want string }{
		"refuses an id looked up by a value":    {`var box = document.getElementById('box-' + node.id);`, "an element looked up by a value"},
		"refuses the helper with a built id":    {`byId('box-' + node.id).focus();`, "an element looked up by a value"},
		"refuses the helper with a value":       {`byId(node.id).focus();`, "an element looked up by a value"},
		"refuses a selector built from a value": {`svg.querySelector('[data-id="' + node.id + '"]');`, "an element looked up by a value"},
		"refuses a selector that is a value":    {`svg.querySelectorAll(selector);`, "an element looked up by a value"},
		"refuses a selector in a template":      {"svg.querySelector(`#${node.id}`);", "an element looked up by a value"},
		"refuses closest with a built selector": {`event.target.closest('.' + node.kind);`, "an element looked up by a value"},
		"refuses matches with a built selector": {`if (el.matches('#' + id)) pick(id);`, "an element looked up by a value"},
		"refuses a literal with more after it":  {`svg.querySelector('g.node' + suffix);`, "an element looked up by a value"},
		"refuses a class that is a value":       {`var boxes = svg.getElementsByClassName(node.kind);`, "an element looked up by a value"},
		"refuses a name that is a value":        {`var named = document.getElementsByName('mode-' + node.id);`, "an element looked up by a value"},
		"refuses a tag that is a value":         {`var made = svg.getElementsByTagName(node.kind);`, "an element looked up by a value"},
		"refuses an id set as a property":       {`group.id = 'box-' + node.id;`, "an element's id set as a property"},
		"refuses an id set by its name":         {`group['id'] = node.id;`, "an element's id set as a property"},
		"refuses an id made from a value":       {`group.setAttribute('id', 'box-' + node.id);`, "an element's id made from a value"},
		"refuses an id that is a value":         {`group.setAttribute("id", node.id);`, "an element's id made from a value"},
		"refuses an id of a space from a value": {`group.setAttributeNS(null, 'id', node.id);`, "an element's id made from a value"},
		"refuses a script with no helper":       {`var el = document.querySelector('main');`, "the helper is not written once"},
	} {
		t.Run(name, func(t *testing.T) {
			js := c.js
			if !strings.Contains(c.want, "the helper") {
				js = jsHelper + "\n" + js
			}
			expectFaults(t, lookupFaults(js), c.want)
		})
	}
	t.Run("accepts a text in quotes, a Map and an id that is read", func(t *testing.T) {
		expectFaults(t, lookupFaults(jsHelper+`
			var area = byId('map'), main = document.querySelector("main"); byId( 'lines' ).querySelectorAll('.picked');
			var boxes = new Map(); boxes.set(node.id, group); var group = boxes.get(id); if (node.id === id || found.id == id) pick(node.id);
			marker.setAttribute('id', 'arrow-head'); line.setAttribute('marker-end', 'url(#arrow-head)'); var about = { id: node.id };
			if (event.target.closest('.node')) return; var same = el.matches('[aria-current="true"]');`))
	})
}

var (
	jsByID     = regexp.MustCompile(`\bbyId\(\s*'([^'\\]*)'\s*\)`)
	jsKeyWords = regexp.MustCompile(`[!=]==?\s*` + jsQuote + `(?:role|input)` + jsQuote + `|` + jsQuote + `(?:prompt|output|agent|model|reasoning|images|inactivity)` + jsQuote)
	jsTitle    = regexp.MustCompile(`\.title\s*=[^=]|` + setsAttr(`title`))
)

// fieldFaults says where the script of the page would break what the fields promise (spec §3.6). It looks up an
// element page.html does not hold, which is a fault only a browser shows. It names a key of a node, or a setting of a
// role, as a text of its own: what a key says and does is pick.js's to decide, which a test runs in Node, and the
// page draws the rows it gives. (role and input are also names of the browser's, so those two are a fault only where
// a value is compared with them.) It makes a button that is not type=button. Or it sets a title, which shows a
// sentence only to a pointer that rests on it.
func fieldFaults(js, page string) []string {
	tags, err := scanHTML(page)
	if err != nil {
		return []string{err.Error()}
	}
	ids := map[string]bool{}
	for _, tag := range tags {
		if id, ok := tag.attrs["id"]; ok {
			ids[id] = true
		}
	}
	var faults []string
	missing := map[string]bool{}
	for _, m := range jsByID.FindAllStringSubmatch(js, -1) {
		if !ids[m[1]] && !missing[m[1]] {
			missing[m[1]] = true
			faults = append(faults, "it looks up #"+m[1]+", which page.html does not hold")
		}
	}
	if m := jsKeyWords.FindString(js); m != "" {
		faults = append(faults, "it names a key of a node: "+m+": what a key says is for YggPick.rows to give")
	}
	if made, typed := strings.Count(js, "make('button'"), strings.Count(js, ".type = 'button';"); made != typed {
		faults = append(faults, fmt.Sprintf("it makes %d buttons and gives %d the type button", made, typed))
	}
	if m := jsTitle.FindString(js); m != "" {
		faults = append(faults, fmt.Sprintf("it sets a title, which shows on hover only: %q", m))
	}
	return faults
}

// The fields explain themselves and a prompt opens in the side panel (spec §3.6). The words and the choices are
// pick.js's (TestPickRows); here, the page draws its rows, asks the prompt route, and has in the side panel two
// buttons that choose between two texts, each a group the keys can scroll.
func TestPageFieldsAndTexts(t *testing.T) {
	js, page := string(read(t, "page.js")), pageHTML(t)
	for _, f := range fieldFaults(js, page) {
		t.Error("page.js: " + f)
	}
	for _, want := range []string{"YggPick.head(", "YggPick.rows(", "setAttribute('aria-label', row.says)", "function openPrompt(row)"} {
		if !strings.Contains(js, want) {
			t.Errorf("page.js has no %s", want)
		}
	}
	// A pick from the fields is the map's own pick: no second way to show a node.
	if body, ok := jsFunc(js, "pickFrom(id)"); !ok || !strings.Contains(body, "pick(id);") {
		t.Error("page.js has no function pickFrom(id) that calls pick(id)")
	}
	// A note is the page's own words in the place of a value (spec §3.7 keeps the mono font for the file, ids and
	// durations): the page draws it in the interface font, in the caption style. A button's words are in the mono
	// font by the rule of a row's button, so the button of a note has a rule that gives it the interface font.
	if !strings.Contains(js, "row.note") || !strings.Contains(js, "'remark caption'") {
		t.Error("page.js does not draw the note of a row as a remark in the caption style")
	}
	var noteButton bool
	for _, r := range mustCSS(t, "page.css", cssText(t, "page.css")) {
		for _, d := range r.decls {
			if !strings.Contains(r.sel, ".remark") || d.prop != "font-family" && d.prop != "font" {
				continue
			}
			if d.value != "var(--font-ui)" {
				t.Errorf("page.css: %s { %s: %s }: a note is drawn in the interface font", r, d.prop, d.value)
			}
			noteButton = noteButton || strings.Contains(r.sel, "button")
		}
	}
	if !noteButton {
		t.Error("page.css has no rule that gives the button of a note (button.remark) the interface font")
	}
	// A long line of the file scrolls inside its text. Each text is a thing of the side panel's grid, which would
	// grow to its longest line and widen the page, were its least width not 0.
	var textMin string
	for _, r := range mustCSS(t, "page.css", cssText(t, "page.css")) {
		for _, d := range r.decls {
			if r.sel == ".text" && len(r.at) == 0 && d.prop == "min-width" {
				textMin = d.value
			}
		}
	}
	if textMin != "0" {
		t.Errorf("page.css: .text has the min-width %q, want 0: a long line of the file would widen the side panel past the window", textMin)
	}

	tags, err := scanHTML(page)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]htmlTag{}
	for _, tag := range tags {
		byID[tag.attrs["id"]] = tag
	}
	for id, pressed := range map[string]string{"show-graph": "true", "show-prompt": "false", "show-run": "false"} {
		if got := byID[id]; got.name != "button" || got.attrs["type"] != "button" || got.attrs["aria-pressed"] != pressed {
			t.Errorf(`the side panel's #%s is %v, want a <button type="button" aria-pressed=%q>`, id, got, pressed)
		}
	}
	if _, hidden := byID["show-prompt"].attrs["hidden"]; !hidden {
		t.Error("#show-prompt is on the page before a prompt was opened")
	}
	if _, hidden := byID["show-run"].attrs["hidden"]; !hidden {
		t.Error("#show-run is on the page before a run was opened")
	}
	if _, hidden := byID["run-text"].attrs["hidden"]; !hidden {
		t.Error("page.html has no #run-text that starts hidden")
	}
	if got := byID["texts"]; got.attrs["role"] != "group" || got.attrs["aria-label"] == "" {
		t.Errorf("the two buttons are in %v, want a named group #texts", got)
	}
	if _, hidden := byID["graph-text"].attrs["hidden"]; hidden || byID["graph-text"].name == "" {
		t.Error("page.html has no #graph-text, or it starts hidden")
	}
	if _, hidden := byID["prompt-text"].attrs["hidden"]; !hidden {
		t.Error("page.html has no #prompt-text that starts hidden")
	}
	var scrolled int
	for _, tag := range tags {
		if tag.attrs["class"] == "lines" && tag.attrs["tabindex"] == "0" && tag.attrs["role"] == "group" && tag.attrs["aria-label"] != "" {
			scrolled++
		}
	}
	if scrolled != 3 || byID["lines"].name == "" || byID["prompt-lines"].name == "" || byID["gate-lines"].name == "" {
		t.Errorf("page.html has %d named groups of lines that take the focus, want 3, with #lines, #prompt-lines and #gate-lines in them", scrolled)
	}

	const helper = "function byId(id) { return document.getElementById(id); }\n"
	const frame = `<main><section id="fields"></section><div id="lines"></div></main>`
	for name, c := range map[string]struct{ js, want string }{
		"refuses an id the page has not":     {`byId('prompt-lines').replaceChildren();`, "it looks up #prompt-lines, which page.html does not hold"},
		"refuses a key held by the page":     {`if (field.key === 'role') value.append(roleWords(field.value));`, "it names a key of a node: === 'role'"},
		"refuses a setting held by the page": {`list.append(make('dt', 'caption', "reasoning"));`, `it names a key of a node: "reasoning"`},
		"refuses a button with no type":      {`var button = make('button', 'value', row.value);`, "it makes 1 buttons and gives 0 the type button"},
		"refuses a title as a property":      {`button.title = row.about;`, "it sets a title"},
		"refuses a title as an attribute":    {`button.setAttribute('title', row.about);`, "it sets a title"},
	} {
		t.Run(name, func(t *testing.T) { expectFaults(t, fieldFaults(helper+c.js, frame), c.want) })
	}
	t.Run("accepts rows drawn as they are given", func(t *testing.T) {
		expectFaults(t, fieldFaults(helper+`var button = make('button', 'value', row.value);
			button.type = 'button'; button.setAttribute('aria-label', row.says); byId('fields').append(button, make('span', 'key', row.key));
			var title = draw('title'); title.textContent = what.says; byId('lines').querySelectorAll('input'); group.setAttribute('role', 'button');`, frame))
	})
}

// The legend (spec §3.6) is a panel the toggle on the map's row opens: the toggle says its state, the panel has a name and a
// list, and it starts closed. Its samples are drawn with the classes of the map, so every look of the legend has a
// rule in page.css that styles it, and page.css has no rule that draws a sample on its own.
func TestPageHoldsTheLegend(t *testing.T) {
	tags, err := scanHTML(pageHTML(t))
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]htmlTag{}
	for _, tag := range tags {
		byID[tag.attrs["id"]] = tag
	}
	if got := byID["legend-toggle"]; got.name != "button" || got.attrs["type"] != "button" || got.attrs["aria-expanded"] != "false" || got.attrs["aria-controls"] != "legend" {
		t.Errorf(`the legend's toggle is %v, want a <button type="button" id="legend-toggle"> with aria-expanded="false" and aria-controls="legend"`, got)
	}
	if !regexp.MustCompile(`<button[^>]*id="legend-toggle"[^>]*>Legend</button>`).MatchString(pageHTML(t)) {
		t.Error("the legend's toggle does not say Legend")
	}
	panel := byID["legend"]
	if _, hidden := panel.attrs["hidden"]; panel.name == "" || !hidden {
		t.Errorf("the legend is %v, want an element #legend that starts closed (hidden)", panel)
	}
	if title := byID[panel.attrs["aria-labelledby"]]; panel.attrs["aria-labelledby"] == "" || title.name != "h2" {
		t.Errorf("the legend's name is %q, want the id of a heading in the page", panel.attrs["aria-labelledby"])
	}
	if list := byID["legend-list"]; list.name != "dl" {
		t.Errorf("the legend's list is %v, want a <dl id=\"legend-list\">", list)
	}

	// The samples: a look of the legend is drawn with the classes the map draws it with, and page.css has a rule for
	// each of them. A sample has no rule of its own that sets a shape's stroke or fill.
	js, pick, css := string(read(t, "page.js")), string(read(t, "pick.js")), cssText(t, "page.css")
	for _, want := range []string{"draw('g', 'node ' + look)", "look.replace('line', 'arrow')", "draw('path', 'head')", "setAttribute('aria-hidden', 'true')", "'aria-expanded'"} {
		if !strings.Contains(js, want) {
			t.Errorf("page.js has no %s: the legend's samples are drawn as the map draws its shapes", want)
		}
	}
	_, rest, ok := strings.Cut(pick, "\n  function legend(store) {")
	body, _, closed := strings.Cut(rest, "\n  }\n")
	if !ok || !closed {
		t.Fatal("pick.js has no function legend(store)")
	}
	looks := regexp.MustCompile(`\b(?:entry|kind)\("([^"]+)"`).FindAllStringSubmatch(body, -1)
	if len(looks) == 0 {
		t.Fatal("legend(store) gives no look")
	}
	for _, m := range looks {
		var classes []string
		if strings.HasPrefix(m[1], "line") {
			classes = append(strings.Fields(strings.Replace(m[1], "line", "arrow", 1)), "head")
		} else {
			classes = append(strings.Fields(m[1]), "node", "shape")
		}
		for _, class := range classes {
			if class != "box" && !strings.Contains(css, "."+class) {
				t.Errorf("the legend's look %q is drawn with the class %s, which page.css has no rule for", m[1], class)
			}
		}
	}
	for _, r := range mustCSS(t, "page.css", css) {
		if strings.Contains(r.sel, ".sample") {
			for _, d := range r.decls {
				if d.prop == "stroke" || d.prop == "fill" || d.prop == "stroke-width" || d.prop == "stroke-dasharray" {
					t.Errorf("page.css: %s sets %s: a sample is styled by the map's rules, not by its own", r, d.prop)
				}
			}
		}
	}
}

// flexOf reads the flex of the rule with a selector: how much it grows, how much it gives way, and the room it
// starts from. It reads the shorthand of three parts and the shorthand of one number, which is that number, 1 and 0%.
func flexOf(rules []cssRule, sel string) (grow, shrink float64, basis string, ok bool) {
	for _, r := range rules {
		for _, d := range r.decls {
			if r.sel != sel || len(r.at) != 0 || d.prop != "flex" {
				continue
			}
			parts := strings.Fields(d.value)
			switch len(parts) {
			case 1:
				if _, err := fmt.Sscanf(parts[0], "%g", &grow); err != nil {
					return 0, 0, "", false
				}
				return grow, 1, "0%", true
			case 3:
				if _, err := fmt.Sscanf(parts[0]+" "+parts[1], "%g %g", &grow, &shrink); err != nil {
					return 0, 0, "", false
				}
				return grow, shrink, parts[2], true
			}
			return 0, 0, "", false
		}
	}
	return 0, 0, "", false
}

// The properties that cut a text to a room, or keep it from the next line.
var cssCuts = []string{"height", "max-height", "overflow", "overflow-x", "overflow-y", "text-overflow", "line-clamp", "-webkit-line-clamp"}

// barFaults says where the top bar could again leave the open pack's name no room, or cut the line of the realm
// preview (spec §3.6). Both happened when the line was a thing of the bar's one row: it took 44 letters of the row,
// and the name, the one thing of the row that gives way, had what was left of it. So the line is not in the bar: it
// is the element after it, still the picker's description, and no rule cuts it. In the bar, the name's room is its
// own width (a flex-basis of auto: with 0 it is given only what the others leave), and the page's title gives way
// before the name does. A flex row has no order of giving way, only shares, and a name that gives a twentieth of a
// pixel is drawn cut, with an ellipsis (seen at 960 px with a share of a thousand). So the title's share is at
// least barOrder times the name's, and the title may go down to no width.
func barFaults(page string, rules []cssRule) []string {
	tags, err := scanHTML(page)
	if err != nil {
		return []string{err.Error()}
	}
	var faults []string
	bar, line := strings.Index(page, "</header>"), strings.Index(page, `id="realm-help"`)
	switch {
	case bar < 0 || line < 0:
		return []string{"page.html has no <header> that closes, or no #realm-help"}
	case line < bar:
		faults = append(faults, "#realm-help is in the top bar: there it takes the room of the open pack's name")
	}
	inside, _, _ := strings.Cut(page[line:], "</p>")
	for _, id := range []string{"realm-line", "realm-empty"} {
		if !strings.Contains(inside, `id="`+id+`"`) {
			faults = append(faults, "#"+id+" is not in #realm-help: the line and the sentence of an empty picker show in one place")
		}
	}
	for _, tag := range tags {
		if tag.attrs["id"] == "realm" && tag.attrs["aria-describedby"] != "realm-help" {
			faults = append(faults, "the realm picker is not described by #realm-help: the line is the picker's, wherever it is drawn")
		}
	}
	for _, r := range rules {
		if !strings.Contains(r.sel, "realm-help") {
			continue
		}
		for _, d := range r.decls {
			if slices.Contains(cssCuts, d.prop) || d.prop == "white-space" && d.value != "normal" {
				faults = append(faults, fmt.Sprintf("page.css: %s { %s: %s } cuts the line of the realm preview", r, d.prop, d.value))
			}
		}
	}
	_, nameGives, nameRoom, okName := flexOf(rules, ".bar .open")
	_, titleGives, _, okTitle := flexOf(rules, ".title")
	switch {
	case !okName || !okTitle:
		faults = append(faults, "page.css gives .open or .title no flex the check can read")
	case nameRoom != "auto":
		faults = append(faults, fmt.Sprintf("the room of .open starts from %s, want auto: the name of the open pack is given its own width first, not what the bar has left", nameRoom))
	case titleGives < barOrder*nameGives:
		faults = append(faults, fmt.Sprintf(".title gives way by %g and .open by %g, want %g times as much: the title gives way before the name of the open pack, which then loses no part of a pixel",
			titleGives, nameGives, float64(barOrder)))
	}
	var titleLeast string
	for _, r := range rules {
		for _, d := range r.decls {
			if r.sel == ".title" && len(r.at) == 0 && d.prop == "min-width" {
				titleLeast = d.value
			}
		}
	}
	if titleLeast != "0" {
		faults = append(faults, fmt.Sprintf(".title has the min-width %q, want 0: with its words as its least width it gives way to nothing", titleLeast))
	}
	return faults
}

// barOrder is how many times the title's share of what the bar lacks is the name's. A name of 400 px then gives
// less than a sixty-fourth of a pixel, the least a browser lays out, while the title has any width left.
const barOrder = 100000

// The top bar has room for the name of the open pack, and the line of the realm preview is whole (spec §3.6).
func TestPageBarKeepsThePackName(t *testing.T) {
	for _, f := range barFaults(pageHTML(t), mustCSS(t, "page.css", cssText(t, "page.css"))) {
		t.Error(f)
	}
	const page = `<header class="bar"><h1 class="title">Graph editor</h1><p class="open"></p><select id="realm" aria-describedby="realm-help"></select></header>
<p class="caption realm-help" id="realm-help"><span id="realm-line"></span> <span id="realm-empty"></span></p>`
	const css = ".title { flex: 0 1000000 auto; min-width: 0; overflow: hidden; }\n.bar .open { flex: 1 1 auto; min-width: 0; overflow: hidden; }\n.realm-help { grid-row: 2; padding: 0 12px 8px; }\n"
	t.Run("accepts a line under the bar and a name with its own room", func(t *testing.T) {
		expectFaults(t, barFaults(page, mustCSS(t, "the test", css)))
	})
	for name, c := range map[string]struct {
		in, from, to string
		want         []string
	}{
		"refuses the line in the bar": {"page", `</header>
<p class="caption realm-help" id="realm-help"><span id="realm-line"></span> <span id="realm-empty"></span></p>`,
			`<p class="caption realm-help" id="realm-help"><span id="realm-line"></span> <span id="realm-empty"></span></p></header>`,
			[]string{"#realm-help is in the top bar"}},
		"refuses a picker with no description": {"page", ` aria-describedby="realm-help"`, "", []string{"the realm picker is not described by #realm-help"}},
		"refuses the empty sentence elsewhere": {"page", ` <span id="realm-empty"></span></p>`, `</p><p><span id="realm-empty"></span></p>`,
			[]string{"#realm-empty is not in #realm-help"}},
		"refuses a line cut to three lines": {"css", "grid-row: 2;", "max-height: 3em; overflow: hidden;",
			[]string{"{ max-height: 3em } cuts the line", "{ overflow: hidden } cuts the line"}},
		"refuses a line kept on one line": {"css", "grid-row: 2;", "white-space: nowrap;", []string{"{ white-space: nowrap } cuts the line"}},
		"refuses a name given what is left": {"css", ".bar .open { flex: 1 1 auto;", ".bar .open { flex: 1;",
			[]string{"the room of .open starts from 0%, want auto"}},
		"refuses a name that gives way with the title": {"css", ".title { flex: 0 1000000 auto;", ".title { flex: 0 1 auto;",
			[]string{".title gives way by 1 and .open by 1"}},
		"refuses a name that gives a part of a pixel": {"css", ".title { flex: 0 1000000 auto;", ".title { flex: 0 1000 auto;",
			[]string{".title gives way by 1000 and .open by 1, want 100000 times as much"}},
		"refuses a title that cannot give way": {"css", ".title { flex: 0 1000000 auto; min-width: 0;", ".title { flex: 0 1000000 auto;",
			[]string{`.title has the min-width "", want 0`}},
	} {
		t.Run(name, func(t *testing.T) {
			p, s := page, css
			if c.in == "page" {
				p = strings.Replace(page, c.from, c.to, 1)
			} else {
				s = strings.Replace(css, c.from, c.to, 1)
			}
			if p == page && s == css {
				t.Fatalf("the sample of the test does not hold %q", c.from)
			}
			expectFaults(t, barFaults(p, mustCSS(t, "the test", s)), c.want...)
		})
	}
}

// legendRoomFaults says where the open legend could again lie over the start of the map, or over a box that has the
// focus (spec §3.6). The legend is a panel over the map's left side. While it is open the page says so on <main>
// (data-legend), and a rule of page.css then gives #map a padding at its left that holds the legend's own width, so
// the map at its start is clear of the legend, and the two cannot drift. What is under the legend is out of view:
// mapView gives the part of the map's area a person sees, and what decides whether a box is seen (seen), how far the
// map scrolls to show one (bring) and what scale shows the whole map (fitScale) measure that part, not #map.
func legendRoomFaults(js string, rules []cssRule) []string {
	var faults []string
	var width, room string
	for _, r := range rules {
		for _, d := range r.decls {
			if r.sel == "#legend" && d.prop == "width" {
				width = d.value
			}
			if strings.Contains(r.sel, `[data-legend="open"]`) && strings.HasSuffix(r.sel, "#map") && d.prop == "padding-left" {
				room = d.value
			}
		}
	}
	switch {
	case width == "":
		faults = append(faults, "page.css gives #legend no width")
	case room == "":
		faults = append(faults, `page.css has no rule that gives #map a padding-left while <main> has data-legend="open": the open legend lies over the start of the map`)
	case !strings.Contains(room, width):
		faults = append(faults, fmt.Sprintf("the room of #map beside the open legend is %s, which does not hold the legend's width, %s", room, width))
	}
	for _, need := range [][2]string{
		{"setLegend(open, keep)", "dataset.legend"},
		{"mapView()", "byId('legend')"},
		{"seen(el)", "mapView()"},
		{"bring(el, room)", "mapView()"},
		{"fitScale(map)", "mapView()"},
	} {
		body, ok := jsFunc(js, need[0])
		switch {
		case !ok:
			faults = append(faults, "no function "+need[0])
		case !strings.Contains(body, need[1]):
			faults = append(faults, fmt.Sprintf("%s does not hold %s: what is under the open legend is out of view", need[0], need[1]))
		}
	}
	return faults
}

// The open legend leaves the map its start, and a box that takes the focus is brought clear of it (spec §3.6).
func TestPageLegendLeavesTheMapRoom(t *testing.T) {
	for _, f := range legendRoomFaults(string(read(t, "page.js")), mustCSS(t, "page.css", cssText(t, "page.css"))) {
		t.Error(f)
	}
	const css = "#legend { position: absolute; width: min(320px, calc(100% - 32px)); }\n" +
		`main[data-legend="open"]:not([data-map="none"]) #map { padding-left: calc(min(320px, calc(100% - 32px)) + 24px); }` + "\n"
	const js = `function setLegend(open, keep) {
  if (open) mainArea().dataset.legend = 'open';
}
function mapView() {
  var legend = byId('legend');
}
function seen(el) {
  var v = mapView();
}
function bring(el, room) {
  var v = mapView();
}
function fitScale(map) {
  var v = mapView();
}
`
	t.Run("accepts a map with room beside the legend", func(t *testing.T) {
		expectFaults(t, legendRoomFaults(js, mustCSS(t, "the test", css)))
	})
	for name, c := range map[string]struct {
		in, from, to string
		want         string
	}{
		"refuses a map with no room":          {"css", `main[data-legend="open"]:not([data-map="none"]) #map`, "#map", "page.css has no rule that gives #map a padding-left"},
		"refuses a room of another width":     {"css", "padding-left: calc(min(320px, calc(100% - 32px)) + 24px)", "padding-left: 344px", "does not hold the legend's width"},
		"refuses a legend the page keeps mum": {"js", "  if (open) mainArea().dataset.legend = 'open';\n", "", "setLegend(open, keep) does not hold dataset.legend"},
		"refuses a box seen under the legend": {"js", "function seen(el) {\n  var v = mapView();", "function seen(el) {\n  var v = byId('map').getBoundingClientRect();", "seen(el) does not hold mapView()"},
		"refuses a box brought under it":      {"js", "function bring(el, room) {\n  var v = mapView();", "function bring(el, room) {\n  var v = byId('map').getBoundingClientRect();", "bring(el, room) does not hold mapView()"},
		"refuses a fit under the legend":      {"js", "function fitScale(map) {\n  var v = mapView();", "function fitScale(map) {\n  var v = byId('map').clientWidth;", "fitScale(map) does not hold mapView()"},
		"refuses a view that knows no legend": {"js", "  var legend = byId('legend');\n", "", "mapView() does not hold byId('legend')"},
		"refuses a script with no such view":  {"js", "function mapView() {", "function wholeArea() {", "no function mapView()"},
	} {
		t.Run(name, func(t *testing.T) {
			j, s := js, css
			if c.in == "js" {
				j = strings.Replace(js, c.from, c.to, 1)
			} else {
				s = strings.Replace(css, c.from, c.to, 1)
			}
			if j == js && s == css {
				t.Fatalf("the sample of the test does not hold %q", c.from)
			}
			expectFaults(t, legendRoomFaults(j, mustCSS(t, "the test", s)), c.want)
		})
	}
}

// jsArrowDecides finds a place that reads what decides the look or the words of an arrow.
var jsArrowDecides = regexp.MustCompile(`\barrow\s*\.\s*(?:kind|implied)\b|\barrow\s*\[`)

// arrowFaults says where the page would decide the look or the words of an arrow itself (spec §3.6, criterion 15).
// pick.js decides both (YggPick.arrowLook and YggPick.arrowWords), where a test runs them: testdata/pick/legend.js
// asks them for every arrow of every view, and fails on a look that the legend has no entry for. That test holds
// the map only while the page draws an arrow from what the two give, so the page reads neither the kind of an arrow
// nor whether it is implied.
func arrowFaults(js string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	for _, call := range []string{"YggPick.arrowLook(arrow)", "YggPick.arrowWords(arrow, state.index)"} {
		if !strings.Contains(code, call) {
			faults = append(faults, "it does not call "+call+": the look and the words of an arrow are pick.js's to decide")
		}
	}
	if m := jsArrowDecides.FindString(code); m != "" {
		faults = append(faults, fmt.Sprintf("it reads %q: the look and the words of an arrow are pick.js's to decide, where a test runs them", m))
	}
	return faults
}

// The page draws an arrow with the look and the words pick.js gives it, and decides neither.
func TestPageDrawsArrowsAsPickSays(t *testing.T) {
	for _, f := range arrowFaults(string(read(t, "page.js"))) {
		t.Error("page.js: " + f)
	}
	const good = "var path = draw('polyline', YggPick.arrowLook(arrow).replace('line', 'arrow'));\n" +
		"var words = line(map, 'text', 'note', YggPick.arrowWords(arrow, state.index), Infinity); // arrow.kind is pick.js's\n" +
		"path.setAttribute('points', arrow.points.map(function (p) { return p.x + ',' + p.y; }).join(' '));\n"
	t.Run("accepts an arrow drawn from what pick.js gives", func(t *testing.T) { expectFaults(t, arrowFaults(good)) })
	for name, c := range map[string]struct{ from, to, want string }{
		"refuses a look decided by the page":  {"YggPick.arrowLook(arrow).replace('line', 'arrow')", "'arrow' + (arrow.implied ? ' implied' : '')", "it does not call YggPick.arrowLook(arrow)"},
		"refuses words decided by the page":   {"YggPick.arrowWords(arrow, state.index)", "WORDS[arrow.kind]", "it does not call YggPick.arrowWords(arrow, state.index)"},
		"refuses a kind read beside the call": {"join(' '));\n", "join(' '));\nif (arrow.kind === 'over') path.classList.add('wide');\n", `it reads "arrow.kind"`},
		"refuses a kind read by its name":     {"join(' '));\n", "join(' '));\nif (arrow['implied']) path.classList.add('dotted');\n", `it reads "arrow["`},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(good, c.from) {
				t.Fatalf("the script of the test does not hold %q", c.from)
			}
			got := arrowFaults(strings.Replace(good, c.from, c.to, 1))
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
}

// fitFaults says where Fit does not stay on (spec §3.6, criterion 16). The state is state.fit. One function, fitAgain(),
// fits the map when Fit is on and does nothing when it is off: drawMap (which every frame that opens or closes,
// Overview, Details, another realm and another pack go through), setLegend, showPanel (the side panel opens or
// closes), refit and the window's resize call it. The buttons of the zoom turn Fit off before they change the scale,
// the button of Fit turns it on or off, and the page keeps the choice as it keeps the legend. A pick moves the map
// to a box (bring) and never changes a scale, so it names neither.
func fitFaults(js, html string) []string {
	js = jsLineComment.ReplaceAllString(js, "") // a name in a comment is no call
	var faults []string
	if m := regexp.MustCompile(`<button[^>]*id="zoom-fit"[^>]*>`).FindString(html); !strings.Contains(m, `aria-pressed="false"`) {
		faults = append(faults, `page.html: #zoom-fit has no aria-pressed="false": Fit says its state`)
	}
	need := func(head string, wants ...string) {
		body, ok := jsFunc(js, head)
		if !ok {
			faults = append(faults, "no function "+head)
			return
		}
		for _, want := range wants {
			if !strings.Contains(body, want) {
				faults = append(faults, fmt.Sprintf("%s does not hold %s", head, want))
			}
		}
	}
	need("fitAgain()", "state.fit", "fitScale(state.map)", "setScale(")
	need("setFit(on, keep)", "state.fit = on", "aria-pressed", "FIT_KEY")
	need("savedFit()", "FIT_KEY")
	for _, head := range []string{"drawMap(view, pack)", "setLegend(open, keep)", "showPanel(panel, toggle, open)", "refit()"} {
		need(head, "fitAgain()")
	}
	need("redraw(frame)", "if (state.fit) return;")
	need("start()", "byId('zoom-fit').setAttribute('aria-label', YggPick.fitWords())", "setFit(savedFit(), false)")
	// the room changes first, and the fit then reads it
	for _, head := range []string{"setLegend(open, keep)", "showPanel(panel, toggle, open)"} {
		if body, ok := jsFunc(js, head); ok && strings.Contains(body, "fitAgain()") && strings.Contains(body, "hidden =") &&
			strings.Index(body, "fitAgain()") < strings.Index(body, "hidden =") {
			faults = append(faults, head+" fits before the room changes: fitAgain() comes before hidden =")
		}
	}
	need("drawMap(view, pack)", "state.map = map;")
	if body, ok := jsFunc(js, "drawMap(view, pack)"); ok && strings.Index(body, "fitAgain()") < strings.Index(body, "state.map = map;") {
		faults = append(faults, "drawMap(view, pack) fits before state.map is the new map")
	}
	need("zoomBy(factor, at)", "setFit(false, true)")
	need("fitToArea()", "setFit(", "fitAgain()")
	for _, head := range []string{"bring(el, room)", "seen(el)", "reveal()", "pick(id)", "mark(id)", "focusBox(id)"} {
		if body, ok := jsFunc(js, head); ok {
			for _, name := range []string{"fitAgain(", "setScale(", "fitToArea(", "setFit("} {
				if strings.Contains(body, name) {
					faults = append(faults, fmt.Sprintf("%s calls %s: a pick changes no scale", head, name))
				}
			}
		}
	}
	if !strings.Contains(js, "addEventListener('resize', fitAgain)") {
		faults = append(faults, "the window's resize does not call fitAgain")
	}
	return faults
}

// The map's row (GE-T25): three groups in #map-tools, in this order: the legend's toggle; the zoom's out, in, Fit, the
// one level button and the scale; the file's toggle. The top bar holds neither toggle. Every write of state.closed is
// followed by showLevelWord(), the one function that sets the level button, and the row's buttons look pressed as the
// bar's do.
func TestPageMapControls(t *testing.T) {
	html, js, css := pageHTML(t), string(read(t, "page.js")), string(read(t, "page.css"))
	bar, rest, ok := strings.Cut(html, "</header>")
	if !ok {
		t.Fatal("page.html has no </header>")
	}
	for _, id := range []string{"file-toggle", "legend-toggle"} {
		if strings.Contains(bar, `id="`+id+`"`) {
			t.Errorf("the top bar holds #%s: it belongs to the map's row", id)
		}
	}
	_, tools, ok := strings.Cut(rest, `id="map-tools"`)
	if !ok {
		t.Fatal("page.html has no #map-tools")
	}
	tools, _, _ = strings.Cut(tools, `class="map-area"`)
	if strings.Contains(tools, `id="level-overview"`) || strings.Contains(tools, `id="level-details"`) || strings.Contains(tools, `id="levels"`) {
		t.Error("the row still holds the two level buttons")
	}
	for _, id := range []string{"legend-group", "zoom-group"} {
		if !regexp.MustCompile(`<div[^>]*\bid="` + id + `"[^>]*\shidden[\s>]`).MatchString(html) {
			t.Errorf("#%s has no hidden attribute: before the first map the row would show its controls", id)
		}
	}
	if n := strings.Count(html, `id="level-toggle"`); n != 1 {
		t.Errorf("page.html has %d #level-toggle, want 1", n)
	}
	last := -1
	for _, id := range []string{"legend-toggle", "zoom-out", "zoom-in", "zoom-fit", "level-toggle", "zoom-scale", "file-toggle"} {
		at := strings.Index(tools, `id="`+id+`"`)
		if at < 0 {
			t.Errorf("#map-tools has no #%s", id)
			continue
		}
		if at < last {
			t.Errorf("#%s is out of order in #map-tools: want legend, out, in, Fit, level, scale, file", id)
		}
		last = at
	}
	if n := strings.Count(tools, `role="group"`); n < 3 {
		t.Errorf("#map-tools has %d named groups, want its three", n)
	}
	code := jsLineComment.ReplaceAllString(js, "")
	for _, call := range []string{"YggPick.level(", "YggPick.levelWords()", "showLevel(word === 'overview')"} {
		if !strings.Contains(code, call) {
			t.Errorf("page.js does not hold %s", call)
		}
	}
	if _, ok := jsFunc(code, "showLevelWord()"); !ok {
		t.Error("page.js has no function showLevelWord()")
	}
	// every write of state.closed is followed by showLevelWord() in its function
	writes := regexp.MustCompile(`state\.closed(\.add\(|\.delete\(| = )`)
	for _, at := range writes.FindAllStringIndex(code, -1) {
		line := strings.LastIndex(code[:at[0]], "\nfunction ")
		if line < 0 {
			line = strings.LastIndex(code[:at[0]], "\nasync function ")
		}
		end := strings.Index(code[at[0]:], "\n}")
		if line < 0 || end < 0 {
			t.Errorf("a write of state.closed at %d is in no function", at[0])
			continue
		}
		if !strings.Contains(code[at[1]:at[0]+end], "showLevelWord()") {
			t.Errorf("the write of state.closed at %q is not followed by showLevelWord()", strings.TrimSpace(code[at[0]:at[0]+30]))
		}
	}
	// the row's pressed look: the rule of the bar's pressed buttons names the row's buttons too
	if !regexp.MustCompile(`\.map-tools button\[aria-pressed="true"\]`).MatchString(css) ||
		!regexp.MustCompile(`\.map-tools button\[aria-expanded="true"\]`).MatchString(css) {
		t.Error("page.css gives the row's pressed buttons no pressed look")
	}
	if !regexp.MustCompile(`\.map-tools\s*\{[^}]*flex-wrap:\s*wrap`).MatchString(css) {
		t.Error("page.css does not let the row wrap")
	}
	// with no map the row keeps File: stopMap hides the rest, and the row itself is never hidden
	if strings.Contains(code, "byId('map-tools').hidden") {
		t.Error("page.js hides the whole row: File must stay reachable with no map")
	}
}

func TestPageFitStaysOn(t *testing.T) {
	for _, f := range fitFaults(string(read(t, "page.js")), pageHTML(t)) {
		t.Error(f)
	}
	// Fit fills the area: a map smaller than its area is made larger, up to the most the zoom has, not only to 100%.
	if body, _ := jsFunc(jsLineComment.ReplaceAllString(string(read(t, "page.js")), ""), "fitScale(map)"); !strings.Contains(body, "YggPick.ZOOM_MOST") || strings.Contains(body, "Math.min(1,") {
		t.Error("fitScale(map) stops at 100%: Fit makes a small map as large as its area allows, up to YggPick.ZOOM_MOST")
	}
	const html = `<button type="button" id="zoom-fit" aria-pressed="false">Fit</button>`
	const js = `function fitAgain() {
  if (!state.fit || !state.map) return;
  setScale(state.map, fitScale(state.map));
}
function setFit(on, keep) {
  state.fit = on;
  byId('zoom-fit').setAttribute('aria-pressed', on);
  localStorage.setItem(FIT_KEY, 'on');
}
function savedFit() { return localStorage.getItem(FIT_KEY) === 'on'; }
function drawMap(view, pack) {
  state.map = map;
  fitAgain();
}
function setLegend(open, keep) {
  byId('legend').hidden = !open;
  fitAgain(); // the legend takes room
}
function showPanel(panel, toggle, open) {
  panel.hidden = !open;
  fitAgain();
}
function redraw(frame) {
  showMap(state.view, state.map.pack);
  if (state.fit) return; // fitted
}
function refit() {
  fitAgain();
}
function zoomBy(factor, at) {
  setFit(false, true);
}
function fitToArea() {
  setFit(!state.fit, true);
  fitAgain();
}
function bring(el, room) {
  area.scrollLeft = 0;
}
async function start() {
  listen(function () { window.addEventListener('resize', fitAgain); });
  byId('zoom-fit').setAttribute('aria-label', YggPick.fitWords());
  setFit(savedFit(), false);
}
`
	t.Run("accepts a page whose Fit stays on", func(t *testing.T) { expectFaults(t, fitFaults(js, html)) })
	for name, c := range map[string]struct{ in, from, to, want string }{
		"refuses a Fit that says no state":     {"html", ` aria-pressed="false"`, "", "has no aria-pressed"},
		"refuses a map drawn and not fitted":   {"js", "  state.map = map;\n  fitAgain();\n", "  state.map = map;\n", "drawMap(view, pack) does not hold fitAgain()"},
		"refuses a fit before the new map":     {"js", "  state.map = map;\n  fitAgain();", "  fitAgain();\n  state.map = map;", "fits before state.map is the new map"},
		"refuses a legend that leaves it":      {"js", "  fitAgain(); // the legend takes room\n", "", "setLegend(open, keep) does not hold fitAgain()"},
		"refuses a panel that leaves it":       {"js", "  panel.hidden = !open;\n  fitAgain();\n", "  panel.hidden = !open;\n", "showPanel(panel, toggle, open) does not hold fitAgain()"},
		"refuses a window that leaves it":      {"js", "window.addEventListener('resize', fitAgain);", "", "resize does not call fitAgain"},
		"refuses a zoom that leaves Fit on":    {"js", "  setFit(false, true);\n", "", "zoomBy(factor, at) does not hold setFit(false, true)"},
		"refuses a Fit that stays on always":   {"js", "setFit(!state.fit, true);\n  fitAgain();", "fitAgain();", "fitToArea() does not hold setFit("},
		"refuses a fit that is not kept":       {"js", "  setFit(savedFit(), false);\n", "", "start() does not hold setFit(savedFit(), false)"},
		"refuses a Fit that is not named":      {"js", "  byId('zoom-fit').setAttribute('aria-label', YggPick.fitWords());\n", "  // the name: YggPick.fitWords()\n", "start() does not hold byId('zoom-fit').setAttribute('aria-label'"},
		"refuses a redraw that keeps an edge":  {"js", "  if (state.fit) return; // fitted\n", "", "redraw(frame) does not hold if (state.fit) return;"},
		"refuses a fit that is only a comment": {"js", "  state.map = map;\n  fitAgain();\n", "  state.map = map;\n  // fitAgain();\n", "drawMap(view, pack) does not hold fitAgain()"},
		"refuses a legend that fits first":     {"js", "  byId('legend').hidden = !open;\n  fitAgain(); // the legend takes room\n", "  fitAgain();\n  byId('legend').hidden = !open;\n", "setLegend(open, keep) fits before the room changes"},
		"refuses a panel that fits first":      {"js", "  panel.hidden = !open;\n  fitAgain();\n", "  fitAgain();\n  panel.hidden = !open;\n", "showPanel(panel, toggle, open) fits before the room changes"},
		"refuses a fit that ignores the flag":  {"js", "if (!state.fit || !state.map) return;\n", "", "fitAgain() does not hold state.fit"},
		"refuses a pick that changes a scale":  {"js", "function bring(el, room) {\n  area.scrollLeft = 0;", "function bring(el, room) {\n  setScale(state.map, 1);", "bring(el, room) calls setScale("},
	} {
		t.Run(name, func(t *testing.T) {
			h, j := html, js
			if c.in == "html" {
				h = strings.Replace(h, c.from, c.to, 1)
			} else {
				if !strings.Contains(j, c.from) {
					t.Fatalf("the script of the test does not hold %q", c.from)
				}
				j = strings.Replace(j, c.from, c.to, 1)
			}
			got := fitFaults(j, h)
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
}

// jsWrites are the ways a script changes which stages and frames are drawn closed.
var jsWrites = regexp.MustCompile(`state\.closed(?:\s*=[^=]|\.(?:add|delete|clear)\()`)

// functionAt gives the head of the function of a script that holds the byte at, written from the start of a line as
// jsFunc reads them, or "" for a byte outside any.
func functionAt(js string, at int) string {
	head := ""
	for _, line := range strings.SplitAfter(js, "\n") {
		if at < 0 {
			break
		}
		if h, ok := strings.CutPrefix(line, "function "); ok {
			head, _, _ = strings.Cut(h, " {")
		} else if h, ok := strings.CutPrefix(line, "async function "); ok {
			head, _, _ = strings.Cut(h, " {")
		} else if strings.HasPrefix(line, "}") {
			head = ""
		}
		at -= len(line)
	}
	return head
}

// foldFaults says where the page could close a frame that is inside a stage (ruling D): inside an open stage a frame
// is open, and nothing closes it alone. pick.js says what opens and closes (YggPick.folds: every stage and every
// top-level frame in no stage, from the layout's stages) and gives a button that closes only to a fold
// (testdata/pick/holds.js holds both). So the page writes state.closed in four places only: a view starts with
// YggPick.closedIn given the stages, Overview takes YggPick.folds given the layout's stages, and the button that closes
// a fold and a pick that opens one add or take its id. The button is the only caller of closeFold, and buildMap draws
// one only where pick.js gave a name for it. The page never asks for the list of the frames alone.
func foldFaults(js string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	if strings.Contains(code, "YggPick.frames(") {
		faults = append(faults, "page.js asks for YggPick.frames(: what opens and closes is YggPick.folds, which leaves out a frame in a stage")
	}
	need := func(head, want string) {
		body, ok := jsFunc(code, head)
		if !ok {
			faults = append(faults, "no function "+head)
		} else if !strings.Contains(body, want) {
			faults = append(faults, fmt.Sprintf("%s does not hold %s", head, want))
		}
	}
	need("showLevel(overview)", "YggPick.folds(state.view, state.map.plan.stages)")
	need("showView(view)", "YggPick.closedIn(view, before, Array.from(state.closed), stagesOf(view), before ? state.map.plan.stages : [])")
	need("closeFold(id)", "state.closed.add(id)")
	need("openFold(id)", "state.closed.delete(id)")
	need("buildMap(view, plan, pack)", "if (!what.closes) return;")
	need("buildMap(view, plan, pack)", "drawMark(")
	need("buildMap(view, plan, pack)", "closers.set(stage.nodes[0], drawCloser(at, what))")
	need("press(box)", "focusBox(stage.nodes[0])")
	need("fitMap(map)", "map.marks")
	// the room above the map for a stage's caption is there whenever the plan has a stage, or opening one moves the map
	need("fitMap(map)", "if (map.plan.stages.length > 0) y0 = Math.min(y0, -STAGE_HEAD);")
	need("pick(id)", "YggPick.foldOf(")
	// first comes before second in the function: a pick opens its fold before it marks, a fold that closes moves the
	// pick before it forgets the fold's inside, and Overview moves it before it closes everything.
	order := func(head, first, second string) {
		body, ok := jsFunc(code, head)
		if !ok {
			faults = append(faults, "no function "+head)
			return
		}
		a, b := strings.Index(body, first), strings.Index(body, second)
		if a >= 0 && b >= 0 && a > b {
			faults = append(faults, fmt.Sprintf("%s holds %s after %s", head, first, second))
		}
	}
	order("pick(id)", "openFold(fold)", "mark(id)")
	order("closeFold(id)", "mark(id)", "state.closed.add(id)")
	order("showLevel(overview)", "mark(fold)", "state.closed =")
	need("pick(id)", "openFold(fold)")
	need("closeFold(id)", "mark(id)")
	need("showLevel(overview)", "mark(fold)")
	allowed := map[string]bool{"showView(view)": true, "showLevel(overview)": true, "closeFold(id)": true, "openFold(id)": true}
	for _, at := range jsWrites.FindAllStringIndex(code, -1) {
		if head := functionAt(code, at[0]); !allowed[head] {
			faults = append(faults, fmt.Sprintf("%q changes state.closed in %q: only showView, showLevel, closeFold and openFold may", code[at[0]:at[1]], head))
		}
	}
	for _, call := range []struct{ name, in string }{{"closeFold(", "drawCloser(box, what)"}, {"drawCloser(", "buildMap(view, plan, pack)"}} {
		for _, at := range regexp.MustCompile(regexp.QuoteMeta(call.name)).FindAllStringIndex(code, -1) {
			if line := code[strings.LastIndex(code[:at[0]], "\n")+1 : at[0]]; strings.HasPrefix(line, "function ") {
				continue
			}
			if head := functionAt(code, at[0]); head != call.in {
				faults = append(faults, fmt.Sprintf("%s is called in %q: only %s may call it", strings.TrimSuffix(call.name, "("), head, call.in))
			}
		}
	}
	return faults
}

// The page never closes a frame that is in a stage (ruling D), and Overview closes what the layout's stages say.
func TestPageClosesNoFrameOfAStage(t *testing.T) {
	for _, f := range foldFaults(string(read(t, "page.js"))) {
		t.Error("page.js: " + f)
	}
	const good = `function drawCloser(box, what) {
  onPress(group, function () { closeFold(box.id); });
}
function buildMap(view, plan, pack) {
  stages.append(drawMark(map, mark, what));
  closers.set(stage.nodes[0], drawCloser(at, what));
  if (!what.closes) return;
  nodes.append(drawCloser(box, what));
}
function fitMap(map) {
  if (map.plan.stages.length > 0) y0 = Math.min(y0, -STAGE_HEAD);
  map.taken.concat(map.marks).forEach(function (r) {});
}
function pick(id) {
  var fold = YggPick.foldOf(found, state.map.plan.stages);
  if (fold) openFold(fold);
  if (mark(id)) reveal();
}
function press(box) {
  openFold(box.id);
  focusBox(stage.nodes[0]);
}
function openFold(id) {
  if (state.closed.delete(id)) redraw(id);
}
function closeFold(id) {
  if (picked) mark(id);
  state.closed.add(id);
}
function showLevel(overview) {
  if (overview && fold) mark(fold);
  state.closed = new Set(overview ? YggPick.folds(state.view, state.map.plan.stages) : []);
}
function showView(view) {
  state.closed = new Set(YggPick.closedIn(view, before, Array.from(state.closed), stagesOf(view), before ? state.map.plan.stages : []));
}
`
	t.Run("accepts a page that closes folds only", func(t *testing.T) { expectFaults(t, foldFaults(good)) })
	for name, c := range map[string]struct{ from, to, want string }{
		"refuses an overview of every frame": {"YggPick.folds(state.view, state.map.plan.stages)", "YggPick.frames(state.view)",
			"page.js asks for YggPick.frames("},
		"refuses an overview with no stages": {"YggPick.folds(state.view, state.map.plan.stages)", "YggPick.folds(state.view)",
			"showLevel(overview) does not hold YggPick.folds(state.view, state.map.plan.stages)"},
		"refuses a start with no stages": {", stagesOf(view), before ? state.map.plan.stages : []", "",
			"showView(view) does not hold YggPick.closedIn("},
		"refuses another place that closes": {"function openFold(id) {", "function press(box) {\n  state.closed.add(box.id);\n}\nfunction openFold(id) {",
			`"state.closed.add(" changes state.closed in "press(box)"`},
		"refuses another caller of the close": {"function openFold(id) {", "function press(box) {\n  closeFold(box.id);\n}\nfunction openFold(id) {",
			`closeFold is called in "press(box)"`},
		"refuses a button that pick.js did not name": {"  if (!what.closes) return;\n", "",
			"buildMap(view, plan, pack) does not hold if (!what.closes) return;"},
		"refuses a stage with no mark":                          {"  stages.append(drawMark(map, mark, what));\n", "", "buildMap(view, plan, pack) does not hold drawMark("},
		"refuses a stage with no closer":                        {"  closers.set(stage.nodes[0], drawCloser(at, what));\n", "", "does not hold closers.set(stage.nodes[0], drawCloser(at, what))"},
		"refuses a press that focuses none":                     {"  focusBox(stage.nodes[0]);\n", "", "press(box) does not hold focusBox(stage.nodes[0])"},
		"refuses marks left out of the view":                    {"map.taken.concat(map.marks)", "map.taken", "fitMap(map) does not hold map.marks"},
		"refuses room for a caption only while a stage is open": {"  if (map.plan.stages.length > 0) y0 = Math.min(y0, -STAGE_HEAD);\n", "", "fitMap(map) does not hold if (map.plan.stages.length > 0)"},
		"refuses a pick that opens no fold":                     {"  if (fold) openFold(fold);\n", "", "pick(id) does not hold openFold(fold)"},
		"refuses a pick that opens late":                        {"  if (fold) openFold(fold);\n  if (mark(id)) reveal();", "  if (mark(id)) reveal();\n  if (fold) openFold(fold);", "pick(id) holds openFold(fold) after mark(id)"},
		"refuses a close that keeps a pick":                     {"  if (picked) mark(id);\n", "", "closeFold(id) does not hold mark(id)"},
		"refuses a close that marks late":                       {"  if (picked) mark(id);\n  state.closed.add(id);", "  state.closed.add(id);\n  if (picked) mark(id);", "closeFold(id) holds mark(id) after state.closed.add(id)"},
		"refuses an overview that keeps a pick":                 {"  if (overview && fold) mark(fold);\n", "", "showLevel(overview) does not hold mark(fold)"},
		"refuses a mark only in a comment":                      {"  if (overview && fold) mark(fold);\n", "  // mark(fold);\n", "showLevel(overview) does not hold mark(fold)"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(good, c.from) {
				t.Fatalf("the script of the test does not hold %q", c.from)
			}
			got := foldFaults(strings.Replace(good, c.from, c.to, 1))
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
}

// stageRuleFaults says where a script other than layout.js could work a stage out (spec criterion 17): the rule reads
// the reruns refs of the gates, names a stage by its gate's id and "#stage", and its name by "-gate". The page and
// pick.js read none of that: they take the stages from the layout's result, and pick.js reads no ref of the view.
func stageRuleFaults(page, pick string) []string {
	var faults []string
	for name, js := range map[string]string{"page.js": page, "pick.js": pick} {
		code := jsLineComment.ReplaceAllString(js, "")
		for _, word := range []string{"#stage", "-gate", ".refs"} {
			if strings.Contains(code, word) {
				faults = append(faults, fmt.Sprintf("%s holds %q: the stages are the layout's to work out", name, word))
			}
		}
	}
	code := jsLineComment.ReplaceAllString(page, "")
	if strings.Contains(code, "reruns") {
		faults = append(faults, `page.js holds "reruns": the stages are the layout's to work out`)
	}
	for _, want := range []string{"YggLayout.layout(view).stages", "plan.stages"} {
		if !strings.Contains(code, want) {
			faults = append(faults, "page.js does not read "+want+": the page takes the stages from the layout's result")
		}
	}
	return faults
}

// The rule of a stage is in layout.js once (spec criterion 17): the page and pick.js take the stages from the result.
func TestPageTakesStagesFromTheLayout(t *testing.T) {
	page, pick := string(read(t, "page.js")), string(read(t, "pick.js"))
	for _, f := range stageRuleFaults(page, pick) {
		t.Error(f)
	}
	if layout := string(read(t, "layout.js")); !strings.Contains(layout, `"#stage"`) || !strings.Contains(layout, `"-gate"`) {
		t.Error(`layout.js does not hold "#stage" and "-gate": the check had nothing to hold`)
	}
	const goodPage = "var plan = YggLayout.layout(view, Array.from(state.closed));\nplan.stages.forEach(drawStage);\nvar first = YggLayout.layout(view).stages;\n"
	const goodPick = "function foldOf(found, stages) {\n  return stages.find(function (s) { return s.nodes.includes(found.key); });\n}\n"
	t.Run("accepts stages taken from the layout", func(t *testing.T) { expectFaults(t, stageRuleFaults(goodPage, goodPick)) })
	for name, c := range map[string]struct{ page, pick, want string }{
		"refuses a page that names a stage":     {goodPage + "var id = gate.id + '#stage';\n", goodPick, `page.js holds "#stage"`},
		"refuses a page that reads the reruns":  {goodPage + "if (ref.kind === 'reruns') stage = ref.to;\n", goodPick, `page.js holds "reruns"`},
		"refuses a pick that names a stage":     {goodPage, goodPick + "var name = id.replace(/-gate$/, '');\n", `pick.js holds "-gate"`},
		"refuses a pick that reads the refs":    {goodPage, goodPick + "var refs = view.refs;\n", `pick.js holds ".refs"`},
		"refuses a page with stages of its own": {strings.Replace(goodPage, "plan.stages", "own.stages", 1), goodPick, "page.js does not read plan.stages"},
	} {
		t.Run(name, func(t *testing.T) {
			got := stageRuleFaults(c.page, c.pick)
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
}

// ---- The run mode (watch spec §3.9 and §3.10)

// needIn gives a fault for each text of wants that the function head of a script does not hold, or one when the
// script has no such function.
func needIn(code, head string, wants ...string) []string {
	body, ok := jsFunc(code, head)
	if !ok {
		return []string{"no function " + head}
	}
	var faults []string
	for _, want := range wants {
		if !strings.Contains(body, want) {
			faults = append(faults, fmt.Sprintf("%s does not hold %s", head, want))
		}
	}
	return faults
}

// callsOnlyIn gives a fault for each call of name in a script that is not in one of the functions in: name is the
// start of a call, such as "askRun(". The function that defines it is no call.
func callsOnlyIn(code, name string, in ...string) []string {
	var faults []string
	for _, at := range regexp.MustCompile(regexp.QuoteMeta(name)).FindAllStringIndex(code, -1) {
		if line := code[strings.LastIndex(code[:at[0]], "\n")+1 : at[0]]; strings.Contains(line, "function ") {
			continue
		}
		if head := functionAt(code, at[0]); !slices.Contains(in, head) {
			faults = append(faults, fmt.Sprintf("%s is in %q: only %s may hold it", name, head, strings.Join(in, " and ")))
		}
	}
	return faults
}

// The ways a script writes the view or the pace of a run.
var (
	jsRunView = regexp.MustCompile(`\brun\.view\s*=[^=]`)
	jsRunPace = regexp.MustCompile(`\.pace\s*=[^=]`)
)

// refreshFaults says where the asking for a run's view could stop when it should go on, or go on when it should stop
// (watch spec §3.9, review focus 5: a tab left open overnight). refresh() is the one function that asks for a run's
// view (askRun) and the one that asks again (setTimeout(refresh); nothing asks with setInterval. It takes the view and
// the pace from an answer of 200 only, in the one block that reads it, and nowhere else does the script write a run's
// view or a pace: so an answer that fails keeps the last view and the pace. After the answer it returns only when the
// run was left; it shows what it has, the error with it, and asks again only while the pace is more than 0, which
// YggWatch.every gives for a run that ended. The pace before a first view is FIRST_PACE, so a first answer that fails
// is asked again too. One chain of requests runs at a time: only openRun calls refresh(), and it stops the run before
// (endRun) before it opens one; a pack that opens leaves the run mode (quitRun). The next request is set before the
// answer is drawn, and a fault in the drawing is caught and shown, so it stops no asking.
func refreshFaults(js string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	faults = append(faults, callsOnlyIn(code, "askRun(", "refresh()")...)
	faults = append(faults, callsOnlyIn(code, "setTimeout(refresh", "refresh()")...)
	if strings.Contains(code, "setInterval(refresh") {
		faults = append(faults, "setInterval(refresh asks at a pace of its own: refresh asks again at the pace of the view")
	}
	body, ok := jsFunc(code, "refresh()")
	if !ok {
		return append(faults, "no function refresh()")
	}
	const ok200 = "if (got.status === 200) {"
	_, rest, found := strings.Cut(body, ok200)
	block, _, _ := strings.Cut(rest, "}")
	if !found {
		faults = append(faults, "refresh() does not read the answer in "+ok200)
	}
	for _, set := range []string{"run.view = got.doc;", "run.pace = YggWatch.every(got.doc, run.moved, Date.now());"} {
		if found && !strings.Contains(block, set) {
			faults = append(faults, fmt.Sprintf("refresh() does not hold %s in %s", set, ok200))
		}
	}
	for what, re := range map[string]*regexp.Regexp{"a run's view": jsRunView, "a pace": jsRunPace} {
		if n := len(re.FindAllString(code, -1)); n != 1 {
			faults = append(faults, fmt.Sprintf("page.js writes %s %d times, want once, in refresh() for an answer of 200: an answer that fails keeps the last view and the pace", what, n))
		}
	}
	if _, after, ok := strings.Cut(body, "await askRun("); !ok || strings.Count(after, "return") != 1 || !strings.Contains(after, "if (state.run !== run) return;") {
		faults = append(faults, "refresh() returns after the answer when the run was not left: an answer that fails would stop the asking")
	}
	faults = append(faults, needIn(code, "refresh()", "run.error = got.status === 200 ? '' : got.error;", "showRun(run);",
		"if (run.pace > 0) run.timer = setTimeout(refresh, run.pace);")...)
	faults = append(faults, needIn(code, "openRun(id)", "pace: FIRST_PACE", "refresh();", "endRun();")...)
	// askNow asks at once when the person comes back, and only when no answer is on its way: it stops the timer first.
	faults = append(faults, callsOnlyIn(code, "refresh()", "openRun(id)", "askNow()")...)
	faults = append(faults, needIn(code, "askNow()", "if (!run || run.asking || run.pace === 0) return;", "clearTimeout(run.timer);")...)
	faults = append(faults, needIn(code, "refresh()", "run.asking = true;", "run.asking = false;")...)
	if body, ok := jsFunc(code, "openRun(id)"); ok {
		if ends, opens := strings.Index(body, "endRun();"), strings.Index(body, "state.run = {"); ends >= 0 && (opens < 0 || ends > opens) {
			faults = append(faults, "openRun(id) opens the run before it stops the one before (endRun();): two chains of requests would run")
		}
	}
	faults = append(faults, needIn(code, "openPack(name)", "quitRun();")...)
	asks, shows := strings.Index(body, "run.timer = setTimeout(refresh"), strings.Index(body, "showRun(run);")
	if asks >= 0 && shows >= 0 && asks > shows {
		faults = append(faults, "refresh() sets the next request after it draws the answer: a fault in the drawing would stop the asking")
	}
	if !regexp.MustCompile(`try \{\s*showRun\(run\);\s*\} catch \(e\) \{\s*note\(byId\('run-problem'\), NOT_EXPECTED \+ e\);`).MatchString(body) {
		faults = append(faults, "refresh() does not catch a fault of showRun(run) and show it in #run-problem with NOT_EXPECTED, as showAnswer does")
	}
	if !strings.Contains(code, "var FIRST_PACE = 15000;") {
		faults = append(faults, "page.js has no var FIRST_PACE = 15000;")
	}
	faults = append(faults, needIn(code, "endRun()", "clearTimeout(state.run.timer);")...)
	return faults
}

// tickFaults says where a time that still runs could stand still between two answers (watch spec §3.9): start() shows
// the top line again every TICK, which is a second, through tick(), which gives it the page's clock; showTop reads
// the top line from YggWatch.top at the time it is given, and is the one function that does. Every call of showTop is
// given the page's clock.
func tickFaults(js string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	if !strings.Contains(code, "var TICK = 1000;") {
		faults = append(faults, "page.js has no var TICK = 1000;")
	}
	faults = append(faults, needIn(code, "start()", "setInterval(tick, TICK);")...)
	faults = append(faults, needIn(code, "tick()", "showTop(Date.now())", "var room = roomOfTop();", "if (roomOfTop() !== room) fitAgain();")...)
	// with Fit on, a top line or a notice that changed height fits the map again, as a panel that opens does
	faults = append(faults, needIn(code, "refresh()", "var room = roomOfTop();", "if (roomOfTop() !== room) fitAgain();")...)
	faults = append(faults, needIn(code, "roomOfTop()", "byId('run-top').offsetHeight", "byId('run-notice').offsetHeight")...)
	faults = append(faults, needIn(code, "showTop(now)", "YggWatch.top(run.view, run.plan, now)")...)
	faults = append(faults, callsOnlyIn(code, "YggWatch.top(", "showTop(now)")...)
	for _, at := range regexp.MustCompile(`showTop\(`).FindAllStringIndex(code, -1) {
		if line := code[strings.LastIndex(code[:at[0]], "\n")+1 : at[0]]; strings.Contains(line, "function ") {
			continue
		}
		if !strings.HasPrefix(code[at[0]:], "showTop(Date.now())") {
			faults = append(faults, fmt.Sprintf("showTop is given %.30q, not the page's clock Date.now()", code[at[0]:]))
		}
	}
	return faults
}

// runListFaults says where the list of runs could leave the order of the list, hide an entry's error, open no run,
// or leave no way out of the run mode (watch spec §3.10, §3.9). showRuns writes the entries as the list gives them and
// sorts nothing, and keeps the list there is when an answer fails; an entry shows its error; a pick opens the run;
// #run-leave leaves the run mode; an address with #run=<id> opens that run, at the start and when it changes; and the
// list is asked again every RUNS_PACE, 15 s, while it is shown.
func runListFaults(js, html string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	faults = append(faults, needIn(code, "showRuns(got)", "got.doc.runs.forEach(function (entry) { list.append(runItem(entry)); });")...)
	for _, head := range []string{"showRuns(got)", "runItem(entry)"} {
		if body, ok := jsFunc(code, head); ok && regexp.MustCompile(`\.(sort|reverse|toSorted|toReversed)\(`).MatchString(body) {
			faults = append(faults, head+" sorts the runs: the page keeps the order of the list")
		}
	}
	if body, ok := jsFunc(code, "showRuns(got)"); ok {
		failed, cleared := strings.Index(body, "if (got.status !== 200) {"), strings.Index(body, "list.replaceChildren()")
		if failed < 0 || cleared < 0 || cleared < failed || !strings.Contains(body[failed:cleared], "return;") {
			faults = append(faults, "showRuns(got) clears the list before it returns on an answer that failed: the last list stays")
		}
	}
	faults = append(faults, needIn(code, "runItem(entry)", "if (entry.error) button.append(make('span', 'problem', '✗ ' + entry.error));",
		"button.addEventListener('click', function () { openRun(entry.id); });")...)
	faults = append(faults, needIn(code, "listen()", "byId('run-leave').addEventListener('click', leaveRun);", "window.addEventListener('hashchange', followHash);")...)
	faults = append(faults, needIn(code, "start()", "hashRun()", "if (named) openRun(named);", "setTimeout(runsTick, RUNS_PACE);")...)
	faults = append(faults, needIn(code, "followHash()", "openRun(id)", "leaveRun()")...)
	faults = append(faults, needIn(code, "runsTick()", "!byId('packs').hidden", "await listRuns()", "setTimeout(runsTick, RUNS_PACE);")...)
	if strings.Contains(code, "setInterval(runsTick") {
		faults = append(faults, "setInterval(runsTick asks again before the answer came: one list is asked for at a time")
	}
	faults = append(faults, needIn(code, "listen()", "if (!byId('packs').hidden && state.runs) listRuns();")...)
	faults = append(faults, needIn(code, "leaveRun()", "showPanel(byId('packs'), byId('packs-toggle'), true);")...)
	// a run left with no pack before it, and a page whose list holds runs, says a pack or a run is picked from the list
	faults = append(faults, needIn(code, "showNoPack()", "state.runs ? 'No pack or run is open. Pick one from the list.'")...)
	// a server started again has a new key: an answer of 404 with no document says so, and where the page is now
	faults = append(faults, needIn(code, "answer(asked, asText)", "res.status === 404", "Open the new address the command printed.")...)
	if !strings.Contains(code, "var RUNS_PACE = 15000;") {
		faults = append(faults, "page.js has no var RUNS_PACE = 15000;")
	}
	if !regexp.MustCompile(`<button type="button" id="run-leave">[^<]+</button>`).MatchString(html) {
		faults = append(faults, `page.html has no <button type="button" id="run-leave"> with words`)
	}
	return faults
}

// runMapFaults says where the run mode could draw a map that is not of the run's pack, show the realm preview, or say
// nothing of a pack that changed or that gives no map (watch spec §3.10). In the run mode askView asks api/view?run=
// with no realm, and the map is drawn by showView as a pack's; showRunMode hides the four parts of the realm preview;
// a pack that is missing or refused is asked for no map, and the page says why there is none; showPackNotice says
// that a pack changed, and gives the reader's words.
func runMapFaults(js, html string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	faults = append(faults, needIn(code, "askView(pack, realm)", "{ run: pack.slice(RUN.length) }", "if (realm && !run)")...)
	faults = append(faults, needIn(code, "openRun(id)", "state.pack = RUN + id;", "showRunMode(true);")...)
	faults = append(faults, needIn(code, "quitRun()", "showRunMode(false);")...)
	faults = append(faults, needIn(code, "showRunMode(on)", "byId('realm-label').hidden = on;", "byId('realm').hidden = on;",
		"byId('realm-help').hidden = on;", "byId('realm-notice').hidden = on;", "byId('run-top').hidden = !on;")...)
	faults = append(faults, needIn(code, "showRun(run)", "if (run.view.pack.state === 'missing' || run.view.pack.state === 'refused') showNoRunMap(run.view.pack);",
		"else loadRunMap(run);", "showPackNotice(run.view.pack);")...)
	faults = append(faults, needIn(code, "loadRunMap(run)", "await load();", "layoutOf(state.view)")...)
	// the map is asked for again when the state of the run's pack changes, so that the notice says what the map shows
	faults = append(faults, needIn(code, "showRun(run)", "if (run.mapAsked && run.packState === run.view.pack.state) return;", "run.packState = run.view.pack.state;")...)
	faults = append(faults, needIn(code, "showNoRunMap(pack)", "noMap(")...)
	faults = append(faults, needIn(code, "showPackNotice(pack)", "pack.state === 'changed'", "pack.error", "if (area.textContent === words) return;")...)
	// a run that could not be opened says so, in the server's words, and the map does not stay on loading
	faults = append(faults, needIn(code, "showRun(run)", "'The page could not open this run. ' + sentence(run.error)", "noMap('There is no map: the page could not open this run.")...)
	// the page's own name of a run is never shown
	faults = append(faults, needIn(code, "showError(text)", "byId('pack-name').textContent = named ? nameOf(state.pack) : ''", "'No view of ' + nameOf(state.pack)")...)
	faults = append(faults, needIn(code, "showView(view)", "nameOf(state.pack)")...)
	faults = append(faults, needIn(code, "buildMap(view, plan, pack)", "nameOf(pack)")...)
	if !regexp.MustCompile(`<div id="run-notice" role="status"`).MatchString(html) {
		faults = append(faults, `page.html has no <div id="run-notice" role="status">: the notice of the run's pack is said when it changes`)
	}
	return faults
}

// The run mode keeps its rules (watch spec §3.9 and §3.10): what the page source holds and no test of Node can drive,
// the list of runs, the map of the run's pack, and the count of a time between two answers.
func TestPageWatchesARun(t *testing.T) {
	js, html := string(read(t, "page.js")), pageHTML(t)
	for _, f := range runListFaults(js, html) {
		t.Error("the list of runs: " + f)
	}
	for _, f := range runMapFaults(js, html) {
		t.Error("the map of a run: " + f)
	}
	for _, f := range tickFaults(js) {
		t.Error("the count of a time: " + f)
	}
	for name, c := range map[string]struct {
		from, to string
		faults   func(js, html string) []string
		want     string
	}{
		"refuses a list sorted by the page": {"got.doc.runs.forEach(", "got.doc.runs.sort(byTime).forEach(", runListFaults, "showRuns(got) sorts the runs"},
		"refuses a list cleared by an answer that failed": {"  if (got.status !== 200) {\n    note(byId('runs-error')", "  list.replaceChildren();\n  if (got.status !== 200) {\n    note(byId('runs-error')", runListFaults,
			"showRuns(got) clears the list before it returns"},
		"refuses an entry that hides its error": {"if (entry.error) button.append(make('span', 'problem', '✗ ' + entry.error));", "", runListFaults,
			"runItem(entry) does not hold if (entry.error)"},
		"refuses an address that opens no run":    {"if (named) openRun(named);", "", runListFaults, "start() does not hold if (named) openRun(named);"},
		"refuses a list asked again while hidden": {"!byId('packs').hidden", "true", runListFaults, "runsTick() does not hold !byId('packs').hidden"},
		"refuses a realm preview shown in a run":  {"byId('realm').hidden = on;", "", runMapFaults, "showRunMode(on) does not hold byId('realm').hidden = on;"},
		"refuses a map asked of a pack that is gone": {"if (run.view.pack.state === 'missing' || run.view.pack.state === 'refused') showNoRunMap(run.view.pack);\n  else loadRunMap(run);",
			"loadRunMap(run);", runMapFaults, "showRun(run) does not hold if (run.view.pack.state === 'missing'"},
		"refuses a changed pack said nowhere": {"pack.state === 'changed'", "false", runMapFaults, "showPackNotice(pack) does not hold pack.state === 'changed'"},
		"refuses a top line at the time of the answer": {"function tick() {\n  var room = roomOfTop();\n  showTop(Date.now());", "function tick() {\n  var room = roomOfTop();\n  showTop(state.run.view.run.updated);",
			func(js, _ string) []string { return tickFaults(js) }, "tick() does not hold showTop(Date.now())"},
		"refuses a list asked again before its answer": {"  setTimeout(runsTick, RUNS_PACE);\n}", "  setInterval(runsTick, RUNS_PACE);\n}", runListFaults,
			"setInterval(runsTick"},
		"refuses a list that opens stale":                     {"if (!byId('packs').hidden && state.runs) listRuns();", "", runListFaults, "listen() does not hold if (!byId('packs').hidden"},
		"refuses a run left to a closed list":                 {"  showPanel(byId('packs'), byId('packs-toggle'), true);", "", runListFaults, "leaveRun() does not hold showPanel("},
		"refuses a notice said again with the same words":     {"  if (area.textContent === words) return;", "", runMapFaults, "showPackNotice(pack) does not hold if (area.textContent === words) return;"},
		"refuses a run that could not be opened left loading": {"    noMap('There is no map: the page could not open this run.", "    noMap('There is no map yet.", runMapFaults, "showRun(run) does not hold noMap("},
		"refuses the page's own name of a run shown":          {"'No view of ' + nameOf(state.pack)", "'No view of ' + state.pack", runMapFaults, "showError(text) does not hold 'No view of ' + nameOf(state.pack)"},
		"refuses a top line that grows and fits nothing": {"  if (roomOfTop() !== room) fitAgain(); // a line", "  // a line", func(js, _ string) []string { return tickFaults(js) },
			"tick() does not hold if (roomOfTop() !== room) fitAgain();"},
		"refuses a top line that never ticks": {"setInterval(tick, TICK);", "", func(js, _ string) []string { return tickFaults(js) }, "start() does not hold setInterval(tick, TICK);"},
		"refuses a map asked for once whatever its pack does": {"if (run.mapAsked && run.packState === run.view.pack.state) return;", "if (run.mapAsked) return;", runMapFaults,
			"showRun(run) does not hold if (run.mapAsked && run.packState"},
		"refuses a list of packs named where runs are listed too": {"state.runs ? 'No pack or run is open. Pick one from the list.'", "'No pack is open. Pick one from the list of packs.'",
			runListFaults, "showNoPack() does not hold state.runs ?"},
		"refuses a 404 of a server started again said as any 404": {"Open the new address the command printed.", "", runListFaults, "answer(asked, asText) does not hold Open the new address"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(js, c.from) {
				t.Fatalf("page.js does not hold %q", c.from)
			}
			got := c.faults(strings.Replace(js, c.from, c.to, 1), html)
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
}

// ---- The run on the map (watch spec §3.10)

// jsGlyph is an entry of the page's GLYPHS: a state and the path of its glyph.
var jsGlyph = regexp.MustCompile(`(?m)^  ([a-z]+): '([^']+)',?$`)

// markFaults says where the run on the map could show a mark that is not of the run's last view at the page's clock,
// stand still, show a state by colour alone, or move a box (watch spec §3.10), which no test of Node can drive. The
// page asks YggWatch.marks in one place, runMarks, for the layout the map is drawn with, the open run's last view and
// its picked task; buildMap asks it for the map of the open run's pack only, and showMarks for the map on screen. Every
// call is given the page's clock: tick writes the marks again each second, showRun after each answer, and pickTask
// when a task is picked, which openRun starts with none. Each of the eight states of the contract has a glyph of its
// own, and writeMark writes its class, its glyph, its words and the name of its box's button. Nothing that draws a
// mark lays the map out: YggLayout.layout is called where it was, and a mark has places in each kind of box.
func markFaults(js string, states []string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	faults = append(faults, needIn(code, "runMarks(plan, now)", "YggWatch.marks(state.run.view, plan, state.run.task, now, state.run.plan)")...)
	faults = append(faults, callsOnlyIn(code, "YggWatch.marks(", "runMarks(plan, now)")...)
	faults = append(faults, needIn(code, "buildMap(view, plan, pack)", "if (state.run && pack === RUN + state.run.id) map.run = runMarks(plan, Date.now());")...)
	faults = append(faults, needIn(code, "showMarks(now, again)", "var marks = runMarks(map.plan, now);", "if (!map || !map.run) return;",
		"writeMark(slot, marks.get(slot.id), true)", "if (again && cut) refit();")...)
	for _, at := range regexp.MustCompile(`runMarks\(`).FindAllStringIndex(code, -1) {
		if line := code[strings.LastIndex(code[:at[0]], "\n")+1 : at[0]]; strings.Contains(line, "function ") {
			continue
		}
		if head := functionAt(code, at[0]); head != "buildMap(view, plan, pack)" && head != "showMarks(now, again)" {
			faults = append(faults, fmt.Sprintf("runMarks( is in %q: only buildMap and showMarks ask for the marks", head))
		}
	}
	for _, at := range regexp.MustCompile(`showMarks\(`).FindAllStringIndex(code, -1) {
		if line := code[strings.LastIndex(code[:at[0]], "\n")+1 : at[0]]; strings.Contains(line, "function ") {
			continue
		}
		if !strings.HasPrefix(code[at[0]:], "showMarks(Date.now(), ") {
			faults = append(faults, fmt.Sprintf("showMarks is given %.30q, not the page's clock Date.now()", code[at[0]:]))
		}
	}
	faults = append(faults, needIn(code, "tick()", "showMarks(Date.now(), false);")...)
	faults = append(faults, needIn(code, "showRun(run)", "showMarks(Date.now(), true);")...)
	faults = append(faults, needIn(code, "pickTask(slug)", "state.run.task = slug;", "showMarks(Date.now(), true);")...)
	faults = append(faults, needIn(code, "openRun(id)", "task: ''")...)
	faults = append(faults, needIn(code, "writeMark(slot, mark, measured)", "'run-mark state-' + s", "GLYPHS[s]", "YggWatch.markText(mark, 0)",
		"slot.button.setAttribute('aria-label', says);", "var level = fitMark(slot, mark);")...)
	// the words of a mark lose the wait, then the time, then the other words, never the state or the rejections (ruling 11)
	faults = append(faults, needIn(code, "fitMark(slot, mark)", "var head = Array.from(YggWatch.markText(mark, 3)).length;",
		"[0, 1, 2].map(function (drop) { return YggWatch.markText(mark, drop); }), room, head);", "[YggWatch.markText(mark, 2)], room, head)")...)
	faults = append(faults, needIn(code, "cutLine(made, room, least)", "} while (keep > min && made.width > room);")...)
	faults = append(faults, needIn(code, "fitMap(map)", "if (!slot.label) fitMark(slot, map.run.get(slot.id));")...)
	faults = append(faults, needIn(code, "placeLabels(map)", "while (spot.cost >= HIT && label.shorter && label.shorter()) spot = bestSpot(map, label);")...)
	// a gate's mark stays inside its open stage, and an open stage's mark is said by the button that closes it
	faults = append(faults, needIn(code, "gateMark(map, group, box, id)", "inside: inside")...)
	faults = append(faults, needIn(code, "bestSpot(map, label)", "(label.inside && !within(r, label.inside) ? HIT : 0)")...)
	faults = append(faults, needIn(code, "buildMap(view, plan, pack)", "drawMark(map, at, what, closers.get(stage.nodes[0]))")...)
	// a mark in every kind of box
	faults = append(faults, needIn(code, "drawPlain(map, group, box, what)", "markSlot(")...)
	faults = append(faults, needIn(code, "drawClosed(map, group, box, what)", "markSlot(")...)
	faults = append(faults, needIn(code, "drawGate(map, group, box, what)", "gateMark(map, group, box, label)")...)
	faults = append(faults, needIn(code, "drawNode(map, box, what)", "frameMark(map, group, box, what)")...)
	faults = append(faults, needIn(code, "drawMark(map, mark, what, button)", "mark.w - 2 * FRAME_PAD - start, button)")...)
	// a mark moves no box: the map is laid out where it was, and nowhere else
	for _, at := range regexp.MustCompile(`YggLayout\.layout\(`).FindAllStringIndex(code, -1) {
		if head := functionAt(code, at[0]); !slices.Contains([]string{"drawMap(view, pack)", "stagesOf(view)", "layoutOf(view)"}, head) {
			faults = append(faults, fmt.Sprintf("YggLayout.layout( is in %q: a mark moves no box, and the map is laid out only where it was", head))
		}
	}
	// a glyph of its own for each state
	_, rest, ok := strings.Cut(code, "\nvar GLYPHS = {\n")
	body, _, closed := strings.Cut(rest, "\n};")
	if !ok || !closed {
		return append(faults, "page.js has no var GLYPHS = { … };")
	}
	glyphs := map[string]string{}
	paths := map[string]string{}
	for _, m := range jsGlyph.FindAllStringSubmatch(body, -1) {
		if was, ok := paths[m[2]]; ok {
			faults = append(faults, fmt.Sprintf("the glyphs of %s and %s are one shape: a state is told by its glyph, not by its colour alone", was, m[1]))
		}
		glyphs[m[1]], paths[m[2]] = m[2], m[1]
	}
	for _, s := range states {
		if glyphs[s] == "" {
			faults = append(faults, "GLYPHS has no glyph for the state "+s)
		}
	}
	for s := range glyphs {
		if !slices.Contains(states, s) {
			faults = append(faults, "GLYPHS has a glyph for "+s+", which is no state of a node")
		}
	}
	return faults
}

// The run on the map keeps its rules (watch spec §3.10): what the page source holds and no test of Node can drive,
// with a breaking edit each case refuses. testdata/watch/run.js holds the marks themselves (TestMarksOfEachFixtureRun).
func TestPageDrawsTheRunOnTheMap(t *testing.T) {
	js, states := string(read(t, "page.js")), nodeStates(t)
	for _, f := range markFaults(js, states) {
		t.Error("page.js: " + f)
	}
	for name, c := range map[string]struct{ from, to, want string }{
		"refuses marks that stand still between two answers": {"  showMarks(Date.now(), false);\n", "\n", "tick() does not hold showMarks(Date.now(), false);"},
		"refuses a tick that is only in a comment": {"  showMarks(Date.now(), false);\n", "  // showMarks(Date.now(), false);\n",
			"tick() does not hold showMarks(Date.now(), false);"},
		"refuses marks of an answer not drawn":    {"  showMarks(Date.now(), true);\n  showPackNotice", "  showPackNotice", "showRun(run) does not hold showMarks(Date.now(), true);"},
		"refuses marks at the time of the answer": {"  showMarks(Date.now(), false);", "  showMarks(state.run.view.run.updated, false);", "showMarks is given"},
		"refuses marks of the run on a pack's map": {"if (state.run && pack === RUN + state.run.id) map.run", "if (state.run) map.run",
			"buildMap(view, plan, pack) does not hold if (state.run && pack === RUN + state.run.id)"},
		"refuses marks without the picked task": {"YggWatch.marks(state.run.view, plan, state.run.task, now, state.run.plan)", "YggWatch.marks(state.run.view, plan, '', now, state.run.plan)",
			"runMarks(plan, now) does not hold YggWatch.marks(state.run.view, plan, state.run.task, now, state.run.plan)"},
		"refuses marks with no kinds of the open map": {"YggWatch.marks(state.run.view, plan, state.run.task, now, state.run.plan)", "YggWatch.marks(state.run.view, plan, state.run.task, now)",
			"runMarks(plan, now) does not hold YggWatch.marks(state.run.view, plan, state.run.task, now, state.run.plan)"},
		"refuses a mark cut through its rejections": {"YggWatch.markText(mark, drop); }), room, head);", "YggWatch.markText(mark, drop); }), room, 0);",
			"fitMark(slot, mark) does not hold [0, 1, 2].map"},
		"refuses a closed box cut through its rejections": {"[YggWatch.markText(mark, 2)], room, head)", "[YggWatch.markText(mark, 2)], room, 0)",
			"fitMark(slot, mark) does not hold [YggWatch.markText(mark, 2)], room, head)"},
		"refuses a cut past the letters it keeps": {"} while (keep > min && made.width > room);", "} while (keep > 0 && made.width > room);",
			"cutLine(made, room, least) does not hold"},
		"refuses a mark that only a comment fits": {"    if (!slot.label) fitMark(slot, map.run.get(slot.id));", "    // if (!slot.label) fitMark(slot, map.run.get(slot.id));",
			"fitMap(map) does not hold if (!slot.label) fitMark"},
		"refuses a gate's mark that is never made shorter": {"    while (spot.cost >= HIT && label.shorter && label.shorter()) spot = bestSpot(map, label);\n", "",
			"placeLabels(map) does not hold while (spot.cost >= HIT"},
		"refuses a gate's mark out of its stage": {" + (label.inside && !within(r, label.inside) ? HIT : 0)", "", "bestSpot(map, label) does not hold"},
		"refuses an open stage whose mark no button says": {"drawMark(map, at, what, closers.get(stage.nodes[0]))", "drawMark(map, at, what, null)",
			"buildMap(view, plan, pack) does not hold drawMark(map, at, what, closers.get(stage.nodes[0]))"},
		"refuses a second place that asks for the marks": {"function pickTask(slug) {", "function peek() {\n  return YggWatch.marks(state.run.view, state.run.plan, '', Date.now());\n}\nfunction pickTask(slug) {",
			`YggWatch.marks( is in "peek()"`},
		"refuses a task picked and not shown":                    {"  state.run.task = slug;\n  showMarks(Date.now(), true);", "  state.run.task = slug;", "pickTask(slug) does not hold showMarks(Date.now(), true);"},
		"refuses a run that opens on the task of the run before": {", from: from, task: '' }", ", from: from }", "openRun(id) does not hold task: ''"},
		"refuses a plain box with no mark":                       {"    markSlot(map, group, box.id, box.x + INSET, box.y + 37, room, group);\n", "", "drawPlain(map, group, box, what) does not hold markSlot("},
		"refuses a gate with no mark":                            {"  if (map.run) gateMark(map, group, box, label);\n", "", "drawGate(map, group, box, what) does not hold gateMark(map, group, box, label)"},
		"refuses a mark that lays the map out again": {"function pickTask(slug) {\n  if (!state.run) return;", "function pickTask(slug) {\n  if (!state.run) return;\n  state.map.plan = YggLayout.layout(state.view, []);",
			`YggLayout.layout( is in "pickTask(slug)"`},
		"refuses a state told by its colour alone": {"  failed: 'M3,3 L9,9 M9,3 L3,9',", "  failed: 'M3.5,2 L10,6 L3.5,10 Z',", "the glyphs of running and failed are one shape"},
		"refuses a state with no glyph":            {"  paused: 'M4,2.5 V9.5 M8,2.5 V9.5',\n", "", "GLYPHS has no glyph for the state paused"},
		"refuses a button that does not say its mark": {"    slot.button.setAttribute('aria-label', says);\n", "",
			"writeMark(slot, mark, measured) does not hold slot.button.setAttribute('aria-label', says);"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(js, c.from) {
				t.Fatalf("page.js does not hold %q", c.from)
			}
			got := markFaults(strings.Replace(js, c.from, c.to, 1), states)
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
}

// ---- The tables of a run, its waiting gate and the notice of its ledger (watch spec §3.10)

// tableFaults says where the tables of a run could show what is not the run's last view at the page's clock, stand
// still, write a text of the run as anything but text, or be out of reach of the keys, and where the gate that waits
// or the lines of the ledger that do not parse could be said nowhere (watch spec §3.10, review focus 3), which
// no test of Node can drive. The page asks YggWatch.rows in one place, runRows, for the open run's last view and its
// picked task. fillTable writes every value with textContent and makes every table take the focus; a row of the tasks
// table holds a button that picks the task. The tables are written after each answer, once a second, when a task is
// picked and when a node is, at the page's clock. showGate writes the gate's text a line for each of its lines, each
// as text (lineList), under the name of its file, and its error in its place; showRun says the ledger's notice. The
// run's text in the side panel opens with the run.
func tableFaults(js, html string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	faults = append(faults, needIn(code, "runRows(what, now, id)", "YggWatch.rows(state.run.view, what, now, id, state.run.task)")...)
	faults = append(faults, callsOnlyIn(code, "YggWatch.rows(", "runRows(what, now, id)")...)
	faults = append(faults, needIn(code, "fillTable(place, name, rows, empty, picks)", "if (at.textContent !== c.value) at.textContent = c.value;", "table.tabIndex = 0;")...)
	faults = append(faults, needIn(code, "tableRow(n, picks)", "button.addEventListener('click', function () { pickTask(")...)
	faults = append(faults, needIn(code, "markTask(button, slug)", "button.setAttribute('aria-pressed', state.run.task === slug ? 'true' : 'false');")...)
	faults = append(faults, needIn(code, "showTables(now)", "runRows('sessions', now, '')", "runRows('tasks', now, '')", "runRows('unplaced', now, '')",
		"showItems(now);", "showPicked(now);")...)
	faults = append(faults, needIn(code, "showItems(now)", "runRows('items', now, n.id)")...)
	faults = append(faults, needIn(code, "showPicked(now)", "runRows('runs', now, run.picked.id)", "YggWatch.noRuns(run.view, run.picked.id, run.task)")...)
	faults = append(faults, needIn(code, "tick()", "showTables(Date.now());")...)
	faults = append(faults, needIn(code, "showRun(run)", "showTables(Date.now());", "showGate(run.view.waiting);",
		"note(byId('run-ledger'), YggWatch.ledgerWords(run.view));")...)
	faults = append(faults, needIn(code, "pickTask(slug)", "showTables(Date.now());")...)
	faults = append(faults, needIn(code, "showFields(found)", "showPicked(Date.now());")...)
	// every call is given the page's clock, but showTables', which passes on its own
	for _, name := range []string{"showTables(", "showPicked("} {
		for _, at := range regexp.MustCompile(regexp.QuoteMeta(name)).FindAllStringIndex(code, -1) {
			if line := code[strings.LastIndex(code[:at[0]], "\n")+1 : at[0]]; strings.Contains(line, "function ") {
				continue
			}
			if name == "showPicked(" && strings.HasPrefix(code[at[0]:], "showPicked(now);") && functionAt(code, at[0]) == "showTables(now)" {
				continue
			}
			if !strings.HasPrefix(code[at[0]:], name+"Date.now())") {
				faults = append(faults, fmt.Sprintf("%s is given %.30q, not the page's clock Date.now()", name, code[at[0]:]))
			}
		}
	}
	faults = append(faults, needIn(code, "showGate(waiting)", "byId('gate-lines').replaceChildren(lineList(waiting.text || ''));",
		"byId('gate-file').textContent = waiting.file;", "note(place, waiting.error ? 'There is no text to show. ' + sentence(waiting.error)")...)
	faults = append(faults, needIn(code, "lineList(text)", "make('span', 'src', source)")...)
	faults = append(faults, needIn(code, "openRun(id)", "chooseText('run-text');")...)
	for _, want := range []string{`<p id="run-ledger" hidden></p>`, `<section id="unplaced"`, `id="gate-lines"`, `<button type="button" id="show-run"`} {
		if !strings.Contains(html, want) {
			faults = append(faults, "page.html has no "+want)
		}
	}
	return faults
}

// A value of a table of the run that is long and has no space, a path or a slug, wraps where it must, so the panel
// does not scroll sideways: overflow-wrap: anywhere, which an auto-layout table counts in its narrowest width, where
// break-word is not.
func TestRunTablesWrapLongValues(t *testing.T) {
	wraps := func(rules []cssRule) bool {
		for _, r := range rules {
			for _, d := range r.decls {
				if r.sel == ".run-table td" && len(r.at) == 0 && d.prop == "overflow-wrap" && d.value == "anywhere" {
					return true
				}
			}
		}
		return false
	}
	css := cssText(t, "page.css")
	if !wraps(mustCSS(t, "page.css", css)) {
		t.Error("page.css: .run-table td has no overflow-wrap: anywhere")
	}
	if wraps(mustCSS(t, "page.css", strings.Replace(css, ".run-table td { white-space: pre-wrap; overflow-wrap: anywhere; }", ".run-table td { white-space: pre-wrap; }", 1))) {
		t.Error("the check finds overflow-wrap: anywhere where the rule has none")
	}
}

// The tables of a run, its waiting gate and the notice of its ledger keep their rules (watch spec §3.10): what the
// page source holds and no test of Node can drive, with a breaking edit each case refuses. testdata/watch/run.js holds
// the rows themselves (TestRowsOfEachFixtureRun, TestRowsKeepTextAsText).
func TestPageDrawsTheTables(t *testing.T) {
	js, html := string(read(t, "page.js")), pageHTML(t)
	for _, f := range tableFaults(js, html) {
		t.Error("page.js: " + f)
	}
	for name, c := range map[string]struct{ from, to, want string }{
		"refuses a value written as other than it is": {"if (at.textContent !== c.value) at.textContent = c.value;", "if (at.textContent !== c.value) at.textContent = c.value.trim();",
			"does not hold if (at.textContent !== c.value) at.textContent = c.value;"},
		"refuses a table that Tab skips": {"table.tabIndex = 0;", "", "does not hold table.tabIndex = 0;"},
		"refuses a row of a task that picks nothing": {"button.addEventListener('click', function () { pickTask(", "button.addEventListener('click', function () { (",
			"tableRow(n, picks) does not hold button.addEventListener('click', function () { pickTask("},
		"refuses a button that does not say its task is picked": {"button.setAttribute('aria-pressed', state.run.task === slug ? 'true' : 'false');", "",
			"markTask(button, slug) does not hold"},
		"refuses tables that stand still between two answers": {"  showTables(Date.now());\n  if (roomOfTop() !== room) fitAgain(); // a line", "  if (roomOfTop() !== room) fitAgain(); // a line",
			"tick() does not hold showTables(Date.now());"},
		"refuses a tick that is only in a comment": {"  showTables(Date.now());\n  if (roomOfTop() !== room) fitAgain(); // a line", "  // showTables(Date.now());\n  if (roomOfTop() !== room) fitAgain(); // a line",
			"tick() does not hold showTables(Date.now());"},
		"refuses tables at the time of the answer":      {"  showTables(Date.now());\n  if (roomOfTop() !== room) fitAgain(); // a line", "  showTables(state.run.view.run.updated);\n  if (roomOfTop() !== room) fitAgain(); // a line", "showTables( is given"},
		"refuses a second place that asks for the rows": {"function runRows(what, now, id) {", "function peekRows() {\n  return YggWatch.rows(state.run.view, 'tasks', Date.now());\n}\nfunction runRows(what, now, id) {", `YggWatch.rows( is in "peekRows()"`},
		"refuses rows without the picked task":          {"YggWatch.rows(state.run.view, what, now, id, state.run.task)", "YggWatch.rows(state.run.view, what, now, id, '')", "runRows(what, now, id) does not hold"},
		"refuses a gate that waits shown nowhere":       {"  showGate(run.view.waiting);\n", "  // showGate(run.view.waiting);\n", "showRun(run) does not hold showGate(run.view.waiting);"},
		"refuses a gate's text in one line":             {"byId('gate-lines').replaceChildren(lineList(waiting.text || ''));", "byId('gate-lines').textContent = waiting.text || '';", "showGate(waiting) does not hold byId('gate-lines')"},
		"refuses a gate's file not named":               {"byId('gate-file').textContent = waiting.file;", "", "showGate(waiting) does not hold byId('gate-file')"},
		"refuses a gate's error not shown": {"note(place, waiting.error ? 'There is no text to show. ' + sentence(waiting.error)", "note(place, false ? ''",
			"showGate(waiting) does not hold note(place, waiting.error ?"},
		"refuses lines of a text that are not text":      {"make('span', 'src', source)", "make('span', 'src')", "lineList(text) does not hold make('span', 'src', source)"},
		"refuses unreadable lines said nowhere":          {"  note(byId('run-ledger'), YggWatch.ledgerWords(run.view));\n", "", "showRun(run) does not hold note(byId('run-ledger')"},
		"refuses a task picked and its tables not shown": {"  state.run.task = slug;\n  showMarks(Date.now(), true);\n  showTables(Date.now());", "  state.run.task = slug;\n  showMarks(Date.now(), true);", "pickTask(slug) does not hold showTables(Date.now());"},
		"refuses a pick whose runs are not shown":        {"showPicked(Date.now());\n  }\n  area.replaceChildren", "\n  }\n  area.replaceChildren", "showFields(found) does not hold showPicked(Date.now());"},
		"refuses a run whose text does not open with it": {"  chooseText('run-text');\n", "", "openRun(id) does not hold chooseText('run-text');"},
		"refuses runs of a pick at the time of the answer": {"showPicked(Date.now());\n  }\n  area.replaceChildren", "showPicked(state.run.view.run.updated);\n  }\n  area.replaceChildren",
			"showPicked( is given"},
		"refuses the sessions left out of the tables": {"runRows('sessions', now, '')", "[]", "showTables(now) does not hold runRows('sessions', now, '')"},
		"refuses the names with no place left out":    {"runRows('unplaced', now, '')", "[]", "showTables(now) does not hold runRows('unplaced', now, '')"},
		"refuses the items of a fanout left out":      {"runRows('items', now, n.id)", "[]", "showItems(now) does not hold runRows('items', now, n.id)"},
		"refuses a body node that says it has not run": {"YggWatch.noRuns(run.view, run.picked.id, run.task)", "'It has not run.'",
			"showPicked(now) does not hold YggWatch.noRuns("},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(js, c.from) {
				t.Fatalf("page.js does not hold %q", c.from)
			}
			got := tableFaults(strings.Replace(js, c.from, c.to, 1), html)
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
	t.Run("refuses a page with no notice of the ledger", func(t *testing.T) {
		got := tableFaults(js, strings.Replace(html, `<p id="run-ledger" hidden></p>`, "", 1))
		if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, `page.html has no <p id="run-ledger"`) }) {
			t.Errorf("want a fault that names #run-ledger, got %q", got)
		}
	})
}

// The wheel and the drag (GE-T26): a guard of the source of page.js and page.css. The scale of a turn is
// YggPick.wheelScale (holds.js); the page turns Fit off, keeps the point under the pointer, and drags the map's scroll.
func TestPageWheelAndDrag(t *testing.T) {
	js, css := string(read(t, "page.js")), string(read(t, "page.css"))
	code := jsLineComment.ReplaceAllString(js, "")
	pick := jsLineComment.ReplaceAllString(string(read(t, "pick.js")), "")
	for _, c := range []string{"ZOOM_STEP", "ZOOM_MOST", "ZOOM_LEAST"} {
		if regexp.MustCompile(`\bvar\s+` + c + `\b`).MatchString(code) {
			t.Errorf("page.js defines %s: it comes from YggPick", c)
		}
		if !strings.Contains(code, "YggPick."+c) {
			t.Errorf("page.js does not take %s from YggPick", c)
		}
		if !strings.Contains(pick, c) {
			t.Errorf("pick.js does not hold %s", c)
		}
	}
	for _, call := range []string{
		"YggPick.wheelScale(",
		"addEventListener('wheel'",
		"passive: false",
		"zoomBy(",
		"addEventListener('pointerdown'",
		"addEventListener('pointermove'",
		"addEventListener('pointerup'",
		"addEventListener('pointercancel'",
		"setPointerCapture(",
		"releasePointerCapture(",
		"addEventListener('click'",
		"stopPropagation()",
		"event.shiftKey",
		"event.button",
		"Math.abs(event.deltaY) > Math.abs(event.deltaX)",
		"DRAG_FROM = 4",
		"scrollLeft =",
		"scrollTop =",
	} {
		if !strings.Contains(code, call) {
			t.Errorf("page.js does not hold %s", call)
		}
	}
	if !regexp.MustCompile(`function zoomBy\(factor, at\)`).MatchString(code) {
		t.Error("page.js has no zoomBy(factor, at): the wheel zooms around a point")
	}
	wheel, ok := jsFunc(js, "onWheel(event)")
	if !ok {
		t.Fatal("page.js has no function onWheel(event)")
	}
	wheel = jsLineComment.ReplaceAllString(wheel, "")
	if n := strings.Count(wheel, "preventDefault()"); n != 1 {
		t.Errorf("onWheel holds %d preventDefault(), want 1: the page takes every turn", n)
	}
	turn, shift, scale := strings.Index(wheel, "Math.abs(event.deltaY) > Math.abs(event.deltaX)"), strings.Index(wheel, "event.shiftKey"), strings.Index(wheel, "YggPick.wheelScale(")
	if turn < 0 || shift < 0 || scale < 0 {
		t.Errorf("onWheel lacks a part: the vertical test at %d, Shift at %d, wheelScale at %d", turn, shift, scale)
	}
	if i, j := strings.Index(wheel, "preventDefault()"), strings.Index(wheel, "scrollLeft"); i < 0 || j < 0 || i > j {
		t.Error("onWheel must prevent the default and scroll sideways itself with scrollLeft, after it")
	}
	if i, j := strings.Index(wheel, "if (!state.map) return"), strings.Index(wheel, "preventDefault()"); i < 0 || j < 0 || i > j {
		t.Error("onWheel must return before preventDefault() when there is no map: the wheel then scrolls the page")
	}
	if i, j := strings.Index(wheel, "setFit(false, true)"), strings.Index(wheel, "< 1e-9"); i < 0 || j < 0 || i > j {
		t.Error("onWheel must turn Fit off before it returns for a scale that does not move: a turn turns Fit off, as - does")
	}
	if strings.Contains(wheel, "scrollTop") {
		t.Error("onWheel changes scrollTop: nothing scrolls up or down by the wheel")
	}
	for _, want := range []string{"deltaMode"} {
		if !strings.Contains(wheel, want) {
			t.Errorf("onWheel does not read %s for a sideways scroll", want)
		}
	}
	if !strings.Contains(wheel, "zoomBy(") || !strings.Contains(wheel, "event.clientX") || !strings.Contains(wheel, "event.clientY") {
		t.Error("onWheel does not zoom around the pointer: zoomBy with event.clientX and event.clientY")
	}
	if !strings.Contains(code, "window.addEventListener('pointerup', dragEnd)") {
		t.Error("the end of a press is not heard on the window: a release outside the map would leave the drag on")
	}
	if !strings.Contains(code, "event.buttons === 0") || !strings.Contains(code, "lostpointercapture") {
		t.Error("a move with no button held, and a lost capture, must end the press")
	}
	up, ok := jsFunc(js, "dragEnd(event)")
	if !ok {
		t.Error("page.js has no function dragEnd(event)")
	} else if !strings.Contains(up, "moved") {
		t.Error("dragEnd does not read whether the press moved")
	}
	if !regexp.MustCompile(`(?s)addEventListener\('click',\s*function \(event\) \{.*?stopPropagation\(\)`).MatchString(code) &&
		!strings.Contains(code, "addEventListener('click', swallowClick, true)") {
		t.Error("page.js does not stop the click that ends a drag before it picks (a capturing click listener)")
	}
	if i := strings.Index(code, "setPointerCapture("); i >= 0 {
		before := code[:i]
		if !strings.Contains(before[strings.LastIndex(before, "function "):], "DRAG_FROM") {
			t.Error("setPointerCapture is called before the press has moved past DRAG_FROM: the capture starts with the drag")
		}
	}
	for _, want := range []string{"scrollbar-width: none", "#map::-webkit-scrollbar", "display: none", "cursor: grab", "cursor: grabbing", "user-select: none"} {
		if !strings.Contains(css, want) {
			t.Errorf("page.css does not hold %s", want)
		}
	}
	for _, name := range []string{"README.md", "docs/architecture.md"} {
		b, err := os.ReadFile("../../" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "wheel") {
			t.Errorf("%s does not say the wheel zooms the map", name)
		}
	}
}

// A top-level var, let or const of page.js must not take the name of one of its top-level functions: the last one
// written replaces the function (GE-T26 review: `var press` replaced `function press(box)`).
func TestPageNoNameTaken(t *testing.T) {
	code := jsLineComment.ReplaceAllString(string(read(t, "page.js")), "")
	funcs := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^(?:async )?function ([A-Za-z_$][\w$]*)`).FindAllStringSubmatch(code, -1) {
		funcs[m[1]] = true
	}
	for _, m := range regexp.MustCompile(`(?m)^(?:var|let|const) ([A-Za-z_$][\w$]*)`).FindAllStringSubmatch(code, -1) {
		if funcs[m[1]] {
			t.Errorf("page.js declares %s as a variable and as a function", m[1])
		}
	}
}

// ---- The run's state where the page leads with it (DESIGN.md, The tab and The One Lever Rule)

// tabFaults says where the page could bury the run's state, say it again when nothing changed, leave it behind when
// the run is left, or show the band of a gate when the run waits at none. The state word leads the top line: in
// page.html #run-state stands in .run-now before #run-line, and showTop puts the run's serpent before it there (The
// Serpent Rule), hidden from a screen reader, which the word tells; so the line that is written again each second is
// not its place. showTop writes the state
// word, the tab's title and #run-said only when their words change (writeOnce), and the title is the text of the
// head's <title>. #run-said is a status that stays in the page, out of sight: never hidden. While the run waits at a
// gate, the band #run-waits shows where and the commands, and #run-why gives only what besides says. The state is no
// part of the line written each second. openRun starts
// with no band and a title of the run with no state, and quitRun gives the page its own title back and says nothing.
func tabFaults(js, html string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	faults = append(faults, needIn(code, "showTop(now)", "writeOnce(byId('run-state'), top.now);", "showWaits(top);", "writeTitle(top.title);",
		"writeOnce(byId('run-said'), top.said);", "note(byId('run-why'), top.waits ? top.besides : top.why);", "showSerpent(run.view.run.state);")...)
	faults = append(faults, needIn(code, "runSerpent()", "var word = byId('run-state')", "word.before(serpent);", "serpent.setAttribute('aria-hidden', 'true');")...)
	faults = append(faults, needIn(code, "writeOnce(place, text)", "if (place.textContent !== text) place.textContent = text;")...)
	faults = append(faults, needIn(code, "writeTitle(text)", "writeOnce(document.head.querySelector('title'), text);")...)
	faults = append(faults, needIn(code, "showWaits(top)", "byId('run-waits').hidden = !top.waits;", "writeOnce(byId('waits-words'), top.waits);",
		"writeOnce(byId('answer-approve'), top.answers[0] || '');", "writeOnce(byId('answer-reject'), top.answers[1] || '');")...)
	faults = append(faults, needIn(code, "openRun(id)", "byId('run-waits').hidden = true;", "writeTitle('Run ' + id + ' · ' + PAGE_TITLE);")...)
	faults = append(faults, needIn(code, "quitRun()", "writeTitle(PAGE_TITLE);", "byId('run-said').textContent = '';")...)
	if !strings.Contains(code, "var PAGE_TITLE = document.head.querySelector('title').textContent;") {
		faults = append(faults, "page.js has no var PAGE_TITLE = document.head.querySelector('title').textContent;")
	}
	if strings.Contains(code, "topPart('run-state'") {
		faults = append(faults, "the state is a part of the line written each second (topPart('run-state'): its place is #run-state, before the line")
	}
	now, state, line := strings.Index(html, `<span class="run-now">`), strings.Index(html, `<span class="run-state" id="run-state"></span>`), strings.Index(html, `<span id="run-line"></span>`)
	if now < 0 || state < 0 || line < 0 || !(now < state && state < line) {
		faults = append(faults, `page.html has no <span class="run-now"> that holds #run-state before #run-line: the state leads the top line`)
	}
	if !strings.Contains(html, `<p class="unseen" id="run-said" role="status"></p>`) {
		faults = append(faults, `page.html has no <p class="unseen" id="run-said" role="status"></p>: a change of the run's state is said`)
	}
	if !regexp.MustCompile(`<div class="run-waits" id="run-waits" hidden>`).MatchString(html) {
		faults = append(faults, `page.html has no <div class="run-waits" id="run-waits" hidden>`)
	}
	if waits, end := strings.Index(html, `id="run-waits"`), strings.Index(html, `</section>`); waits < 0 || end < waits ||
		strings.Count(html[waits:end], `id="run-`) != 2 || !strings.Contains(html[waits:end], `id="run-said"`) {
		faults = append(faults, "#run-waits is not the last of the top lines, with only #run-said after it: the band is at their foot, so the state word does not move")
	}
	return faults
}

// bandFaults says where page.css could take the band of a gate or the status out of the rules: the band is --accent
// with --on-accent words, and the commands on it sit on --bg (The One Lever Rule: orange where a person decides, and
// its words never white); the status is out of sight but never display: none, so its live region stays.
func bandFaults(rules []cssRule) []string {
	value := func(sel, prop string) string {
		for _, r := range rules {
			if strings.Join(strings.Fields(r.sel), " ") != sel {
				continue
			}
			for _, d := range r.decls {
				if d.prop == prop {
					return d.value
				}
			}
		}
		return ""
	}
	var faults []string
	for _, c := range []struct{ sel, prop, want string }{
		{".run-waits", "background", "var(--accent)"}, {".run-waits", "color", "var(--on-accent)"},
		{".answer", "background", "var(--bg)"}, {".answer", "color", "var(--text)"},
		{".unseen", "position", "absolute"}, {".unseen", "clip-path", "inset(50%)"},
	} {
		if got := value(c.sel, c.prop); got != c.want {
			faults = append(faults, fmt.Sprintf("%s sets %s to %q, want %s", c.sel, c.prop, got, c.want))
		}
	}
	for _, r := range rules {
		if strings.Contains(r.sel, ".unseen") || strings.Contains(r.sel, "#run-said") {
			for _, d := range r.decls {
				if (d.prop == "display" && d.value == "none") || d.prop == "visibility" {
					faults = append(faults, fmt.Sprintf("%s sets %s: %s, which takes the status out of what a screen reader hears", r.sel, d.prop, d.value))
				}
			}
		}
	}
	return faults
}

// clearFaults says where a box the page brings into view could again land under a cue at an edge of the map, or the
// run's place open at the edge of what is seen (DESIGN.md, The map: the edges and the run's place; critique
// 2026-12-12 F3, audit P2). A cue lies over the map: showEdges counts too what a shown cue covers (YggPick.under).
// bring writes the cues as they stand first, and then stops the box clear of each that shows (clearOfCues), on each
// of the four sides, unless the box is too large for the room the cue leaves. centre puts a box in the middle of what
// is seen, and then brings it: so the run's map opens with its place in the middle (showPlace), and "Go to the gate"
// puts it there (goToPlace). centre only scrolls: it never fits, zooms, opens a fold or glides.
func clearFaults(js string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	faults = append(faults, needIn(code, "showEdges()", "YggPick.under(edgeBoxes(map), rectOf(cue), cue.dataset.side, mapView())")...)
	faults = append(faults, needIn(code, "bring(el, room)", "showEdges();", "clearOfCues(a, x, y, room, v)", "area.scrollLeft += clear.x;", "area.scrollTop += clear.y;")...)
	faults = append(faults, needIn(code, "clearOfCues(a, x, y, room, v)", "if (cue.hidden) return;", "x += r - c.left;", "x -= c.right - l;", "y += b - c.top;", "y -= c.bottom - t;",
		"r - l <= c.left - v.left", "b - t <= c.top - v.top")...)
	faults = append(faults, needIn(code, "centre(el, room)", "mapView()", "bring(el, room);")...)
	if body, ok := jsFunc(code, "centre(el, room)"); ok {
		for _, does := range []string{"fitAgain(", "setScale(", "setFit(", "zoomBy(", "openFold(", "behavior"} {
			if strings.Contains(body, does) {
				faults = append(faults, "centre(el, room) does more than scroll: "+does)
			}
		}
	}
	faults = append(faults, needIn(code, "showPlace(first)", "if (first && place.box) centre(place.box, FOCUS_ROOM);")...)
	faults = append(faults, needIn(code, "goToPlace()", "if (box) centre(box, FOCUS_ROOM);")...)
	return faults
}

// decisionFaults says where the band could again say what ran in place of what the person decides on (DESIGN.md, The
// waiting band; critique 2026-12-12 F2): its third line is YggWatch.decision's, whose lead says which it is.
// TestWatchSaysWhatTheGateDecides holds the words.
func decisionFaults(js string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	faults := needIn(code, "showWaits(top)", "YggWatch.decision(state.run.view)", "decides.lead + ': ' + decides.items.join('; ')")
	if strings.Contains(code, "'It decides on: '") {
		faults = append(faults, "page.js writes 'It decides on: ' itself: the lead is YggWatch.decision's, which says it only of a verdict")
	}
	return faults
}

// A box brought into view stops clear of the cues, the run's place opens in the middle, and the band says what the
// person decides on: what the page source holds and no test of Node can drive, with a breaking edit each case
// refuses. TestPickCountsWhatACueCovers and TestWatchSaysWhatTheGateDecides hold the counts and the words.
func TestPageKeepsTheGateInViewAndSaysItsVerdict(t *testing.T) {
	js := string(read(t, "page.js"))
	for _, f := range append(clearFaults(js), decisionFaults(js)...) {
		t.Error(f)
	}
	for name, c := range map[string]struct{ from, to, want string }{
		"refuses a cue that does not count what it covers":  {"      n += YggPick.under(edgeBoxes(map), rectOf(cue), cue.dataset.side, mapView());\n", "", "showEdges() does not hold YggPick.under"},
		"refuses a box brought under a cue":                 {"  var clear = clearOfCues(a, x, y, room, v);\n  area.scrollLeft += clear.x;\n  area.scrollTop += clear.y;", "  area.scrollLeft += x;\n  area.scrollTop += y;", "bring(el, room) does not hold clearOfCues"},
		"refuses a box brought by stale cues":               {"  showEdges(); // the cues as they stand now, which the box is to stop clear of\n", "", "bring(el, room) does not hold showEdges();"},
		"refuses a box left under the bottom cue":           {"    if (side === 'down' && b - t <= c.top - v.top) y += b - c.top;\n", "", "does not hold y += b - c.top;"},
		"refuses a large box pushed out at its top":         {"side === 'down' && b - t <= c.top - v.top", "side === 'down'", "does not hold b - t <= c.top - v.top"},
		"refuses a place that opens at the edge":            {"  if (first && place.box) centre(place.box, FOCUS_ROOM); // a run's map opens with its place in the middle\n", "", "showPlace(first) does not hold if (first && place.box) centre("},
		"refuses a button that leaves the gate at the edge": {"  if (box) centre(box, FOCUS_ROOM);", "", "goToPlace() does not hold if (box) centre("},
		"refuses a centre that zooms":                       {"  area.scrollLeft += Math.round(x);", "  setScale(state.map, 1);\n  area.scrollLeft += Math.round(x);", "centre(el, room) does more than scroll: setScale("},
		"refuses a band that says paths":                    {"var decides = YggWatch.decision(state.run.view);", "var decides = { lead: 'It decides on', items: gate.decides, more: gate.more };", "showWaits(top) does not hold YggWatch.decision"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(js, c.from) {
				t.Fatalf("page.js does not hold %q", c.from)
			}
			got := append(clearFaults(strings.Replace(js, c.from, c.to, 1)), decisionFaults(strings.Replace(js, c.from, c.to, 1))...)
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
}

// The run's state leads where the page says it (DESIGN.md, The tab and The One Lever Rule): what the page source holds
// and no test of Node can drive, with a breaking edit each case refuses. testdata/watch/tab.js holds the words
// themselves (TestWatchTellsTheState).
func TestPageLeadsWithTheState(t *testing.T) {
	js, html := string(read(t, "page.js")), pageHTML(t)
	css := string(read(t, "page.css"))
	for _, f := range tabFaults(js, html) {
		t.Error(f)
	}
	for _, f := range bandFaults(mustCSS(t, "page.css", cssText(t, "page.css"))) {
		t.Error("page.css: " + f)
	}
	for name, c := range map[string]struct{ in, from, to, want string }{
		"refuses a status said every second": {"js", "  if (place.textContent !== text) place.textContent = text;", "  place.textContent = text;",
			"writeOnce(place, text) does not hold if (place.textContent"},
		"refuses a title left with the run's state": {"js", "  writeTitle(PAGE_TITLE);\n", "", "quitRun() does not hold writeTitle(PAGE_TITLE);"},
		"refuses a title that never says the state": {"js", "  writeTitle(top.title);\n", "", "showTop(now) does not hold writeTitle(top.title);"},
		"refuses a run with no serpent":             {"js", "  showSerpent(run.view.run.state);\n", "", "showTop(now) does not hold showSerpent"},
		"refuses a serpent a screen reader reads":   {"js", "  serpent.setAttribute('aria-hidden', 'true');\n", "", "runSerpent() does not hold serpent.setAttribute('aria-hidden'"},
		"refuses a band shown at no gate":           {"js", "  byId('run-waits').hidden = !top.waits;\n", "  byId('run-waits').hidden = false;\n", "showWaits(top) does not hold byId('run-waits').hidden = !top.waits;"},
		"refuses the gate said twice":               {"js", "note(byId('run-why'), top.waits ? top.besides : top.why);", "note(byId('run-why'), top.why);", "showTop(now) does not hold note(byId('run-why'), top.waits"},
		"refuses the state written in the line of each second": {"js", "showLine(byId('run-line'), [topPart('run-id', top.run),", "showLine(byId('run-line'), [topPart('run-state', top.now), topPart('run-id', top.run),",
			"its place is #run-state"},
		"refuses the state after the run": {"html", `<span class="run-now"><span class="run-state" id="run-state"></span></span><span id="run-line"></span>`,
			`<span id="run-line"></span><span class="run-now"><span class="run-state" id="run-state"></span></span>`, "the state leads the top line"},
		"refuses a status hidden from all": {"html", `<p class="unseen" id="run-said" role="status"></p>`, `<p class="unseen" id="run-said" role="status" hidden></p>`,
			"a change of the run's state is said"},
		"refuses the band above the state's lines": {"html", `  <div class="run-waits" id="run-waits" hidden>`, `  <div class="run-waits" id="run-waits" hidden></div>
  <p class="run-line" id="run-stage-before">`, "the last of the top lines"},
		"refuses white words on the band":    {"css", "  color: var(--on-accent);\n  --on: var(--accent);", "  color: var(--bg);\n  --on: var(--accent);", ".run-waits sets color"},
		"refuses a status that is not there": {"css", "  clip-path: inset(50%);\n", "  clip-path: inset(50%);\n  display: none;\n", "takes the status out"},
	} {
		t.Run(name, func(t *testing.T) {
			src := map[string]string{"js": js, "html": html, "css": css}[c.in]
			if !strings.Contains(src, c.from) {
				t.Fatalf("the %s does not hold %q", c.in, c.from)
			}
			broken := strings.Replace(src, c.from, c.to, 1)
			var got []string
			switch c.in {
			case "js":
				got = tabFaults(broken, html)
			case "html":
				got = tabFaults(js, broken)
			case "css":
				stripped, err := stripCSSComments(broken)
				if err != nil {
					t.Fatal(err)
				}
				got = bandFaults(mustCSS(t, name, stripped))
			}
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
}

// ---- The edges of the map, and the run's place on it (DESIGN.md, The map: the edges, and the run's place)

// cssValue gives the value of a property in the rule of a selector, written as the stylesheet writes it, or "".
func cssValue(rules []cssRule, sel, prop string) string {
	for _, r := range rules {
		if strings.Join(strings.Fields(r.sel), " ") != sel {
			continue
		}
		for _, d := range r.decls {
			if d.prop == prop {
				return d.value
			}
		}
	}
	return ""
}

// edgeFaults says where the map could again open cut off with no sign of what lies past its edge. page.html has a
// cue for each of the four sides in the map's area, hidden until the page writes it, with a place for its words.
// showEdges counts with YggPick.beyond the boxes of edgeBoxes past each edge of mapView, writes the words of
// YggPick.edgeWords, and hides a cue with none. It is called wherever what is seen can change: a scroll of #map, a
// change of the scale (setScale), a map drawn or forgotten (drawMap, stopMap), and a change of the size of #map (a
// ResizeObserver). edgeBoxes counts the boxes that hold no other. A press moves the map at once: nothing glides. In
// page.css a cue lies over the map's area on --bg, as a control, and its arrow is a shape in --text.
func edgeFaults(js, html string, rules []cssRule) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	area, _, _ := strings.Cut(html[strings.Index(html, `class="map-area"`)+1:], `id="legend"`)
	for _, side := range []string{"left", "right", "up", "down"} {
		if !strings.Contains(area, `<button type="button" class="edge" data-side="`+side+`" hidden><span class="edge-words"></span></button>`) {
			faults = append(faults, fmt.Sprintf(`page.html has no hidden cue of the %s edge in the map's area, before the legend: <button type="button" class="edge" data-side="%s" hidden><span class="edge-words"></span></button>`, side, side))
		}
	}
	faults = append(faults, needIn(code, "showEdges()", "YggPick.beyond(edgeBoxes(map), mapView())", "YggPick.edgeWords(", "cue.hidden = words.text === '';")...)
	faults = append(faults, needIn(code, "edgeBoxes(map)", "!holders.has(box.id)", "map.scale")...)
	for _, head := range []string{"setScale(map, scale)", "drawMap(view, pack)", "stopMap()"} {
		faults = append(faults, needIn(code, head, "showEdges();")...)
	}
	faults = append(faults, needIn(code, "listen()", "byId('map').addEventListener('scroll', showEdges", "new ResizeObserver(showEdges).observe(byId('map'));", "moveToEdge(cue)")...)
	if body, ok := jsFunc(code, "moveToEdge(cue)"); !ok {
		faults = append(faults, "no function moveToEdge(cue)")
	} else if strings.Contains(body, "smooth") || strings.Contains(body, "scrollBy(") || strings.Contains(body, "scrollTo(") {
		faults = append(faults, "moveToEdge(cue) glides the map: it moves at once, by scrollLeft and scrollTop")
	}
	for _, c := range []struct{ sel, prop, want string }{
		{".edge", "position", "absolute"}, {".edge-arrow", "stroke", "var(--text)"}, {".edge-arrow", "--as", "shape"}, {".edge-arrow", "fill", "none"},
	} {
		if got := cssValue(rules, c.sel, c.prop); got != c.want {
			faults = append(faults, fmt.Sprintf("page.css: %s sets %s to %q, want %s", c.sel, c.prop, got, c.want))
		}
	}
	control := false
	for _, r := range rules {
		if slices.Contains(strings.Split(strings.ReplaceAll(r.sel, " ", ""), ","), ".edge") && strings.Contains(r.sel, ".map-tools button") {
			control = control || slices.ContainsFunc(r.decls, func(d cssDecl) bool { return d.prop == "background" && d.value == "var(--bg)" })
		}
	}
	if !control {
		faults = append(faults, "page.css: .edge is not in the rule of the page's controls, with .map-tools button, on --bg")
	}
	return faults
}

// placeFaults says where the run's place could again be off screen with no way back to it, or where keeping it in
// view could do what only a person does. page.html has #go-place in the zoom's group, hidden until the run's map shows
// a place. placeOf takes the first id of YggWatch.place the index knows; boxOf gives its box or its fold's
// (YggPick.foldOf). showPlace writes the button's word from YggWatch.place, and brings the place into view (bring)
// when the run's map was first drawn, or when the run moved on from a place that was in view (seen). It never fits,
// zooms or opens a fold: Fit and the folds stay as the person set them (The Overview First Rule). showRun calls it
// after each answer, loadRunMap when the run's map is drawn, and showRunMode hides the button. The button picks the
// place as a button of the fields does (pickFrom). drawMap brings nothing into view: a pack's map opens at its start
// (spec §3.6).
func placeFaults(js, html string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	_, zoom, _ := strings.Cut(html, `id="zoom-group"`)
	zoom, _, _ = strings.Cut(zoom, "</div>")
	if !strings.Contains(zoom, `<button type="button" id="go-place" hidden></button>`) {
		faults = append(faults, `page.html has no <button type="button" id="go-place" hidden></button> in #zoom-group`)
	}
	faults = append(faults, needIn(code, "placeOf()", "YggWatch.place(run.view).ids", "state.index.get(ids[i])", "boxOf(found.key)")...)
	faults = append(faults, needIn(code, "boxOf(id)", "map.boxes.get(found.key)", "YggPick.foldOf(found, map.plan.stages)")...)
	faults = append(faults, needIn(code, "showPlace(first)", "button.hidden = !place;", "YggWatch.place(run.view).go", "var follow = first || (left !== null && seen(left));",
		"if (follow && place.box) bring(place.box, FOCUS_ROOM);")...)
	if body, ok := jsFunc(code, "showPlace(first)"); ok {
		for _, does := range []string{"fitAgain(", "setScale(", "setFit(", "zoomBy(", "openFold(", "pick(", "state.closed"} {
			if strings.Contains(body, does) {
				faults = append(faults, "showPlace(first) does what only a person does: "+does)
			}
		}
	}
	faults = append(faults, needIn(code, "goToPlace()", "pickFrom(place.id)")...)
	faults = append(faults, needIn(code, "showRun(run)", "showPlace(false);")...)
	faults = append(faults, needIn(code, "loadRunMap(run)", "showPlace(true);")...)
	faults = append(faults, needIn(code, "showRunMode(on)", "byId('go-place').hidden = true;")...)
	faults = append(faults, needIn(code, "listen()", "byId('go-place').addEventListener('click', goToPlace);")...)
	if body, ok := jsFunc(code, "drawMap(view, pack)"); ok && (strings.Contains(body, "bring(") || strings.Contains(body, "showPlace(")) {
		faults = append(faults, "drawMap(view, pack) brings a box into view: a map opens at its start, and only the run's map moves to its place")
	}
	return faults
}

// The map says what lies past its edges, and the run's place is kept in view with a way back to it (DESIGN.md, The map:
// the edges, and the run's place): what the page source holds and no test of Node can drive, with a breaking edit each
// case refuses. testdata/pick/edges.js holds the counts and the words (TestPickEdges), and testdata/watch/place.js the
// place (TestWatchPlace).
func TestPageShowsPastTheEdgeAndThePlace(t *testing.T) {
	js, html, css := string(read(t, "page.js")), pageHTML(t), string(read(t, "page.css"))
	rules := mustCSS(t, "page.css", cssText(t, "page.css"))
	for _, f := range edgeFaults(js, html, rules) {
		t.Error(f)
	}
	for _, f := range placeFaults(js, html) {
		t.Error(f)
	}
	for name, c := range map[string]struct{ in, from, to, want string }{
		"refuses an edge with no cue": {"html", `<button type="button" class="edge" data-side="down" hidden><span class="edge-words"></span></button>`, "",
			"no hidden cue of the down edge"},
		"refuses cues that are never hidden":           {"js", "  cue.hidden = words.text === '';", "  cue.hidden = false;", "showEdges() does not hold cue.hidden"},
		"refuses an edge that counts open frames":      {"js", "!holders.has(box.id) && ", "", "edgeBoxes(map) does not hold !holders.has(box.id)"},
		"refuses cues left as they were after a zoom":  {"js", "  showEdges(); // the drawing changed its size", "  // the drawing changed its size", "setScale(map, scale) does not hold showEdges();"},
		"refuses cues blind to a scroll":               {"js", "  byId('map').addEventListener('scroll', showEdges, { passive: true });\n", "", "listen() does not hold byId('map').addEventListener('scroll'"},
		"refuses cues blind to a panel":                {"js", "  new ResizeObserver(showEdges).observe(byId('map'));", "", "listen() does not hold new ResizeObserver"},
		"refuses a cue that glides":                    {"js", "  if (side === 'right') area.scrollLeft += across;", "  if (side === 'right') area.scrollBy({ left: across, behavior: 'smooth' });", "glides the map"},
		"refuses a cue in the flow of the page":        {"css", "  position: absolute;\n  display: flex;\n  gap: 4px;", "  display: flex;\n  gap: 4px;", ".edge sets position"},
		"refuses a cue that is no control":             {"css", ".map-tools button, .edge, .texts button, #run-top button {", ".map-tools button, .texts button, #run-top button {", "is not in the rule of the page's controls"},
		"refuses no way back to the place":             {"html", `        <button type="button" id="go-place" hidden></button>` + "\n", "", "no <button type=\"button\" id=\"go-place\" hidden>"},
		"refuses a place that fits the map":            {"js", "  if (follow && place.box) bring(place.box, FOCUS_ROOM);", "  if (follow && place.box) { setFit(true, true); fitAgain(); }", "does what only a person does: fitAgain("},
		"refuses a place that opens its fold":          {"js", "  if (follow && place.box) bring(place.box, FOCUS_ROOM);", "  if (follow && place.box) { openFold(run.place); bring(place.box, FOCUS_ROOM); }", "does what only a person does: openFold("},
		"refuses a map that pulls a person back":       {"js", "var follow = first || (left !== null && seen(left));", "var follow = true;", "showPlace(first) does not hold var follow"},
		"refuses a run's map that opens off its place": {"js", "  showPlace(true);\n", "", "loadRunMap(run) does not hold showPlace(true);"},
		"refuses a place that moves no more":           {"js", "  showPlace(false);\n", "", "showRun(run) does not hold showPlace(false);"},
		"refuses a pack that opens off its start":      {"js", "  fitAgain();\n  showEdges();\n}", "  fitAgain();\n  showEdges();\n  bring(map.svg, FOCUS_ROOM);\n}", "drawMap(view, pack) brings a box into view"},
		"refuses a button that does not pick":          {"js", "  if (place) pickFrom(place.id);", "  if (place) bring(place.box, FOCUS_ROOM);", "goToPlace() does not hold pickFrom(place.id)"},
	} {
		t.Run(name, func(t *testing.T) {
			src := map[string]string{"js": js, "html": html, "css": css}[c.in]
			if !strings.Contains(src, c.from) {
				t.Fatalf("the %s does not hold %q", c.in, c.from)
			}
			broken := strings.Replace(src, c.from, c.to, 1)
			var got []string
			switch c.in {
			case "js":
				got = append(edgeFaults(broken, html, rules), placeFaults(broken, html)...)
			case "html":
				got = append(edgeFaults(js, broken, rules), placeFaults(js, broken)...)
			case "css":
				stripped, err := stripCSSComments(broken)
				if err != nil {
					t.Fatal(err)
				}
				got = edgeFaults(js, html, mustCSS(t, name, stripped))
			}
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
}

// ---- The serpent's turn (DESIGN.md, The Serpent Rule)

// serpentFaults says where the serpent could turn when the run did not write, turn on a timer, or turn for a person who
// asked for a still page. refresh() asks YggWatch.turns of the view before and the answer, and is the one caller of
// turnSerpents(), which is the one caller of turnOnce. turnSerpents stops at once with Motion off or a system that asks
// for less motion, and turns no loop but those whose mark is running. turnOnce makes no second turn over a first, and
// no script turns anything with a timer.
func serpentFaults(js string) []string {
	code := jsLineComment.ReplaceAllString(js, "")
	var faults []string
	faults = append(faults, needIn(code, "refresh()", "turns = YggWatch.turns(run.view, got.doc);", "if (turns) turnSerpents();")...)
	faults = append(faults, callsOnlyIn(code, "turnSerpents(", "refresh()")...)
	faults = append(faults, callsOnlyIn(code, "turnOnce(", "turnSerpents()")...)
	faults = append(faults, needIn(code, "turnSerpents()", "if (!state.motion || LESS_MOTION.matches) return;",
		"slot.group.classList.contains('state-running')")...)
	faults = append(faults, needIn(code, "turnOnce(path, x, y, scale)", "if (path.getAnimations().length > 0) return;")...)
	if !strings.Contains(code, "var LESS_MOTION = window.matchMedia('(prefers-reduced-motion: reduce)');") {
		faults = append(faults, "page.js has no var LESS_MOTION = window.matchMedia('(prefers-reduced-motion: reduce)');")
	}
	if regexp.MustCompile(`setInterval\([^)]*turn|setTimeout\(turn`).MatchString(code) {
		faults = append(faults, "a timer turns the serpent: it turns only when the run writes")
	}
	return faults
}

// The serpent turns once for each answer that brings a new line of a running run, and never else (DESIGN.md, The
// Serpent Rule): what the page source holds and no test of Node can drive, with a breaking edit each case refuses.
// testdata/watch/run.js holds YggWatch.turns itself (TestTheRefreshStopsAndSurvives). Motion in the bar starts
// pressed, and the page keeps it off when a person turns it off.
func TestPageTurnsTheSerpentWhenTheRunWrites(t *testing.T) {
	js := string(read(t, "page.js"))
	for _, f := range serpentFaults(js) {
		t.Error("page.js: " + f)
	}
	if !strings.Contains(pageHTML(t), `<button type="button" id="motion-toggle" aria-pressed="true">Motion</button>`) {
		t.Error(`page.html has no <button type="button" id="motion-toggle" aria-pressed="true">Motion</button>`)
	}
	for name, c := range map[string]struct{ from, to, want string }{
		"refuses a turn for every answer": {"  if (turns) turnSerpents();", "  turnSerpents();", "refresh() does not hold if (turns) turnSerpents();"},
		"refuses a turn with Motion off":  {"if (!state.motion || LESS_MOTION.matches) return;", "if (LESS_MOTION.matches) return;", "turnSerpents() does not hold if (!state.motion"},
		"refuses a turn for less motion":  {"if (!state.motion || LESS_MOTION.matches) return;", "if (!state.motion) return;", "turnSerpents() does not hold if (!state.motion"},
		"refuses a turn on a timer":       {"function turnSerpents() {", "setInterval(turnSerpents, 3000);\nfunction turnSerpents() {", "a timer turns the serpent"},
		"refuses a turn of every loop":    {"slot.group.classList.contains('state-running')", "true", "slot.group.classList.contains('state-running')"},
		"refuses a turn over a turn":      {"  if (path.getAnimations().length > 0) return;\n", "", "turnOnce(path, x, y, scale) does not hold"},
		"refuses a turn from elsewhere":   {"function setMotion(on, keep) {", "function setMotion(on, keep) {\n  turnSerpents();", "turnSerpents( is in"},
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(js, c.from) {
				t.Fatalf("page.js does not hold %q", c.from)
			}
			got := serpentFaults(strings.Replace(js, c.from, c.to, 1))
			if !slices.ContainsFunc(got, func(f string) bool { return strings.Contains(f, c.want) }) {
				t.Errorf("want a fault that holds %q, got %q", c.want, got)
			}
		})
	}
}
