// Package fields decodes YAML configuration files and mapping nodes without implicit coercions.
package fields

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/env"
)

const (
	// intTag is the YAML integer type.
	intTag = "!!int"
	// stringTag is the YAML string type.
	stringTag = "!!str"
)

// Fields owns the remaining YAML fields while a record's settings are decoded.
type Fields struct {
	// base is the directory used to resolve relative paths within this mapping.
	base string
	// nodes holds unconsumed YAML mapping entries keyed by field name.
	nodes map[string]yaml.Node
}

// New constructs a Fields decoder over a YAML mapping rooted at base.
func New(base string, nodes map[string]yaml.Node) Fields {
	return Fields{
		base:  base,
		nodes: nodes,
	}
}

// Base returns the directory used to resolve relative paths in this mapping.
func (f Fields) Base() string {
	return f.base
}

// Has reports whether an unconsumed field with the given name is present.
func (f Fields) Has(name string) bool {
	_, ok := f.nodes[name]
	return ok
}

// TakeNode consumes a field if present and returns its dereferenced YAML node.
func (f Fields) TakeNode(name string) (yaml.Node, bool) {
	node, ok := f.nodes[name]
	if !ok {
		return yaml.Node{}, false
	}
	delete(f.nodes, name)
	return *dereference(&node), true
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
	path, err := env.ResolvePath(*target, f.base)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", name, err)
	}
	*target = path
	return nil
}

// CheckEmpty rejects fields not owned by the common loader or selected driver.
func (f Fields) CheckEmpty() error {
	for _, name := range slices.Sorted(maps.Keys(f.nodes)) {
		return fmt.Errorf("unknown or unsupported setting %q", name)
	}
	return nil
}

// ReadRegularFile reads an operator-selected text source without opening devices or pipes.
func ReadRegularFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q is not a regular file", path)
	}
	return os.ReadFile(path) //nolint:gosec // Operator-authored configuration path.
}

// ReadFile decodes a single-document YAML file into the projection requested by its caller.
func ReadFile(path string, target any) error {
	file, err := os.Open(path) //nolint:gosec // The operator selects the configuration file.
	if err != nil {
		return fmt.Errorf("open configuration: %w", err)
	}
	if readErr := errors.Join(Decode(file, target), file.Close()); readErr != nil {
		return fmt.Errorf("read configuration %q: %w", path, readErr)
	}
	return nil
}

// Decode accepts exactly one YAML document from r.
func Decode(r io.Reader, target any) error {
	dec := yaml.NewDecoder(r)
	if err := dec.Decode(target); err != nil {
		return err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return err
		}
		return errors.New("expected one YAML document")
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
