package antigravity

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/config/fields"
)

const (
	// defaultOrchestratorAgentDescription is the default description for the managed Antigravity orchestrator agent.
	defaultOrchestratorAgentDescription = "Subfleet orchestrator agent."

	orchestratorDescriptionKey = "description"
	orchestratorToolsKey       = "tools"
)

// clientSettingsWire is the JSON encoding of Antigravity-specific orchestrator settings.
type clientSettingsWire struct {
	Description string    `json:"description"`
	Tools       *[]string `json:"tools,omitzero"`
}

// decodedClientSettings holds Antigravity-specific orchestrator settings after decoding.
type decodedClientSettings struct {
	description string
	tools       mo.Option[[]string]
}

// ConfigDecoder validates Antigravity settings under orchestrator.clients.antigravity.
type ConfigDecoder struct{}

var _ config.OrchestratorClientConfigDecoder = (*ConfigDecoder)(nil)

// NewConfigDecoder constructs the stateless Antigravity orchestrator client configuration decoder.
func NewConfigDecoder() *ConfigDecoder {
	return &ConfigDecoder{}
}

// DecodeClient validates Antigravity-specific orchestrator settings and encodes them as JSON.
func (*ConfigDecoder) DecodeClient(f fields.Fields) ([]byte, error) {
	description := defaultOrchestratorAgentDescription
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

// decodeClientSettings unmarshals Antigravity orchestrator client settings or returns defaults when absent.
func decodeClientSettings(raw mo.Option[[]byte]) (decodedClientSettings, error) {
	data, ok := raw.Get()
	if !ok || len(data) == 0 {
		return decodedClientSettings{
			description: defaultOrchestratorAgentDescription,
			tools:       mo.None[[]string](),
		}, nil
	}
	var wire clientSettingsWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return decodedClientSettings{}, fmt.Errorf("decode antigravity orchestrator settings: %w", err)
	}
	description := wire.Description
	if strings.TrimSpace(description) == "" {
		description = defaultOrchestratorAgentDescription
	}
	tools := mo.None[[]string]()
	if wire.Tools != nil {
		copied := append([]string{}, *wire.Tools...)
		tools = mo.Some(copied)
	}
	return decodedClientSettings{
		description: description,
		tools:       tools,
	}, nil
}
