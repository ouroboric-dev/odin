package credentials

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/ouroboric-dev/gungnir/schema"
)

// ErrInRepository is wrapped by the refusal of a config that names endpoints or a credential's command and is reached
// through a git work tree.
var ErrInRepository = errors.New("endpoints or a credential's command may only be named in a config outside every repository: " +
	"move the file out of the repository, and name it with --config")

// ErrPlaceUnknown is wrapped by the refusal of a config that names endpoints or a credential's command and can be read,
// but whose path cannot be resolved, such as a pipe.
var ErrPlaceUnknown = errors.New("endpoints or a credential's command may only be named in a config file whose place can be checked")

// maxLinks is how many links the walk to a config follows before it calls the path a loop, as Linux does.
const maxLinks = 40

// Load reads and parses the operator's factory.yaml at configPath, and refuses it by its place as CheckPlace does.
// It reads the very file whose place it judged: the path's links are resolved once, before the read. A path that
// cannot be resolved and can be read, such as a pipe, has no place to judge: its config is taken only when it names
// no endpoint and no command (ErrPlaceUnknown). It refuses a variable of an endpoint's credential, or a tracker's token_env, that does
// not look like a secret's name (SecretName), and takes the others out of the program's environment (UnsetTokenEnvs),
// from a config it refuses too. Errors name the path as given. The bytes are returned whenever they were read, with a
// refusal too; the config only without one.
func Load(configPath string, ad schema.Adapters) (*schema.Factory, []byte, error) {
	return load(configPath, ad, func(file string, data []byte, ad schema.Adapters) (*schema.Factory, error) {
		f, err := schema.ParseFactory(file, data, ad)
		if err != nil {
			return nil, err
		}
		if err := checkAddresses(f); err != nil {
			return nil, fmt.Errorf("%s: %w", file, AddressError{err})
		}
		return f, nil
	})
}

// AddressError is the refusal of an address that no gateway can serve, in a config that is in order otherwise.
type AddressError struct{ error }

// checkAddresses refuses an endpoint whose address no gateway can serve. The address is not shown, since a person may
// have put a password there.
func checkAddresses(f *schema.Factory) error {
	for _, name := range slices.Sorted(maps.Keys(f.Endpoints)) {
		e := f.Endpoints[name]
		u, err := url.Parse(e.URL)
		switch {
		case err != nil: // the parse of the config takes none like it
			return fmt.Errorf("endpoints.%s.url: is not an address", name)
		case strings.Contains(u.Hostname(), ":"):
			return fmt.Errorf("endpoints.%s.url: an IPv6 address is not served: use the server's name, or its IPv4 address", name)
		case u.Scheme == "https" && e.OnThisMachine():
			return fmt.Errorf("endpoints.%s.url: a server on this machine is reached with http, not https", name)
		}
	}
	return nil
}

// LoadOld is Load for a command that only reads or cleans a run. It takes a config from before endpoints too, less what
// is gone from it: the commands of its credentials, which nothing asks for, and its list of models.
func LoadOld(configPath string, ad schema.Adapters) (*schema.Factory, []byte, error) {
	return load(configPath, ad, schema.ParseFactoryOfOldRun)
}

func load(configPath string, ad schema.Adapters, parse func(string, []byte, schema.Adapters) (*schema.Factory, error)) (*schema.Factory, []byte, error) {
	file, place, unresolved := resolve(configPath)
	if unresolved != nil {
		file, place = configPath, fmt.Errorf("%s: %w", configPath, ErrPlaceUnknown)
	}
	data, err := os.ReadFile(file) //nolint:gosec // the config the operator names
	if err != nil {
		return nil, nil, asGiven(configPath, err)
	}
	if want, ok := expected.Load(configPath); ok && !bytes.Equal(want.([]byte), data) {
		return nil, nil, fmt.Errorf("%s changed after ygg checked it", configPath)
	}
	// Before the config is judged: a config that does not load still has its bytes used, to start an engine.
	if err := UnsetTokenEnvs(data); err != nil {
		return nil, data, fmt.Errorf("%s: %w", configPath, err)
	}
	f, err := parse(configPath, data, ad)
	if err != nil {
		return nil, data, err
	}
	for _, name := range slices.Sorted(maps.Keys(f.Endpoints)) {
		if c := f.Endpoints[name].Credential; c != nil && c.Env != "" && !SecretName(c.Env) {
			// The name is not shown, since a person may have put the credential there.
			return nil, data, fmt.Errorf("%s: %s.env does not look like the name of a secret: %s", configPath, key(name), secretForm())
		}
	}
	for _, t := range f.Trackers {
		if t.TokenEnv != "" && !SecretName(t.TokenEnv) {
			return nil, data, fmt.Errorf("%s: trackers: project %q: token_env %s does not look like the name of a secret: %s",
				configPath, t.Project, t.TokenEnv, secretForm())
		}
	}
	// The names as parsed too: what the loader took is taken out, however the bytes' reading above saw it.
	for _, v := range variablesOf(f) {
		if err := unsetOnLoad(v.name); err != nil {
			return nil, data, fmt.Errorf("%s: %w", configPath, err)
		}
	}
	if needsPlace(f) && place != nil {
		return nil, data, place
	}
	return f, data, nil
}

