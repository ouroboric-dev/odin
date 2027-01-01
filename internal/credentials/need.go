package credentials

import (
	"context"
	"errors"
	"fmt"

	"github.com/ouroboric-dev/gungnir/schema"
)

// SourceOf says where the credential of the endpoint comes from in f: a command, or else a variable. Both are empty for
// an endpoint that needs none, which is one of the operator's own whose entry names none.
func SourceOf(f *schema.Factory, endpoint string) (command []string, variable string) {
	if c := f.Endpoints[endpoint].Credential; c != nil {
		return c.Command, c.Env
	}
	return nil, usualVars[endpoint]
}

// key is where the credential of the endpoint stands in the config, which every message about it starts with.
func key(endpoint string) string { return "endpoints." + endpoint + ".credential" }

// Need asks for the credential of every endpoint given, and for the token of each tracker entry given: NeedVariables,
// which costs nothing, and then NeedCommands, so that nobody is asked to unlock a secret tool for what is refused.
// The endpoints are those of the config the holder was made from, as for Get.
func (h *Holder) Need(ctx context.Context, endpoints []string, trackers ...schema.FactoryTracker) error {
	if err := h.NeedVariables(ctx, endpoints, trackers...); err != nil {
		return err
	}
	return h.NeedCommands(ctx, endpoints, trackers...)
}

// NeedVariables looks at the variable of every such credential whose config names no command, and runs none. It
// returns the refusal of the first that is not set, which wraps ErrNotSet. A token_env variable that is set and empty
// passes: the adapter is handed it as it is.
func (h *Holder) NeedVariables(ctx context.Context, endpoints []string, trackers ...schema.FactoryTracker) error {
	for _, name := range endpoints {
		if command, _ := SourceOf(h.made, name); len(command) > 0 {
			continue
		}
		if _, err := h.Get(ctx, name); errors.Is(err, ErrNotSet) {
			return noSource(key(name), err)
		} else if err != nil {
			return err
		}
	}
	for _, t := range trackers {
		if t.TokenEnv != "" {
			if _, _, err := h.Tracker(ctx, t); errors.Is(err, ErrNotSet) {
				if !h.set(t.TokenEnv) {
					return noSource("trackers."+t.Project+".token", err)
				}
			} else if err != nil {
				return err
			}
		}
		// An auth: env entry needs every named variable set: TrackerEnv names only the variable, never a value.
		if _, err := h.TrackerEnv(ctx, t); err != nil {
			return err
		}
	}
	return nil
}

// NeedCommands runs the command of every such credential that has one, once, and returns the first failure.
func (h *Holder) NeedCommands(ctx context.Context, endpoints []string, trackers ...schema.FactoryTracker) error {
	for _, name := range endpoints {
		if command, _ := SourceOf(h.made, name); len(command) > 0 {
			if _, err := h.Get(ctx, name); err != nil {
				return err
			}
		}
	}
	for _, t := range trackers {
		if t.Token != nil {
			if _, _, err := h.Tracker(ctx, t); err != nil {
				return err
			}
		}
	}
	return nil
}

// noSource completes err, which says that the variable of the credential at key is not set, with the two ways out.
func noSource(key string, err error) error {
	return fmt.Errorf("%s: %w: name a command under %s, or set the variable", key, err, key)
}
