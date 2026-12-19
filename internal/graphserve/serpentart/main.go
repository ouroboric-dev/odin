// Command serpentart turns the serpent's drawings into the path data the graph editor draws them from (DESIGN.md,
// The Serpent Rule). docs/serpent/serpent.md says how to draw them and how to use it. From anywhere in the repository:
//
//	go run ./internal/graphserve/serpentart
//
// It reads docs/serpent/open.svg, closed.svg and head.svg, and checks each. It writes docs/serpent/preview.html,
// which shows them as the page draws them, beside the ones the page draws now, in both themes. And it prints the
// three lines of page.js that hold them, to paste in place of the ones there. It changes no file of the page itself.
package main

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// drawing is one of the serpent's three drawings: its name in page.js and in docs/serpent, the box page.js draws it
// in, and what it is.
type drawing struct {
	name  string
	into  box
	about string
}

var drawings = []drawing{
	{"open", box{20, 20}, "the open ring, of every state but done"},
	{"closed", box{20, 20}, "the closed ring, of done"},
	{"head", box{10, 8}, "the head a loop's return arrow ends in"},
}

// The places in the repository this tool reads and writes, from its root.
const (
	artDir    = "docs/serpent"
	pageJS    = "internal/graphserve/serpentart/serpent.js"
	tokensCSS = "internal/graphserve/serpentart/tokens.css"
	preview   = "docs/serpent/preview.html"
)

func main() {
	root, err := repoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	js, err := os.ReadFile(filepath.Join(root, pageJS))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	now := pageSerpent(string(js))
	fmt.Printf("Reading the drawings in %s\n\n", folder(filepath.Join(root, artDir)))
	yours := map[string]string{}
	failed := false
	var told []string
	for _, dr := range drawings {
		fmt.Printf("%s.svg, %s\n", dr.name, dr.about)
		d, notes, err := convertFile(filepath.Join(root, artDir, dr.name+".svg"), dr)
		if err != nil {
			fmt.Printf("  ✗ %s\n\n", err)
			failed = true
			continue
		}
		yours[dr.name] = d
		if len(notes) == 0 {
			fmt.Println("  ✓ read, and nothing to tell")
		} else {
			fmt.Println("  ✓ read. To look at:")
		}
		for _, n := range notes {
			fmt.Printf("  • %s\n", n)
			told = append(told, dr.name+".svg: "+n)
		}
		fmt.Println()
	}
	if failed {
		fmt.Println("Mend the drawing that has a ✗, save it, and run this again. docs/serpent/serpent.md says how.")
		os.Exit(1)
	}
	if yours["open"] == yours["closed"] {
		n := "open.svg and closed.svg are the same drawing: done must look different from every other state, also without colour."
		fmt.Printf("  • %s\n\n", n)
		told = append(told, n)
	}
	tokens, err := os.ReadFile(filepath.Join(root, tokensCSS))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	page := filepath.Join(root, preview)
	if err := os.WriteFile(page, previewPage(now, yours, told, string(tokens)), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("Look at them as the page draws them, beside the ones it draws now:")
	fmt.Printf("  %s\n\n", link(page))
	if same(now, yours) {
		fmt.Println("page.js already draws these three: there is nothing to paste.")
		return
	}
	fmt.Println("When you like what you see, put these three lines in " + pageJS + ", in place of the")
	fmt.Println("lines of `var SERPENT = {` that start the same way (the preview has them too, with a Copy button):")
	fmt.Println()
	fmt.Println(snippet(yours))
}

// convertFile reads one drawing and checks it, as convert does.
func convertFile(file string, dr drawing) (string, []string, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil, fmt.Errorf("there is no %s: save your drawing there, under that name", filepath.Join(artDir, dr.name+".svg"))
	}
	if err != nil {
		return "", nil, err
	}
	return convert(b, dr)
}

