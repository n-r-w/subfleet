package config

import (
	"net"
	"strconv"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

// DefaultDaemonURL returns the default loopback origin for clients of the daemon.
func DefaultDaemonURL() string {
	const scheme = "http://"
	return scheme + net.JoinHostPort(policy.Loopback, strconv.Itoa(defaultPort))
}
