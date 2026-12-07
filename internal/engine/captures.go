package engine

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/ouroboric-dev/gleipnir/checks"
	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/run"
	"github.com/ouroboric-dev/odin/internal/uipage"
)

// The capture of a task's screens (spec §9.5, "Screens, capture" and "Screens, evidence"; change reviewer screenshots).
// The rung that photographs them is the leaf's pack's leaf.captures. Odin gives it the task's views in YGG_SCREENS,
// from the run's record and never from the leaf, and writes the prototype pages into the leaf's input folder for
// the length of that one command. After the rung passes, Odin reads each expected file by a name that it built
// itself, refuses anything out of bounds, and keeps the pictures in the run folder. It never asks the sandbox what
// the folder holds: a file nobody asked for is never taken.

const (
	// CapturesDir is the folder of the sandbox the capture rung writes its pictures to, and CapturesEnv names it to the
	// rung. ScreensEnv holds the task's views, a JSON list of captureView.
	CapturesDir = "/tmp/ygg-captures"
	CapturesEnv = "YGG_CAPTURES"
	ScreensEnv  = "YGG_SCREENS"

	// The bounds of a picture and of a task's pictures, and of a picture's size in pixels (a width of 1280 and a
	// height of 1600 under a caption of 32).
	maxPicture    = 2 << 20
	maxPictures   = 18 << 20
	maxPicWidth   = 1280
	maxPicHeight  = 1632
	capturePrefix = "captures" // the folder of the run's kept pictures: captures/<node>/<attempt>/
	// prototypesFolder is the folder of the leaf's input folder where the capture rung looks for the prototype pages,
	// as .ygg-inputs/ui-design/ui/ (its default), and manifestName the file in the kept folder that says what it holds.
	prototypesFolder = "ui-design"
	manifestName     = "manifest.json"
)

// The modes and the widths of a picture, in the order the reviewers read them.
var (
	captureModes  = []string{"light", "dark"}
	captureWidths = []int{390, 820, 1280}
	captureSides  = []string{"built", "prototype"}
)

// captureView is a view as the capture rung reads it from YGG_SCREENS: a screen, or a failure state of one, the path of
// the app that shows it, the file of its prototype under .ygg-inputs/ui-design/ui/, and, for a state, the answer
// of the contract that brings it about.
type captureView struct {
	ID        string             `json:"id"`
	State     string             `json:"state,omitempty"`
	Address   string             `json:"address"`
	Prototype string             `json:"prototype"`
	Answer    *schema.ViewAnswer `json:"answer,omitempty"`
}

// pictureEntry is one picture of a view: the name the rung writes and what it shows, in the order the reviewers read them.
type pictureEntry struct {
	Name    string `json:"-"`
	Picture string `json:"picture,omitempty"` // where the picture is in the reviewer's leaf; set by the section
	Screen  string `json:"screen"`
	State   string `json:"state"` // "" is the screen's success state
	Address string `json:"address"`
	Mode    string `json:"mode"`
	Width   int    `json:"width"`
	Side    string `json:"side"`
}

// pictureEntries are the pictures of views, in the order the reviewers read them: each view, then each mode, each
// width, the built picture then its prototype's. The rung writes <screen>.<state or _>.<mode>.<width>.<side>.png.
func pictureEntries(vs []captureView) []pictureEntry {
	var es []pictureEntry
	for _, v := range vs {
		state := v.State
		if state == "" {
			state = "_"
		}
		for _, m := range captureModes {
			for _, w := range captureWidths {
				for _, side := range captureSides {
					es = append(es, pictureEntry{Name: v.ID + "." + state + "." + m + "." + strconv.Itoa(w) + "." + side + ".png",
						Screen: v.ID, State: v.State, Address: v.Address, Mode: m, Width: w, Side: side})
				}
			}
		}
	}
	return es
}

// pictureNames are the names of the pictures of views, in the order of pictureEntries.
func pictureNames(vs []captureView) []string {
	var names []string
	for _, e := range pictureEntries(vs) {
		names = append(names, e.Name)
	}
	return names
}

