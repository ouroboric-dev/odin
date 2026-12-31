// Package endpoint asks an endpoint of the operator's factory.yaml for its list of models, and writes entries for the
// config from it. It sends no credential.
package endpoint

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/ouroboric-dev/gungnir/schema"
)

// Model is what an endpoint's list says of one model. A fact that the list does not name has its zero value.
type Model struct {
	Name    string   // the endpoint's own name for it
	Context int      // the tokens that the server runs with
	Weights int      // the most tokens that the weights allow, which says nothing of what the server runs with
	Output  int      // the longest answer, in tokens
	Images  *bool    // it reads pictures
	Efforts []string // in the words of a config
	// Price is in dollars for a million tokens, and complete as that of a config is: a price for cached tokens that the
	// list does not name is the input price. OpenRouter's list alone has one.
	Price  *schema.Price
	Varies bool // the list has other prices too
}

// ErrNoList says that an endpoint gives no list without a credential, so it was not asked.
var ErrNoList = errors.New("it gives its list only with a credential, and ygg sends none for a list")

// limits are the bounds on one answer.
type limits struct {
	wait  time.Duration
	bytes int64
}

// List asks the endpoint e, which the config calls name, for its list. No error holds the address or a text of the
// server: either may hold a password.
func List(ctx context.Context, name string, e schema.Endpoint) ([]Model, error) {
	return limits{wait: 10 * time.Second, bytes: 16 << 20}.list(ctx, name, e) // OpenRouter's list has 1 MiB
}

func (l limits) list(ctx context.Context, name string, e schema.Endpoint) ([]Model, error) {
	if name == schema.EndpointClaude {
		return nil, ErrNoList
	}
	ctx, cancel := context.WithTimeout(ctx, l.wait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.URL+"/models", nil)
	if err != nil {
		return nil, errors.New("its url is not an address")
	}
	req.Header.Set("Accept", "application/json")
	client := &http.Client{
		// Of its own: a proxy of the environment may hold a password, and would see what is asked.
		Transport:     &http.Transport{DialContext: dial, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, l.why(ctx, err)
	}
	defer resp.Body.Close()
	switch code := resp.StatusCode; {
	case code >= 300 && code < 400:
		return nil, errors.New("it answers with a redirect, which ygg does not follow: write the address that it leads to as its url")
	case code == http.StatusUnauthorized, code == http.StatusForbidden:
		return nil, ErrNoList
	case code == http.StatusNotFound:
		return nil, errors.New("it has nothing at <url>/models (status 404): its url is the address up to there, often one that ends in /v1")
	case code != http.StatusOK:
		return nil, fmt.Errorf("it answers with the status %d", code)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, l.bytes+1))
	if err != nil {
		return nil, l.why(ctx, err)
	}
	if int64(len(data)) > l.bytes {
		return nil, fmt.Errorf("its answer is longer than the %d bytes that ygg reads", l.bytes)
	}
	return parse(name, data)
}

var errAddress = errors.New("its address is a link-local one or no server's, which no run reaches")

// dial connects to an IPv4 address, as a run does. An address of this machine or of the operator's network is honest
// here. A link-local one is not: a machine in a cloud has its own secrets there.
func dial(ctx context.Context, _, address string) (net.Conn, error) {
	d := net.Dialer{Control: func(_, address string, _ syscall.RawConn) error {
		at, err := netip.ParseAddrPort(address)
		if ip := at.Addr(); err != nil || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast() || ip.Is4() && ip.As4()[0] >= 240 {
			return errAddress
		}
		return nil
	}}
	return d.DialContext(ctx, "tcp4", address)
}

