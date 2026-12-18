// Package config reads Subfleet's YAML configuration.
package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/env"
	"github.com/n-r-w/subfleet/internal/config/fields"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

// maxPort is the highest valid TCP port.
const maxPort = 65535

// document holds the server, backend, and agent sections of the YAML configuration.
type document struct {
	Server   server                          `yaml:"server"`
	Extra    map[string]yaml.Node            `yaml:",inline"`
	Backends map[string]map[string]yaml.Node `yaml:"backends"`
	Agents   map[string]map[string]yaml.Node `yaml:"agents"`
}

// server holds the daemon startup fields at the YAML boundary.
type server struct {
	Host     string    `yaml:"host"`
	Port     yaml.Node `yaml:"port"`
	Web      yaml.Node `yaml:"web"`
	StateDir string    `yaml:"state_dir"`

	MaxDepth       yaml.Node            `yaml:"max_depth"`
	IdleTTLSeconds yaml.Node            `yaml:"idle_ttl_seconds"`
	LogLevel       string               `yaml:"log_level"`
	LogMaxSizeMiB  yaml.Node            `yaml:"log_max_size_mib"`
	LogMaxArchives yaml.Node            `yaml:"log_max_archives"`
	Extra          map[string]yaml.Node `yaml:",inline"`
}

// Load reads a YAML file and resolves its startup paths.
func Load(
	path string,
	backends map[driver.Kind]DriverConfigDecoder,
	server map[driver.Kind]ServerConfigDecoder,
	orchestratorClients map[string]OrchestratorClientConfigDecoder,
) (policy.Config, error) {
	path, err := env.ResolvePath(path, "")
	if err != nil {
		return policy.Config{}, fmt.Errorf("resolve configuration path: %w", err)
	}
	doc := defaultDocument()
	if readErr := fields.ReadFile(path, &doc); readErr != nil {
		return policy.Config{}, readErr
	}
	result, err := doc.validate(filepath.Dir(path), decoders{
		backends:            backends,
		server:              server,
		orchestratorClients: orchestratorClients,
	})
	if err != nil {
		return policy.Config{}, fmt.Errorf("validate configuration %q: %w", path, err)
	}
	return result, nil
}

// defaultDocument holds the values to use when serve settings are omitted.
func defaultDocument() document {
	return document{
		Server: server{
			Host:     policy.Loopback,
			Port:     yaml.Node{},
			Web:      yaml.Node{},
			StateDir: env.DefaultStateDirPath,

			MaxDepth:       yaml.Node{},
			IdleTTLSeconds: yaml.Node{},
			LogLevel:       defaultLogLevel,
			LogMaxSizeMiB:  yaml.Node{},
			LogMaxArchives: yaml.Node{},
			Extra:          nil,
		},
		Extra:    nil,
		Backends: nil,
		Agents:   nil,
	}
}

// rejectObsoletePolicies rejects legacy keys even when set to null.
func (d document) rejectObsoletePolicies() error {
	for _, key := range []string{"callers", "strict_callers", "default_caller"} {
		if _, ok := d.Extra[key]; ok {
			return fmt.Errorf("%s is not supported; configure orchestrator or role grants", key)
		}
	}
	return nil
}

// validate resolves startup settings, installations, agents and grants.
func (d document) validate(base string, adapters decoders) (policy.Config, error) {
	if err := d.rejectObsoletePolicies(); err != nil {
		return policy.Config{}, err
	}
	if d.Server.Host != policy.Loopback {
		return policy.Config{}, fmt.Errorf("server.host must be %s", policy.Loopback)
	}
	port, err := d.Server.listenPort()
	if err != nil {
		return policy.Config{}, err
	}
	webCfg, err := d.Server.webConfig(port)
	if err != nil {
		return policy.Config{}, err
	}
	if strings.TrimSpace(d.Server.StateDir) == "" {
		return policy.Config{}, errors.New("server.state_dir must not be empty")
	}
	stateDir, err := env.ResolvePath(d.Server.StateDir, base)
	if err != nil {
		return policy.Config{}, fmt.Errorf("resolve server.state_dir: %w", err)
	}
	driverSettings := make(map[driver.Kind][]byte, len(adapters.server))
	for kind, decoder := range adapters.server {
		settings, decodeErr := decoder.DecodeServer(fields.New(base, d.Server.Extra))
		if decodeErr != nil {
			return policy.Config{}, fmt.Errorf("server: %w", decodeErr)
		}
		driverSettings[kind] = settings
	}
	if settingsErr := d.Server.validateRuntime(); settingsErr != nil {
		return policy.Config{}, settingsErr
	}
	runtimeCfg, err := d.Server.decodeRuntime()
	if err != nil {
		return policy.Config{}, err
	}
	backends, err := d.resolveBackends(base, adapters)
	if err != nil {
		return policy.Config{}, err
	}
	catalog, err := d.resolveCatalog(base, backends, adapters)
	if err != nil {
		return policy.Config{}, err
	}

	return policy.Config{
		Port:                     port,
		Web:                      webCfg,
		StateDir:                 stateDir,
		Backends:                 backends,
		Agents:                   catalog.workflows.Agents,
		Orchestrator:             catalog.workflows.Orchestrator,
		OrchestratorInstructions: catalog.instructions,
		Workflows:                catalog.workflows.Definitions,
		ManagedOrchestrators:     catalog.managed,
		ManagedAgents:            nil,
		ServerDriverSettings:     driverSettings,
		MaxDepth:                 runtimeCfg.maxDepth,
		IdleTTLSeconds:           runtimeCfg.idleTTLSeconds,
		LogLevel:                 d.Server.LogLevel,
		LogMaxSizeMiB:            runtimeCfg.logMaxSizeMiB,
		LogMaxArchives:           runtimeCfg.logMaxArchives,
	}, nil
}