// capturePlan is what the capture rung of one attempt needs, from the run's record.
type capturePlan struct {
	views  []captureView
	names  []string
	ui     schema.UI
	uiNode string
}

// planCapture is the plan of the capture of task node n, nil when the task lists no screen or the node works for none.
func planCapture(r *run.Run, n schema.Node) (*capturePlan, error) {
	i := slices.IndexFunc(r.State.Features, func(f schema.FeatureRecord) bool { return n.Task != "" && f.Slug() == n.Task })
	if i < 0 || len(r.State.Features[i].Screens) == 0 {
		return nil, nil
	}
	node, err := keptUINode(r, n)
	if err != nil {
		return nil, err
	}
	u, err := loadOutput[schema.UI](r, node)
	if err != nil {
		return nil, &nodeFailure{err}
	}
	p := &capturePlan{ui: u, uiNode: node}
	for _, v := range r.State.Features[i].Screens {
		j := slices.IndexFunc(u.Screens, func(s schema.Screen) bool { return s.ID == v.Screen })
		if j < 0 {
			return nil, &nodeFailure{fmt.Errorf("the task lists the view %s, which is not in the UI design", v.Screen)}
		}
		cv := captureView{ID: v.Screen, State: v.State, Address: u.Screens[j].Address, Prototype: v.Screen + ".html"}
		if v.State != "" {
			// Only a failure state is captured (spec §4.2): a state of the design only has no answer that brings it about.
			if !slices.ContainsFunc(u.Screens[j].States, func(st schema.State) bool { return st.ID == v.State && st.IsFailure() }) {
				return nil, &nodeFailure{fmt.Errorf("the task lists the view %s/%s, which is not a failure state of the UI design", v.Screen, v.State)}
			}
			if v.Answer == nil {
				return nil, &nodeFailure{fmt.Errorf("the view %s/%s names no answer", v.Screen, v.State)}
			}
			cv.Prototype, cv.Answer = uipage.StatePage(v.Screen, v.State), v.Answer
		}
		p.views = append(p.views, cv)
	}
	p.names = pictureNames(p.views)
	return p, nil
}

// keptUINode is the node whose UI design the task's screens come from: one of n's inputs when it declares one, and
// otherwise the only UI design the run keeps.
func keptUINode(r *run.Run, n schema.Node) (string, error) {
	var found []string
	for id, ref := range r.State.Outputs {
		if schema.Contract(ref.Contract) == schema.ContractUI {
			found = append(found, id)
		}
	}
	slices.Sort(found)
	for _, in := range n.Input {
		if slices.Contains(found, in) {
			return in, nil
		}
	}
	if len(found) != 1 {
		return "", &nodeFailure{fmt.Errorf("the task lists screens, and the run keeps %d UI designs to read them from", len(found))}
	}
	return found[0], nil
}

// writePrototypes puts the prototype pages of the design, and what they load, into the leaf's input folder where the
// capture rung reads them. The folder is emptied first and the caller removes it after the rung (dropInputs).
func (p *capturePlan) writePrototypes(r *run.Run, n schema.Node) error {
	files, err := inputFiles(r, n)
	if err != nil {
		return &nodeFailure{err}
	}
	if r.Setup.Design == nil {
		return &nodeFailure{errors.New("the run has no design input to build its prototypes from")}
	}
	pageFiles, err := uipage.Files(p.ui, r.Setup.Design)
	if err != nil {
		return &nodeFailure{err}
	}
	var pages []document
	for _, f := range pageFiles {
		pages = append(pages, document{path.Join(prototypes, f.Path), f.Data})
	}
	if _, err := files.writeFolder(prototypesFolder, pages); err != nil {
		return &nodeFailure{err}
	}
	return nil
}

// leafHead is the commit that leaf repo stands at.
func leafHead(ctx context.Context, r *run.Run, repo string) (string, error) {
	l, err := r.Leaf(repo)
	if err != nil {
		return "", err
	}
	return l.Git(ctx, "rev-parse", "HEAD")
}

