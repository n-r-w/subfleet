// Package env reads Subfleet process environment variables, defaults, and local paths.
package env

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/caarlos0/env/v11"
	"github.com/samber/mo"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/delegation"
)

const (
	// DefaultPath is the configuration path if neither CLI nor environment sets one.
	DefaultPath = "~/.config/subfleet/config.yaml"

	// DefaultStateDirPath is the unexpanded default location of the daemon database and client state.
	DefaultStateDirPath = "~/.local/state/subfleet"

	// DefaultPort is the local daemon port when the YAML omits it.
	DefaultPort = 7337

	// DefaultWebPort is the dedicated web monitor port when the YAML omits server.web.port.
	DefaultWebPort = 7338

	// SessionIDEnv names the environment variable that binds a delegated bridge to its global session.
	SessionIDEnv = "SUBFLEET_SESSION_ID"

	// ManagedProofEnv is injected only into a managed handle and its bridge.
	ManagedProofEnv = "SUBFLEET_MANAGED_PROOF"

	// homePrefix introduces a path relative to the user's home directory.
	homePrefix = "~/"
)

// Environment holds the process configuration path override.
type Environment struct {
	// ConfigPath overrides the default Subfleet YAML configuration file path.
	ConfigPath string `env:"SUBFLEET_CONFIG"`
}

// ReadEnvironment loads the process configuration path.
func ReadEnvironment() (Environment, error) {
	return env.ParseAs[Environment]()
}

// ManagedProof preserves presence so a malformed binding never downgrades to external.
func ManagedProof() mo.Option[string] {
	return mo.TupleToOption(os.LookupEnv(ManagedProofEnv))
}

// BridgeSessionID distinguishes an external launch from a malformed delegated environment.
func BridgeSessionID() (mo.Option[string], error) {
	id, present := os.LookupEnv(SessionIDEnv)
	if present && !delegation.ValidID(id) {
		return mo.None[string](), fmt.Errorf("%s must be absent or a valid global Subfleet session ID", SessionIDEnv)
	}
	return mo.TupleToOption(id, present), nil
}

// DefaultDaemonURL returns the default loopback origin for clients of the daemon.
func DefaultDaemonURL() string { return DaemonURL(DefaultPort) }

// DaemonURL builds the local HTTP endpoint for a configured primary port.
func DaemonURL(port int) string {
	const scheme = "http://"
	return scheme + net.JoinHostPort(policy.Loopback, strconv.Itoa(port))
}

// DefaultStateDir returns the resolved default directory for local daemon and client state.
func DefaultStateDir() (string, error) {
	return ResolvePath(DefaultStateDirPath, "")
}

// ResolvePath expands a home-relative path or makes it absolute relative to base.
func ResolvePath(path, base string) (string, error) {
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
