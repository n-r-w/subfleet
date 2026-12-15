package codex

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/controller/setup"
)

const (
	// profileFileSuffix is the Codex profile configuration file extension under CODEX_HOME.
	profileFileSuffix = ".config.toml"

	// profileOwnershipMarker is the required first line of Subfleet-managed Codex profile files.
	profileOwnershipMarker = "# managed by subfleet setup; do not edit manually"
)

// profileTOML is the TOML layout for a managed $CODEX_HOME/<agent_name>.config.toml profile.
type profileTOML struct {
	SandboxMode           string               `toml:"sandbox_mode,omitempty"`
	ApprovalPolicy        string               `toml:"approval_policy,omitempty"`
	WebSearch             string               `toml:"web_search,omitempty"`
	DeveloperInstructions string               `toml:"developer_instructions,omitempty"`
	Agents                profileAgentsTOML    `toml:"agents"`
	Features              *profileFeaturesTOML `toml:"features,omitempty"`
}

// profileAgentsTOML disables Codex's built-in multi-agent tools inside the orchestrator profile.
type profileAgentsTOML struct {
	Enabled bool `toml:"enabled"`
}

// profileFeaturesTOML encodes optional Codex [features] overrides for the orchestrator profile.
type profileFeaturesTOML struct {
	ShellTool bool `toml:"shell_tool"`
}

// plannedProfileInstall holds pre-validated install state for a managed Codex profile file.
type plannedProfileInstall struct {
	path     string
	original []byte
	rendered []byte
	existed  bool
	changed  bool
}

// plannedProfileUninstall holds pre-validated uninstall state for managed Codex profile files.
type plannedProfileUninstall struct {
	managedPaths []string
	targetPath   string
}

// resolveTargetProfileName returns the configured orchestrator agent name or the default "subfleet".
func resolveTargetProfileName(opts setup.Options) string {
	if agent, ok := opts.OrchestratorAgent.Get(); ok && strings.TrimSpace(agent.Name) != "" {
		return agent.Name
	}
	return config.DefaultOrchestratorAgentName
}

