package metrics

import (
	"testing"

	"github.com/ouroboric-dev/gungnir"
)

func ev(name gungnir.EventName, node, finding string) gungnir.Event {
	return gungnir.Event{Name: name, Node: node, FindingID: finding}
}

func TestRepairPathNamesTheFindingThatCameFurthest(t *testing.T) {
	t.Parallel()
	raised, fin, closed := gungnir.EventFindingRaised, gungnir.EventNodeFinished, gungnir.EventFindingClosed
	cases := []struct {
		name       string
		events     []gungnir.Event
		finding    string
		node       string
		step       int
		r, x, c    int
		isComplete bool
	}{
		{"second goes further", []gungnir.Event{ev(raised, "a", "F1"), ev(raised, "b", "F2"), ev(fin, "b", ""), ev(closed, "", "F2")}, "F2", "b", stepClosed, 2, 1, 1, true},
		{"second reaches fixed, first only raised", []gungnir.Event{ev(raised, "a", "F1"), ev(raised, "b", "F2"), ev(fin, "b", "")}, "F2", "b", stepFixed, 2, 1, 0, false},
		{"tie names the first raised", []gungnir.Event{ev(raised, "a", "F1"), ev(raised, "b", "F2")}, "F1", "a", stepRaised, 2, 0, 0, false},
		{"tie at closed names the first raised", []gungnir.Event{ev(raised, "a", "F1"), ev(raised, "a", "F2"), ev(fin, "a", ""), ev(closed, "", "F2"), ev(closed, "", "F1")}, "F1", "a", stepClosed, 2, 2, 2, true},
	}
	for _, c := range cases {
		v := RepairPath(c.events)
		if v.Finding != c.finding || v.Node != c.node || v.Step != c.step || v.R != c.r || v.X != c.x || v.C != c.c || v.Complete() != c.isComplete {
			t.Errorf("%s: got %+v", c.name, v)
		}
	}
}
