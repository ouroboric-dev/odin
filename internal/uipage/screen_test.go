package uipage

import (
	"errors"
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir/schema"
)

// One screen of a design is checked, and its pages are written, without the other screens (change ui-design-quality,
// spec §4.2): the fanout checks a screen's answer when it comes, before the other screens have answered.

// sharedBy is what the screens of u share: its shells, its recipes and the ids of its screens.
func sharedBy(u schema.UI) Shared {
	sh := Shared{Shells: u.Shells, Components: u.Components}
	for _, s := range u.Screens {
		sh.Screens = append(sh.Screens, s.ID)
	}
	return sh
}

func TestTheFilesOfOneScreenAreTheOnesOfTheWholeDesign(t *testing.T) {
	in := fixture(t)
	u := shelled()
	whole := pagesOf(t, u, in)
	for _, s := range u.Screens {
		files, err := ScreenFiles(in, sharedBy(u), s)
		if err != nil {
			t.Fatalf("ScreenFiles(%s) = %v", s.ID, err)
		}
		mine := map[string]bool{s.ID + ".html": true}
		for _, st := range s.States {
			mine[StatePage(s.ID, st.ID)] = true
		}
		got := map[string]string{}
		for _, f := range files {
			if _, twice := got[f.Path]; twice {
				t.Errorf("the files of %s hold %s twice", s.ID, f.Path)
			}
			got[f.Path] = string(f.Data)
		}
		for name, want := range whole {
			page, ok := got[name]
			switch {
			case strings.HasSuffix(name, ".html") && !mine[name]:
				if ok {
					t.Errorf("the files of %s hold %s, the page of another screen", s.ID, name)
				}
			case !ok:
				t.Errorf("the files of %s lack %s", s.ID, name)
			case page != want:
				t.Errorf("%s of the screen %s alone is not the one of the whole design:\n%s\nwant:\n%s", name, s.ID, page, want)
			}
		}
		for name := range got {
			if _, ok := whole[name]; !ok {
				t.Errorf("only the files of %s alone hold %s", s.ID, name)
			}
		}
		if len(got) != len(whole)-(4-len(mine)) {
			t.Errorf("the files of %s are %d, want the %d of the design without the pages of the other screens", s.ID, len(got), len(whole)-(4-len(mine)))
		}
	}
	// The proof reaches a state's page, with the shell of its screen and the link to the screen marked.
	if page := whole["viewer.expired.html"]; !strings.Contains(page, `<a href="viewer.html#top" aria-current="page">A photo</a>`) || !strings.Contains(page, "<footer>") {
		t.Errorf("viewer.expired.html holds no shell with its link marked:\n%s", page)
	}
}

