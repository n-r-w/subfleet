package config

import (
	"fmt"
	"log/slog"

	"go.yaml.in/yaml/v3"
)

// Default runtime limits applied when omitted from the server block.
const (
	defaultMaxDepth             = 3      // defaultMaxDepth permits three nested levels.
	defaultIdleTTL              = 1800   // defaultIdleTTL is the default session lifetime in seconds when idle.
	defaultAutoArchiveAfterDays = 30     // defaultAutoArchiveAfterDays is the default days before auto-archiving.
	defaultLogLevel             = "info" // defaultLogLevel includes session lifecycle diagnostics.
	defaultLogMaxSizeMiB        = 10     // defaultLogMaxSizeMiB bounds an individual log file.
	defaultLogMaxArchives       = 3      // defaultLogMaxArchives bounds the number of retained logs.

	// autoArchiveAfterDaysKey names the YAML configuration key for the background auto-archive threshold.
	autoArchiveAfterDaysKey = "auto_archive_after_days"
)

// runtimeSettings holds validated numeric runtime limits decoded from the server block.
type runtimeSettings struct {
	// maxDepth limits nested delegation depth from the root session.
	maxDepth uint64
	// idleTTLSeconds is the default idle session lifetime in seconds.
	idleTTLSeconds int
	// autoArchiveAfterDays is the inactivity threshold in days before background archiving; zero disables it.
	autoArchiveAfterDays int
	// logMaxSizeMiB bounds the size of a single log file in MiB.
	logMaxSizeMiB int
	// logMaxArchives bounds the number of rotated log archives retained.
	logMaxArchives int
}

// decodeRuntime validates and resolves numeric runtime limits from server settings.
func (s server) decodeRuntime() (runtimeSettings, error) {
	depth, err := serverInteger(s.MaxDepth, "max_depth", uint64(defaultMaxDepth))
	if err != nil {
		return runtimeSettings{}, err
	}
	ttl, err := positiveServerInt(s.IdleTTLSeconds, "idle_ttl_seconds", defaultIdleTTL)
	if err != nil {
		return runtimeSettings{}, err
	}
	autoArchiveDays, err := nonNegativeServerInt(
		s.AutoArchiveAfterDays,
		autoArchiveAfterDaysKey,
		defaultAutoArchiveAfterDays,
	)
	if err != nil {
		return runtimeSettings{}, err
	}
	size, err := positiveServerInt(s.LogMaxSizeMiB, "log_max_size_mib", defaultLogMaxSizeMiB)
	if err != nil {
		return runtimeSettings{}, err
	}
	archives, err := positiveServerInt(s.LogMaxArchives, "log_max_archives", defaultLogMaxArchives)
	if err != nil {
		return runtimeSettings{}, err
	}
	return runtimeSettings{
		maxDepth:             depth,
		idleTTLSeconds:       ttl,
		autoArchiveAfterDays: autoArchiveDays,
		logMaxSizeMiB:        size,
		logMaxArchives:       archives,
	}, nil
}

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

// nonNegativeServerInt accepts an omitted key or a non-negative YAML integer.
func nonNegativeServerInt(node yaml.Node, key string, fallback int) (int, error) {
	parsed, err := serverInteger(node, key, fallback)
	if err != nil {
		return 0, err
	}
	if parsed < 0 {
		return 0, fmt.Errorf("server.%s must be non-negative", key)
	}
	return parsed, nil
}
