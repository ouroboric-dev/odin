package engine

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"github.com/ouroboric-dev/gungnir"
	"github.com/ouroboric-dev/odin/internal/gateway"
)

// A session holds a placeholder in place of the token, and may quote it. withoutPlaceholder cuts it out of what the
// session handed back and of what the gateway reports of its requests, before any of it is recorded. The transcript is
// what the agent wrote, and is left as it is.
func withoutPlaceholder(placeholder string, res gungnir.Result, err error, rep gateway.Report) (gungnir.Result, error, gateway.Report) {
	if placeholder == "" {
		return res, err, rep
	}
	cut := func(s string) string { return strings.ReplaceAll(s, placeholder, "[placeholder]") }
	res.Summary, res.Output = cut(res.Summary), cut(res.Output)
	if res.Submitted != nil {
		res.Submitted = bytes.ReplaceAll(res.Submitted, []byte(placeholder), []byte("[placeholder]"))
	}
	rep.Refused, rep.CountFailed = slices.Clone(rep.Refused), slices.Clone(rep.CountFailed) // the gateway may still add to its own
	for _, answers := range [][]gateway.Answer{rep.Refused, rep.CountFailed} {
		for i := range answers {
			a := &answers[i]
			a.Path, a.Model, a.Refused, a.Type = cut(a.Path), cut(a.Model), cut(a.Refused), cut(a.Type)
		}
	}
	var se *gungnir.SessionError
	switch {
	case err == nil || !strings.Contains(err.Error(), placeholder):
	case errors.As(err, &se): // its kind and its usage still hold
		err = &gungnir.SessionError{Kind: se.Kind, Usage: se.Usage, Err: &reworded{cut(err.Error()), se.Err}}
	default:
		err = &reworded{cut(err.Error()), err}
	}
	return res, err, rep
}

// reworded is an error in other words.
type reworded struct {
	msg string
	err error
}

func (e *reworded) Error() string { return e.msg }
func (e *reworded) Unwrap() error { return e.err }
