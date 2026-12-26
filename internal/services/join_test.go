package services

import (
	"strings"
	"testing"

	"github.com/ouroboric-dev/gungnir"
)

func TestJoin(t *testing.T) {
	t.Parallel()
	pg, s3 := gungnir.Service{Name: "postgres", Image: "pg:1"}, gungnir.Service{Name: "s3", Image: "s3:1"}
	got, err := Join([]Set{{"the shop", []gungnir.Service{s3, pg}}, {"the company", []gungnir.Service{pg}}})
	if err != nil || len(got) != 2 || got[0].Name != "postgres" || got[1].Name != "s3" {
		t.Errorf("Join() = %+v, %v; want postgres once, then s3", got, err)
	}
	other := pg
	other.Image = "pg:2"
	_, err = Join([]Set{{"the shop", []gungnir.Service{pg}}, {"the company", []gungnir.Service{other}}})
	if err == nil || !strings.Contains(err.Error(), "two different services named postgres") || !strings.Contains(err.Error(), "the shop") || !strings.Contains(err.Error(), "the company") {
		t.Errorf("Join() = %v; want the two postgres refused, with where each is from", err)
	}
	if got, err := Join(nil); err != nil || len(got) != 0 {
		t.Errorf("Join(nil) = %+v, %v", got, err)
	}
}
