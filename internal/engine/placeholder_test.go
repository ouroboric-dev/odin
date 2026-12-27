package engine

import (
	"testing"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/gateway"
)

// The gateway may still add to the lists of the report that it returned, so the placeholder is cut in copies of them.
func TestThePlaceholderIsCutInACopyOfTheReport(t *testing.T) {
	t.Parallel()
	mine := gateway.Report{Refused: []gateway.Answer{{Path: "/a-ph"}}, CountFailed: []gateway.Answer{{Model: "m-ph"}}}
	_, _, got := withoutPlaceholder("ph", gungnir.Result{}, nil, mine)
	if got.Refused[0].Path != "/a-[placeholder]" || got.CountFailed[0].Model != "m-[placeholder]" {
		t.Errorf("the report still has the placeholder: %+v", got)
	}
	if mine.Refused[0].Path != "/a-ph" || mine.CountFailed[0].Model != "m-ph" {
		t.Errorf("the report of the gateway was changed: %+v", mine)
	}
}