// validateProfileName verifies name matches Codex's --profile plain ASCII rule (^[A-Za-z0-9_-]+$).
func validateProfileName(name string) error {
	if name == "" {
		return errors.New("codex profile name must not be empty")
	}
	for i := range len(name) {
		ch := name[i]
		isAlpha := (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z')
		isDigit := ch >= '0' && ch <= '9'
		isAllowedPunct := ch == '_' || ch == '-'
		if !isAlpha && !isDigit && !isAllowedPunct {
			return fmt.Errorf(
				"invalid codex profile name %q: must contain only ASCII letters, digits, '_' or '-'",
				name,
			)
		}
	}
	return nil
}

// profilePath returns the target path for a named Codex profile under configDir.
func profilePath(configDir, name string) string {
	return filepath.Join(configDir, name+profileFileSuffix)
}

// hasOwnershipMarker reports whether content starts with the exact Subfleet setup ownership marker line.
func hasOwnershipMarker(content []byte) bool {
	firstLine, _, _ := strings.Cut(string(content), "\n")
	return strings.TrimSuffix(firstLine, "\r") == profileOwnershipMarker
}

// renderProfile generates valid TOML bytes for $CODEX_HOME/<agent_name>.config.toml.
func renderProfile(body string, settings clientSettings) ([]byte, error) {
	doc := profileTOML{
		SandboxMode:           settings.sandboxMode.OrEmpty(),
		ApprovalPolicy:        settings.approvalPolicy.OrEmpty(),
		WebSearch:             settings.webSearch.OrEmpty(),
		DeveloperInstructions: strings.TrimSpace(body),
		Agents:                profileAgentsTOML{Enabled: false},
		Features:              nil,
	}
	if shellTool, ok := settings.shellTool.Get(); ok {
		doc.Features = &profileFeaturesTOML{ShellTool: shellTool}
	}
	encoded, err := toml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("encode codex profile TOML: %w", err)
	}
	var buf bytes.Buffer
	buf.WriteString(profileOwnershipMarker)
	buf.WriteByte('\n')
	buf.Write(encoded)
	if !bytes.HasSuffix(encoded, []byte("\n")) {
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

// prepareProfileInstall validates profile name and target ownership, and renders profile bytes before any writes.
func prepareProfileInstall(configDir string, opts setup.Options) (plannedProfileInstall, error) {
	name := resolveTargetProfileName(opts)
	if err := validateProfileName(name); err != nil {
		return plannedProfileInstall{}, err
	}

	var (
		body     string
		settings clientSettings
	)
	if agent, ok := opts.OrchestratorAgent.Get(); ok {
		body = agent.Body
		decoded, err := decodeClientSettings(agent.ClientSettings)
		if err != nil {
			return plannedProfileInstall{}, err
		}
		settings = decoded
	}

	target := profilePath(configDir, name)
	original, existed, err := inspectOwnedProfileTarget(target)
	if err != nil {
		return plannedProfileInstall{}, err
	}
	rendered, err := renderProfile(body, settings)
	if err != nil {
		return plannedProfileInstall{}, err
	}
	return plannedProfileInstall{
		path:     target,
		original: original,
		rendered: rendered,
		existed:  existed,
		changed:  !existed || !bytes.Equal(original, rendered),
	}, nil
}

// prepareProfileUninstall validates the configured target and discovers all ownership-marked *.config.toml files.
func prepareProfileUninstall(configDir string, opts setup.Options) (plannedProfileUninstall, error) {
	name := resolveTargetProfileName(opts)
	if err := validateProfileName(name); err != nil {
		return plannedProfileUninstall{}, err
	}
	target := profilePath(configDir, name)
	if _, _, err := inspectOwnedProfileTarget(target); err != nil {
		return plannedProfileUninstall{}, err
	}
	managedPaths, err := discoverManagedProfiles(configDir)
	if err != nil {
		return plannedProfileUninstall{}, err
	}
	return plannedProfileUninstall{
		managedPaths: managedPaths,
		targetPath:   target,
	}, nil
}

// inspectOwnedProfileTarget verifies via os.Lstat that target either does not exist or is a Subfleet-managed file.
func inspectOwnedProfileTarget(target string) (data []byte, existed bool, err error) {
	info, statErr := os.Lstat(target)
	switch {
	case statErr == nil:
		if !info.Mode().IsRegular() {
			return nil, false, fmt.Errorf(
				"codex profile %s is not a regular file managed by Subfleet; remove or rename it, "+
					"or set a different orchestrator.agent_name",
				target,
			)
		}
		content, readErr := os.ReadFile(target) //nolint:gosec // Path is within resolved Codex config dir.
		if readErr != nil {
			return nil, false, fmt.Errorf("read %s: %w", target, readErr)
		}
		if !hasOwnershipMarker(content) {
			return nil, false, fmt.Errorf(
				"codex profile %s exists and is not managed by Subfleet; remove or rename it, "+
					"or set a different orchestrator.agent_name",
				target,
			)
		}
		return content, true, nil
	case errors.Is(statErr, os.ErrNotExist):
		return nil, false, nil
	default:
		return nil, false, fmt.Errorf("stat %s: %w", target, statErr)
	}
}

// discoverManagedProfiles returns sorted regular *.config.toml files in configDir carrying the ownership marker.
func discoverManagedProfiles(configDir string) ([]string, error) {
	entries, err := os.ReadDir(configDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", configDir, err)
	}
	var managed []string
	for _, entry := range entries {
		name := entry.Name()
		if name == configFileName || !strings.HasSuffix(name, profileFileSuffix) || !entry.Type().IsRegular() {
			continue
		}
		candidate := filepath.Join(configDir, name)
		data, readErr := os.ReadFile(candidate) //nolint:gosec // Direct child of resolved Codex config dir.
		if readErr != nil {
			return nil, fmt.Errorf("read %s: %w", candidate, readErr)
		}
		if hasOwnershipMarker(data) {
			managed = append(managed, candidate)
		}
	}
	return managed, nil
}
