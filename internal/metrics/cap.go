package metrics

import (
	"fmt"
	"io"
	"os"

	"github.com/ouroboric-dev/odin/internal/credentials"
	"go.yaml.in/yaml/v3"
)

// PerRunCap is the dollar cap of one run, as a factory config sets it. Known is false when it sets none.
type PerRunCap struct {
	USD   float64
	Known bool
}

// ReadPerRunCap reads budget.per_run.usd from the factory config at path. It checks nothing else of the config.
func ReadPerRunCap(path string) (PerRunCap, error) {
	b, err := os.ReadFile(path) //nolint:gosec // the operator names the config on purpose
	if err != nil {
		return PerRunCap{}, fmt.Errorf("cannot read the config %s: %w", path, err)
	}
	if err := credentials.UnsetTokenEnvs(b); err != nil {
		return PerRunCap{}, fmt.Errorf("the config %s: %w", path, err)
	}
	var doc struct {
		Budget struct {
			PerRun struct {
				USD *float64 `yaml:"usd"`
			} `yaml:"per_run"`
		} `yaml:"budget"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return PerRunCap{}, fmt.Errorf("the config %s is not YAML it can read: %w", path, err)
	}
	if doc.Budget.PerRun.USD == nil {
		return PerRunCap{}, nil
	}
	return PerRunCap{USD: *doc.Budget.PerRun.USD, Known: true}, nil
}

// WriteCapLine writes the ygg-cost line of the per_run dollar cap.
func WriteCapLine(w io.Writer, c PerRunCap) {
	if !c.Known {
		fmt.Fprintln(w, "ygg-cost: per_run cap unknown")
		return
	}
	fmt.Fprintf(w, "ygg-cost: per_run cap $%.2f\n", c.USD)
}
