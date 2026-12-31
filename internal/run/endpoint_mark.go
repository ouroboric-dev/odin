package run

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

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

// markKey reads the key of the marks. It makes one when there is none and create says so, and else returns nil. A key that
// cannot be used stops no run, since only a line depends on it: trouble then says why, and what to do.
func (s *Setup) markKey(create bool) (key []byte, trouble string) {
	const cannot = "ygg cannot tell when another server stands behind the name of an endpoint: "
	journal, err := BudgetJournal(s.Config, nil)
	if err != nil {
		return nil, cannot + err.Error()
	}
	path := filepath.Join(journal.Dir, markKeyFile)
	reason := func(err error) error { // without the path, which the line has
		if p := (*fs.PathError)(nil); errors.As(err, &p) {
			return p.Err
		}
		return err
	}
	key, why, err := readKey(path)
	if errors.Is(err, fs.ErrNotExist) {
		if !create {
			return nil, ""
		}
		if err := makeKey(path); err != nil {
			return nil, fmt.Sprintf("%s%s could not be made (%v). See that you can write in that folder.", cannot, path, reason(err))
		}
		key, why, err = readKey(path)
	}
	if err != nil {
		why = fmt.Sprintf("cannot be read (%v)", reason(err))
	}
	if why != "" {
		return nil, cannot + path + " " + why + ". Remove it, and ygg makes another."
	}
	return key, ""
}

// readKey reads the key at path, or says what is wrong with it.
func readKey(path string) (key []byte, why string, err error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // the operator's own folder
	switch {
	case errors.Is(err, syscall.ELOOP):
		return nil, "is a link", nil
	case err != nil:
		return nil, "", err
	}
	defer f.Close()
	var st syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &st); err != nil { //nolint:gosec // a descriptor
		return nil, "", err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return nil, "is no plain file", nil
	}
	if why := keyTrouble(st.Mode&0o777, st.Uid, uint32(os.Geteuid())); why != "" { //nolint:gosec // a user's number
		return nil, why, nil
	}
	key, err = io.ReadAll(io.LimitReader(f, sha256.Size+1))
	if err == nil && len(key) != sha256.Size {
		return nil, "is not whole", nil
	}
	return key, "", err
}

// keyTrouble says who else could have written or read a key with that mode and owner. me is the user of ygg.
func keyTrouble(mode, owner, me uint32) string {
	switch {
	case owner != me:
		return "belongs to another user"
	case mode&0o077 != 0:
		return "is open to other users"
	}
	return ""
}

// makeKey makes a key at path, whole under its name or not there, also after a power cut. Runs can start at once: the
// first one's key stays, and the others read it.
func makeKey(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	key := make([]byte, sha256.Size)
	_, _ = rand.Read(key)
	f, err := os.CreateTemp(dir, markKeyFile+".*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(key)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Link(f.Name(), path); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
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

// endpointRecords are the endpoints that serve the run. create says that the run writes them. was are those that it has: their
// marks stay while the key cannot be used, for a later resume to compare. trouble is that of markKey.
func (s *Setup) endpointRecords(create bool, was map[string]EndpointRecord) (out map[string]EndpointRecord, trouble string) {
	names := s.Endpoints()
	if len(names) == 0 {
		return nil, ""
	}
	key, trouble := s.markKey(create)
	out = map[string]EndpointRecord{}
	for _, name := range names {
		e := s.Config.Endpoints[name]
		r := EndpointRecord{API: e.API}
		switch {
		case trouble != "":
			r.Address, r.Credential = was[name].Address, was[name].Credential
		case key == nil: // the marks of no key, which are never recorded: they differ from those of any key, and from none
			r.Address, r.Credential = "none:", "none:"
		default:
			command, env := credentials.SourceOf(s.Config, name)
			r.Address, r.Credential = mark(key, "address", e.URL), mark(key, append([]string{"credential", env}, command...)...)
		}
		out[name] = r
	}
	return out, trouble
}

// behind says what changed behind the name of the endpoint of a step that stays there, "" for nothing. was and is are the
// step's records, and wasAt and isAt those of its endpoint. A run of an older ygg has none of its endpoint. done says that
// the step is done.
func behind(cfgPath, step string, done bool, was, is StepRecord, wasAt, isAt EndpointRecord) string {
	var all []string
	say := func(changed bool, text string) {
		if changed {
			all = append(all, text)
		}
	}
	if wasAt != (EndpointRecord{}) {
		keyOf := func(mark string) string { k, _, _ := strings.Cut(mark, ":"); return k }
		say(wasAt.API != isAt.API, fmt.Sprintf("it speaks %s, and spoke %s", isAt.API, wasAt.API))
		if wasAt.Address == "" && isAt.Address != "" {
			say(true, "ygg cannot tell whether its address or its credential changed, since the run could not record them")
		} else if keyOf(wasAt.Address) != keyOf(isAt.Address) {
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
	if done {
		return fmt.Sprintf("The endpoint %s of the step %s, which is done, is not as it was: %s. A rejection can send the work back to it.", is.Endpoint, step, strings.Join(all, "; "))
	}
	return fmt.Sprintf("The endpoint %s of the step %s is not as it was: %s.", is.Endpoint, step, strings.Join(all, "; "))
}
