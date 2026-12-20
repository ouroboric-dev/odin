package cli

import (
	"github.com/ouroboric-dev/gleipnir/adapters"
	"github.com/ouroboric-dev/gungnir/schema"
)

// loadFactory reads factory.yaml with the adapters this build of ygg holds, so the loader names none itself.
func loadFactory(path string) (*schema.Factory, error) {
	return schema.LoadFactory(path, adapters.All)
}
