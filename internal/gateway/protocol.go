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
	Signed   *Begun    `json:"signed-reasoning,omitempty"` // its name alone: it had reasoning that its program does not send back
	Small    *Small    `json:"small,omitempty"`
}

// Begun says that the placeholder of the session's begin is accepted from now on.
type Begun struct {
	Name string `json:"name"`
}

// Answer is what one request of a session came to. At claude a request that broke has two lines, answered and then cut. At
// any other endpoint a request that was sent has one, cut or answered, with the last four fields.
type Answer struct {
	Name      string `json:"name"` // the session; "" for a request with no live placeholder
	Path      string `json:"path"`
	Model     string `json:"model,omitempty"`
	Status    int    `json:"status,omitempty"` // none when the connection to the provider broke
	Type      string `json:"type,omitempty"`   // of the provider's error
	Ratelimit string `json:"ratelimit,omitempty"`
	Kind      string `json:"kind,omitempty"`    // of a refusal of the gateway
	Refused   string `json:"refused,omitempty"` // and what was refused

	Size   int      `json:"size,omitempty"`  // of the request, in bytes: 0 when nothing was sent, which cost nothing
	Spent  *Spent   `json:"spent,omitempty"` // as the endpoint reported it
	Failed *Failure `json:"error,omitempty"` // inside an answer with a 2xx
	Cut    bool     `json:"cut,omitempty"`   // the answer was not whole, or could not pass
}

// Spent is what the endpoint said that an answer cost. A nil is unknown, and never 0.
type Spent struct {
	Tokens *Tokens  `json:"tokens"`
	Cost   *float64 `json:"cost"` // in dollars
}

// Tokens are those that the endpoint counted. Cached and CacheWrite are parts of Input.
type Tokens struct {
	Input      int64 `json:"input"`
	Cached     int64 `json:"cached"`
	CacheWrite int64 `json:"cache_write"`
	Output     int64 `json:"output"`
}

// Failure is an error inside an answer that began well. Code is nil when it gave none.
type Failure struct {
	Code *int `json:"code"`
}

// Small is what a small request of the gateway's own came to (change model-endpoints, R20).
type Small struct {
	Model    string   `json:"model"`
	Program  string   `json:"program"`
	Effort   string   `json:"effort"`
	Passed   bool     `json:"passed"`           // a 200 came, with one whole answer that holds no error
	Status   int      `json:"status,omitempty"` // none when no answer came
	Failed   *Failure `json:"error,omitempty"`
	Size     int      `json:"size,omitempty"`
	Spent    *Spent   `json:"spent,omitempty"`            // of all its tries; nil is unknown, or nothing when Size is 0
	Signed   bool     `json:"signed_reasoning,omitempty"` // which the program would not send back
	Confirms bool     `json:"confirms,omitempty"`         // it followed a 401 to a session, and ygg did not ask for it
	Refused  string   `json:"refused,omitempty"`          // why nothing was sent
	// Lost is how often ygg asked a gateway that then ended or gave no answer. It is of no line: Gateway.Small counts it.
	// Each of these may have been sent, and what it cost is unknown.
	Lost int `json:"-"`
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
	Last    *Answer `json:"last"`            // nil when the session had none
	Spent   *Spent  `json:"spent,omitempty"` // the sum, at an endpoint that is not claude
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
		l.Rejected != nil, l.Ended != nil, l.Signed != nil, l.Small != nil} {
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
	Program     string   `json:"program"` // agent.Spec.Program
	Models      []string `json:"models"`
}

// endpointLine is the first line: the one endpoint that the gateway serves.
type endpointLine struct {
	Kind       string  `json:"kind"`
	Credential *string `json:"credential"` // nil when there is none
	Strict     bool    `json:"strict"`
	// One of these at an endpoint of the operator's own, and none at one that the program knows.
	Address *addressLine `json:"address,omitempty"`
	Socket  *socketLine  `json:"socket,omitempty"`
}

type addressLine struct {
	Scheme string `json:"scheme"`
	Name   string `json:"name"`
	Port   int    `json:"port"`
	Path   string `json:"path"`
}

type socketLine struct {
	Path string `json:"path"`
}

type smallLine struct {
	Model   string `json:"model"`
	Program string `json:"program"`
	Effort  string `json:"effort"` // as the server gets it; "" for none
}

type command struct {
	Endpoint  *endpointLine `json:"endpoint,omitempty"`
	Addresses []string      `json:"addresses,omitempty"`
	Begin     *beginLine    `json:"begin,omitempty"`
	End       *Begun        `json:"end,omitempty"` // its name alone
	Small     *smallLine    `json:"small,omitempty"`
	Beat      bool          `json:"beat,omitempty"`
}
