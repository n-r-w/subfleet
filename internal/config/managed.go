package config

import (
	"errors"
	"fmt"

	"github.com/samber/mo"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

// readManaged resolves only explicitly named root launches, without probing installations.
func (d decoders) readManaged(
	top fields.Fields,
	backends map[string]policy.Backend,
	shared string,
) (map[string]policy.ManagedOrchestrator, error) {
	var nodes map[string]yaml.Node
	if err := top.Read(orchestratorManagedKey, &nodes); err != nil {
		return nil, err
	}
	result := make(map[string]policy.ManagedOrchestrator, len(nodes))
	entries := fields.New(top.Base(), nodes)
	for name := range nodes {
		if !validName(name) {
			return nil, fmt.Errorf("invalid managed configuration name %q", name)
		}
		var settings map[string]yaml.Node
		if err := entries.Read(name, &settings); err != nil {
			return nil, fmt.Errorf("managed: %w", err)
		}
		choice, err := readManagedChoice(fields.New(top.Base(), settings), shared)
		if err != nil {
			return nil, fmt.Errorf("managed.%s: %w", name, err)
		}
		backend, ok := backends[choice.Backend]
		if !ok {
			return nil, fmt.Errorf("managed.%s.backend refers to unknown backend %q", name, choice.Backend)
		}
		capability, ok := d.backends[backend.Driver].(ManagedConfigDecoder)
		if !ok {
			return nil, fmt.Errorf("managed.%s.backend %q does not support managed chats", name, choice.Backend)
		}
		if validateErr := capability.ValidateManaged(choice, backend); validateErr != nil {
			return nil, fmt.Errorf("managed.%s: %w", name, validateErr)
		}
		result[name] = choice
	}
	return result, nil
}

// readManagedChoice decodes one named managed orchestrator launch and appends its instructions to shared.
func readManagedChoice(f fields.Fields, shared string) (policy.ManagedOrchestrator, error) {
	var choice policy.ManagedOrchestrator
	var inline, path string
	var tools, excludeTools []string
	if err := errors.Join(
		required(f, backendKey, &choice.Backend),
		f.ReadNonempty(modelKey, &choice.Model),
		f.ReadNonempty(thinkingKey, &choice.Thinking),
		f.Read(orchestratorInstructionsKey, &inline),
		f.ReadPath(orchestratorInstructionsFileKey, &path),
		f.Read(toolsKey, &tools),
		f.Read(excludeToolsKey, &excludeTools),
	); err != nil {
		return policy.ManagedOrchestrator{}, err
	}
	if tools != nil {
		choice.Tools = mo.Some(tools)
	}
	if excludeTools != nil {
		choice.ExcludeTools = mo.Some(excludeTools)
	}
	seconds, waitErr := readMaxWaitSeconds(f)
	if waitErr != nil {
		return policy.ManagedOrchestrator{}, waitErr
	}
	choice.MaxWaitSeconds = seconds
	if err := f.CheckEmpty(); err != nil {
		return policy.ManagedOrchestrator{}, err
	}
	if path != "" {
		if err := checkInstructions(path); err != nil {
			return policy.ManagedOrchestrator{}, err
		}
	}
	body, err := resolveInstructions(inline, mo.EmptyableToOption(path))
	if err != nil {
		return policy.ManagedOrchestrator{}, err
	}
	choice.Instructions = joinInstructions(shared, body)
	return choice, nil
}