// why says in plain words why no answer came. The errors of the network hold the address.
func (l limits) why(ctx context.Context, err error) error {
	var name *net.DNSError
	var cert *tls.CertificateVerificationError
	switch {
	case errors.Is(err, errAddress):
		return errAddress
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("it did not end its answer in %s", l.wait)
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.As(err, &name):
		return errors.New("the name in its url is not known here, or has no IPv4 address")
	case errors.Is(err, syscall.ECONNREFUSED):
		return errors.New("nothing answers at its url: is the server started, and is the port the right one?")
	case errors.As(err, &cert):
		return errors.New("its certificate is not one that this machine trusts for the name in its url")
	}
	return errors.New("no answer came from its url: is it http or https, and is the server reached from this machine?")
}

// object is a JSON object of a server, of which nothing is certain: a field that is missing or of another kind is the
// zero value.
type object map[string]any

func (o object) in(key string) object {
	m, _ := o[key].(map[string]any)
	return m
}

func (o object) list(key string) []any {
	l, _ := o[key].([]any)
	return l
}

func (o object) tokens(key string) int {
	n, _ := o[key].(json.Number)
	return tokens(n.String())
}

// tokens is a number of tokens, 0 for a text that is none.
func tokens(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// parse reads the list of the endpoint name.
func parse(name string, data []byte) ([]Model, error) {
	errNone := errors.New("its answer is no list of models: is its url that of a server which speaks openai?")
	var answer object
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&answer); err != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errNone
	}
	entries, ok := answer["data"].([]any)
	if !ok {
		return nil, errNone
	}
	var models []Model
	seen := map[string]bool{}
	for _, e := range entries {
		m, _ := e.(map[string]any)
		id, _ := m["id"].(string)
		if id == "" {
			return nil, errNone
		}
		if !seen[id] {
			seen[id] = true
			models = append(models, model(name, id, m))
		}
	}
	return models, nil
}

func model(endpoint, id string, o object) Model {
	m := Model{Name: id, Output: o.in("top_provider").tokens("max_completion_tokens")}
	most := o.tokens("context_length")
	if endpoint == schema.EndpointOpenRouter { // whose list says what the service itself takes
		m.Context = most
		m.Price, m.Varies = price(o.in("pricing"))
	} else {
		m.Weights = max(most, o.in("meta").tokens("n_ctx_train"))
		if m.Context = o.in("meta").tokens("n_ctx"); m.Context == 0 {
			args := o.in("status").list("args")
			if i := slices.Index(args, any("--ctx-size")); i >= 0 && i+1 < len(args) {
				value, _ := args[i+1].(string)
				m.Context = tokens(value) // 0 is that of the weights
			}
		}
	}
	if in := o.in("architecture").list("input_modalities"); in != nil {
		reads := slices.Contains(in, any("image"))
		m.Images = &reads
	}
	takes := o.in("reasoning").list("supported_efforts")
	for _, w := range []struct{ there, here string }{{"low", "low"}, {"medium", "medium"}, {"high", "high"}, {"none", "off"}} {
		if slices.Contains(takes, any(w.there)) {
			m.Efforts = append(m.Efforts, w.here)
		}
	}
	return m
}

// price is what OpenRouter's list says of the price of a model, in dollars for one token; nil when it has none that a
// config could hold, as for a model that is free.
func price(o object) (p *schema.Price, varies bool) {
	million := func(key string) float64 {
		s, _ := o[key].(string)
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || !(v >= 0 && v < 1) {
			return -1
		}
		return math.Round(v*1e12) / 1e6 // the product of two floats has digits that nobody wrote
	}
	p = &schema.Price{Input: million("prompt"), Output: million("completion"), CacheRead: million("input_cache_read"), CacheWrite: million("input_cache_write")}
	if p.Input <= 0 || p.Output <= 0 {
		return nil, false
	}
	if p.CacheRead < 0 {
		p.CacheRead = p.Input
	}
	if p.CacheWrite < 0 {
		p.CacheWrite = p.Input
	}
	return p, len(o.list("overrides")) > 0
}

