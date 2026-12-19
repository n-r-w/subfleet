package config

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/samber/mo"
	"go.yaml.in/yaml/v3"

	"github.com/n-r-w/subfleet/internal/config/env"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
)

// webServer holds the optional server.web YAML mapping at the configuration boundary.
type webServer struct {
	// Host is the raw YAML node for server.web.host.
	Host yaml.Node `yaml:"host"`
	// Port is the raw YAML node for server.web.port.
	Port yaml.Node `yaml:"port"`
	// Extra captures unrecognized keys under server.web.
	Extra map[string]yaml.Node `yaml:",inline"`
}

// webConfig parses and validates the optional server.web block against the primary daemon port.
func (s server) webConfig(primaryPort int) (policy.WebConfig, error) {
	if s.Web.IsZero() {
		return policy.WebConfig{
			Host: "",
			Port: mo.None[int](),
		}, nil
	}

	node := dereference(&s.Web)
	if node.Kind != yaml.MappingNode {
		return policy.WebConfig{}, errors.New("server.web must be a mapping")
	}

	var raw webServer
	if err := node.Decode(&raw); err != nil {
		return policy.WebConfig{}, fmt.Errorf("decode server.web: %w", err)
	}
	for _, key := range slices.Sorted(maps.Keys(raw.Extra)) {
		return policy.WebConfig{}, fmt.Errorf("unknown server.web key %q", key)
	}

	host, err := raw.decodeHost()
	if err != nil {
		return policy.WebConfig{}, err
	}
	port, err := raw.decodePort()
	if err != nil {
		return policy.WebConfig{}, err
	}

	cfg := policy.WebConfig{
		Host: host,
		Port: port,
	}
	if _, resolveErr := cfg.ResolveListener(primaryPort, env.DefaultWebPort); resolveErr != nil {
		return policy.WebConfig{}, resolveErr
	}
	return cfg, nil
}

// decodeHost validates server.web.host as a YAML string and canonicalizes non-empty IP literals.
func (w webServer) decodeHost() (string, error) {
	if w.Host.IsZero() {
		return "", nil
	}
	node := dereference(&w.Host)
	if node.Kind != yaml.ScalarNode || !isString(node) {
		return "", errors.New("server.web.host must be a YAML string")
	}
	var raw string
	if err := node.Decode(&raw); err != nil {
		return "", fmt.Errorf("decode server.web.host: %w", err)
	}
	if raw == "" {
		return "", nil
	}
	addr, err := policy.ParseWebHost(raw)
	if err != nil {
		return "", err
	}
	return addr.String(), nil
}

// decodePort validates server.web.port as an optional YAML integer within TCP port bounds.
func (w webServer) decodePort() (mo.Option[int], error) {
	if w.Port.IsZero() {
		return mo.None[int](), nil
	}
	node := dereference(&w.Port)
	if node.Kind != yaml.ScalarNode || node.ShortTag() != intTag {
		return mo.None[int](), errors.New("server.web.port must be a YAML integer")
	}
	var port int
	if err := node.Decode(&port); err != nil {
		return mo.None[int](), fmt.Errorf("decode server.web.port: %w", err)
	}
	if port < 0 || port > maxPort {
		return mo.None[int](), fmt.Errorf("server.web.port must be between 0 and %d", maxPort)
	}
	return mo.Some(port), nil
}
