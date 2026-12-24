package credentials

import (
	"context"
	"errors"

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

// Need asks for every credential the roles of f use, and returns the first failure, so that a command that fails
// stops ygg before a session starts. A variable that is not set is no failure here: the config names no command
// for it, and the session that needs it says so itself.
func (h *Holder) Need(ctx context.Context, f *schema.Factory, roles []string) error {
	for _, role := range roles {
		name := For(f.Roles[role])
		if name == "" {
			continue
		}
		if _, err := h.Get(ctx, name); err != nil && !errors.Is(err, ErrNotSet) {
			return err
		}
	}
	return nil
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
