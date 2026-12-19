package main

import (
	"bytes"
	"html/template"
	"regexp"
	"strings"
)

// mark is one serpent of a row of the preview: the word of its state, the token it is filled in, its path data.
type mark struct {
	Word, Colour string
	D            string
}

// row is the serpent of one source in the preview: the page's now, or the drawings.
type row struct {
	Label              string
	Top, Map           []mark
	Open, Closed, Head string
}

// theme is a theme of the page: its name and its colours, as tokens.css gives them.
type theme struct {
	Name string
	Vars template.CSS
}

// The states as the page colours them (page.css): the run's serpent in the top line, and a loop's on the map.
var (
	topStates = []mark{{"running", "text", "open"}, {"waiting", "accent", "open"}, {"failed", "crit", "open"}, {"paused", "muted", "open"}, {"done", "ok", "closed"}}
	mapStates = []mark{{"running", "text", "open"}, {"waiting", "accent", "open"}, {"failed", "crit", "open"}, {"to do", "muted", "open"}, {"done", "text", "closed"}}
)

func marks(states []mark, d map[string]string) []mark {
	out := make([]mark, len(states))
	for i, s := range states {
		out[i] = mark{s.Word, s.Colour, d[s.D]}
	}
	return out
}

func rowOf(label string, d map[string]string) row {
	return row{label, marks(topStates, d), marks(mapStates, d), d["open"], d["closed"], d["head"]}
}

var (
	themeBlock = regexp.MustCompile(`:root\[data-theme="(light|dark)"\]\s*\{([^}]*)\}`)
	hexColour  = regexp.MustCompile(`^#[0-9A-Fa-f]{3,8}$`)
)

// themes reads the two themes' colours from tokens.css, so the preview shows what the page shows.
func themes(css string) []theme {
	var out []theme
	for _, m := range themeBlock.FindAllStringSubmatch(css, -1) {
		var vars []string
		for k, v := range declarations(m[2]) {
			if strings.HasPrefix(k, "--") && hexColour.MatchString(v) {
				vars = append(vars, k+":"+v)
			}
		}
		out = append(out, theme{strings.ToUpper(m[1][:1]) + m[1][1:], template.CSS(strings.Join(vars, ";"))})
	}
	return out
}

// previewPage is the preview: the drawings and the page's own serpent, at the sizes the page draws them, in both
// themes, with a button to turn them as the page does when a run writes, and the lines for page.js.
func previewPage(now, yours map[string]string, notes []string, tokens string) []byte {
	var rows []row
	if len(now) == 3 {
		rows = append(rows, rowOf("Now", now))
	}
	rows = append(rows, rowOf("Yours", yours))
	var b bytes.Buffer
	err := previewTemplate.Execute(&b, map[string]any{
		"Themes":  themes(tokens),
		"Rows":    rows,
		"Snippet": snippet(yours),
		"Same":    same(now, yours),
		"Notes":   notes,
	})
	if err != nil {
		panic(err) // the template is this file's, and its data always fits it
	}
	return b.Bytes()
}

