package credentials

import (
	"context"
	"errors"
	"fmt"

	"github.com/ouroboric-dev/gungnir/schema"
)

// For returns the credential a role needs, or "" for none: claude-code needs claude, and opencode and pi need
// openrouter on a model that is not local/<name>.
func For(role schema.Role) string {
	switch role.Agent {
	case "claude-code":
		return schema.CredentialClaude
	case "opencode", "pi":
		if _, local := schema.LocalModel(role.Model); !local {
			return schema.CredentialOpenRouter
		}
	}
	return ""
}

// Need asks for every credential the roles of f use, and for the token of each tracker entry given: NeedVariables,
// which costs nothing, and then NeedCommands, so that nobody is asked to unlock a secret tool for what is refused.
func (h *Holder) Need(ctx context.Context, f *schema.Factory, roles []string, trackers ...schema.FactoryTracker) error {
	if err := h.NeedVariables(ctx, f, roles, trackers...); err != nil {
		return err
	}
	return h.NeedCommands(ctx, f, roles, trackers...)
}

// NeedVariables looks at the variable of every such credential whose config names no command, and runs none. It
// returns the refusal of the first that is not set, which wraps ErrNotSet. A token_env variable that is set and empty
// passes: the adapter is handed it as it is.
func (h *Holder) NeedVariables(ctx context.Context, f *schema.Factory, roles []string, trackers ...schema.FactoryTracker) error {
	for _, role := range roles {
		name := For(f.Roles[role])
		if name == "" || len(h.sources[name].Command) > 0 {
			continue
		}
		if _, err := h.Get(ctx, name); errors.Is(err, ErrNotSet) {
			return noSource("credentials."+name, err)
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
func (h *Holder) NeedCommands(ctx context.Context, f *schema.Factory, roles []string, trackers ...schema.FactoryTracker) error {
	for _, role := range roles {
		if name := For(f.Roles[role]); name != "" && len(h.sources[name].Command) > 0 {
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

// Getenv serves an agent adapter as its view of the environment: for the variable of a credential it returns the
// value Get gives, and "" for every other. It runs no command: a credential that a command gives is "" until Get
// has had its answer, and after Close every one is "".
func (h *Holder) Getenv(variable string) string {
	for name, v := range envVars {
		if v != variable {
			continue
		}
		h.mu.Lock()
		closed := h.closed
		var a *answer
		command := h.sources[name].Command
		if len(command) > 0 {
			a = h.answers[answerID("credentials."+name, command)]
		}
		h.mu.Unlock()
		switch {
		case closed:
		case len(command) == 0:
			value, _ := h.variable(variable) // "" when it is not set
			return value
		case a != nil && a.ready():
			return a.value // "" when the command failed
		}
	}
	return ""
}