// capturedFile is a kept picture: its name, its hash, its size and its size in pixels.
type capturedFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// captureManifest says what a kept folder holds: the node and attempt, the commit the pictures were taken from, the
// views, and each picture with its hash, in the order the reviewers read them.
type captureManifest struct {
	Node    string         `json:"node"`
	Attempt int            `json:"attempt"`
	Commit  string         `json:"commit"`
	Views   []captureView  `json:"views"`
	Files   []capturedFile `json:"files"`
}

// pictureSize checks that data is a PNG within bounds and returns its size in pixels: the signature, then an IHDR
// chunk, whose width and height are bounded. A PNG is never decoded.
func pictureSize(data []byte) (w, h int, err error) {
	const signature = "\x89PNG\r\n\x1a\n"
	switch {
	case len(data) > maxPicture:
		return 0, 0, fmt.Errorf("is over the limit of %d bytes", maxPicture)
	case len(data) < len(signature)+8+13 || string(data[:len(signature)]) != signature:
		return 0, 0, errors.New("is not a PNG (its signature is wrong)")
	case binary.BigEndian.Uint32(data[8:12]) != 13 || string(data[12:16]) != "IHDR":
		return 0, 0, errors.New("is not a PNG (its first chunk is not an IHDR)")
	}
	width, height := binary.BigEndian.Uint32(data[16:20]), binary.BigEndian.Uint32(data[20:24])
	switch {
	case width == 0 || height == 0:
		return 0, 0, errors.New("has no size")
	case width > maxPicWidth:
		return 0, 0, fmt.Errorf("is %d pixels wide, wider than %d", width, maxPicWidth)
	case height > maxPicHeight:
		return 0, 0, fmt.Errorf("is %d pixels high, higher than %d", height, maxPicHeight)
	}
	return int(width), int(height), nil
}

// keepCaptures validates the files that the passed rung left, as Result.Files holds them by name, and keeps them
// with a manifest in the run folder, under the node and the attempt, replacing what an earlier capture of the attempt
// kept. A picture out of bounds, or a file that is missing, keeps nothing and is a failure of the node. It returns
// the manifest.
func (p *capturePlan) keepCaptures(r *run.Run, n schema.Node, attempt int, commit string, got map[string][]byte) (*captureManifest, error) {
	m := &captureManifest{Node: n.ID, Attempt: attempt, Commit: commit, Views: p.views}
	for _, name := range p.names {
		data, ok := got[name]
		if !ok {
			return nil, &nodeFailure{fmt.Errorf("the capture of %s, attempt %d, is refused: the picture %s is missing", n.ID, attempt, name)}
		}
		w, h, err := pictureSize(data)
		if err != nil {
			return nil, &nodeFailure{fmt.Errorf("the capture of %s, attempt %d, is refused: the picture %s %v", n.ID, attempt, name, err)}
		}
		sum := sha256.Sum256(data)
		m.Files = append(m.Files, capturedFile{Name: name, SHA256: hex.EncodeToString(sum[:]), Bytes: len(data), Width: w, Height: h})
	}
	if err := writeKept(keptDir(r, n.ID, attempt), m, m.Files, got); err != nil {
		return nil, err
	}
	return m, nil
}

// keptDir is where the pictures of node's attempt are kept, in the run folder.
func keptDir(r *run.Run, node string, attempt int) string {
	return filepath.Join(r.Dir, capturePrefix, node, strconv.Itoa(attempt))
}

// writeKept writes the pictures files, whose bytes got holds by name, and then the manifest m, which lists them, into a
// folder made new for them, which then takes the place of dir. It is the one way a kept folder is written: the capture
// rung's and the measured check's (renders.go).
func writeKept(dir string, m any, files []capturedFile, got map[string][]byte) error {
	tmp := dir + ".new"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(tmp, f.Name), got[f.Name], 0o644); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(tmp, manifestName), append(raw, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(tmp, dir)
}

