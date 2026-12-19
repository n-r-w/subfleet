// Package config decodes and validates orchestrator.clients.antigravity settings.
package config

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/samber/mo"

	appconfig "github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/config/fields"
)

const (
	// DefaultOrchestratorAgentDescription is the default description for the managed Antigravity orchestrator agent.
	DefaultOrchestratorAgentDescription = "Subfleet orchestrator agent."

	orchestratorDescriptionKey = "description"
	orchestratorToolsKey       = "tools"
)

// clientSettingsWire is the JSON encoding of Antigravity-specific orchestrator settings.
type clientSettingsWire struct {
	Description string    `json:"description"`    // Description is the orchestrator agent description.
	Tools       *[]string `json:"tools,omitzero"` // Tools is the optional explicit tools allowlist.
}

// Settings holds Antigravity-specific orchestrator settings after decoding.
type Settings struct {
	Description string              // Description is the resolved orchestrator agent description.
	Tools       mo.Option[[]string] // Tools is the optional explicit tools allowlist.
}

// Decoder validates Antigravity settings under orchestrator.clients.antigravity.
type Decoder struct{}

var _ appconfig.OrchestratorClientConfigDecoder = (*Decoder)(nil)

// NewConfigDecoder constructs the stateless Antigravity orchestrator client configuration decoder.
func NewConfigDecoder() *Decoder {
	return &Decoder{}
}

// DecodeClient validates Antigravity-specific orchestrator settings and encodes them as JSON.
func (*Decoder) DecodeClient(f fields.Fields) ([]byte, error) {
	description := DefaultOrchestratorAgentDescription
	var tools []string
	toolsSet := f.Has(orchestratorToolsKey)
	if err := errors.Join(
		f.ReadNonempty(orchestratorDescriptionKey, &description),
		f.Read(orchestratorToolsKey, &tools),
	); err != nil {
		return nil, err
	}
	if err := f.CheckEmpty(); err != nil {
		return nil, err
	}
	var toolsPtr *[]string
	if toolsSet {
		if tools == nil {
			tools = []string{}
		}
		toolsPtr = &tools
	}
	encoded, err := json.Marshal(clientSettingsWire{
		Description: description,
		Tools:       toolsPtr,
	})
	if err != nil {
		return nil, fmt.Errorf("encode antigravity orchestrator settings: %w", err)
	}
	return encoded, nil
}

// DecodeSettings unmarshals Antigravity orchestrator client settings or returns defaults when absent.
func DecodeSettings(raw mo.Option[[]byte]) (Settings, error) {
	data, ok := raw.Get()
	if !ok || len(data) == 0 {
		return Settings{
			Description: DefaultOrchestratorAgentDescription,
			Tools:       mo.None[[]string](),
		}, nil
	}
	var wire clientSettingsWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return Settings{}, fmt.Errorf("decode antigravity orchestrator settings: %w", err)
	}
	description := wire.Description
	if strings.TrimSpace(description) == "" {
		description = DefaultOrchestratorAgentDescription
	}
	tools := mo.None[[]string]()
	if wire.Tools != nil {
		copied := append([]string{}, *wire.Tools...)
		tools = mo.Some(copied)
	}
	return Settings{
		Description: description,
		Tools:       tools,
	}, nil
}
