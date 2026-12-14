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

// BridgeSessionID distinguishes an external launch from a malformed delegated environment.
func BridgeSessionID() (mo.Option[string], error) {
	const key = "SUBFLEET_SESSION_ID"
	id, present := os.LookupEnv(key)
	if present && !session.ValidID(id) {
		return mo.None[string](), fmt.Errorf("%s must be absent or a valid global Subfleet session ID", key)
	}
	return mo.TupleToOption(id, present), nil
}

// DefaultDaemonURL returns the default loopback origin for clients of the daemon.
func DefaultDaemonURL() string {
	const scheme = "http://"
	return scheme + net.JoinHostPort(policy.Loopback, strconv.Itoa(defaultPort))
}
