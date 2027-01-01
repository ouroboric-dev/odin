package credentials

import (
	"bytes"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

// UnsetOnLoad, when it is set, takes a variable out of the program's own environment: UnsetTokenEnvs calls it for each
// token_env of a config, so that no program started afterwards inherits one, the programs of a command that makes no
// holder too. Only the real program sets it, once, before anything reads a config: what reads such a variable takes it
// from the environment ygg was started with.
var UnsetOnLoad func(string) error

// secretWords are what the name of a secret's variable holds, in any letter case.
var secretWords = []string{"TOKEN", "KEY", "SECRET", "PASSWORD", "CREDENTIAL"}

// secretSuffix ends the name of a personal access token's variable, such as GH_PAT. It is a suffix and not one of the
// words, since PATH holds PAT.
const secretSuffix = "_PAT"

// SecretName says whether the environment variable name looks like the name of a secret. A report hides the value of
// such a variable, and a tracker's token_env must be one, since ygg takes it out of its environment: the rule keeps out
// the names ygg relies on, such as PATH, HOME and the XDG folders. An operator can still name a variable that a tool
// reads, such as a registry token.
func SecretName(name string) bool {
	up := strings.ToUpper(name)
	return strings.HasSuffix(up, secretSuffix) ||
		slices.ContainsFunc(secretWords, func(w string) bool { return strings.Contains(up, w) })
}

// Shown is name for a message when the variable is set, or when name has the form that names of variables have. Another one
// may be the credential itself, pasted where its variable belongs, so it is not shown.
func Shown(name string, set bool) string {
	if set || !strings.ContainsFunc(name, unicode.IsLower) {
		return name
	}
	return "a variable whose name is not shown (it has lower case letters, so it may be a pasted token)"
}

// shownProgram completes "the command" in a message: with its program, or, when there is no such program, without it. The
// credential itself may have been pasted where its command belongs.
func shownProgram(program string) string {
	if _, err := exec.LookPath(program); err != nil {
		return "whose program cannot run (its name is not shown, since it may be a pasted token)"
	}
	return program
}

// noSecretName completes the refusal of a name that SecretName does not take, after the key where it stands.
func noSecretName() string {
	last := len(secretWords) - 1
	return "does not look like the name of a secret, and is not shown, since it may be a pasted token: such a name holds " + strings.Join(secretWords[:last], ", ") + " or " + secretWords[last] + ", or ends in " + secretSuffix
}

// UnsetTokenEnvs takes the variables that the factory config in data names with token_env, or as the env of a
// credential, out of the program's environment, through UnsetOnLoad. Whoever reads the operator's config calls it
// before it starts a program, Load too: it asks nothing of the config, which need not load. A name is taken wherever
// such a key stands, in each document read, and only when it looks like a secret's. Bytes that are not YAML name
// nothing.
func UnsetTokenEnvs(data []byte) error {
	if UnsetOnLoad == nil {
		return nil
	}
	for dec := yaml.NewDecoder(bytes.NewReader(data)); ; {
		var doc yaml.Node
		if dec.Decode(&doc) != nil { // the end, or what is not YAML
			return nil
		}
		for _, name := range tokenEnvs(&doc) {
			if err := unsetOnLoad(name); err != nil {
				return err
			}
		}
	}
}

// unsetOnLoad takes name out of the program's environment through UnsetOnLoad, when that is set and name looks like
// the name of a secret.
func unsetOnLoad(name string) error {
	if UnsetOnLoad == nil || !SecretName(name) {
		return nil
	}
	if err := UnsetOnLoad(name); err != nil {
		return fmt.Errorf("taking %s out of the environment: %w", name, err)
	}
	return nil
}

// tokenEnvs is the value of every token_env key at n and below it, and of every env key of a credential, key and value
// read as scalarText reads them. An alias is not walked into: what it stands for is walked where it is written. The
// alias of a credential is, since the key that makes its env a secret's name stands here.
func tokenEnvs(n *yaml.Node) []string {
	var names []string
	for i, child := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 1 {
			switch scalarText(n.Content[i-1]) {
			case "token_env":
				names = append(names, scalarText(child))
			case "credential":
				names = append(names, envOf(child))
			}
		}
		names = append(names, tokenEnvs(child)...)
	}
	return names
}

// envOf is the value of the env key of the mapping n, or of the one it is an alias of; "" without one.
func envOf(n *yaml.Node) string {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if n.Kind != yaml.MappingNode {
		return ""
	}
	for i := 1; i < len(n.Content); i += 2 {
		if scalarText(n.Content[i-1]) == "env" {
			return scalarText(n.Content[i])
		}
	}
	return ""
}

// scalarText is the string that the scalar n, or the scalar it is an alias of, stands for: a !!binary one is decoded.
// It is empty for any other node, and for a scalar that does not decode.
func scalarText(n *yaml.Node) string {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	var s string
	if n.Kind != yaml.ScalarNode || n.Decode(&s) != nil {
		return ""
	}
	return s
}
