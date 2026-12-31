// Package endpoint asks an endpoint of the operator's factory.yaml for its list of models, and writes entries for the
// config from it. It sends no credential.
package endpoint

import (
	"bytes"
	"cmp"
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
	"sync/atomic"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
)

// Model is what an endpoint's list says of one model. A fact that the list does not name has its zero value.
type Model struct {
	Name    string   // the endpoint's own name for it
	Context int      // the tokens that the server runs with
	Most    int      // another number of the list: with no Context, one that may be that of the weights; else, at openrouter, the larger of two
	Slots   int      // Context is the server's whole one divided by so many requests at once; 0 when nothing was divided
	Output  int      // the longest answer, in tokens
	Images  *bool    // it reads pictures
	Efforts []string // in the words of a config
	Reasons bool     // it always reasons, so it refuses the effort off
	// Price is in dollars for a million tokens, and complete as that of a config is: a price for cached tokens that the
	// list does not name is the input price. OpenRouter's list alone has one.
	Price  *schema.Price
	Varies bool // the list has other prices too
}

// Answer is what an endpoint says of its models.
type Answer struct {
	Models []Model
	// Here says that the url leads to this machine by another name than localhost or 127.0.0.1, which a run refuses. It
	// holds beside an error too.
	Here bool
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
func List(ctx context.Context, name string, e schema.Endpoint) (Answer, error) {
	return limits{wait: 10 * time.Second, bytes: 16 << 20}.list(ctx, name, e) // OpenRouter's list has 1 MiB
}

func (l limits) list(ctx context.Context, name string, e schema.Endpoint) (a Answer, err error) {
	if name == schema.EndpointClaude {
		return a, ErrNoList
	}
	ctx, cancel := context.WithTimeout(ctx, l.wait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.URL+"/models", nil)
	if err != nil {
		return a, errors.New("its url is not an address")
	}
	req.Header.Set("Accept", "application/json")
	var here atomic.Bool // a connection may still be made after the time is over
	defer func() { a.Here = here.Load() && !e.OnThisMachine() }()
	client := &http.Client{
		Transport:     transport(&here),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return a, l.why(ctx, err)
	}
	defer resp.Body.Close()
	switch code := resp.StatusCode; {
	case code >= 300 && code < 400:
		return a, errors.New("it answers with a redirect, which ygg does not follow: write the address that it leads to as its url")
	case code == http.StatusUnauthorized, code == http.StatusForbidden:
		return a, ErrNoList
	case code == http.StatusNotFound:
		return a, errors.New("it has nothing at <url>/models (status 404): its url is the address up to there, often one that ends in /v1")
	case code != http.StatusOK:
		return a, fmt.Errorf("it answers with the status %d", code)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, l.bytes+1))
	if err != nil {
		return a, l.why(ctx, err)
	}
	if int64(len(data)) > l.bytes {
		return a, fmt.Errorf("its answer is longer than the %d bytes that ygg reads", l.bytes)
	}
	a.Models, err = parse(name, data)
	return a, err
}

// transport has no proxy: one of the environment may hold a password, and would see what is asked.
// here is set when it connects to this machine.
func transport(here *atomic.Bool) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, _, address string) (net.Conn, error) {
		c, err := dial(ctx, address)
		if err != nil {
			return nil, err
		}
		// A connection to an address of this machine has that address at both ends.
		from, _ := netip.ParseAddrPort(c.LocalAddr().String())
		if to, _ := netip.ParseAddrPort(c.RemoteAddr().String()); to.Addr() == from.Addr() || to.Addr().IsLoopback() {
			here.Store(true)
		}
		return c, nil
	}, DisableKeepAlives: true, MaxResponseHeaderBytes: 64 << 10}
}

var errAddress = errors.New("its address is a link-local one or no server's, which no run reaches")

