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
		defaultDir       = ".codex"
		fileName         = "config.toml"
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
		serversKey = "mcp_servers"
		serverKey  = "subfleet"
		enabledKey = "enabled"
		commandKey = "command"
		varsKey    = "env_vars"
		invalid    = "Cannot check Subfleet forwarding: invalid Codex user config.toml"
		location   = invalid + " at line %d, column %d."
		missing    = "Codex user config.toml: add SUBFLEET_SESSION_ID to env_vars in [mcp_servers.subfleet]. " +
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
	servers, _ := settings[serversKey].(map[string]any)
	server, _ := servers[serverKey].(map[string]any)
	command, _ := server[commandKey].(string)
	if command == "" || server[enabledKey] == false {
		return ""
	}
	if enabled := server[enabledKey]; enabled != nil && enabled != true {
		return invalid
	}
	entries, ok := server[varsKey].([]any)
	if !ok && server[varsKey] != nil {
		return invalid
	}
	warning := missing
	for _, entry := range entries {
		local, valid := isLocalSessionID(entry)
		if !valid {
			return invalid
		}
		if local {
			warning = ""
		}
	}
	return warning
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
