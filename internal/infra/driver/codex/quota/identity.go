// Package quota implements Codex subscription identity, probing, and rate-limit decoding.
package quota

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// Provider display labels and canonical subscription identifier formatting constants.
const (
	ProviderLabel         = "Codex"
	ShortProviderLabel    = "Codex"
	defaultSubscriptionID = "codex:default"
	subscriptionIDPrefix  = "codex:"
	relativeHomePrefix    = "relative:"
	defaultHomeDirName    = ".codex"
	hashPrefixLength      = 12
)

// resolvedHome describes an effective CODEX_HOME value and its canonical subscription identifier.
type resolvedHome struct {
	// id is the canonical subscription identifier derived from the effective home.
	id string
	// raw is the effective non-empty CODEX_HOME value before validation.
	raw string
	// relative reports whether raw is a non-empty relative path.
	relative bool
}

// ResolveBackend derives the Codex subscription descriptor from backend configuration.
func ResolveBackend(backend config.Backend) (quotauc.SubscriptionDescriptor, bool) {
	overrides, err := effectiveEnv(backend)
	if err != nil {
		return quotauc.SubscriptionDescriptor{}, false
	}
	return ResolveEnv(overrides), true
}

// ResolveEnv derives the Codex subscription descriptor from frozen environment overrides.
func ResolveEnv(overrides map[string]string) quotauc.SubscriptionDescriptor {
	home := resolveHomeWith(overrides, os.LookupEnv, os.UserHomeDir)
	return quotauc.SubscriptionDescriptor{
		SubscriptionID:     home.id,
		ProviderLabel:      ProviderLabel,
		ShortProviderLabel: ShortProviderLabel,
	}
}

// ResolvePushSubscriptionID returns the subscription ID for passive push observations,
// declining indeterminate relative CODEX_HOME paths.
func ResolvePushSubscriptionID(overrides map[string]string) (string, bool) {
	home := resolveHomeWith(overrides, os.LookupEnv, os.UserHomeDir)
	if home.relative {
		return "", false
	}
	return home.id, true
}

// effectiveEnv applies codex_home overrides on top of backend.Env without mutating backend.
func effectiveEnv(backend config.Backend) (map[string]string, error) {
	if len(backend.Settings) == 0 {
		return backend.Env, nil
	}
	return launch.Env(backend)
}

// resolveHomeWith resolves CODEX_HOME precedence using injectable environment and home directory lookups.
func resolveHomeWith(
	overrides map[string]string,
	lookupEnv func(string) (string, bool),
	userHomeDir func() (string, error),
) resolvedHome {
	raw, overridden := overrides[launch.HomeEnv]
	if !overridden {
		raw, _ = lookupEnv(launch.HomeEnv)
	}
	// Empty CODEX_HOME (including an explicit empty override shadowing host env) uses ~/.codex.
	if raw == "" {
		return resolvedHome{
			id:       defaultSubscriptionID,
			raw:      "",
			relative: false,
		}
	}
	// Raw env CODEX_HOME is interpreted literally by Codex without shell tilde expansion.
	if !filepath.IsAbs(raw) {
		cleaned := filepath.Clean(raw)
		return resolvedHome{
			id:       subscriptionIDPrefix + sha256HexPrefix(relativeHomePrefix+cleaned),
			raw:      raw,
			relative: true,
		}
	}
	cleaned := filepath.Clean(raw)
	if homeDir, err := userHomeDir(); err == nil && homeDir != "" {
		defaultHome := filepath.Clean(filepath.Join(homeDir, defaultHomeDirName))
		if cleaned == defaultHome {
			return resolvedHome{
				id:       defaultSubscriptionID,
				raw:      raw,
				relative: false,
			}
		}
	}
	return resolvedHome{
		id:       subscriptionIDPrefix + sha256HexPrefix(cleaned),
		raw:      raw,
		relative: false,
	}
}

// sha256HexPrefix returns the leading lowercase hex characters of the SHA-256 digest.
func sha256HexPrefix(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])[:hashPrefixLength]
}
