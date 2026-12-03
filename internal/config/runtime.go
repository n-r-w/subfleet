package config

import (
	"fmt"
	"log/slog"

	"go.yaml.in/yaml/v3"
)

const (
	defaultMaxDepth       = 3      // defaultMaxDepth permits three nested levels.
	defaultIdleTTL        = 1800   // defaultIdleTTL is the default session lifetime in seconds when idle.
	defaultLogLevel       = "info" // defaultLogLevel includes session lifecycle diagnostics.
	defaultLogMaxSizeMiB  = 10     // defaultLogMaxSizeMiB bounds an individual log file.
	defaultLogMaxArchives = 3      // defaultLogMaxArchives bounds the number of retained logs.
)

// validateLogLevel checks that startup can use the configured log threshold.
func validateLogLevel(name string) error {
	var level slog.Level
	if err := level.UnmarshalText([]byte(name)); err != nil {
		return fmt.Errorf("decode server.log_level: %w", err)
	}
	return nil
}

// serverInteger decodes the effective YAML node without allowing numeric coercion.
func serverInteger[T int | uint64](node yaml.Node, key string, fallback T) (T, error) {
	if node.IsZero() {
		return fallback, nil
	}
	value := dereference(&node)
	if value.Kind != yaml.ScalarNode || value.ShortTag() != intTag {
		return 0, fmt.Errorf("server.%s must be a YAML integer", key)
	}
	var parsed T
	if err := value.Decode(&parsed); err != nil {
		return 0, fmt.Errorf("decode server.%s: %w", key, err)
	}
	return parsed, nil
}

// positiveServerInt accepts an omitted key or a strictly positive YAML integer.
func positiveServerInt(node yaml.Node, key string, fallback int) (int, error) {
	parsed, err := serverInteger(node, key, fallback)
	if err != nil {
		return 0, err
	}
	if parsed <= 0 {
		return 0, fmt.Errorf("server.%s must be positive", key)
	}
	return parsed, nil
}