// keptCaptures reads the pictures that node's attempt kept, and checks them against the manifest: it holds
// exactly the pictures the manifest names, each of the hash it says, and it is of commit. A resume that finds it
// otherwise captures again.
func keptCaptures(r *run.Run, n schema.Node, attempt int, commit string) (*captureManifest, error) {
	m, _, err := readKept(r, n, attempt, commit)
	return m, err
}

// readKept is keptCaptures that also returns the bytes of each picture, by name, as they were checked.
func readKept(r *run.Run, n schema.Node, attempt int, commit string) (*captureManifest, map[string][]byte, error) {
	of := fmt.Sprintf("%s, attempt %d", n.ID, attempt)
	return readKeptDir(keptDir(r, n.ID, attempt), of, func(m *captureManifest) ([]capturedFile, error) {
		if m.Commit != commit {
			return nil, fmt.Errorf("the kept pictures of %s are of the commit %s, not %s", of, m.Commit, commit)
		}
		return m.Files, nil
	})
}

// readKeptDir reads the kept folder dir, which a message calls of: its manifest, a document of M, and each picture
// that files lists from it, by name, as it was checked. The folder holds exactly those pictures and the
// manifest, and each picture has the hash the manifest says: a picture that is missing or changed, and a file the
// manifest does not name, are errors. files may refuse the manifest for what else it says.
func readKeptDir[M any](dir, of string, files func(*M) ([]capturedFile, error)) (*M, map[string][]byte, error) {
	raw, err := os.ReadFile(filepath.Join(dir, manifestName))
	if err != nil {
		return nil, nil, fmt.Errorf("the kept pictures of %s: %w", of, err)
	}
	var m M
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, nil, fmt.Errorf("the kept pictures of %s: %w", of, err)
	}
	listed, err := files(&m)
	if err != nil {
		return nil, nil, err
	}
	got := map[string][]byte{}
	for _, f := range listed {
		if path.Base(f.Name) != f.Name || f.Name == manifestName {
			return nil, nil, fmt.Errorf("the manifest of %s names %q", of, f.Name)
		}
		data, err := os.ReadFile(filepath.Join(dir, f.Name))
		if err != nil {
			return nil, nil, fmt.Errorf("the kept pictures of %s: %w", of, err)
		}
		if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != f.SHA256 {
			return nil, nil, fmt.Errorf("the kept picture %s of %s, is not the one that was kept", f.Name, of)
		}
		got[f.Name] = data
	}
	if es, err := os.ReadDir(dir); err != nil || len(es) != len(listed)+1 {
		return nil, nil, fmt.Errorf("the kept folder of %s, holds files that the manifest does not name", of)
	}
	return &m, got, nil
}

// captureSpec is the check spec of the capture rung: the typed rung, and the bounded read of each expected picture.
func (p *capturePlan) captureSpec(name string, argv []string) checks.Spec {
	return checks.Spec{Name: name, Argv: argv, Timeout: ExecTimeout, Typed: true,
		ReadDir: CapturesDir, ReadFiles: p.names, MaxFile: maxPicture, MaxTotal: maxPictures}
}

// env is what the capture rung is given: the task's views and the folder it writes to.
func (p *capturePlan) env() (map[string]string, error) {
	raw, err := json.Marshal(p.views)
	if err != nil {
		return nil, err
	}
	return map[string]string{ScreensEnv: string(raw), CapturesEnv: CapturesDir}, nil
}

// logCapture writes the capture to the ledger: how many pictures, of which commit, and where they are.
func logCapture(r *run.Run, n schema.Node, check string, attempt int, m *captureManifest) error {
	return r.Log(gungnir.Event{Name: gungnir.EventCheckResult, Node: n.ID, Attempt: attempt, Commit: m.Commit,
		Result: fmt.Sprintf("%s: kept %d pictures", check, len(m.Files)),
		Note:   "in " + filepath.ToSlash(filepath.Join(capturePrefix, n.ID, strconv.Itoa(attempt))) + "/" + manifestName})
}