// dial connects to an IPv4 address, as a run does. An address of this machine or of the operator's network is honest
// here. A link-local one is not: a machine in a cloud has its own secrets there.
func dial(ctx context.Context, address string) (net.Conn, error) {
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
	if endpoint == schema.EndpointOpenRouter {
		m.Context, m.Most = smaller(o.tokens("context_length"), o.in("top_provider").tokens("context_length"))
		m.Price, m.Varies = price(o.in("pricing"))
	} else {
		m.Context, m.Most, m.Slots = ownContext(o)
	}
	if in := o.in("architecture").list("input_modalities"); in != nil {
		reads := slices.Contains(in, any("image"))
		m.Images = &reads
	}
	m.Reasons, _ = o.in("reasoning")["mandatory"].(bool)
	takes := o.in("reasoning").list("supported_efforts")
	for _, w := range []struct{ there, here string }{{"low", "low"}, {"medium", "medium"}, {"high", "high"}, {"none", "off"}} {
		if slices.Contains(takes, any(w.there)) && !(w.here == "off" && m.Reasons) {
			m.Efforts = append(m.Efforts, w.here)
		}
	}
	return m
}

// smaller is the smaller of two numbers that a list has for a context, 0 being none, and the other when they differ.
func smaller(a, b int) (less, other int) {
	if a == 0 || b == 0 || a == b {
		return max(a, b), 0
	}
	return min(a, b), max(a, b)
}

