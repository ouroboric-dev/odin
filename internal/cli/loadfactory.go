package cli

import (
	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
)

// loadFactory reads factory.yaml with the adapters this build of ygg holds, so the loader names none itself, and
// refuses one that names a credential's command from inside a repository.
func loadFactory(path string) (*schema.Factory, error) {
	f, _, err := credentials.Load(path, adapters.All)
	return f, err
}

// loadOldFactory is loadFactory for what only reads or cleans a run: a config from before endpoints loads too.
func loadOldFactory(path string) (*schema.Factory, error) {
	f, _, err := credentials.LoadOld(path, adapters.All)
	return f, err
}
