package credentials

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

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

// secretForm completes the refusal of a name that SecretName does not take.
func secretForm() string {
	last := len(secretWords) - 1
	return "such a name holds " + strings.Join(secretWords[:last], ", ") + " or " + secretWords[last] + ", or ends in " + secretSuffix
}

// UnsetTokenEnvs takes the variables that the factory config in data names with token_env out of the program's
// environment, through UnsetOnLoad. Whoever reads the operator's config calls it before it starts a program, Load too:
// it asks nothing of the config, which need not load. A name is taken wherever a token_env stands, in each document
// read, and only when it looks like a secret's. Bytes that are not YAML name nothing.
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

// tokenEnvs is the value of every token_env key at n and below it, key and value read as scalarText reads them. An
// alias is not walked into: what it stands for is walked where it is written.
func tokenEnvs(n *yaml.Node) []string {
	var names []string
	for i, child := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 1 && scalarText(n.Content[i-1]) == "token_env" {
			names = append(names, scalarText(child))
		}
		names = append(names, tokenEnvs(child)...)
	}
	return names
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