// expected holds the bytes that Load must find at a path (Expect).
var expected sync.Map

// Expect has every Load of the config at configPath refuse other bytes than data, until done is called: what a caller
// checked is then what each part of ygg parses.
func Expect(configPath string, data []byte) (done func()) {
	before, had := expected.Swap(configPath, data)
	return func() {
		if expected.Delete(configPath); had {
			expected.Store(configPath, before)
		}
	}
}

// needsPlace reports whether f may stand only where no agent can edit it.
func needsPlace(f *schema.Factory) bool { return len(f.Endpoints) > 0 || f.NamesCredentialCommand() }

// CheckPlace refuses a config that names endpoints or a credential's command and is reached through a git work tree: a
// file an agent can edit must never name a program that ygg runs on the host, nor the server that prompts and a
// credential go to, and a link an agent can edit would choose that file. So neither the file nor any link followed to it, a folder's link included, may lie in a work tree: a folder
// that holds .git, a folder or a file, or any folder below one. It starts no git. A caller that has yet to read the
// config uses Load, which reads what it checked.
func CheckPlace(configPath string, f *schema.Factory) error {
	if !needsPlace(f) {
		return nil
	}
	_, place, err := resolve(configPath)
	if err == nil {
		return place
	}
	if _, statErr := os.Stat(configPath); statErr == nil { // it is there, as a pipe is, and has no place
		return fmt.Errorf("%s: %w", configPath, ErrPlaceUnknown)
	}
	return err
}

// resolve walks configPath one name at a time and returns the file it ends at, a path with no link in it. place is why
// no endpoint and no command may be named there: the file, or a link followed on the way, lies in a work tree. err is a path that
// leads to no file, with the words a read of it would give.
func resolve(configPath string) (file string, place, err error) {
	rest := configPath
	if !filepath.IsAbs(rest) {
		// The working folder may be named through a link, and filepath.Abs would take a ".." off the text before the
		// links are followed: join, and walk the whole of it.
		wd, err := os.Getwd()
		if err != nil {
			return "", nil, asGiven(configPath, err)
		}
		rest = wd + string(filepath.Separator) + rest
	}
	// judge keeps the first reason against the folder dir, which holds a link or the file itself.
	judge := func(dir string) {
		if place == nil {
			place = outside(configPath, dir)
		}
	}
	dir := string(filepath.Separator) // never holds a link: what follows is added only once it is known not to be one
	names := strings.Split(rest, string(filepath.Separator))
	for links := 0; len(names) > 0; {
		name := names[0]
		names = names[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			dir = filepath.Dir(dir)
			continue
		}
		next := filepath.Join(dir, name)
		info, err := os.Lstat(next)
		if err != nil {
			return "", nil, asGiven(configPath, err)
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			if len(names) > 0 && !info.IsDir() {
				return "", nil, &fs.PathError{Op: "open", Path: configPath, Err: syscall.ENOTDIR}
			}
			dir = next
			continue
		}
		judge(dir)
		if links++; links > maxLinks {
			return "", nil, &fs.PathError{Op: "open", Path: configPath, Err: syscall.ELOOP}
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", nil, asGiven(configPath, err)
		}
		if filepath.IsAbs(target) {
			dir = string(filepath.Separator)
		}
		names = append(strings.Split(target, string(filepath.Separator)), names...)
	}
	judge(filepath.Dir(dir))
	return dir, place, nil
}

// outside is nil when neither dir, a path with no link in it, nor a folder above it holds .git.
func outside(configPath, dir string) error {
	for {
		switch _, err := os.Lstat(filepath.Join(dir, ".git")); {
		case err == nil:
			return fmt.Errorf("%s: %w", configPath, ErrInRepository)
		case !errors.Is(err, fs.ErrNotExist): // a place that cannot be told is not outside
			return fmt.Errorf("%s: %w", configPath, err)
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
		dir = filepath.Dir(dir)
	}
}

// asGiven is err as a read of the config by the path the operator gave would report it.
func asGiven(configPath string, err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return &fs.PathError{Op: "open", Path: configPath, Err: pe.Err}
	}
	return fmt.Errorf("%s: %w", configPath, err)
}