type resolvedCatalog struct {
	managed      map[string]policy.ManagedOrchestrator
	workflows    policy.WorkflowCatalog
	instructions string
}

// resolveCatalog checks all named grants and selections against the candidate definitions.
func (d document) resolveCatalog(
	base string,
	backends map[string]policy.Backend,
	adapters decoders,
) (resolvedCatalog, error) {
	root := fields.New(base, d.Extra)
	var dir string
	if err := root.ReadPath(workflowsDirKey, &dir); err != nil {
		return resolvedCatalog{}, err
	}
	var defs map[string]workflow.Definition
	if dir != "" {
		definitions, err := readWorkflows(dir)
		if err != nil {
			return resolvedCatalog{}, err
		}
		defs = definitions
	}
	agents, err := d.resolveAgents(base, backends, adapters, defs)
	if err != nil {
		return resolvedCatalog{}, err
	}
	var nodes map[string]yaml.Node
	if readErr := root.Read(policy.Orchestrator, &nodes); readErr != nil {
		return resolvedCatalog{}, readErr
	}
	top := fields.New(base, nodes)
	grants, err := readPermissions(top, true)
	if err != nil {
		return resolvedCatalog{}, fmt.Errorf("orchestrator: %w", err)
	}
	agent, err := readOrchestratorAgent(top, adapters.orchestratorClients, true)
	if err != nil {
		return resolvedCatalog{}, fmt.Errorf("orchestrator: %w", err)
	}
	instructions, err := agent.ResolvedBody()
	if err != nil {
		return resolvedCatalog{}, fmt.Errorf("orchestrator: %w", err)
	}
	managed, err := readManaged(top, backends, instructions)
	if err != nil {
		return resolvedCatalog{}, fmt.Errorf("orchestrator: %w", err)
	}
	if err = top.CheckEmpty(); err != nil {
		return resolvedCatalog{}, fmt.Errorf("orchestrator: %w", err)
	}
	if err = grants.Validate(agents, defs); err != nil {
		return resolvedCatalog{}, fmt.Errorf("orchestrator.%w", err)
	}
	return resolvedCatalog{
		managed:      managed,
		instructions: instructions,
		workflows: policy.WorkflowCatalog{
			Orchestrator: grants,
			Definitions:  defs,
			Agents:       agents,
		},
	}, nil
}

// validateRuntime rejects unknown server options and unusable runtime settings.
func (s server) validateRuntime() error {
	for key := range s.Extra {
		return fmt.Errorf("unknown server key %q", key)
	}
	return validateLogLevel(s.LogLevel)
}

// listenPort accepts the effective YAML integer rather than YAML's numeric coercions.
func (s server) listenPort() (int, error) {
	if s.Port.IsZero() {
		return env.DefaultPort, nil
	}
	// The YAML decoder applies merge precedence when it populates the port node.
	value := &s.Port
	if value.Kind == yaml.AliasNode {
		value = value.Alias
	}
	if value.Kind != yaml.ScalarNode || value.ShortTag() != intTag {
		return 0, errors.New("server.port must be a YAML integer")
	}
	var port int
	if err := value.Decode(&port); err != nil {
		return 0, fmt.Errorf("decode server.port: %w", err)
	}
	if port < 0 || port > maxPort {
		return 0, fmt.Errorf("server.port must be between 0 and %d", maxPort)
	}
	return port, nil
}
