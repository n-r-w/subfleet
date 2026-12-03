// Package config loads the startup configuration for the daemon.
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

	policy "github.com/n-r-w/subfleet-go/internal/domain/config"
)

const (
	// DefaultPath is the configuration path if neither CLI nor environment sets one.
	DefaultPath = "~/.config/subfleet/config.yaml"

	// defaultStateDir is the default location of the daemon database.
	defaultStateDir = "~/.local/state/subfleet"

	// defaultPort is the local daemon port when the YAML omits it.
	defaultPort = 7337

	// defaultCaller is the initial policy label when none is configured.
	defaultCaller = "default"

	// homePrefix introduces a path relative to the user's home directory.
	homePrefix = "~/"

	// maxPort is the highest valid TCP port.
	maxPort = 65535
)

// Environment holds process configuration inputs used by serve.
type Environment struct {
	ConfigPath string `env:"SUBFLEET_CONFIG"`
}

// ReadEnvironment loads the process configuration path.
func ReadEnvironment() (Environment, error) {
	return env.ParseAs[Environment]()
}

// document contains the startup fields consumed by serve and the configured caller names.
type document struct {
	Server  server               `yaml:"server"`
	Callers map[string]yaml.Node `yaml:"callers"`
}

// server holds the daemon startup fields at the YAML boundary.
type server struct {
	Host          string               `yaml:"host"`
	Port          yaml.Node            `yaml:"port"`
	StateDir      string               `yaml:"state_dir"`
	DefaultCaller string               `yaml:"default_caller"`
	StrictCallers bool                 `yaml:"strict_callers"`
	Extra         map[string]yaml.Node `yaml:",inline"`
}

// Load reads a YAML file and resolves its startup paths.
func Load(path string) (policy.Config, error) {
	path, err := resolvePath(path, "")
	if err != nil {
		return policy.Config{}, fmt.Errorf("resolve configuration path: %w", err)
	}
	file, err := os.Open(path) //nolint:gosec // The operator selects the configuration file.
	if err != nil {
		return policy.Config{}, fmt.Errorf("open configuration: %w", err)
	}
	doc, decodeErr := decode(file)
	if err = errors.Join(decodeErr, file.Close()); err != nil {
		return policy.Config{}, fmt.Errorf("read configuration %q: %w", path, err)
	}
	result, err := doc.validate(filepath.Dir(path))
	if err != nil {
		return policy.Config{}, fmt.Errorf("validate configuration %q: %w", path, err)
	}
	return result, nil
}

// decode overlays YAML on the startup defaults and accepts exactly one document.
func decode(r io.Reader) (document, error) {
	doc := document{
		Server: server{
			Host:          policy.Loopback,
			Port:          yaml.Node{},
			StateDir:      defaultStateDir,
			DefaultCaller: defaultCaller,
			StrictCallers: false,
			Extra:         nil,
		},
		Callers: nil,
	}
	dec := yaml.NewDecoder(r)
	if err := dec.Decode(&doc); err != nil {
		return document{}, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return document{}, err
		}
		return document{}, errors.New("expected one YAML document")
	}
	return doc, nil
}

// validate checks listener and caller settings before the daemon opens storage or listens.
func (d document) validate(base string) (policy.Config, error) {
	if d.Server.Host != policy.Loopback {
		return policy.Config{}, fmt.Errorf("server.host must be %s", policy.Loopback)
	}
	if err := d.Server.validateKeys(); err != nil {
		return policy.Config{}, err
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
	names := make(map[string]struct{}, len(d.Callers))
	if d.Callers == nil {
		names[defaultCaller] = struct{}{}
	}
	for name := range d.Callers {
		if strings.TrimSpace(name) != name || name == "" {
			return policy.Config{}, fmt.Errorf("invalid caller name %q", name)
		}
		names[name] = struct{}{}
	}
	if _, ok := names[d.Server.DefaultCaller]; !ok {
		return policy.Config{}, fmt.Errorf(
			"server.default_caller %q is not configured in callers", d.Server.DefaultCaller,
		)
	}
	return policy.Config{Port: port, StateDir: stateDir, Callers: policy.Callers{
		Default: d.Server.DefaultCaller, Strict: d.Server.StrictCallers, Names: names,
	}}, nil
}

// validateKeys distinguishes documented but unused server fields from unrecognized keys.
func (s server) validateKeys() error {
	const (
		idleTTL        = "idle_ttl_seconds"
		maxDepth       = "max_depth"
		logLevel       = "log_level"
		logMaxBytes    = "log_max_bytes"
		logMaxArchives = "log_max_archives"
		tmuxSocket     = "tmux_socket"
	)
	for key := range s.Extra {
		switch key {
		case idleTTL, maxDepth, logLevel, logMaxBytes, logMaxArchives, tmuxSocket:
		default:
			return fmt.Errorf("unknown server key %q", key)
		}
	}
	return nil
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
	const intTag = "!!int"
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
