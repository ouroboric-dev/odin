package runview

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/graphmap"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// Reader keeps what it read of each run's ledger (spec §3.7), for at most max runs, so a poll reads only the lines
// that are new. It also keeps the pinned pack's answer while the pack's files have not changed, and what List read
// of each run.json. It is safe for use by several requests at once; it serves one at a time.
type Reader struct {
	mu     sync.Mutex
	max    int
	tick   uint64
	runs   map[string]*runRead           // by the run's folder, absolute
	listed map[string]map[string]*listed // by the project, then the run's id
}

// runRead is what the Reader keeps of one run.
type runRead struct {
	used   uint64      // the Reader's tick when the run was last asked for
	info   fs.FileInfo // the ledger's, at the last read: its device and inode
	offset int64       // after the last whole line read
	events []gungnir.Event
	ledger schema.RunViewLedger
	pack   *packRead
}

// NewReader is a Reader that keeps at most max runs (at least one).
func NewReader(max int) *Reader {
	if max < 1 {
		max = 1
	}
	return &Reader{max: max, runs: map[string]*runRead{}, listed: map[string]map[string]*listed{}}
}

// View is Build, reading only the ledger's lines that are new since the last View of the same run.
func (r *Reader) View(dir string) (*schema.RunView, error) {
	at, err := locate(dir)
	if err != nil {
		return nil, err
	}
	st, err := readState(at)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	k := r.keep(at.dir)
	if err := k.readLedger(at); err != nil {
		delete(r.runs, at.dir)
		return nil, err
	}
	pack, g := k.packOf(st)
	in := input{state: st, events: slices.Clip(k.events), ledger: k.ledger, pack: pack, graph: g, lock: "unknown"}
	if held, known := lockHeld(filepath.Join(at.dir, "lock")); known && held {
		in.lock = "held"
	} else if known {
		in.lock = "free"
	}
	v := view(in)
	if w := v.Waiting; w != nil && w.File != "" {
		w.Text, w.Error = gateText(at, w.File)
	}
	return v, nil
}

// PackDir gives the folder of the pack the run in dir pinned, checked as spec §3.7 says: absolute, not a symbolic
// link, a folder with a pack.yaml. A pack that is not there wraps fs.ErrNotExist.
func (r *Reader) PackDir(dir string) (string, error) {
	at, err := locate(dir)
	if err != nil {
		return "", err
	}
	st, err := readState(at)
	if err != nil {
		return "", err
	}
	if _, err := checkPackDir(st.GraphDir); err != nil {
		return "", fmt.Errorf("the pack run %s pinned: %w", st.ID, err)
	}
	return st.GraphDir, nil
}

// keep is the run's kept read, made when it has none: the run read longest ago is dropped when max are kept.
func (r *Reader) keep(dir string) *runRead {
	r.tick++
	k := r.runs[dir]
	if k == nil {
		for len(r.runs) >= r.max {
			oldest := ""
			for d, o := range r.runs {
				if oldest == "" || o.used < r.runs[oldest].used {
					oldest = d
				}
			}
			delete(r.runs, oldest)
		}
		k = &runRead{}
		r.runs[dir] = k
	}
	k.used = r.tick
	return k
}

// runAt is a run folder: <project>/.factory/runs/<id>.
type runAt struct {
	project, id string
	dir         string // absolute
}

// rel is the path of name in the run folder, from the project.
func (a runAt) rel(name string) string { return filepath.Join(".factory", "runs", a.id, name) }

// locate gives the project and the id of the run folder dir. A folder whose name is not a run id is no run: its error
// wraps fs.ErrNotExist.
func locate(dir string) (runAt, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return runAt{}, err
	}
	runs := filepath.Dir(abs)
	factory := filepath.Dir(runs)
	if filepath.Base(runs) != "runs" || filepath.Base(factory) != ".factory" {
		return runAt{}, fmt.Errorf("%s is not a run folder: a run folder is <project>/.factory/runs/<id>", abs)
	}
	id := filepath.Base(abs)
	if !run.ValidID(id) {
		return runAt{}, fmt.Errorf("%s: %q is not a run id: %w", abs, id, fs.ErrNotExist)
	}
	return runAt{project: filepath.Dir(factory), id: id, dir: abs}, nil
}

