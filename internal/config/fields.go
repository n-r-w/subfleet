package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

const (
	// intTag is the YAML integer type.
	intTag = "!!int"
	// stringTag is the YAML string type.
	stringTag = "!!str"
)

// required checks mandatory scalar text before compilation.
func required(f fields.Fields, key string, value *string) error {
	if !f.Has(key) {
		return fmt.Errorf("missing %s", key)
	}
	return f.ReadNonempty(key, value)
}

// readPermissions applies each category's omission default independently.
func readPermissions(f fields.Fields, defaultAll bool) (policy.Permissions, error) {
	const agentsKey, workflowsKey = "agents", "workflows"
	agents, err := readGrants(f, agentsKey, defaultAll)
	if err != nil {
		return policy.Permissions{}, err
	}
	workflows, err := readGrants(f, workflowsKey, defaultAll)
	if err != nil {
		return policy.Permissions{}, err
	}
	return policy.Permissions{
		Agents:    agents,
		Workflows: workflows,
	}, nil
}

// readGrants decodes either the scalar wildcard or an explicit sequence.
func readGrants(f fields.Fields, key string, defaultAll bool) (policy.Grants, error) {
	node, ok := f.TakeNode(key)
	if !ok {
		return policy.Grants{
			All:   defaultAll,
			Names: nil,
		}, nil
	}
	if node.ShortTag() == stringTag && node.Value == policy.Wildcard {
		return policy.Grants{
			All:   true,
			Names: nil,
		}, nil
	}
	var names []string
	if err := fields.New(f.Base(), map[string]yaml.Node{key: node}).Read(key, &names); err != nil {
		return policy.Grants{}, err
	}
	grant := policy.Grants{
		All:   false,
		Names: make(map[string]struct{}, len(names)),
	}
	for _, name := range names {
		grant.Names[name] = struct{}{}
	}
	return grant, nil
}

// readPrompt substitutes only references from the original text.
func readPrompt(f fields.Fields) (string, error) {
	var raw string
	if err := f.ReadNonempty(promptKey, &raw); err != nil || raw == "" {
		return "", err
	}
	expanded, err := expandReferences(raw, f.Base())
	if err == nil && strings.TrimSpace(expanded) == "" {
		return "", errors.New("prompt is blank after expansion")
	}
	return expanded, err
}

// expandReferences substitutes relative files once, leaving their contents literal.
func expandReferences(raw, base string) (string, error) {
	var expanded strings.Builder
	for {
		prefix, rest, found := strings.Cut(raw, "{{")
		expanded.WriteString(prefix)
		if !found {
			break
		}
		path, suffix, closed := strings.Cut(rest, "}}")
		if !closed {
			return "", errors.New("prompt: unclosed reference")
		}
		if strings.TrimSpace(path) == "" {
			return "", errors.New("prompt: empty reference")
		}
		if filepath.IsAbs(path) {
			return "", fmt.Errorf("prompt: absolute reference %q", path)
		}
		data, err := fields.ReadRegularFile(filepath.Join(base, path))
		if err != nil {
			return "", fmt.Errorf("prompt: read reference %q: %w", path, err)
		}
		if !utf8.Valid(data) {
			return "", fmt.Errorf("prompt: reference %q is not UTF-8", path)
		}
		expanded.Write(data)
		raw = suffix
	}
	return expanded.String(), nil
}

// isString checks whether the effective node is a string without embedded NUL.
func isString(node *yaml.Node) bool {
	value := dereference(node)
	return value.ShortTag() == stringTag && !strings.ContainsRune(value.Value, 0)
}

// dereference returns the effective value of a YAML alias.
func dereference(node *yaml.Node) *yaml.Node {
	if node.Kind == yaml.AliasNode {
		return node.Alias
	}
	return node
}
