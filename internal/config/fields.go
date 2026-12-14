package config

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

const (
	// intTag is the YAML integer type.
	intTag = "!!int"
	// stringTag is the YAML string type.
	stringTag = "!!str"
)

// Fields owns the remaining YAML fields while a record's settings are decoded.
type Fields struct {
	base  string
	nodes map[string]yaml.Node
}

// Read decodes and consumes a field if present, retaining the target's default otherwise.
func (f Fields) Read(name string, target any) error {
	node, ok := f.nodes[name]
	if !ok {
		return nil
	}
	delete(f.nodes, name)
	value := dereference(&node)
	if err := validateType(value, target); err != nil {
		return fmt.Errorf("decode %s: %w", name, err)
	}
	if err := value.Decode(target); err != nil {
		return fmt.Errorf("decode %s: %w", name, err)
	}
	return nil
}

// ReadNonempty decodes a string, rejecting a blank value when supplied.
func (f Fields) ReadNonempty(name string, target *string) error {
	_, present := f.nodes[name]
	if err := f.Read(name, target); err != nil {
		return err
	}
	if present && strings.TrimSpace(*target) == "" {
		return fmt.Errorf("%s must not be blank", name)
	}
	return nil
}

// ReadPath resolves a configured path without requiring the target to exist.
func (f Fields) ReadPath(name string, target *string) error {
	if err := f.ReadNonempty(name, target); err != nil {
		return err
	}
	if *target == "" {
		return nil
	}
	path, err := resolvePath(*target, f.base)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", name, err)
	}
	*target = path
	return nil
}

// required checks mandatory scalar text before compilation.
func (f Fields) required(key string, value *string) error {
	if _, ok := f.nodes[key]; !ok {
		return fmt.Errorf("missing %s", key)
	}
	return f.ReadNonempty(key, value)
}

// readPermissions applies each category's omission default independently.
func (f Fields) readPermissions(defaultAll bool) (policy.Permissions, error) {
	const agentsKey, workflowsKey = "agents", "workflows"
	agents, err := f.readGrants(agentsKey, defaultAll)
	if err != nil {
		return policy.Permissions{}, err
	}
	workflows, err := f.readGrants(workflowsKey, defaultAll)
	if err != nil {
		return policy.Permissions{}, err
	}
	return policy.Permissions{
		Agents:    agents,
		Workflows: workflows,
	}, nil
}

// readGrants decodes either the scalar wildcard or an explicit sequence.
func (f Fields) readGrants(key string, defaultAll bool) (policy.Grants, error) {
	node, ok := f.nodes[key]
	if !ok {
		return policy.Grants{
			All:   defaultAll,
			Names: nil,
		}, nil
	}
	if value := dereference(&node); value.ShortTag() == stringTag && value.Value == policy.Wildcard {
		delete(f.nodes, key)
		return policy.Grants{
			All:   true,
			Names: nil,
		}, nil
	}
	var names []string
	if err := f.Read(key, &names); err != nil {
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
func (f Fields) readPrompt() (string, error) {
	var raw string
	if err := f.ReadNonempty(promptKey, &raw); err != nil || raw == "" {
		return "", err
	}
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
		// The trusted workflow author selects the relative file.
		data, err := os.ReadFile(filepath.Join(f.base, path)) //nolint:gosec // Operator-authored reference.
		if err != nil {
			return "", fmt.Errorf("prompt: read reference %q: %w", path, err)
		}
		if !utf8.Valid(data) {
			return "", fmt.Errorf("prompt: reference %q is not UTF-8", path)
		}
		expanded.Write(data)
		raw = suffix
	}
	if strings.TrimSpace(expanded.String()) == "" {
		return "", errors.New("prompt is blank after expansion")
	}
	return expanded.String(), nil
}

// CheckEmpty rejects fields not owned by the common loader or selected driver.
func (f Fields) CheckEmpty() error {
	for _, name := range slices.Sorted(maps.Keys(f.nodes)) {
		return fmt.Errorf("unknown or unsupported setting %q", name)
	}
	return nil
}

// validateType rejects YAML scalar coercions before decoding a typed field.
func validateType(node *yaml.Node, target any) error {
	var valid bool
	tag := node.ShortTag()
	switch target.(type) {
	case *string:
		valid = isString(node)
	case *bool:
		valid = tag == "!!bool"
	case *int:
		valid = tag == intTag
	case *float64:
		valid = tag == "!!float" || tag == intTag
	case *[]string:
		valid = node.Kind == yaml.SequenceNode
		for _, item := range node.Content {
			if !isString(item) {
				return errors.New("sequence items must be YAML strings without NUL bytes")
			}
		}
	case *map[string]yaml.Node:
		valid = node.Kind == yaml.MappingNode
	case *map[string]string:
		return validateStringMap(node)
	}
	if !valid {
		return fmt.Errorf("invalid YAML value of type %s for %T", tag, target)
	}
	return nil
}

// validateStringMap checks the effective values after YAML merges and aliases.
func validateStringMap(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("expected a mapping, got %s", node.ShortTag())
	}
	var entries map[string]yaml.Node
	if err := node.Decode(&entries); err != nil {
		return fmt.Errorf("decode string map: %w", err)
	}
	for name := range entries {
		entry := entries[name]
		if !isString(&entry) {
			return fmt.Errorf("%q must be a YAML string without NUL bytes", name)
		}
	}
	return nil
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