// readState reads the run's run.json, at most 16 MiB, and refuses what run.LoadState refuses.
func readState(at runAt) (*run.State, error) {
	f, err := openIn(at.project, at.rel("run.json"), maxState)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := readAll(f, filepath.Join(at.dir, "run.json"), maxState)
	if err != nil {
		return nil, err
	}
	return run.ParseState(at.dir, b)
}

// readLedger reads the ledger's lines that are new since the last read: from the offset after the last whole line
// to the end. A last line with no line break is not read until it is whole. A ledger that is shorter than the offset,
// or is another file, is read again from the start; no ledger is a ledger with no line.
func (k *runRead) readLedger(at runAt) error {
	f, err := openIn(at.project, at.rel("ledger.jsonl"), maxLedger)
	if errors.Is(err, fs.ErrNotExist) {
		*k = runRead{used: k.used, pack: k.pack}
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if k.info == nil || !os.SameFile(k.info, info) || info.Size() < k.offset {
		*k = runRead{used: k.used, pack: k.pack}
	}
	k.info = info
	if info.Size() == k.offset {
		return nil
	}
	if _, err := f.Seek(k.offset, io.SeekStart); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxLedger-k.offset+1))
	if err != nil {
		return err
	}
	if k.offset+int64(len(data)) > maxLedger {
		return tooLarge(filepath.Join(at.dir, "ledger.jsonl"), maxLedger)
	}
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		return nil
	}
	for l := range bytes.SplitSeq(data[:end], []byte("\n")) {
		k.ledger.Lines++
		var e gungnir.Event
		if len(l) > maxLine || json.Unmarshal(l, &e) != nil {
			k.ledger.Unreadable++
			if k.ledger.FirstUnreadable == 0 {
				k.ledger.FirstUnreadable = k.ledger.Lines
			}
			continue
		}
		k.events = append(k.events, e)
	}
	k.offset += int64(end + 1)
	return nil
}

// gateText reads the gate file the run waits at: a file of the run's gates folder, at most 1 MiB, with no link on its
// path, as UTF-8 text. It gives the text, or why there is none.
func gateText(at runAt, file string) (text, why string) {
	rel := filepath.Clean(filepath.FromSlash(file))
	if !filepath.IsLocal(rel) || !strings.HasPrefix(rel, "gates"+string(filepath.Separator)) {
		return "", metrics.Clean(fmt.Sprintf("the gate file %s is not a file of the run's gates folder", file))
	}
	f, err := openIn(at.project, at.rel(rel), maxGate)
	if err != nil {
		return "", metrics.Clean(err.Error())
	}
	defer f.Close()
	b, err := readAll(f, filepath.Join(at.dir, rel), maxGate)
	if err != nil {
		return "", metrics.Clean(err.Error())
	}
	if !utf8.Valid(b) {
		return "", metrics.Clean(fmt.Sprintf("the gate file %s is not UTF-8 text", file))
	}
	return string(b), ""
}

// packRead is what the pinned pack gave, read through the graph editor's reader, and the Lstat of its pack.yaml and
// graph file taken before the read.
type packRead struct {
	dir, file   string      // the pack's folder, and its graph file's path in it
	pack, graph fs.FileInfo // the Lstat of pack.yaml and of the graph file before the read; nil: not to keep
	version     string
	sha         string        // the graph file's SHA-256
	g           *schema.Graph // nil when the pack is refused
	refusal     error
}

// stamp is the Lstat of the pack's pack.yaml and of its graph file file, or nil.
func stamp(dir, file string) (pack, graph fs.FileInfo) {
	if file == "" {
		return nil, nil
	}
	p, err := os.Lstat(filepath.Join(dir, "pack.yaml"))
	if err != nil {
		return nil, nil
	}
	g, err := os.Lstat(filepath.Join(dir, file))
	if err != nil {
		return nil, nil
	}
	return p, g
}