func TestOneScreenIsCheckedWithoutTheOthers(t *testing.T) {
	in := fixture(t)
	u := shelled()
	for _, s := range u.Screens {
		if got := CheckScreen(in, sharedBy(u), s); len(got) != 0 {
			t.Errorf("CheckScreen(%s) = %q, want no problem", s.ID, got)
		}
	}

	// A link goes to any screen of the outline, answered or not: the ids are the outline's.
	linked := u.Screens[1]
	linked.Prototype = framed(`<a class="ds-link" href="account.html">Your account</a>`)
	outline := sharedBy(u)
	outline.Screens = append(outline.Screens, "account")
	if got := CheckScreen(in, outline, linked); len(got) != 0 {
		t.Errorf("a link to a screen of the outline that has no answer yet is refused: %q", got)
	}
	if got := strings.Join(CheckScreen(in, sharedBy(u), linked), "\n"); !strings.Contains(got, "/prototype: ") || !strings.Contains(got, "account.html") {
		t.Errorf("a link to no screen of the outline: CheckScreen() = %q, want it refused by its place in the screen", got)
	}

	// What Check refuses in a screen, CheckScreen refuses in the same words, from the place in the screen, and
	// ScreenFiles writes no page of it.
	for name, change := range map[string]func(*schema.Screen){
		"a script":           func(s *schema.Screen) { s.Prototype = framed(`<script>alert(1)</script>`) },
		"a class of its own": func(s *schema.Screen) { s.Prototype = framed(`<p class="hero">One photo.</p>`) },
		"two mains":          func(s *schema.Screen) { s.Prototype = framed(`<p>One.</p>`) + framed(`<p>Two.</p>`) },
		"a state that leaves": func(s *schema.Screen) {
			s.States[0].Prototype = `<main class="ds-page made-up"><script>alert(1)</script></main>`
		},
		"a shell the list lacks":     func(s *schema.Screen) { s.Shell = "signed-out" },
		"a listed component no show": func(s *schema.Screen) { s.ProductComponents = []string{"photo-grid"} },
		"a mark the company lacks": func(s *schema.Screen) {
			s.Prototype = framed(`<img class="ds-image" src="logo/mark.svg" alt="Example Studio"/>`)
		},
		"a screen and a state at one": func(s *schema.Screen) {
			s.Prototype, s.States[0].Prototype = `<main><p>x</p></main>`, framed(`<a href="cart.html">x</a>`)
		},
	} {
		bad := shelled()
		change(&bad.Screens[1])
		want := strings.Split(problemsOf(t, bad, in), "\n")
		got := CheckScreen(in, sharedBy(bad), bad.Screens[1])
		if len(got) == 0 || len(got) != len(want) {
			t.Errorf("%s: CheckScreen() = %q, want the %d problems of Check: %q", name, got, len(want), want)
			continue
		}
		for i := range got {
			if "/screens/1"+got[i] != want[i] {
				t.Errorf("%s: problem %d = %q, want %q without /screens/1", name, i, got[i], want[i])
			}
		}
		files, err := ScreenFiles(in, sharedBy(bad), bad.Screens[1])
		var ve *schema.ValidationError
		if !errors.As(err, &ve) || len(files) != 0 || strings.Join(ve.Errors, "\n") != strings.Join(got, "\n") {
			t.Errorf("%s: ScreenFiles() = %d files, %v; want no file and the problems of CheckScreen", name, len(files), err)
		}
	}

	// A problem of another screen is not this screen's.
	bad := shelled()
	bad.Screens[0].Prototype = framed(`<script>alert(1)</script>`)
	if got := CheckScreen(in, sharedBy(bad), bad.Screens[1]); len(got) != 0 {
		t.Errorf("the viewer is refused for the home's script: %q", got)
	}
}

// The pages of one screen load recipes.css and stand in their shell, so ScreenFiles writes none with a recipe or a
// shell that Files refuses. Neither is the screen's to mend, so CheckScreen does not list them.
func TestTheFilesOfOneScreenAreNotWrittenWithARecipeOrAShellThatIsRefused(t *testing.T) {
	in := fixture(t)
	for name, c := range map[string]struct {
		change func(*schema.UI)
		want   string
	}{
		"a layout value that swallows the rules after it": {func(u *schema.UI) { u.Components[0].Parts[0].Layout[0].Value = "grid /*" }, "/components/0/parts/0/layout/0/value"},
		"a token the design input does not set":           {func(u *schema.UI) { u.Components[0].Parts[0].Tokens[0].Tokens = []string{"--space-42"} }, "--space-42"},
		"a shell with a script":                           {func(u *schema.UI) { u.Shells[0].Header = `<script>alert(1)</script>` }, "/shells/0/header"},
	} {
		bad := shelled()
		c.change(&bad)
		if got := CheckScreen(in, sharedBy(bad), bad.Screens[1]); len(got) != 0 {
			t.Errorf("%s: CheckScreen() = %q, want nothing of the screen's", name, got)
		}
		files, err := ScreenFiles(in, sharedBy(bad), bad.Screens[1])
		if err == nil || len(files) != 0 || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: ScreenFiles() = %d files, %v; want no file and an error naming %s", name, len(files), err, c.want)
		}
	}
}
