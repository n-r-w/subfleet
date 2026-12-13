package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/samber/mo"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// decoders supplies the adapter-owned YAML readers for the daemon.
type decoders struct {
	backends map[driver.Kind]DriverConfigDecoder
	server   map[driver.Kind]ServerConfigDecoder
}

// resolveBackends validates installations by name and selects decoders by authored type.
func (d document) resolveBackends(base string, adapters decoders) (map[string]policy.Backend, error) {
	result := make(map[string]policy.Backend, len(d.Backends))
	for name, nodes := range d.Backends {
		if !validName(name) {
			return nil, fmt.Errorf("invalid backend name %q", name)
		}
		backend, err := resolveBackend(Fields{
			base:  base,
			nodes: nodes,
		}, adapters)
		if err != nil {
			return nil, fmt.Errorf("backends.%s: %w", name, err)
		}
		result[name] = backend
	}
	return result, nil
}

// resolveBackend validates the installation and delegates the driver-specific settings.
func resolveBackend(fields Fields, adapters decoders) (policy.Backend, error) {
	const (
		binKey       = "bin"
		extraArgsKey = "extra_args"
		envKey       = "env"
		homeEnv      = "HOME"
	)
	kind, profile, err := resolveDriverAndProfile(fields)
	if err != nil {
		return policy.Backend{}, err
	}
	backend := policy.Backend{
		Driver:    kind,
		Profile:   profile,
		Bin:       "",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}
	if readErr := errors.Join(
		fields.ReadNonempty(binKey, &backend.Bin),
		fields.Read(extraArgsKey, &backend.ExtraArgs),
		fields.Read(envKey, &backend.Env),
	); readErr != nil {
		return policy.Backend{}, readErr
	}
	if strings.ContainsRune(backend.Bin, '/') {
		path, pathErr := resolvePath(backend.Bin, fields.base)
		if pathErr != nil {
			return policy.Backend{}, fmt.Errorf("resolve bin: %w", pathErr)
		}
		backend.Bin = path
	}
	for key, value := range backend.Env {
		if key == homeEnv || key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
			return policy.Backend{}, fmt.Errorf("invalid backend environment setting %q", key)
		}
	}
	decoder, ok := adapters.backends[backend.Driver]
	if !ok {
		return policy.Backend{}, fmt.Errorf("no configuration decoder for %q", backend.Driver)
	}
	return decoder.DecodeBackend(fields, backend)
}

// resolveDriverAndProfile maps authored backend type and profile fields to internal kinds.
func resolveDriverAndProfile(fields Fields) (driver.Kind, driver.ProfileKind, error) {
	const (
		piType     = "pi"
		codexType  = "codex"
		tmuxType   = "tmux"
		acpType    = "acp"
		typeKey    = "type"
		profileKey = "profile"
	)
	var authoredType string
	if err := fields.Read(typeKey, &authoredType); err != nil {
		return "", "", err
	}
	var profile string
	_, hasProfile := fields.nodes[profileKey]
	if err := fields.ReadNonempty(profileKey, &profile); err != nil {
		return "", "", err
	}
	switch authoredType {
	case piType:
		if hasProfile {
			return "", "", fmt.Errorf("backend type %q does not support profile", authoredType)
		}
		return driver.PiRPC, "", nil
	case codexType:
		if hasProfile {
			return "", "", fmt.Errorf("backend type %q does not support profile", authoredType)
		}
		return driver.CodexAppServer, "", nil
	case tmuxType:
		if !hasProfile {
			return "", "", fmt.Errorf("backend type %q requires profile", authoredType)
		}
		return driver.TmuxSession, driver.ProfileKind(profile), nil
	case acpType:
		if hasProfile {
			return driver.ACP, driver.ProfileKind(profile), nil
		}
		return driver.ACP, driver.Generic, nil
	default:
		return "", "", fmt.Errorf("unsupported backend type %q", authoredType)
	}
}

// resolveAgents checks each role against its selected installation.
func (d document) resolveAgents(
	base string,
	backends map[string]policy.Backend,
	adapters decoders,
	workflows map[string]workflow.Definition,
) (map[string]policy.Agent, error) {
	result := make(map[string]policy.Agent, len(d.Agents))
	for name, nodes := range d.Agents {
		if !policy.ValidAgentName(name) {
			return nil, fmt.Errorf("invalid agent name %q", name)
		}
		fields := Fields{
			base:  base,
			nodes: nodes,
		}
		agent, err := readAgent(fields, workflows)
		if err != nil {
			return nil, fmt.Errorf("agents.%s: %w", name, err)
		}
		if !agent.Type.Delegatable() {
			result[name] = agent
			continue
		}
		backend, ok := backends[agent.Backend]
		if !ok {
			return nil, fmt.Errorf("agents.%s.backend refers to unknown backend %q", name, agent.Backend)
		}
		agent.Settings, err = adapters.backends[backend.Driver].DecodeAgent(fields, agent, backend)
		if err != nil {
			return nil, fmt.Errorf("agents.%s: %w", name, err)
		}
		result[name] = agent
	}
	for name := range result {
		for target := range result[name].Agents.Names {
			role, ok := result[target]
			if !ok {
				return nil, fmt.Errorf("agents.%s.agents refers to unknown agent %q", name, target)
			}
			if !role.Type.Delegatable() {
				return nil, fmt.Errorf("agents.%s.agents cannot target main agent %q", name, target)
			}
		}
	}
	return result, nil
}

