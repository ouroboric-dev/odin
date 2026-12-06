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
	"github.com/ouroboric-dev/odin/internal/uipage"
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

// stateView is a failure state of a screen, with its own prototype.
type stateView struct {
	schema.State
	Frame frame
}

type screenView struct {
	schema.Screen
	Number   int
	Frame    frame
	States   []stateView
	Verdict  string
	Reason   string
	Outgoing []schema.Flow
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
		IDs             string
	}{Review: rv, Offline: policy != ""}
	by := map[string]ScreenChoice{}
	if saved != nil {
		view.Verdict, view.Reason = saved.Verdict, saved.Reason
		for _, s := range saved.Screens {
			by[s.ID] = s
		}
	}
	var ids []string
	for i, s := range rv.UI.Screens {
		v := screenView{Screen: s, Number: i + 1, Frame: at(s.ID), Verdict: by[s.ID].Verdict, Reason: by[s.ID].Reason}
		for _, st := range s.States {
			v.States = append(v.States, stateView{State: st, Frame: at(s.ID + "." + st.ID)})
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
	cssURL = regexp.MustCompile(`url\(\s*["']?([^"')]+)["']?\s*\)`)
)

// Export is the review page as one file, for an owner on another device (spec §7.1): every prototype and what it
// loads is inside it, it asks no server for anything, and it downloads her choices as the decisions file, which the
// operator gives to ygg approve or ygg reject with --decisions. It holds no key. Its frames take the page's policy,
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
		for _, picture := range uipage.Pictures() {
			if d, ok := data(picture); ok {
				page = strings.ReplaceAll(page, ` src="`+picture+`"`, ` src="`+d+`"`)
			}
		}
		return page
	}
	policy := template.HTMLAttr(`content="default-src 'none'; script-src ` + sourceHash(script) +
		`; style-src 'unsafe-inline'; font-src data:; img-src data:; base-uri 'none'; form-action 'none'"`)
	return document(rv, nil, func(screen string) frame {
		return frame{Inline: template.HTMLAttr(`srcdoc="` + html.EscapeString(inline(screen)) + `"`)}
	}, policy, style)
}
