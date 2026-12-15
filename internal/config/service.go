// Package config reads Subfleet's YAML configuration.
package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/caarlos0/env/v11"
	"go.yaml.in/yaml/v3"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/workflow"
)

const (
	// DefaultPath is the configuration path if neither CLI nor environment sets one.
	DefaultPath = "~/.config/subfleet/config.yaml"

	// defaultStateDir is the default location of the daemon database.
	defaultStateDir = "~/.local/state/subfleet"

	// defaultPort is the local daemon port when the YAML omits it.
	defaultPort = 7337

	// homePrefix introduces a path relative to the user's home directory.
	homePrefix = "~/"

	// maxPort is the highest valid TCP port.
	maxPort = 65535
)

// Environment holds the process configuration path override.
type Environment struct {
	ConfigPath string `env:"SUBFLEET_CONFIG"`
}

// ReadEnvironment loads the process configuration path.
func ReadEnvironment() (Environment, error) {
	return env.ParseAs[Environment]()
}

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
) (policy.Config, error) {
	path, err := resolvePath(path, "")
	if err != nil {
		return policy.Config{}, fmt.Errorf("resolve configuration path: %w", err)
	}
	doc := defaultDocument()
	if readErr := readYAML(path, &doc); readErr != nil {
		return policy.Config{}, readErr
	}
	result, err := doc.validate(filepath.Dir(path), decoders{
		backends: backends,
		server:   server,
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
			StateDir: defaultStateDir,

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

// readYAML decodes a configuration file into the projection requested by its caller.
func readYAML(path string, target any) error {
	file, err := os.Open(path) //nolint:gosec // The operator selects the configuration file.
	if err != nil {
		return fmt.Errorf("open configuration: %w", err)
	}
	if readErr := errors.Join(decodeYAML(file, target), file.Close()); readErr != nil {
		return fmt.Errorf("read configuration %q: %w", path, readErr)
	}
	return nil
}

// decodeYAML accepts exactly one YAML document.
func decodeYAML(r io.Reader, target any) error {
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
	if strings.TrimSpace(d.Server.StateDir) == "" {
		return policy.Config{}, errors.New("server.state_dir must not be empty")
	}
	stateDir, err := resolvePath(d.Server.StateDir, base)
	if err != nil {
		return policy.Config{}, fmt.Errorf("resolve server.state_dir: %w", err)
	}
	driverSettings := make(map[driver.Kind][]byte, len(adapters.server))
	for kind, decoder := range adapters.server {
		settings, decodeErr := decoder.DecodeServer(Fields{
			base:  base,
			nodes: d.Server.Extra,
		})
		if decodeErr != nil {
			return policy.Config{}, fmt.Errorf("server: %w", decodeErr)
		}
		driverSettings[kind] = settings
	}
	if settingsErr := d.Server.validateRuntime(); settingsErr != nil {
		return policy.Config{}, settingsErr
	}
	depth, err := serverInteger(d.Server.MaxDepth, "max_depth", uint64(defaultMaxDepth))
	if err != nil {
		return policy.Config{}, err
	}
	ttl, err := positiveServerInt(d.Server.IdleTTLSeconds, "idle_ttl_seconds", defaultIdleTTL)
	if err != nil {
		return policy.Config{}, err
	}
	size, err := positiveServerInt(d.Server.LogMaxSizeMiB, "log_max_size_mib", defaultLogMaxSizeMiB)
	if err != nil {
		return policy.Config{}, err
	}
	archives, err := positiveServerInt(d.Server.LogMaxArchives, "log_max_archives", defaultLogMaxArchives)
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
		Port:                 port,
		StateDir:             stateDir,
		Backends:             backends,
		Agents:               catalog.Agents,
		Orchestrator:         catalog.Orchestrator,
		Workflows:            catalog.Definitions,
		ManagedAgents:        nil,
		ServerDriverSettings: driverSettings,
		MaxDepth:             depth,
		IdleTTLSeconds:       ttl,
		LogLevel:             d.Server.LogLevel,
		LogMaxSizeMiB:        size,
		LogMaxArchives:       archives,
	}, nil
}

// resolveCatalog checks all named grants and selections against the candidate definitions.
func (d document) resolveCatalog(
	base string,
	backends map[string]policy.Backend,
	adapters decoders,
) (policy.WorkflowCatalog, error) {
	fields := Fields{
		base:  base,
		nodes: d.Extra,
	}
	var dir string
	if err := fields.ReadPath(workflowsDirKey, &dir); err != nil {
		return policy.WorkflowCatalog{}, err
	}
	var defs map[string]workflow.Definition
	if dir != "" {
		definitions, err := readWorkflows(dir)
		if err != nil {
			return policy.WorkflowCatalog{}, err
		}
		defs = definitions
	}
	agents, err := d.resolveAgents(base, backends, adapters, defs)
	if err != nil {
		return policy.WorkflowCatalog{}, err
	}
	var nodes map[string]yaml.Node
	if readErr := fields.Read(policy.Orchestrator, &nodes); readErr != nil {
		return policy.WorkflowCatalog{}, readErr
	}
	top := Fields{
		base:  base,
		nodes: nodes,
	}
	grants, err := top.readPermissions(true)
	if err != nil {
		return policy.WorkflowCatalog{}, fmt.Errorf("orchestrator: %w", err)
	}
	if _, err = top.readOrchestratorAgent(true); err != nil {
		return policy.WorkflowCatalog{}, fmt.Errorf("orchestrator: %w", err)
	}
	if err = top.CheckEmpty(); err != nil {
		return policy.WorkflowCatalog{}, fmt.Errorf("orchestrator: %w", err)
	}
	if err = grants.Validate(agents, defs); err != nil {
		return policy.WorkflowCatalog{}, fmt.Errorf("orchestrator.%w", err)
	}
	return policy.WorkflowCatalog{
		Orchestrator: grants,
		Definitions:  defs,
		Agents:       agents,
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
		return defaultPort, nil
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

// resolvePath expands a home-relative path or makes it absolute relative to base.
func resolvePath(path, base string) (string, error) {
	if relative, ok := strings.CutPrefix(path, homePrefix); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, relative), nil
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	return filepath.Abs(filepath.Join(base, path))
}
