package gateway

import (
	"encoding/json"
	"errors"
)

// The lines that the gateway writes, one JSON object a line, each with one key (Gleipnir docs/architecture.md, §Gateway).
// The program is package main and exports no type, so these are Odin's own; protocol_test.go reads the lines of the
// program that Gleipnir's sources build, so that a mismatch shows without an engine.

// Line is one line of the gateway. Exactly one of its fields is set.
type Line struct {
	Ready    *struct{} `json:"ready,omitempty"`
	Begun    *Begun    `json:"begun,omitempty"`
	Answered *Answer   `json:"answered,omitempty"`
	Refused  *Answer   `json:"refused,omitempty"`
	Cut      *Answer   `json:"cut,omitempty"`
	Rejected *struct{} `json:"rejected,omitempty"`
	Ended    *Ended    `json:"ended,omitempty"`
}

// Begun says that the placeholder of the session's begin is accepted from now on.
type Begun struct {
	Name string `json:"name"`
}

// Answer is what one request of a session came to.
type Answer struct {
	Name      string `json:"name"` // the session; "" for a request with no live placeholder
	Path      string `json:"path"`
	Model     string `json:"model,omitempty"`
	Status    int    `json:"status,omitempty"` // none when the connection to the provider broke
	Type      string `json:"type,omitempty"`   // of the provider's error
	Ratelimit string `json:"ratelimit,omitempty"`
	Kind      string `json:"kind,omitempty"`    // of a refusal of the gateway
	Refused   string `json:"refused,omitempty"` // and what was refused
}

// Count is one line of a session's counts.
type Count struct {
	Path   string `json:"path"`
	Model  string `json:"model"`
	Status int    `json:"status"`
	N      int    `json:"n"`
}

// Ended is the gateway's report of a session that is over. Unknown is set, and nothing else but the name, when the
// gateway does not know the session, as after a restart.
type Ended struct {
	Name    string  `json:"name"`
	Counts  []Count `json:"counts"`
	Last    *Answer `json:"last"` // nil when the session had none
	Unknown bool    `json:"unknown,omitempty"`
}

// parse reads one line. Its error quotes nothing of the line.
func parse(b []byte) (Line, error) {
	var l Line
	if err := json.Unmarshal(b, &l); err != nil {
		return Line{}, errUnknownLine
	}
	n := 0
	for _, set := range []bool{l.Ready != nil, l.Begun != nil, l.Answered != nil, l.Refused != nil, l.Cut != nil,
		l.Rejected != nil, l.Ended != nil} {
		if set {
			n++
		}
	}
	if n != 1 {
		return Line{}, errUnknownLine
	}
	return l, nil
}

var errUnknownLine = errors.New("the gateway wrote a line that ygg does not know")

// The lines that ygg writes.
type beginLine struct {
	Placeholder string   `json:"placeholder"`
	Name        string   `json:"name"`
	Models      []string `json:"models"`
}

type command struct {
	Token     string     `json:"token,omitempty"`
	Addresses []string   `json:"addresses,omitempty"`
	Begin     *beginLine `json:"begin,omitempty"`
	End       *Begun     `json:"end,omitempty"` // its name alone
	Beat      bool       `json:"beat,omitempty"`
}