// Entries writes models as the key models of an endpoint's entry in factory.yaml, indented as it stands there. A fact
// that a config needs and the list lacks is a key with no value, so that the config is refused until a person writes it.
// It returns the names that no config or run would take, which have no entry: refused says why a run refuses one.
func Entries(paid bool, models []Model, refused func(name string) error) (entries string, left []string) {
	var b strings.Builder
	used := map[string]bool{}
	for _, m := range models {
		if strings.TrimSpace(m.Name) != m.Name || strings.ContainsFunc(m.Name, func(r rune) bool { return !unicode.IsPrint(r) }) ||
			strings.Contains(m.Name, "://") || refused(m.Name) != nil {
			left = append(left, m.Name)
			continue
		}
		fmt.Fprintf(&b, "      %s:\n        as: %s\n", scalar(commonName(m.Name, used)), scalar(m.Name))
		if m.Context > 0 {
			fmt.Fprintf(&b, "        context: %d\n", m.Context)
		} else {
			b.WriteString("        context:  # missing: write the tokens that the server runs with, such as its --ctx-size")
			if m.Weights > 0 {
				fmt.Fprintf(&b, "; the list has only %d, the most that the weights allow", m.Weights)
			}
			b.WriteString("\n")
		}
		if m.Output > 0 {
			fmt.Fprintf(&b, "        output: %d\n", m.Output)
		} else {
			b.WriteString("        output:  # missing: write the longest answer that you allow, in tokens, such as 8192\n")
		}
		if m.Images != nil {
			fmt.Fprintf(&b, "        images: %v\n", *m.Images)
		} else {
			b.WriteString("        # images: missing: add \"images: true\" if the model reads pictures there\n")
		}
		if m.Efforts != nil {
			fmt.Fprintf(&b, "        efforts: [%s]\n", strings.Join(m.Efforts, ", "))
		} else {
			b.WriteString("        # efforts: missing: without them no effort is sent; add those that it takes, of [low, medium, high, off]\n")
		}
		if paid {
			b.WriteString("        price: " + priceText(m) + "\n")
		}
	}
	if b.Len() == 0 {
		return "", left
	}
	return "    models:\n" + b.String(), left
}

func priceText(m Model) string {
	p := m.Price
	if p == nil {
		return " # missing: write {input: <dollars>, output: <dollars>} for a million tokens"
	}
	text := "{input: " + Dollars(p.Input) + ", output: " + Dollars(p.Output)
	if p.CacheRead != p.Input {
		text += ", cache_read: " + Dollars(p.CacheRead)
	}
	if p.CacheWrite != p.Input {
		text += ", cache_write: " + Dollars(p.CacheWrite)
	}
	text += "}"
	if m.Varies {
		text += "  # the list has other prices too, such as for a long prompt or for some hours"
	}
	return text
}

// Dollars is a price as a person writes it in a config.
func Dollars(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

var notInAName = regexp.MustCompile(`[^a-z0-9._]+`)

// commonName makes a model's common name (the key of its entry) from the server's: without the maker, the folder and
// the ending of a file. used holds the names that are taken.
func commonName(name string, used map[string]bool) string {
	s := strings.ToLower(name[strings.LastIndex(name, "/")+1:])
	s = notInAName.ReplaceAllString(strings.TrimSuffix(s, ".gguf"), "-")
	s = strings.TrimRight(strings.TrimLeft(s, "-._"), "-")
	if s = s[:min(len(s), 56)]; s == "" { // 64 is the most, and a number may follow
		s = "model"
	}
	unique := s
	for n := 2; used[unique]; n++ {
		unique = fmt.Sprintf("%s-%d", s, n)
	}
	used[unique] = true
	return unique
}

// scalar is s, which is one line, as YAML has it.
func scalar(s string) string {
	out, err := yaml.Marshal(s)
	if err != nil { // a string always has a form
		return strconv.Quote(s)
	}
	return strings.TrimSuffix(string(out), "\n")
}
