package run

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ouroboric-dev/odin/internal/credentials"
)

// EndpointRecord is what run.json keeps of an endpoint that serves the run, to say later that another server stands behind
// the name. No record of a run holds an address, and a plain hash of one could be guessed: Address and Credential are
// marks, made with a key that the run's folder does not have (markKey).
type EndpointRecord struct {
	API        string `json:"api"`
	Address    string `json:"address_mark"`
	Credential string `json:"credential_mark"` // of where the credential comes from
}

// markKeyFile is in the folder of the spend journal, which is the operator's own and outside every project.
const markKeyFile = "endpoint-marks.key"

// markKey reads the key of the marks. It makes one when there is none and create says so, and else returns nil.
func (s *Setup) markKey(create bool) ([]byte, error) {
	journal, err := BudgetJournal(s.Config, nil)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(journal.Dir, markKeyFile)
	key, err := os.ReadFile(path) //nolint:gosec // the operator's own folder
	switch {
	case err == nil && len(key) != sha256.Size:
		return nil, fmt.Errorf("%s is not as ygg made it: remove it, and ygg makes another", path)
	case err == nil || !errors.Is(err, fs.ErrNotExist):
		return key, err
	case !create:
		return nil, nil
	}
	if err := os.MkdirAll(journal.Dir, 0o700); err != nil {
		return nil, err
	}
	key = make([]byte, sha256.Size)
	_, _ = rand.Read(key)
	// Whole under its name or not there: two runs can start at once, and both then read the one that came first.
	f, err := os.CreateTemp(journal.Dir, markKeyFile+".*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(key)
	if err := errors.Join(err, f.Close()); err != nil {
		return nil, err
	}
	if err := os.Link(f.Name(), path); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, err
	}
	return os.ReadFile(path) //nolint:gosec // as above
}

// mark is the mark of the parts, with the name of the key before it.
func mark(key []byte, parts ...string) string {
	sum := func(text []byte) string {
		m := hmac.New(sha256.New, key)
		_, _ = m.Write(text)
		return hex.EncodeToString(m.Sum(nil)[:16])
	}
	text, _ := json.Marshal(parts) // strings alone: it cannot fail
	return sum(nil)[:8] + ":" + sum(text)
}

// endpointRecords are the endpoints that serve the run. create says that the run writes them.
func (s *Setup) endpointRecords(create bool) (map[string]EndpointRecord, error) {
	names := s.Endpoints()
	if len(names) == 0 {
		return nil, nil
	}
	key, err := s.markKey(create)
	if err != nil {
		return nil, fmt.Errorf("the key for the marks of the endpoints: %w", err)
	}
	out := map[string]EndpointRecord{}
	for _, name := range names {
		e := s.Config.Endpoints[name]
		r := EndpointRecord{API: e.API}
		if key != nil {
			command, env := credentials.SourceOf(s.Config, name)
			r.Address, r.Credential = mark(key, "address", e.URL), mark(key, append([]string{"credential", env}, command...)...)
		}
		out[name] = r
	}
	return out, nil
}

// behind says what changed behind the name of the endpoint of a step that stays there, "" for nothing. was and is are the
// step's records, and wasAt and isAt those of its endpoint. A run of an older ygg has none of its endpoint.
func behind(cfgPath, step string, was, is StepRecord, wasAt, isAt EndpointRecord) string {
	var all []string
	say := func(changed bool, text string) {
		if changed {
			all = append(all, text)
		}
	}
	if wasAt != (EndpointRecord{}) {
		keyOf := func(mark string) string { k, _, _ := strings.Cut(mark, ":"); return k }
		say(wasAt.API != isAt.API, fmt.Sprintf("it speaks %s, and spoke %s", isAt.API, wasAt.API))
		if keyOf(wasAt.Address) != keyOf(isAt.Address) {
			say(true, "ygg cannot tell whether its address or its credential changed, since the key that it compared them with is gone")
		} else {
			say(wasAt.Address != isAt.Address, "it has another address (endpoints."+is.Endpoint+".url in "+cfgPath+")")
			say(wasAt.Credential != isAt.Credential, "its credential comes from another place")
		}
	}
	paid := func(r StepRecord) bool { return r.Paid != nil && *r.Paid }
	say(!paid(was) && paid(is), "its sessions are billed by use now")
	say(paid(was) && !paid(is), "its sessions are not billed by use any more")
	say(!was.Private && is.Private, "your config calls it private now")
	say(was.Private && !is.Private, "your config does not call it private any more")
	say(was.Context != is.Context, fmt.Sprintf("the context of its model is %d, and was %d", is.Context, was.Context))
	if all == nil {
		return ""
	}
	return fmt.Sprintf("The endpoint %s of the step %s is not as it was: %s.", is.Endpoint, step, strings.Join(all, "; "))
}
