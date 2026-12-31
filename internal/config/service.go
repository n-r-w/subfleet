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
	// Server holds the daemon listener, storage, and runtime settings.
	Server server `yaml:"server"`
	// Extra captures remaining top-level keys such as workflows_dir, orchestrator, and obsolete keys.
	Extra map[string]yaml.Node `yaml:",inline"`
	// Backends maps backend names to their raw YAML field nodes.
	Backends map[string]map[string]yaml.Node `yaml:"backends"`
	// Agents maps role names to their raw YAML field nodes.
	Agents map[string]map[string]yaml.Node `yaml:"agents"`
}

// server holds the daemon startup fields at the YAML boundary.
type server struct {
	// Host is the daemon bind address; only loopback is permitted.
	Host string `yaml:"host"`
	// Connection contains the settings shared with client setup.
	Connection connectionSettings `yaml:",inline"`
	// Web is the raw YAML node for the optional server.web block.
	Web yaml.Node `yaml:"web"`

	// MaxDepth is the raw YAML node for the nested delegation depth limit.
	MaxDepth yaml.Node `yaml:"max_depth"`
	// IdleTTLSeconds is the raw YAML node for the default idle session lifetime.
	IdleTTLSeconds yaml.Node `yaml:"idle_ttl_seconds"`
	// AutoArchiveAfterDays is the raw YAML node for the inactivity threshold before background archiving.
	AutoArchiveAfterDays yaml.Node `yaml:"auto_archive_after_days"`
	// LogLevel is the configured slog threshold name.
	LogLevel string `yaml:"log_level"`
	// LogMaxSizeMiB is the raw YAML node for per-file log rotation size in MiB.
	LogMaxSizeMiB yaml.Node `yaml:"log_max_size_mib"`
	// LogMaxArchives is the raw YAML node for retained rotated log files.
	LogMaxArchives yaml.Node `yaml:"log_max_archives"`
	// Extra captures unrecognized or driver-owned server settings.
	Extra map[string]yaml.Node `yaml:",inline"`
}

// connectionSettings defines the server fields used by installed commands.
type connectionSettings struct {
	// Port is the raw YAML node for the primary daemon TCP port.
	Port yaml.Node `yaml:"port"`
	// StateDir is the configured directory for daemon state and database files.
	StateDir string `yaml:"state_dir"`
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
			Host: policy.Loopback,
			Connection: connectionSettings{
				Port:     yaml.Node{},
				StateDir: env.DefaultStateDirPath,
			},
			Web: yaml.Node{},

			MaxDepth:             yaml.Node{},
			IdleTTLSeconds:       yaml.Node{},
			AutoArchiveAfterDays: yaml.Node{},
			LogLevel:             defaultLogLevel,
			LogMaxSizeMiB:        yaml.Node{},
			LogMaxArchives:       yaml.Node{},
			Extra:                nil,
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
	port, err := d.Server.Connection.listenPort()
	if err != nil {
		return policy.Config{}, err
	}
	webCfg, err := d.Server.webConfig(port)
	if err != nil {
		return policy.Config{}, err
	}
	stateDir, err := d.Server.Connection.resolveStateDir(base)
	if err != nil {
		return policy.Config{}, err
	}
	worktreesDir, worktreeBranchPrefix, err := decodeWorktreeSettings(fields.New(base, d.Server.Extra), stateDir)
	if err != nil {
		return policy.Config{}, err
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

	memoryCfg, err := readMemory(fields.New(base, d.Extra))
	if err != nil {
		return policy.Config{}, err
	}

	if err = fields.New(base, d.Extra).CheckEmpty(); err != nil {
		return policy.Config{}, fmt.Errorf("configuration root: %w", err)
	}

	return policy.Config{
		Memory:                    memoryCfg,
		Port:                      port,
		Web:                       webCfg,
		StateDir:                  stateDir,
		WorktreesDir:              worktreesDir,
		WorktreeBranchPrefix:      worktreeBranchPrefix,
		Backends:                  backends,
		Agents:                    catalog.workflows.Agents,
		Orchestrator:              catalog.workflows.Orchestrator,
		OrchestratorInstructions:  catalog.instructions,
		Workflows:                 catalog.workflows.Definitions,
		ManagedOrchestrators:      catalog.managed,
		ManagedAgents:             nil,
		ManagedOrchestratorAgents: nil,
		ServerDriverSettings:      driverSettings,
		MaxDepth:                  runtimeCfg.maxDepth,
		IdleTTLSeconds:            runtimeCfg.idleTTLSeconds,
		AutoArchiveAfterDays:      runtimeCfg.autoArchiveAfterDays,
		LogLevel:                  d.Server.LogLevel,
		LogMaxSizeMiB:             runtimeCfg.logMaxSizeMiB,
		LogMaxArchives:            runtimeCfg.logMaxArchives,
	}, nil
}

// resolvedCatalog groups the validated workflows, roles, grants, managed launches, and shared instructions.
type resolvedCatalog struct {
	// managed holds named root launches decoded under orchestrator.managed.
	managed map[string]policy.ManagedOrchestrator
	// workflows holds compiled workflow definitions, agent roles, and orchestrator grants.
	workflows policy.WorkflowCatalog
	// instructions holds the resolved shared orchestrator instructions body.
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
	managed, err := adapters.readManaged(top, backends, instructions)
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

// resolveStateDir anchors relative state paths to the configuration file.
func (s connectionSettings) resolveStateDir(base string) (string, error) {
	if strings.TrimSpace(s.StateDir) == "" {
		return "", errors.New("server.state_dir must not be empty")
	}
	dir, err := env.ResolvePath(s.StateDir, base)
	if err != nil {
		return "", fmt.Errorf("resolve server.state_dir: %w", err)
	}
	return dir, nil
}

// listenPort accepts the effective YAML integer rather than YAML's numeric coercions.
func (s connectionSettings) listenPort() (int, error) {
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
