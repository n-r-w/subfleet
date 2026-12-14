package codex

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"

	"github.com/n-r-w/subfleet/internal/driver/codex/launch"
)

// forwardingWarning checks only the user file selected for the probed Codex process.
func forwardingWarning(env map[string]string) string {
	const (
		defaultDir   = ".codex"
		fileName     = "config.toml"
		relativeHome = "Cannot determine the Codex user config.toml for forwarding: relative CODEX_HOME " +
			"depends on the task working directory. Set an absolute CODEX_HOME or configure codex_home."
		inspectionFailed = "Cannot check Subfleet forwarding in Codex user config.toml: %v"
	)
	home, set := env[launch.HomeEnv]
	if !set {
		home = os.Getenv(launch.HomeEnv)
	}
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return fmt.Sprintf(inspectionFailed, err)
		}
		home = filepath.Join(user, defaultDir)
	} else if !filepath.IsAbs(home) {
		return relativeHome
	}
	data, err := readUserConfig(filepath.Join(home, fileName))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		if failure, ok := errors.AsType[*os.PathError](err); ok {
			err = fmt.Errorf("%s: %w", failure.Op, failure.Err)
		}
		return fmt.Sprintf(inspectionFailed, err)
	}
	return checkForwarding(data)
}

// readUserConfig keeps the health probe from reading devices, pipes or oversized files.
func readUserConfig(path string) ([]byte, error) {
	const maxConfigBytes = 16 << 20
	info, err := os.Stat(path) //nolint:gosec // Codex home is selected by the operator.
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > maxConfigBytes {
		return nil, fmt.Errorf("file exceeds %d bytes", maxConfigBytes)
	}
	return os.ReadFile(path) //nolint:gosec // Codex home is selected by the operator.
}

// checkForwarding distinguishes invalid settings from confirmed missing local forwarding.
func checkForwarding(data []byte) string {
	const (
		invalid  = "Cannot check Subfleet forwarding: invalid Codex user config.toml"
		location = invalid + " at line %d, column %d."
		missing  = "Codex user config.toml: add SUBFLEET_SESSION_ID to env_vars in [mcp_servers.subfleet]. " +
			"Without it, a delegated session may appear as a top-level client."
	)
	// TOML keys are case-sensitive; struct decoding can also match case-insensitively.
	var settings map[string]any
	if err := toml.Unmarshal(data, &settings); err != nil {
		// Parser messages can quote private configuration values.
		if decode, ok := errors.AsType[*toml.DecodeError](err); ok {
			row, column := decode.Position()
			return fmt.Sprintf(location, row, column)
		}
		return invalid
	}
	server, valid := selectLocalServer(settings)
	if !valid {
		return invalid
	}
	if server == nil {
		return ""
	}
	entries, ok := server[varsKey].([]any)
	if !ok && server[varsKey] != nil {
		return invalid
	}
	warning := missing
	for _, entry := range entries {
		local, validEntry := isLocalSessionID(entry)
		if !validEntry {
			return invalid
		}
		if local {
			warning = ""
		}
	}
	return warning
}

// varsKey names the stdio allowlist, which is invalid on HTTP registrations.
const varsKey = "env_vars"

// selectLocalServer returns nil for registrations outside the check and false for invalid settings.
func selectLocalServer(settings map[string]any) (server map[string]any, valid bool) {
	const (
		serversKey     = "mcp_servers"
		serverKey      = "subfleet"
		enabledKey     = "enabled"
		environmentKey = "environment_id"
		localID        = "local"
	)
	servers, ok := settings[serversKey].(map[string]any)
	if !ok {
		return nil, settings[serversKey] == nil
	}
	server, ok = servers[serverKey].(map[string]any)
	if !ok {
		return nil, servers[serverKey] == nil
	}
	if server[enabledKey] == false {
		return nil, true
	}
	if enabled := server[enabledKey]; enabled != nil && enabled != true {
		return nil, false
	}
	environment, ok := server[environmentKey].(string)
	if !ok && server[environmentKey] != nil {
		return nil, false
	}
	stdio, valid := checkTransport(server)
	if !stdio || (ok && environment != localID) {
		return nil, valid
	}
	return server, valid
}

// checkTransport checks only the transport selector and mutually exclusive options.
func checkTransport(server map[string]any) (stdio, valid bool) {
	const (
		commandKey    = "command"
		urlKey        = "url"
		argsKey       = "args"
		envKey        = "env"
		cwdKey        = "cwd"
		tokenKey      = "bearer_token"
		tokenEnvKey   = "bearer_token_env_var" //nolint:gosec // TOML field name, not a credential.
		helperKey     = "http_headers_helper"
		headersKey    = "http_headers"
		envHeadersKey = "env_http_headers"
		oauthKey      = "oauth"
		resourceKey   = "oauth_resource"
		authKey       = "auth"
	)
	if server[commandKey] == nil {
		url, ok := server[urlKey].(string)
		return false, ok && url != "" && !hasTransportConflict(server, argsKey, envKey, varsKey, cwdKey, tokenKey)
	}
	command, ok := server[commandKey].(string)
	return true, ok && command != "" && !hasTransportConflict(server, urlKey, tokenEnvKey, tokenKey,
		helperKey, headersKey, envHeadersKey, oauthKey, resourceKey, authKey)
}

// hasTransportConflict detects options Codex rejects for the selected transport.
func hasTransportConflict(server map[string]any, keys ...string) bool {
	for _, key := range keys {
		if server[key] != nil {
			return true
		}
	}
	return false
}

// isLocalSessionID recognizes Codex string and named env_vars entries and reports whether the entry is valid.
func isLocalSessionID(entry any) (local, valid bool) {
	const (
		sessionID    = "SUBFLEET_SESSION_ID"
		nameKey      = "name"
		sourceKey    = "source"
		localSource  = "local"
		remoteSource = "remote"
	)
	switch value := entry.(type) {
	case string:
		return value == sessionID, true
	case map[string]any:
		for key := range value {
			if key != nameKey && key != sourceKey {
				return false, false
			}
		}
		name, ok := value[nameKey].(string)
		switch value[sourceKey] {
		case nil, localSource:
			return name == sessionID, ok
		case remoteSource:
			return false, ok
		}
	}
	return false, false
}
