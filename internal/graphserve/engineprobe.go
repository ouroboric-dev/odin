package graphserve

import (
	"context"
	"os"

	"github.com/ouroboric-dev/gleipnir/sandbox"
)

// ProbeEngine opens the engine with sandbox.New and calls Info, returning the error of either.
// It does not check Info.Rootless: ygg doctor reports that.
func ProbeEngine(ctx context.Context, engine string) error {
	work, err := os.MkdirTemp("", "ygg-probe-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	d, err := sandbox.New(engine, sandbox.Config{}, work)
	if err != nil {
		return err
	}
	_, err = d.Info(ctx)
	return err
}
