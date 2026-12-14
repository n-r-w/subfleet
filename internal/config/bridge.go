package config

import (
	"fmt"
	"net"
	"os"
	"strconv"

	"github.com/samber/mo"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/session"
)

// SessionIDEnv names the environment variable that binds a delegated bridge to its global session.
const SessionIDEnv = "SUBFLEET_SESSION_ID"

// BridgeSessionID distinguishes an external launch from a malformed delegated environment.
func BridgeSessionID() (mo.Option[string], error) {
	id, present := os.LookupEnv(SessionIDEnv)
	if present && !session.ValidID(id) {
		return mo.None[string](), fmt.Errorf("%s must be absent or a valid global Subfleet session ID", SessionIDEnv)
	}
	return mo.TupleToOption(id, present), nil
}

// DefaultDaemonURL returns the default loopback origin for clients of the daemon.
func DefaultDaemonURL() string {
	const scheme = "http://"
	return scheme + net.JoinHostPort(policy.Loopback, strconv.Itoa(defaultPort))
}

// DefaultStateDir returns the resolved default directory for local daemon and client state.
func DefaultStateDir() (string, error) {
	return resolvePath(defaultStateDir, "")
}
