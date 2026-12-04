package config

import (
	"net"
	"strconv"

	"github.com/caarlos0/env/v11"

	policy "github.com/n-r-w/subfleet-go/internal/domain/config"
)

// BridgeEnvironment supplies the caller identity inherited by the stdio process.
type BridgeEnvironment struct {
	Caller string `env:"SUBFLEET_CALLER"`
	Depth  string `env:"SUBFLEET_DEPTH"`
}

// ReadBridgeEnvironment loads the inherited caller and depth without reading daemon configuration.
func ReadBridgeEnvironment() (BridgeEnvironment, error) {
	return env.ParseAs[BridgeEnvironment]()
}

// DefaultDaemonURL returns the default loopback origin for clients of the daemon.
func DefaultDaemonURL() string {
	const scheme = "http://"
	return scheme + net.JoinHostPort(policy.Loopback, strconv.Itoa(defaultPort))
}
