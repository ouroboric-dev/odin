package delivery

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/metrics"
	"github.com/ouroboric-dev/odin/internal/run"
)

// WaitsOf is what the part at i of the run s in runDir waits for, as last looked at. The run of an older ygg has no lines on record: the one line then
// names the gate file.
func WaitsOf(runDir string, s *run.State, i int) []run.PartWait {
	if p := s.Parts[i]; len(p.Waits) == 0 {
		file := filepath.Join(runDir, "gates", fmt.Sprintf("%s-%d.md", gungnir.GatePartDone, i+1))
		return []run.PartWait{{Repository: p.Repository, Do: "what it waits for is in the file " + metrics.Clean(strconv.Quote(file)) + "."}}
	}
	return s.Parts[i].Waits
}

// Parts is how far each part of the run s is, in the order in which they are built, nil for a run with none (change
// changes-across-repositories, R14). The status and the run view both read it. runDir has the run's delivery.json. What waits, for what,
// and what is merged is what run.json says: no repository is asked.
func Parts(runDir string, s *run.State) ([]schema.RunViewPart, error) {
	if len(s.Parts) == 0 {
		return nil, nil
	}
	entries, err := Recorded(runDir, s.ID)
	if err != nil {
		return nil, err
	}
	next := -1 // the part that waits
	if s.Status == run.StatusStopped && s.PendingGate == gungnir.GatePartDone {
		next = slices.IndexFunc(s.Parts, func(p run.PartRecord) bool { return p.Start == "" })
	}
	var out []schema.RunViewPart
	for i, p := range s.Parts {
		leaf, e := s.Leaves[p.Repository], entries[p.Repository]
		v := schema.RunViewPart{Repository: metrics.Clean(p.Repository), State: schema.PartTodo}
		switch {
		case i == next:
			v.State = schema.PartWaiting
			for _, w := range WaitsOf(runDir, s, i) {
				v.Lines = append(v.Lines, s.WithCode(w.Line()))
			}
		case p.Merged != "":
			v.State = schema.PartMerged
		case p.Start != "" && (e.State == "delivered" && e.Landed == leaf.Landed || !hasLanded(leaf) && allDone(s, p.Repository)): // or it changed nothing
			v.State = schema.PartDelivered
		case p.Start != "":
			v.State = schema.PartBuilding
		}
		if v.State != schema.PartMerged {
			for _, on := range p.On {
				if hasLanded(s.Leaves[on]) && slices.ContainsFunc(s.Parts, func(o run.PartRecord) bool { return o.Repository == on && o.Merged == "" }) {
					v.MergeFirst = append(v.MergeFirst, metrics.Clean(on))
				}
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func hasLanded(leaf run.LeafRecord) bool { return leaf.Landed != "" && leaf.Landed != leaf.Base }

func allDone(s *run.State, repository string) bool {
	return !slices.ContainsFunc(s.Features, func(f schema.FeatureRecord) bool {
		return f.Layer == repository && f.Status != schema.TaskDone
	})
}
