package uireview

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"html"
	"html/template"
	"path"
	"regexp"
	"strings"

	"github.com/ouroboric-dev/gungnir/schema"
)

var (
	//go:embed page.html.tmpl
	body string
	//go:embed page.js
	script string
	//go:embed page.css
	style string
)

var pages = template.Must(template.New("body").Funcs(template.FuncMap{"join": func(s []string) string { return strings.Join(s, ", ") }}).Parse(body))

// frame is where the page finds a screen's prototype: its address in each mode, or, in the exported page, the whole
// document as the srcdoc attribute, which Odin writes escaped.
type frame struct {
	Light, Dark string
	Inline      template.HTMLAttr
}

// stateView is a state of a screen, with its own prototype. Label names its kind for a person.
type stateView struct {
	schema.State
	Label string
	Frame frame
}

// stateLabels is what the page calls a state of each kind. A state with no kind is a failure (schema.State.IsFailure).
var stateLabels = map[string]string{"": "Failure state", schema.StateFailure: "Failure state", schema.StateEmpty: "Empty state",
	schema.StateError: "Error state", schema.StateStep: "Step"}

// shellView is a shell of the design as the page names it, once: the screens it is written around, and what the
// measured check left open of it, drawn alone.
type shellView struct {
	Name    string
	Screens []string
	Open    *ShellFindings // nil for a shell with no open finding
}

type screenView struct {
	schema.Screen
	Number   int
	Frame    frame
	States   []stateView
	Verdict  string
	Reason   string
	Outgoing []schema.Flow
	Measured []string // the open findings of the measured check: the screen is marked before its prototype
}

// render is the review page of rv, open on saved, with each screen's prototype at what at says. Everything of the
// design reads as text.
func render(rv Review, saved *Choices, at func(screen string) frame) ([]byte, error) {
	return document(rv, saved, at, "", style)
}

func document(rv Review, saved *Choices, at func(screen string) frame, policy template.HTMLAttr, css string) ([]byte, error) {
	view := struct {
		Review
		Offline         bool
		Verdict, Reason string
		Screens         []screenView
		Shells          []shellView
		IDs             string
	}{Review: rv, Offline: policy != ""}
	for _, sh := range rv.UI.Shells {
		v := shellView{Name: sh.Name}
		for _, s := range rv.UI.Screens {
			if s.Shell == sh.Name {
				v.Screens = append(v.Screens, s.ID)
			}
		}
		if open, ok := rv.Shells[sh.Name]; ok && len(open.Reasons) > 0 {
			v.Open = &open
		}
		view.Shells = append(view.Shells, v)
	}
	by := map[string]ScreenChoice{}
	if saved != nil {
		view.Verdict, view.Reason = saved.Verdict, saved.Reason
		for _, s := range saved.Screens {
			by[s.ID] = s
		}
	}
	var ids []string
	for i, s := range rv.UI.Screens {
		v := screenView{Screen: s, Number: i + 1, Frame: at(s.ID), Verdict: by[s.ID].Verdict, Reason: by[s.ID].Reason, Measured: rv.Measured[s.ID]}
		for _, st := range s.States {
			label, ok := stateLabels[st.Kind]
			if !ok {
				label = "State" // a kind this Odin does not know: the contract's check refuses it before the page
			}
			v.States = append(v.States, stateView{State: st, Label: label, Frame: at(s.ID + "." + st.ID)})
		}
		for _, f := range rv.UI.Flows {
			if f.From == s.ID {
				v.Outgoing = append(v.Outgoing, f)
			}
		}
		view.Screens, ids = append(view.Screens, v), append(ids, s.ID)
	}
	view.IDs = strings.Join(ids, " ")
	var b bytes.Buffer
	b.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n<meta charset=\"utf-8\">\n")
	if policy != "" {
		b.WriteString("<meta http-equiv=\"Content-Security-Policy\" " + string(policy) + ">\n")
	}
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n<title>UI review</title>\n")
	// The style and the script go in as their bytes are, which is what the policy holds the hashes of.
	b.WriteString("<style>" + css + "</style>\n</head>\n")
	if err := pages.Execute(&b, view); err != nil {
		return nil, err
	}
	b.WriteString("<script>" + script + "</script>\n</body>\n</html>\n")
	return b.Bytes(), nil
}

// sourceHash is the source expression of a policy that allows the inline element holding exactly s.
func sourceHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(h[:]) + "'"
}

var (
	sheet  = regexp.MustCompile(`<link rel="stylesheet" href="([^"]+)">`)
	source = regexp.MustCompile(` src="([^"]+)"`)
	cssURL = regexp.MustCompile(`url\(\s*["']?([^"')]+)["']?\s*\)`)
)

// Export is the review page as one file, for an owner on another device (spec §7.1): every prototype and what it
// loads is inside it, it asks no server for anything, and it downloads her choices as the decisions file, which the
// operator gives to ygg run approve or ygg run reject with --decisions. It holds no key. Its frames take the page's policy,
// so its styles are allowed inline; it still runs its own script only, and its frames none.
func Export(rv Review) ([]byte, error) {
	files, err := prototypes(rv)
	if err != nil {
		return nil, err
	}
	data := func(name string) (string, bool) {
		f, ok := files["light/"+name]
		if !ok {
			return "", false
		}
		kind, _, _ := strings.Cut(f.kind, ";")
		return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(f.data), true
	}
	inline := func(screen string) string {
		page := sheet.ReplaceAllStringFunc(string(files["light/"+screen+".html"].data), func(link string) string {
			name := sheet.FindStringSubmatch(link)[1]
			css := cssURL.ReplaceAllStringFunc(string(files["light/"+name].data), func(u string) string {
				if d, ok := data(path.Clean(cssURL.FindStringSubmatch(u)[1])); ok {
					return `url("` + d + `")`
				}
				return u
			})
			return "<style>\n" + strings.ReplaceAll(css, "</", `<\/`) + "</style>"
		})
		// Every picture of the folder goes inside the page: the placeholder, and the logo and the mark of each mode.
		return source.ReplaceAllStringFunc(page, func(attr string) string {
			if d, ok := data(source.FindStringSubmatch(attr)[1]); ok {
				return ` src="` + d + `"`
			}
			return attr
		})
	}
	policy := template.HTMLAttr(`content="default-src 'none'; script-src ` + sourceHash(script) +
		`; style-src 'unsafe-inline'; font-src data:; img-src data:; base-uri 'none'; form-action 'none'"`)
	return document(rv, nil, func(screen string) frame {
		return frame{Inline: template.HTMLAttr(`srcdoc="` + html.EscapeString(inline(screen)) + `"`)}
	}, policy, style)
}
