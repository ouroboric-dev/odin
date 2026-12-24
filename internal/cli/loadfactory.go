package cli

import (
	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
	"github.com/ouroboric-dev/odin/internal/credentials"
)

// loadFactory reads factory.yaml with the adapters this build of ygg holds, so the loader names none itself, and
// refuses one that names a credential's command from inside a repository.
func loadFactory(path string) (*schema.Factory, error) {
	f, err := schema.LoadFactory(path, adapters.All)
	if err != nil {
		return nil, err
	}
	if err := credentials.CheckPlace(path, f); err != nil {
		return nil, err
	}
	return f, nil
}