// unchanged says that a and b are the same file, of the same size and time.
func unchanged(a, b fs.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// loadPack reads the pack in dir through the graph editor's reader: graphmap.GraphText and schema.ParseGraph for the
// graph, and graphmap.Build for the map (spec §3.7). file is the graph file's path in the pack as the last read gave
// it, or "": the pack's files are looked at before the read, and the answer is kept while they do not change. A test
// replaces it to count the reads.
var loadPack = readPackDir

func readPackDir(dir, file string) *packRead {
	if file == "" {
		// The graph file's path is in pack.yaml: a first read learns it, so the files are looked at before the read.
		if pk, _, _ := graphmap.GraphText(dir); pk != nil {
			file = pk.Graph
		}
	}
	p := &packRead{dir: dir}
	p.pack, p.graph = stamp(dir, file)
	pk, text, err := graphmap.GraphText(dir)
	if err != nil {
		p.refusal = err
		if pk == nil || pk.Graph != file {
			p.pack, p.graph = nil, nil
		}
		return p
	}
	p.file, p.version = pk.Graph, pk.Version
	if p.file != file {
		p.pack, p.graph = nil, nil
	}
	sum := sha256.Sum256(text)
	p.sha = hex.EncodeToString(sum[:])
	g, err := schema.ParseGraph(filepath.Join(dir, pk.Graph), text)
	if err != nil {
		p.refusal = err
		return p
	}
	gv, err := graphmap.Build(dir)
	switch {
	case err != nil:
		p.refusal = err
	case !gv.Verdict.Contract.OK:
		p.refusal = errors.New(gv.Verdict.Contract.Refusal)
	default:
		p.g = g
	}
	return p
}

// packOf is the pack the run pinned, and whether it is still the same (spec §3.5, §3.7). The graph is nil when the
// pack is missing or refused. The pack is read again only when its pack.yaml or its graph file changed.
func (k *runRead) packOf(st *run.State) (schema.RunViewPack, *schema.Graph) {
	p := schema.RunViewPack{Name: st.Graph, Version: st.GraphVersion, Dir: st.GraphDir}
	if state, err := checkPackDir(st.GraphDir); err != nil {
		p.State, p.Error = state, metrics.Clean(err.Error())
		k.pack = nil
		return p, nil
	}
	c := k.pack
	if c == nil || c.dir != st.GraphDir || c.pack == nil {
		c = nil
	} else if pack, graph := stamp(c.dir, c.file); !unchanged(pack, c.pack) || !unchanged(graph, c.graph) {
		c = nil
	}
	if c == nil {
		file := ""
		if k.pack != nil && k.pack.dir == st.GraphDir {
			file = k.pack.file
		}
		c = loadPack(st.GraphDir, file)
		k.pack = c
	}
	if c.refusal != nil {
		p.State, p.Error = "refused", metrics.Clean(c.refusal.Error())
		return p, nil
	}
	var changed []string
	if c.version != st.GraphVersion {
		changed = append(changed, fmt.Sprintf("the pack's version is %s; the run pinned %s", c.version, st.GraphVersion))
	}
	if c.sha != st.GraphSHA256 {
		changed = append(changed, fmt.Sprintf("its graph file %s is not the one the run pinned", c.file))
	}
	p.State = "same"
	if len(changed) > 0 {
		p.State, p.Error = "changed", metrics.Clean(strings.Join(changed, "; "))
	}
	return p, c.g
}

// checkPackDir checks the pack's folder as spec §3.7 says. It gives "missing" for no folder or no pack.yaml, with an
// error that wraps fs.ErrNotExist, and "refused" for a folder that is not absolute, is a symbolic link or is not a
// folder.
func checkPackDir(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "refused", fmt.Errorf("graph_dir %q is not an absolute path", dir)
	}
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "missing", err
	case err != nil:
		return "refused", err
	case info.Mode()&fs.ModeSymlink != 0:
		return "refused", fmt.Errorf("%s is a symbolic link: the graph editor reads only a folder of the pack", dir)
	case !info.IsDir():
		return "refused", fmt.Errorf("%s is not a folder", dir)
	}
	if _, err := os.Lstat(filepath.Join(dir, "pack.yaml")); errors.Is(err, fs.ErrNotExist) {
		return "missing", err
	}
	return "", nil
}
