package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/samber/mo"
	"go.yaml.in/yaml/v3"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// Workflow keys name the accepted YAML fields.
const (
	workflowsDirKey = "workflows_dir"
	stagesKey       = "stages"
	transitionsKey  = "transitions"
	groundsKey      = "grounds"
	idKey           = "id"
	descriptionKey  = "description"
	promptKey       = "prompt"
)

// readWorkflows returns a non-nil map even for an empty configured directory.
func readWorkflows(dir string) (map[string]workflow.Definition, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read workflows_dir: %w", err)
	}
	defs := make(map[string]workflow.Definition)
	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		if entry.IsDir() || (ext != ".yaml" && ext != ".yml") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		id := strings.TrimSuffix(entry.Name(), ext)
		if id == policy.Wildcard || strings.TrimSpace(id) == "" || !utf8.ValidString(id) {
			return nil, fmt.Errorf("invalid workflow ID in %q", path)
		}
		if _, ok := defs[id]; ok {
			return nil, fmt.Errorf("duplicate workflow ID %q in %q", id, path)
		}
		var doc yaml.Node
		if readErr := readYAML(path, &doc); readErr != nil {
			return nil, readErr
		}
		def, decodeErr := decodeWorkflow(dir, id, doc.Content[0])
		if decodeErr != nil {
			return nil, fmt.Errorf("workflow %q: %w", path, decodeErr)
		}
		defs[id] = def
	}
	return defs, nil
}

// workflowFields checks keys before YAML can coerce them into strings or merge mappings.
func workflowFields(dir string, node *yaml.Node) (Fields, error) {
	n := dereference(node)
	if n.Kind != yaml.MappingNode || n.ShortTag() != "!!map" {
		return Fields{}, fmt.Errorf("line %d: expected mapping", n.Line)
	}
	const pairSize = 2
	nodes := make(map[string]yaml.Node, len(n.Content)/pairSize)
	for i := 0; i < len(n.Content); i += pairSize {
		k := n.Content[i]
		if !isString(k) || k.Kind != yaml.ScalarNode {
			return Fields{}, fmt.Errorf("line %d: expected a string key", k.Line)
		}
		if _, ok := nodes[k.Value]; ok {
			return Fields{}, fmt.Errorf("line %d: duplicate key %q", k.Line, k.Value)
		}
		nodes[k.Value] = *n.Content[i+1]
	}
	return Fields{
		base:  dir,
		nodes: nodes,
	}, nil
}

// readRecords decodes the ordered stages, edges or grounds with indexed diagnostics.
func readRecords[T any](fields Fields, key string, decode func(Fields) (T, error)) ([]T, error) {
	node, ok := fields.nodes[key]
	if !ok {
		return nil, nil
	}
	delete(fields.nodes, key)
	n := dereference(&node)
	if n.Kind != yaml.SequenceNode || n.ShortTag() != "!!seq" {
		return nil, fmt.Errorf("%s: expected sequence", key)
	}
	result := make([]T, 0, len(n.Content))
	for i, item := range n.Content {
		record, err := workflowFields(fields.base, item)
		var value T
		if err == nil {
			value, err = decode(record)
		}
		if err == nil {
			err = record.CheckEmpty()
		}
		if err != nil {
			return nil, fmt.Errorf("%s[%d]: %w", key, i, err)
		}
		result = append(result, value)
	}
	return result, nil
}

// decodeWorkflow reads the single mapping allowed in a workflow file.
func decodeWorkflow(dir, id string, node *yaml.Node) (workflow.Definition, error) {
	f, err := workflowFields(dir, node)
	if err != nil {
		return workflow.Definition{}, err
	}
	var description string
	if descriptionErr := f.required(descriptionKey, &description); descriptionErr != nil {
		return workflow.Definition{}, descriptionErr
	}
	prompt, err := f.readPrompt()
	if err != nil {
		return workflow.Definition{}, err
	}
	stages, err := readRecords(f, stagesKey, readStage)
	if err != nil {
		return workflow.Definition{}, err
	}
	edges, err := readRecords(f, transitionsKey, readTransition)
	if err != nil {
		return workflow.Definition{}, err
	}
	if fieldErr := f.CheckEmpty(); fieldErr != nil {
		return workflow.Definition{}, fieldErr
	}
	return workflow.Compile(id, description, mo.EmptyableToOption(prompt), stages, edges)
}

// readStage requires full guidance and validates both boolean markers.
func readStage(f Fields) (workflow.Stage, error) {
	var stage workflow.Stage
	var description string
	if err := f.required(idKey, &stage.ID); err != nil {
		return workflow.Stage{}, err
	}
	if err := f.required("goal", &stage.Goal); err != nil {
		return workflow.Stage{}, err
	}
	if err := f.ReadNonempty(descriptionKey, &description); err != nil {
		return workflow.Stage{}, err
	}
	stage.Description = mo.EmptyableToOption(description)
	if err := f.Read("initial", &stage.Initial); err != nil {
		return workflow.Stage{}, err
	}
	if err := f.Read("final", &stage.Final); err != nil {
		return workflow.Stage{}, err
	}
	prompt, err := f.readPrompt()
	if err != nil {
		return workflow.Stage{}, err
	}
	if prompt == "" {
		return workflow.Stage{}, errors.New("missing prompt")
	}
	stage.Prompt = prompt
	return stage, nil
}

// readTransition decodes one directed edge with its local choices.
func readTransition(f Fields) (workflow.Transition, error) {
	var edge workflow.Transition
	if err := f.required("from", &edge.From); err != nil {
		return workflow.Transition{}, err
	}
	if err := f.required("to", &edge.To); err != nil {
		return workflow.Transition{}, err
	}
	if err := f.required("type", &edge.Type); err != nil {
		return workflow.Transition{}, err
	}
	grounds, err := readRecords(f, groundsKey, readGround)
	edge.Grounds = grounds
	return edge, err
}

// readGround requires a reason and its explanation.
func readGround(f Fields) (workflow.Ground, error) {
	var g workflow.Ground
	if err := f.required(idKey, &g.ID); err != nil {
		return workflow.Ground{}, err
	}
	if err := f.required("when", &g.When); err != nil {
		return workflow.Ground{}, err
	}
	return g, nil
}