// readAgent decodes identity and grants before any launch fields.
func readAgent(fields Fields, workflows map[string]workflow.Definition) (policy.Agent, error) {
	const (
		typeKey      = "type"
		agentsKey    = "agents"
		workflowsKey = "workflows"
		initialKey   = "initial_workflow"
	)
	var agent policy.Agent
	var kind string
	if err := fields.ReadNonempty(typeKey, &kind); err != nil {
		return policy.Agent{}, err
	}
	agent.Type = policy.AgentType(kind)
	if !agent.Type.Delegatable() && !agent.Type.Direct() {
		return policy.Agent{}, fmt.Errorf("invalid agent type %q", kind)
	}
	var err error
	agent.Agents, err = fields.readGrants(agentsKey)
	if err != nil {
		return policy.Agent{}, err
	}
	agent.Workflows, err = fields.readGrants(workflowsKey)
	if err != nil {
		return policy.Agent{}, err
	}
	var initial string
	if initialErr := fields.ReadNonempty(initialKey, &initial); initialErr != nil {
		return policy.Agent{}, initialErr
	}
	agent.InitialWorkflow = mo.EmptyableToOption(initial)
	if grantErr := agent.ValidateWorkflows(workflows); grantErr != nil {
		return policy.Agent{}, grantErr
	}

	if descriptionErr := fields.ReadNonempty(descriptionKey, &agent.Description); descriptionErr != nil {
		return policy.Agent{}, descriptionErr
	}
	if !agent.Type.Delegatable() {
		return agent, fields.CheckEmpty()
	}
	return readLaunch(fields, agent)
}

// readLaunch validates the common settings of a delegation target.
func readLaunch(fields Fields, agent policy.Agent) (policy.Agent, error) {
	const (
		backendKey          = "backend"
		modelKey            = "model"
		thinkingKey         = "thinking"
		instructionsKey     = "instructions"
		instructionsFileKey = "instructions_file"
		toolsKey            = "tools"
		excludeToolsKey     = "exclude_tools"
		tagsKey             = "tags"
		ttlKey              = "idle_ttl_seconds"
	)
	_, ttlSet := fields.nodes[ttlKey]
	if err := errors.Join(
		fields.ReadNonempty(backendKey, &agent.Backend),
		fields.ReadNonempty(modelKey, &agent.Model),
		fields.ReadNonempty(thinkingKey, &agent.Thinking),
		fields.Read(
			instructionsKey,
			&agent.Instructions,
		),
		fields.ReadPath(instructionsFileKey, &agent.InstructionsFile),
		fields.Read(toolsKey, &agent.Tools),
		fields.Read(excludeToolsKey, &agent.ExcludeTools),
		fields.Read(tagsKey, &agent.Tags),
		fields.Read(ttlKey, &agent.IdleTTLSeconds),
	); err != nil {
		return policy.Agent{}, err
	}
	if strings.TrimSpace(agent.Description) == "" {
		return policy.Agent{}, errors.New("description must not be empty")
	}
	if ttlSet && agent.IdleTTLSeconds <= 0 {
		return policy.Agent{}, errors.New("idle_ttl_seconds must be positive when set")
	}
	if agent.InstructionsFile != "" {
		if err := checkInstructions(agent.InstructionsFile); err != nil {
			return policy.Agent{}, err
		}
	}
	return agent, nil
}

// checkInstructions verifies that an instructions file is a readable regular file.
func checkInstructions(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("instructions_file %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("instructions_file %q is not a regular file", path)
	}
	file, err := os.Open(path) //nolint:gosec // The operator owns the authored path.
	if err != nil {
		return fmt.Errorf("instructions_file %q: %w", path, err)
	}
	if closeErr := file.Close(); closeErr != nil {
		return fmt.Errorf("instructions_file %q: %w", path, closeErr)
	}
	return nil
}

// readGrants decodes either the scalar wildcard or an explicit sequence.
func (f Fields) readGrants(key string) (policy.Grants, error) {
	node, ok := f.nodes[key]
	if !ok {
		return policy.Grants{}, nil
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

// validName requires an unambiguous nonempty installation name.
func validName(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && !strings.ContainsRune(name, 0)
}