// ownContext is the context that a server of the operator's runs with, or, when its list does not say, the number that may
// be that of the weights. llama-server has meta.n_ctx for a model that it runs. For another one its context_length is
// what one request can use, which is less than --ctx-size with several at once, but in an older one it is that of the
// weights. With --parallel, and unless --kv-unified says that they share it, --ctx-size is divided among the requests.
// vLLM has max_model_len.
func ownContext(o object) (runs, maybe, slots int) {
	length, trained := o.tokens("context_length"), o.in("meta").tokens("n_ctx_train")
	if n := cmp.Or(o.in("meta").tokens("n_ctx"), o.tokens("max_model_len")); n > 0 {
		return n, 0, 0
	}
	args := o.in("status").list("args")
	number := func(flag string) int {
		i := slices.Index(args, any(flag))
		if i < 0 || i+1 >= len(args) {
			return 0
		}
		value, _ := args[i+1].(string)
		return tokens(value)
	}
	whole := number("--ctx-size") // 0 is that of the weights
	if whole == 0 {
		return 0, cmp.Or(length, trained), 0
	}
	each := whole
	if n := number("--parallel"); n > 1 && !slices.Contains(args, any("--kv-unified")) {
		each, slots = max(1, whole/n), n
	}
	if length > 0 && length <= each {
		return length, 0, 0
	}
	return each, 0, slots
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

// MaxModels is how many models of a list get an entry. The longest list known, OpenRouter's, has about 500.
const MaxModels = 2000

// Left is a model that has no entry, and why.
type Left struct{ Name, Why string }

// Entries writes models, the first MaxModels of them, as the key models of an endpoint's entry in factory.yaml, indented
// as it stands there. A fact that a config needs and the list lacks is a key with no value, so that the config is refused
// until a person writes it. A model that a config or a run would refuse has no entry: refused is what a run says of a name.
func Entries(paid bool, models []Model, refused func(name string) error) (entries string, left []Left) {
	models = models[:min(len(models), MaxModels)]
	why := make([]string, len(models))
	refusals(paid, models, why)
	var b strings.Builder
	used := names{}
	for i, m := range models {
		if why[i] == "" {
			if err := refused(m.Name); err != nil {
				why[i] = strings.TrimPrefix(err.Error(), strconv.Quote(m.Name)+" ")
			}
		}
		if why[i] != "" {
			left = append(left, Left{m.Name, why[i]})
			continue
		}
		fmt.Fprintf(&b, "      %s:\n        as: %s", scalar(used.make(m.Name)), scalar(m.Name))
		if strings.HasPrefix(m.Name, "/") || strings.HasPrefix(m.Name, "~/") || strings.HasPrefix(m.Name, ".") || strings.Contains(m.Name, `\`) {
			b.WriteString("  # the path of a file, which the records of your runs will hold: start llama-server with --alias and a name")
		}
		b.WriteString("\n")
		switch {
		case m.Context > 0 && m.Most > 0:
			fmt.Fprintf(&b, "        context: %d  # the smaller of two in the list: the other is %d\n", m.Context, m.Most)
		case m.Slots > 0:
			fmt.Fprintf(&b, "        context: %d  # the server's --ctx-size divided by its --parallel %d, which each request can use at least\n", m.Context, m.Slots)
		case m.Context > 0:
			fmt.Fprintf(&b, "        context: %d\n", m.Context)
		default:
			b.WriteString("        context:  # missing: write the context length that the server is set to, in tokens")
			if m.Most > 0 {
				fmt.Fprintf(&b, "; the list has only %d, which may be the most that the weights allow, and not what the server runs with", m.Most)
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
		switch {
		case m.Efforts != nil:
			fmt.Fprintf(&b, "        efforts: [%s]\n", strings.Join(m.Efforts, ", "))
		case m.Reasons:
			b.WriteString("        # efforts: missing: without them no effort is sent; the model always reasons; add those that it takes, of [low, medium, high]\n")
		default:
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

// refusals puts into why what Gungnir says of each model that a config could not hold, whatever a person writes for what
// is missing. Its own reader of a config is asked, so that the two never differ: once for all, then for the halves.
func refusals(paid bool, models []Model, why []string) {
	const at = "endpoints.e.models."
	type entry struct {
		As      string             `yaml:"as"`
		Context int                `yaml:"context"`
		Output  int                `yaml:"output"`
		Price   map[string]float64 `yaml:"price,omitempty"`
	}
	entries := map[string]entry{}
	for i, m := range models {
		e := entry{As: m.Name, Context: cmp.Or(m.Context, 1), Output: cmp.Or(m.Output, 1)}
		if paid {
			e.Price = map[string]float64{"input": 1, "output": 1} // that of a list is below a config's limit (price)
		}
		entries[fmt.Sprintf("m%d", i)] = e
	}
	limit := map[string]int{"tokens": 1, "turns": 1, "usd": 1}
	data, err := yaml.Marshal(map[string]any{
		"budget":    map[string]any{"per_run": limit, "per_day": limit},
		"endpoints": map[string]any{"e": map[string]any{"url": "https://models.example", "paid": paid, "models": entries}},
	})
	if err == nil {
		_, err = schema.ParseFactory("", data, adapters.All)
	}
	switch {
	case err == nil:
	case len(models) > 1:
		half := len(models) / 2
		refusals(paid, models[:half], why[:half])
		refusals(paid, models[half:], why[half:])
	default: // ...m0.as: <what is wrong>, or ...m0.context alone at the end, for a number out of bounds
		_, text, _ := strings.Cut(err.Error(), at+"m0.")
		key, text, said := strings.Cut(text, ": ")
		if !said {
			text = "a config takes no such " + cmp.Or(key, "model")
		}
		why[0] = text
	}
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

// names are the common names that are taken, each with the number that the next one like it gets.
type names map[string]int

// make makes a model's common name (the key of its entry) from the server's: without the maker, the folder and the
// ending of a file.
func (n names) make(name string) string {
	s := strings.ToLower(name[strings.LastIndex(name, "/")+1:])
	s = notInAName.ReplaceAllString(strings.TrimSuffix(s, ".gguf"), "-")
	s = strings.TrimRight(strings.TrimLeft(s, "-._"), "-")
	if s = s[:min(len(s), 56)]; s == "" { // 64 is the most, and a number may follow
		s = "model"
	}
	unique := s
	for n[unique] > 0 { // the number only grows, so a long list of one name takes no longer for each
		n[s]++
		unique = fmt.Sprintf("%s-%d", s, n[s])
	}
	n[unique] = 1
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
