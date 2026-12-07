package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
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
) (map[string]policy.Agent, error) {
	result := make(map[string]policy.Agent, len(d.Agents))
	for name, nodes := range d.Agents {
		if !validName(name) {
			return nil, fmt.Errorf("invalid agent name %q", name)
		}
		fields := Fields{
			base:  base,
			nodes: nodes,
		}
		agent, err := readAgent(fields)
		if err != nil {
			return nil, fmt.Errorf("agents.%s: %w", name, err)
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
	return result, nil
}

// readAgent decodes the role fields shared by all drivers.
func readAgent(fields Fields) (policy.Agent, error) {
	const (
		backendKey          = "backend"
		descriptionKey      = "description"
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
	var agent policy.Agent
	if err := errors.Join(
		fields.ReadNonempty(backendKey, &agent.Backend),
		fields.ReadNonempty(descriptionKey, &agent.Description),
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

// resolveCallers checks that each allowed role exists and that the default caller is defined.
func (d document) resolveCallers(agents map[string]policy.Agent) (policy.Callers, error) {
	policies := make(map[string]policy.Caller, len(d.Callers))
	if d.Callers == nil {
		policies[defaultCaller] = policy.Caller{
			AllAgents:          false,
			AllowedAgents:      nil,
			CanViewAllSessions: false,
		}
	}
	for name, nodes := range d.Callers {
		if !validName(name) {
			return policy.Callers{}, fmt.Errorf("invalid caller name %q", name)
		}
		caller, err := resolveCaller(nodes, agents)
		if err != nil {
			return policy.Callers{}, fmt.Errorf("callers.%s: %w", name, err)
		}
		policies[name] = caller
	}
	if _, ok := policies[d.Server.DefaultCaller]; !ok {
		return policy.Callers{}, fmt.Errorf(
			"server.default_caller %q is not configured in callers",
			d.Server.DefaultCaller,
		)
	}
	return policy.Callers{
		Default:  d.Server.DefaultCaller,
		Strict:   d.Server.StrictCallers,
		Policies: policies,
	}, nil
}

// resolveCaller interprets a wildcard or a list of role names.
func resolveCaller(nodes map[string]yaml.Node, agents map[string]policy.Agent) (policy.Caller, error) {
	const (
		allowedKey = "allowed_agents"
		viewAllKey = "can_view_all_sessions"
		wildcard   = "*"
	)
	fields := Fields{
		base:  "",
		nodes: nodes,
	}
	var caller policy.Caller
	if err := fields.Read(viewAllKey, &caller.CanViewAllSessions); err != nil {
		return policy.Caller{}, err
	}
	node := nodes[allowedKey]
	value := dereference(&node)
	if value.ShortTag() == stringTag && value.Value == wildcard {
		caller.AllAgents = true
		delete(nodes, allowedKey)
		return caller, fields.CheckEmpty()
	}
	var names []string
	if err := fields.Read(allowedKey, &names); err != nil {
		return policy.Caller{}, err
	}
	caller.AllowedAgents = make(map[string]struct{}, len(names))
	for _, name := range names {
		if _, ok := agents[name]; !ok {
			return policy.Caller{}, fmt.Errorf("allowed_agents refers to unknown agent %q", name)
		}
		caller.AllowedAgents[name] = struct{}{}
	}
	return caller, fields.CheckEmpty()
}

// validName requires an unambiguous nonempty instance, role, or caller key.
func validName(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && !strings.ContainsRune(name, 0)
}
