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

// Need asks for every credential the roles of f use, and for the token of each tracker entry given, and returns the
// first failure, so that ygg refuses before a session starts: a command that fails, or a credential with no source,
// which is one whose config names no command and whose variable is not set. The error of the latter wraps ErrNotSet.
// A token_env variable that is set and empty passes: the adapter is handed it as it is. Every variable is looked at
// before any command runs, so that nobody is asked to unlock a secret tool for what is refused.
func (h *Holder) Need(ctx context.Context, f *schema.Factory, roles []string, trackers ...schema.FactoryTracker) error {
	var variables, commands []string
	for _, role := range roles {
		switch name := For(f.Roles[role]); {
		case name == "":
		case len(h.sources[name].Command) > 0:
			commands = append(commands, name)
		default:
			variables = append(variables, name)
		}
	}
	for _, name := range variables {
		if _, err := h.Get(ctx, name); errors.Is(err, ErrNotSet) {
			return noSource("credentials."+name, err)
		} else if err != nil {
			return err
		}
	}
	for _, t := range trackers {
		if t.TokenEnv == "" {
			continue
		}
		if _, _, err := h.Tracker(ctx, t); errors.Is(err, ErrNotSet) {
			if !h.set(t.TokenEnv) {
				return noSource("trackers."+t.Project+".token", err)
			}
		} else if err != nil {
			return err
		}
	}
	for _, name := range commands {
		if _, err := h.Get(ctx, name); err != nil {
			return err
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