// convert is a drawing's path data in page.js's manner, and what a person should look at before using it: what the
// tool left out, and where the drawing will not sit as the page needs it.
func convert(b []byte, dr drawing) (string, []string, error) {
	a, err := readArt(b, dr.into)
	if err != nil {
		return "", nil, err
	}
	notes := a.notes
	lo, hi := bounds(a.subs)
	if lo.x < -0.05 || lo.y < -0.05 || hi.x > dr.into.w+0.05 || hi.y > dr.into.h+0.05 {
		notes = append(notes, "Part of the drawing is outside its artboard, and the page cuts off what is outside: move it in.")
	}
	if n := steps(a.subs); n > 300 {
		notes = append(notes, fmt.Sprintf("It is drawn with %d steps. The page draws it %s px wide at most, where so much detail cannot be seen: simplify the path in your drawing tool (\"Simplify\").", n, num(dr.into.w)))
	}
	if dr.name == "head" {
		if hi.x < dr.into.w-0.3 {
			notes = append(notes, "Its tip does not reach the right edge of the artboard. The arrow ends where the tip is drawn, so the head would stop short of the box it points to.")
		} else if top, bottom := spanAt(a.subs, hi.x); top > 4.3 || bottom < 3.7 {
			notes = append(notes, "Its tip is not at the middle of the right edge (10, 4). The arrow's line runs through the middle, so the head would point off the line.")
		}
		if lo.x > 0.3 {
			notes = append(notes, "It does not start at the left edge of the artboard, so a gap shows between the line and the head.")
		} else if top, bottom := spanAt(a.subs, lo.x); top > 3.4 || bottom < 4.6 {
			notes = append(notes, "Its left end is not about as thick as the line (1.5 px, round the middle of the edge): the line runs into it there.")
		}
	} else {
		if size := math.Max(hi.x-lo.x, hi.y-lo.y); size < 16 {
			notes = append(notes, fmt.Sprintf("It fills only %s of the 20 of its artboard, so it is drawn smaller than the page means: draw it to fill the artboard, with about one unit free at the edges.", num(size)))
		}
		if c := (pt{(lo.x + hi.x) / 2, (lo.y + hi.y) / 2}); math.Hypot(c.x-10, c.y-10) > 1.5 {
			notes = append(notes, fmt.Sprintf("Its middle is at (%s, %s), and the serpent turns about the middle of the artboard (10, 10), so it would wobble as it turns. Press Turn in the preview to see.", num(c.x), num(c.y)))
		}
	}
	return write(a.subs), notes, nil
}

// repoRoot is the repository this runs in: the folder up from here that holds page.js.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, pageJS)); err == nil {
			return dir, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return "", errors.New("run this from inside the odin repository: it did not find " + pageJS)
		}
		dir = up
	}
}

var (
	serpentVar  = regexp.MustCompile(`(?s)\nvar SERPENT = \{\n(.*?)\n\};`)
	serpentLine = regexp.MustCompile(`(?m)^  (open|closed|head): '([^']*)'`)
)

// pageSerpent is the path data of the serpent page.js draws now, by name.
func pageSerpent(js string) map[string]string {
	out := map[string]string{}
	m := serpentVar.FindStringSubmatch(js)
	if m == nil {
		return out
	}
	for _, l := range serpentLine.FindAllStringSubmatch(m[1], -1) {
		out[l[1]] = l[2]
	}
	return out
}

func same(a, b map[string]string) bool {
	for _, dr := range drawings {
		if a[dr.name] != b[dr.name] {
			return false
		}
	}
	return true
}

// snippet is the three lines of page.js that hold the drawings.
func snippet(d map[string]string) string {
	return fmt.Sprintf("  open: '%s',\n  closed: '%s',\n  head: '%s'", d["open"], d["closed"], d["head"])
}

// link is an address a browser opens the file at. In WSL it is the address a Windows browser reaches it by.
func link(file string) string {
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(file)}
	if distro := os.Getenv("WSL_DISTRO_NAME"); distro != "" {
		u.Host = "wsl.localhost"
		u.Path = "/" + distro + u.Path
	}
	return u.String()
}

// folder is how a person finds a folder: in WSL, the address Windows' Explorer and a drawing tool open it by.
func folder(dir string) string {
	if distro := os.Getenv("WSL_DISTRO_NAME"); distro != "" {
		return `\\wsl.localhost\` + distro + strings.ReplaceAll(dir, "/", `\`)
	}
	return dir
}
