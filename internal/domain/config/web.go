package config

import (
	"fmt"
	"net/netip"

	"github.com/samber/mo"
)

const (
	// WebModeLocal marks loopback-only web serving.
	WebModeLocal = "local"

	// WebModeLAN marks non-loopback web serving.
	WebModeLAN = "lan"

	// webNetworkTCP4 binds an explicit or wildcard IPv4 socket.
	webNetworkTCP4 = "tcp4"

	// webNetworkTCP binds the dual-stack IPv6 wildcard socket.
	webNetworkTCP = "tcp"

	// webNetworkTCP6 binds an explicit non-wildcard IPv6 socket.
	webNetworkTCP6 = "tcp6"

	// maxTCPPort is the highest valid TCP port.
	maxTCPPort = 65535
)

// WebConfig holds optional web monitor listener settings.
type WebConfig struct {
	// Host is the normalized IP literal to bind, or empty to default to loopback.
	Host string
	// Port is the optional TCP port for the web monitor listener.
	Port mo.Option[int]
}

// WebListener describes the effective web monitor listener derived from WebConfig.
type WebListener struct {
	// Dedicated reports whether the web monitor binds its own listener instead of reusing the primary one.
	Dedicated bool
	// Mode classifies the listener as WebModeLocal or WebModeLAN.
	Mode string
	// Host is the canonical IP address bound by the listener.
	Host string
	// Port is the TCP port bound by the listener.
	Port int
	// Network is the Go net.Listen network string ("tcp4", "tcp6", or "tcp").
	Network string
}

// ParseWebHost parses an IP literal for server.web.host, rejecting IPv6 zone IDs and unmapping IPv4-mapped addresses.
func ParseWebHost(raw string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, fmt.Errorf("server.web.host must be an IP address: %w", err)
	}
	if addr.Zone() != "" {
		return netip.Addr{}, fmt.Errorf("server.web.host must not include an IPv6 zone: %q", raw)
	}
	return addr.Unmap(), nil
}

// ResolveListener determines whether the web monitor reuses the primary daemon listener or binds a dedicated one.
func (w WebConfig) ResolveListener(primaryPort, defaultWebPort int) (WebListener, error) {
	port, hasPort := w.Port.Get()
	if hasPort && (port < 0 || port > maxTCPPort) {
		return WebListener{}, fmt.Errorf("server.web.port must be between 0 and %d", maxTCPPort)
	}

	addr := netip.AddrFrom4([4]byte{127, 0, 0, 1})
	if w.Host != "" {
		parsed, err := ParseWebHost(w.Host)
		if err != nil {
			return WebListener{}, err
		}
		addr = parsed
	}
	host := addr.String()

	if reusesPrimaryListener(host, primaryPort, port, hasPort) {
		return WebListener{
			Dedicated: false,
			Mode:      WebModeLocal,
			Host:      Loopback,
			Port:      primaryPort,
			Network:   webNetworkTCP4,
		}, nil
	}

	effectivePort := defaultWebPort
	if hasPort {
		effectivePort = port
	}
	if addr.IsUnspecified() && primaryPort != 0 && effectivePort == primaryPort {
		return WebListener{}, fmt.Errorf(
			"server.web listener %s:%d collides with server.port %d",
			host,
			effectivePort,
			primaryPort,
		)
	}

	return WebListener{
		Dedicated: true,
		Mode:      webListenerMode(addr),
		Host:      host,
		Port:      effectivePort,
		Network:   webListenerNetwork(addr),
	}, nil
}

// reusesPrimaryListener reports whether web traffic shares the primary 127.0.0.1 daemon listener.
func reusesPrimaryListener(host string, primaryPort, port int, hasPort bool) bool {
	if host != Loopback {
		return false
	}
	return !hasPort || (primaryPort != 0 && port == primaryPort)
}

// webListenerMode classifies loopback addresses as local and all other addresses as LAN.
func webListenerMode(addr netip.Addr) string {
	if addr.IsLoopback() {
		return WebModeLocal
	}
	return WebModeLAN
}

// webListenerNetwork chooses the TCP socket network for a normalized IP address.
func webListenerNetwork(addr netip.Addr) string {
	if !addr.Is6() {
		return webNetworkTCP4
	}
	if addr.IsUnspecified() {
		return webNetworkTCP
	}
	return webNetworkTCP6
}
