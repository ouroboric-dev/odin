package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// marking is a credential's command that would leave a mark if it ran, and the path of the mark.
func marking(t *testing.T) (command, mark string) {
	t.Helper()
	dir := t.TempDir()
	command, mark = filepath.Join(dir, "secret"), filepath.Join(dir, "ran")
	if err := os.WriteFile(command, []byte("#!/bin/sh\necho ran > "+mark+"\necho made-up-answer\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return command, mark
}

// doctorWith runs ygg doctor with environ as the environment the command was started with, and returns its output.
func doctorWith(t *testing.T, environ []string, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	c := &command{ctx: context.Background(), out: &out, err: &out, environ: func() []string { return slices.Clone(environ) }}
	defer c.closeCredentials()
	c.doctor(args)
	return out.String()
}

// credentialLines are the lines of doctor's output about a credential.
func credentialLines(out string) []string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, " credentials.") {
			lines = append(lines, l)
		}
	}
	return lines
}

const (
	claudeAndOpenRouter = "  reviewer: { agent: claude-code, model: opus }\n" +
		"  triager: { agent: opencode, model: openrouter/openai/gpt-5 }\n"
	weakest = "), the weakest source"
	// paid is what roles that need a credential need of a config: a sandbox (its engine is at no socket here) and
	// dollar caps.
	paid = "sandbox:\n  engine: unix:///run/ygg-no-engine.sock\n" +
		"budget:\n  per_run: { tokens: 100000, turns: 100, usd: 5 }\n  per_day: { tokens: 200000, turns: 200, usd: 10 }\n"
)

// rolesAnd is body, a factory.yaml of project(), with further roles and with further top-level text before it.
func rolesAnd(body, roles, top string) string {
	return top + strings.Replace(body, "roles:\n", "roles:\n"+roles, 1)
}

func TestDoctorNamesEachSource(t *testing.T) {
	t.Parallel()
	claude, _ := marking(t)
	token, _ := marking(t)
	dir, config := project(t, "script.yaml", paid)
	top := "credentials:\n  claude:\n    command: [" + claude + ", --ref, made-up-reference]\n" +
		"trackers:\n" +
		"  - { project: acme/shop, kind: command, command: adapter, scope: a/b, token_env: SHOP_TOKEN }\n" +
		"  - { project: acme/api, kind: command, command: adapter, scope: a/c, token: { command: [" + token + ", made-up-item] } }\n" +
		"  - { project: acme/open, kind: command, command: adapter, scope: a/d }\n"
	if err := os.WriteFile(config, []byte(rolesAnd(read(t, config), claudeAndOpenRouter, top)), 0o600); err != nil {
		t.Fatal(err)
	}

	out := doctorWith(t, []string{"SHOP_TOKEN=made-up-value"}, "--project", dir, "--config", config)

	want := []string{
		"OK    credentials.claude: from the command " + claude,
		"OK    credentials.openrouter: from the environment (OPENROUTER_API_KEY" + weakest,
		"WARN  credentials.openrouter: OPENROUTER_API_KEY is not set",
		"OK    credentials.trackers.acme/api: from the command " + token,
		"OK    credentials.trackers.acme/shop: from the environment (SHOP_TOKEN" + weakest,
		// Claude Code reaches its provider through the gateway: the other adapter's session is still given its key.
		"WARN  credentials.openrouter: the session of the role triager is given this credential, and its agent can read it",
	}
	if got := credentialLines(out); !slices.Equal(got, want) {
		t.Errorf("lines\n%s\nwant\n%s\nin\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"), out)
	}
	for _, secret := range []string{"made-up-value", "made-up-reference", "made-up-item", "made-up-answer"} {
		if strings.Contains(out, secret) {
			t.Errorf("doctor printed %q:\n%s", secret, out)
		}
	}
}

// A role that needs no credential, a scripted one or one on a local model, brings no line.
func TestDoctorNamesNoCredentialThatNoRoleNeeds(t *testing.T) {
	t.Parallel()
	claude, _ := marking(t)
	dir, config := project(t, "script.yaml", "credentials:\n  claude:\n    command: ["+claude+"]\n")
	out := doctorWith(t, nil, "--project", dir, "--config", config)
	if got := credentialLines(out); len(got) != 0 || !strings.Contains(out, "OK    config: ") {
		t.Errorf("lines %q in\n%s", got, out)
	}
}

func TestDoctorRunsNoCommand(t *testing.T) {
	t.Parallel()
	claude, claudeMark := marking(t)
	openrouter, openrouterMark := marking(t)
	token, tokenMark := marking(t)
	dir, config := project(t, "script.yaml", paid)
	top := "credentials:\n  claude:\n    command: [" + claude + "]\n  openrouter:\n    command: [" + openrouter + "]\n" +
		"trackers:\n  - { project: acme/shop, kind: command, command: adapter, scope: a/b, token: { command: [" + token + "] } }\n"
	if err := os.WriteFile(config, []byte(rolesAnd(read(t, config), claudeAndOpenRouter, top)), 0o600); err != nil {
		t.Fatal(err)
	}

	out := doctorWith(t, nil, "--project", dir, "--config", config)

	// And one for the role whose session is still given a credential.
	if got := credentialLines(out); len(got) != 4 {
		t.Errorf("want a line for each of the three commands and one for the given credential, got %q in\n%s", got, out)
	}
	for _, mark := range []string{claudeMark, openrouterMark, tokenMark} {
		if _, err := os.Stat(mark); err == nil {
			t.Errorf("a credential's command ran: %s", mark)
		}
	}
}

// The real program takes the credential variables out of its own environment: doctor still finds them set, in the copy
// the command kept.
//
// serial: it sets the process environment.
func TestDoctorFindsAVariableTheProgramTookOutOfItsEnvironment(t *testing.T) {
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "made-up-value")
	dir, config := project(t, "script.yaml", paid)
	if err := os.WriteFile(config, []byte(rolesAnd(read(t, config), "  reviewer: { agent: claude-code, model: opus }\n", "")), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	c := &command{ctx: context.Background(), out: &out, err: &out}
	defer c.closeCredentials()
	// In place of os.Unsetenv: the variable is left empty, which reads as not set, and the test's end puts it back.
	takeOut := func(name string) error { t.Setenv(name, ""); return nil }
	if err := c.takeCredentials(takeOut); err != nil {
		t.Fatal(err)
	}
	c.doctor([]string{"--project", dir, "--config", config})
	want := []string{"OK    credentials.claude: from the environment (CLAUDE_CODE_OAUTH_TOKEN" + weakest}
	if got := credentialLines(out.String()); !slices.Equal(got, want) {
		t.Errorf("lines %q, want %q in\n%s", got, want, out.String())
	}
}

// The adapters' warnings about the environment read the command's copy of it, not the process's.
//
// serial: it sets the process environment.
func TestDoctorsAdaptersReadTheCommandsEnvironment(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	dir, config := project(t, "script.yaml", paid)
	if err := os.WriteFile(config, []byte(rolesAnd(read(t, config), "  reviewer: { agent: claude-code, model: opus }\n", "")), 0o600); err != nil {
		t.Fatal(err)
	}
	out := doctorWith(t, []string{"ANTHROPIC_API_KEY=made-up-value"}, "--project", dir, "--config", config)
	if !strings.Contains(out, "WARN  env: ANTHROPIC_API_KEY is set in this shell") {
		t.Errorf("no warning about the command's ANTHROPIC_API_KEY:\n%s", out)
	}
}
