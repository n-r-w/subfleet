package codex

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/pelletier/go-toml/v2"

	codexuc "github.com/n-r-w/subfleet/internal/usecase/setup/codex"
)

const (
	// profileFileSuffix is the Codex profile configuration file extension under CODEX_HOME.
	profileFileSuffix = ".config.toml"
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

// RenderProfile generates valid TOML bytes for $CODEX_HOME/<agent_name>.config.toml.
func (*Store) RenderProfile(spec codexuc.ProfileSpec) ([]byte, error) {
	doc := profileTOML{
		SandboxMode:           spec.Settings.SandboxMode.OrEmpty(),
		ApprovalPolicy:        spec.Settings.ApprovalPolicy.OrEmpty(),
		WebSearch:             spec.Settings.WebSearch.OrEmpty(),
		DeveloperInstructions: strings.TrimSpace(spec.Body),
		Agents:                profileAgentsTOML{Enabled: false},
		Features:              nil,
	}
	if shellTool, ok := spec.Settings.ShellTool.Get(); ok {
		doc.Features = &profileFeaturesTOML{ShellTool: shellTool}
	}
	encoded, err := toml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("encode codex profile TOML: %w", err)
	}
	var buf bytes.Buffer
	buf.WriteString(spec.OwnershipMarker)
	buf.WriteByte('\n')
	buf.Write(encoded)
	if !bytes.HasSuffix(encoded, []byte("\n")) {
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}
