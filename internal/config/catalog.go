package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// decoders supplies the adapter-owned YAML readers for the daemon.
type decoders struct {
	backends            map[driver.Kind]DriverConfigDecoder
	server              map[driver.Kind]ServerConfigDecoder
	orchestratorClients map[string]OrchestratorClientConfigDecoder
}

// resolveBackends validates installations by name and selects decoders by authored type.
func (d document) resolveBackends(base string, adapters decoders) (map[string]policy.Backend, error) {
	result := make(map[string]policy.Backend, len(d.Backends))
	for name, nodes := range d.Backends {
		if !validName(name) {
			return nil, fmt.Errorf("invalid backend name %q", name)
		}
		backend, err := resolveBackend(fields.New(base, nodes), adapters)
		if err != nil {
			return nil, fmt.Errorf("backends.%s: %w", name, err)
		}
		result[name] = backend
	}
	return result, nil
}

// resolveBackend validates the installation and delegates the driver-specific settings.
func resolveBackend(f fields.Fields, adapters decoders) (policy.Backend, error) {
	const (
		binKey       = "bin"
		extraArgsKey = "extra_args"
		envKey       = "env"
		homeEnv      = "HOME"
	)
	kind, profile, err := resolveDriverAndProfile(f)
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
		f.ReadNonempty(binKey, &backend.Bin),
		f.Read(extraArgsKey, &backend.ExtraArgs),
		f.Read(envKey, &backend.Env),
	); readErr != nil {
		return policy.Backend{}, readErr
	}
	if strings.ContainsRune(backend.Bin, '/') {
		path, pathErr := env.ResolvePath(backend.Bin, f.Base())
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
	// The launcher owns these values. They must never enter a saved backend snapshot.
	delete(backend.Env, env.ManagedProofEnv)
	delete(backend.Env, env.SessionIDEnv)
	decoder, ok := adapters.backends[backend.Driver]
	if !ok {
		return policy.Backend{}, fmt.Errorf("no configuration decoder for %q", backend.Driver)
	}
	return decoder.DecodeBackend(f, backend)
}

// resolveDriverAndProfile maps authored backend type and profile fields to internal kinds.
func resolveDriverAndProfile(f fields.Fields) (driver.Kind, driver.ProfileKind, error) {
	const (
		piType     = "pi"
		codexType  = "codex"
		tmuxType   = "tmux"
		acpType    = "acp"
		typeKey    = "type"
		profileKey = "profile"
	)
	var authoredType string
	if err := f.Read(typeKey, &authoredType); err != nil {
		return "", "", err
	}
	var profile string
	hasProfile := f.Has(profileKey)
	if err := f.ReadNonempty(profileKey, &profile); err != nil {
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
		if name == policy.Orchestrator || !policy.ValidAgentName(name) {
			return nil, fmt.Errorf("invalid agent name %q", name)
		}
		agentFields := fields.New(base, nodes)
		agent, err := readAgent(agentFields, workflows)
		if err != nil {
			return nil, fmt.Errorf("agents.%s: %w", name, err)
		}
		backend, ok := backends[agent.Backend]
		if !ok {
			return nil, fmt.Errorf("agents.%s.backend refers to unknown backend %q", name, agent.Backend)
		}
		agent.Settings, err = adapters.backends[backend.Driver].DecodeAgent(agentFields, agent, backend)
		if err != nil {
			return nil, fmt.Errorf("agents.%s: %w", name, err)
		}
		result[name] = agent
	}
	for name := range result {
		if err := result[name].Validate(result, workflows); err != nil {
			return nil, fmt.Errorf("agents.%s.%w", name, err)
		}
	}
	return result, nil
}

// readAgent decodes the role's own permissions and initial assignment.
func readAgent(f fields.Fields, workflows map[string]workflow.Definition) (policy.Agent, error) {
	const typeKey, initialKey = "type", "initial_workflow"
	if f.Has(typeKey) {
		return policy.Agent{}, errors.New("agent type is not supported")
	}
	var agent policy.Agent
	var err error
	agent.Permissions, err = readPermissions(f, false)
	if err != nil {
		return policy.Agent{}, err
	}
	var initial string
	if initialErr := f.ReadNonempty(initialKey, &initial); initialErr != nil {
		return policy.Agent{}, initialErr
	}
	agent.InitialWorkflow = mo.EmptyableToOption(initial)
	if grantErr := agent.ValidateInitialWorkflow(workflows); grantErr != nil {
		return policy.Agent{}, grantErr
	}

	if descriptionErr := f.ReadNonempty(descriptionKey, &agent.Description); descriptionErr != nil {
		return policy.Agent{}, descriptionErr
	}
	return readLaunch(f, agent)
}

// Common launch keys shared by agent roles and managed orchestrator entries.
const (
	backendKey  = "backend"
	modelKey    = "model"
	thinkingKey = "thinking"
)

// readLaunch validates the common settings of a delegation target.
func readLaunch(f fields.Fields, agent policy.Agent) (policy.Agent, error) {
	const (
		instructionsKey     = "instructions"
		instructionsFileKey = "instructions_file"
		toolsKey            = "tools"
		excludeToolsKey     = "exclude_tools"
		tagsKey             = "tags"
		ttlKey              = "idle_ttl_seconds"
	)
	ttlSet := f.Has(ttlKey)
	if err := errors.Join(
		f.ReadNonempty(backendKey, &agent.Backend),
		f.ReadNonempty(modelKey, &agent.Model),
		f.ReadNonempty(thinkingKey, &agent.Thinking),
		f.Read(
			instructionsKey,
			&agent.Instructions,
		),
		f.ReadPath(instructionsFileKey, &agent.InstructionsFile),
		f.Read(toolsKey, &agent.Tools),
		f.Read(excludeToolsKey, &agent.ExcludeTools),
		f.Read(tagsKey, &agent.Tags),
		f.Read(ttlKey, &agent.IdleTTLSeconds),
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

// validName requires an unambiguous nonempty installation name.
func validName(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && !strings.ContainsRune(name, 0)
}
