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
// it asks nothing of the config, which need not load. A name is taken wherever a token_env stands, and only when it
// looks like a secret's. Bytes that are not YAML name nothing.
func UnsetTokenEnvs(data []byte) error {
	var doc yaml.Node
	if UnsetOnLoad == nil || yaml.NewDecoder(bytes.NewReader(data)).Decode(&doc) != nil {
		return nil
	}
	for _, name := range tokenEnvs(&doc) {
		if err := unsetOnLoad(name); err != nil {
			return err
		}
	}
	return nil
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

// tokenEnvs is the value of every token_env key at n and below it. An alias is not walked into: what it stands for is
// walked where it is written.
func tokenEnvs(n *yaml.Node) []string {
	var names []string
	for i, child := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 1 && n.Content[i-1].Value == "token_env" {
			value := child
			if value.Kind == yaml.AliasNode {
				value = value.Alias
			}
			if value.Kind == yaml.ScalarNode {
				names = append(names, value.Value)
			}
		}
		names = append(names, tokenEnvs(child)...)
	}
	return names
}