var previewTemplate = template.Must(template.New("preview").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>The serpent: preview</title>
<style>
  body { margin: 0; font: 14px/20px system-ui, sans-serif; background: #F4F5F7; color: #0B0D12; }
  header { padding: 24px 32px 8px; max-width: 1200px; }
  h1 { font-size: 24px; line-height: 32px; margin: 0 0 8px; }
  h2 { font-size: 16px; line-height: 24px; margin: 24px 0 8px; }
  h3 { font-size: 13px; line-height: 20px; margin: 0 0 4px; font-weight: 600; color: var(--muted); }
  p { margin: 0 0 8px; max-width: 75ch; }
  button { font: inherit; padding: 6px 14px; border-radius: 6px; border: 1px solid #4F5868; background: #FFFFFF; cursor: pointer; }
  textarea { width: 100%; height: 240px; font: 12px/18px ui-monospace, monospace; box-sizing: border-box; }
  .themes { display: grid; grid-template-columns: repeat(auto-fit, minmax(560px, 1fr)); }
  .theme { background: var(--bg); color: var(--text); padding: 16px 32px 32px; }
  .row { display: flex; align-items: center; gap: 24px; flex-wrap: wrap; margin: 4px 0 12px; }
  .label { width: 48px; color: var(--muted); }
  .item { display: inline-flex; align-items: center; gap: 8px; }
  .item.map { gap: 6px; font-size: 12px; }
  .item svg { flex: none; }
  svg { overflow: visible; }
  .f-text { fill: var(--text); } .f-accent { fill: var(--accent); } .f-crit { fill: var(--crit); }
  .f-muted { fill: var(--muted); } .f-ok { fill: var(--ok); }
  .line { stroke: var(--muted); stroke-width: 1.5px; fill: none; }
  .head { fill: var(--muted); }
  .frame { fill: none; stroke: var(--border); stroke-width: 0.05px; }
  .guide { fill: none; stroke: var(--accent); stroke-width: 0.04px; stroke-dasharray: 0.3 0.3; }
  .big { display: flex; gap: 32px; flex-wrap: wrap; align-items: flex-end; }
  .big figure { margin: 0; }
  .big figcaption { color: var(--muted); font-size: 12px; }
  .notes { color: #4F5868; }
</style>
</head>
<body>
<header>
  <h1>The serpent: preview</h1>
  <p>Each drawing as the graph editor draws it, at the sizes it draws it, in both themes. <b>Now</b> is what the page
  draws today; <b>Yours</b> is what is in <code>docs/serpent</code>. Look most at the small sizes: that is where the
  serpent is seen.</p>
  <p><button type="button" id="turn">Turn</button> turns every ring once, as the page does each time a running run
  writes: one turn clockwise in 700 ms about the middle of its artboard (the dashed cross below).</p>
  {{if .Notes}}<p>To look at, as the tool said:</p><ul class="notes">{{range .Notes}}<li>{{.}}</li>{{end}}</ul>{{end}}
</header>
<div class="themes">
{{range $t := .Themes}}
<section class="theme" style="{{$t.Vars}}">
  <h2>{{$t.Name}}</h2>
  <h3>The run's top line: 20 px, before the state's word</h3>
  {{range $.Rows}}
  <div class="row"><span class="label">{{.Label}}</span>
    {{range .Top}}<span class="item"><svg data-turn width="20" height="20" viewBox="0 0 20 20" aria-hidden="true"><path class="f-{{.Colour}}" d="{{.D}}"/></svg>{{.Word}}</span>{{end}}
  </div>
  {{end}}
  <h3>A loop on the map: 14 px, in the colour of its state</h3>
  {{range $.Rows}}
  <div class="row"><span class="label">{{.Label}}</span>
    {{range .Map}}<span class="item map"><svg data-turn width="14" height="14" viewBox="0 0 20 20" aria-hidden="true"><path class="f-{{.Colour}}" d="{{.D}}"/></svg>{{.Word}}</span>{{end}}
  </div>
  {{end}}
  <h3>A loop's return: the head at 100%, beside the triangle of every other arrow</h3>
  {{range $.Rows}}
  <div class="row"><span class="label">{{.Label}}</span>
    <svg width="160" height="16" viewBox="0 0 160 16" aria-hidden="true"><line class="line" x1="0" y1="8" x2="150" y2="8"/><path class="head" transform="translate(150,4)" d="{{.Head}}"/></svg>
    <svg width="160" height="16" viewBox="0 0 160 16" aria-hidden="true"><line class="line" x1="0" y1="8" x2="152" y2="8"/><path class="head" transform="translate(152,4)" d="M0,0.5 L8,4 L0,7.5 Z"/></svg>
  </div>
  {{end}}
  <h3>Large, to see the drawing: the frame is its artboard, the dashed lines its middle</h3>
  {{range $.Rows}}
  <div class="row"><span class="label">{{.Label}}</span>
    <div class="big">
      <figure><svg data-turn width="160" height="160" viewBox="0 0 20 20" aria-hidden="true"><rect class="frame" x="0" y="0" width="20" height="20"/><path class="f-text" d="{{.Open}}"/><path class="guide" d="M10,0 V20 M0,10 H20"/></svg><figcaption>open</figcaption></figure>
      <figure><svg data-turn width="160" height="160" viewBox="0 0 20 20" aria-hidden="true"><rect class="frame" x="0" y="0" width="20" height="20"/><path class="f-ok" d="{{.Closed}}"/><path class="guide" d="M10,0 V20 M0,10 H20"/></svg><figcaption>closed</figcaption></figure>
      <figure><svg width="160" height="128" viewBox="0 0 10 8" aria-hidden="true"><rect class="frame" x="0" y="0" width="10" height="8"/><path class="head" d="{{.Head}}"/><path class="guide" d="M0,4 H10"/></svg><figcaption>head: its tip on the right edge, on the dashed line</figcaption></figure>
    </div>
  </div>
  {{end}}
</section>
{{end}}
</div>
<header>
  <h2>For page.js</h2>
  {{if .Same}}<p>page.js already draws these three: there is nothing to paste.</p>{{else}}
  <p>Put these three lines in <code>internal/graphserve/serpentart/serpent.js</code>, in place of the lines of
  <code>var SERPENT = {</code> that start the same way. Then run <code>go test ./internal/graphserve/...</code>, which
  checks that the page draws what is in <code>docs/serpent</code>.</p>
  <p><button type="button" id="copy">Copy</button> <span id="copied" class="notes"></span></p>
  <textarea id="lines" readonly>{{.Snippet}}</textarea>{{end}}
</header>
<script>
  document.getElementById('turn').addEventListener('click', function () {
    document.querySelectorAll('[data-turn]').forEach(function (el) {
      el.getAnimations().forEach(function (a) { a.cancel(); });
      el.animate([{ transform: 'rotate(0deg)' }, { transform: 'rotate(360deg)' }],
        { duration: 700, easing: 'cubic-bezier(0.65, 0, 0.35, 1)' });
    });
  });
  var copy = document.getElementById('copy');
  if (copy) copy.addEventListener('click', function () {
    var lines = document.getElementById('lines'), said = document.getElementById('copied');
    lines.select();
    var done = function () { said.textContent = 'Copied.'; };
    if (navigator.clipboard) navigator.clipboard.writeText(lines.value).then(done, function () { document.execCommand('copy'); done(); });
    else { document.execCommand('copy'); done(); }
  });
</script>
</body>
</html>
`))
