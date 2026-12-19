// Package config decodes and validates orchestrator.clients.pi settings.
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

// Pi orchestrator client config keys under orchestrator.clients.pi.
const (
	orchestratorToolsKey               = "tools"
	orchestratorExcludeToolsKey        = "exclude_tools"
	orchestratorReplaceSystemPromptKey = "replace_system_prompt"
)

// clientSettingsWire is the JSON encoding of Pi-specific orchestrator settings.
type clientSettingsWire struct {
	Tools               *[]string `json:"tools,omitzero"`                 // Tools is the optional tools allowlist.
	ExcludeTools        *[]string `json:"exclude_tools,omitzero"`         // ExcludeTools lists excluded tools.
	ReplaceSystemPrompt bool      `json:"replace_system_prompt,omitzero"` // ReplaceSystemPrompt replaces the prompt.
}

// Settings holds Pi-specific orchestrator settings after decoding.
type Settings struct {
	Tools               mo.Option[[]string] // Tools is the optional explicit tools allowlist.
	ExcludeTools        mo.Option[[]string] // ExcludeTools is the optional list of excluded tools.
	ReplaceSystemPrompt bool                // ReplaceSystemPrompt replaces the default system prompt when true.
}

// Decoder validates Pi settings under orchestrator.clients.pi.
type Decoder struct{}

var _ appconfig.OrchestratorClientConfigDecoder = (*Decoder)(nil)

// NewConfigDecoder constructs the stateless Pi orchestrator client configuration decoder.
func NewConfigDecoder() *Decoder {
	return &Decoder{}
}

// DecodeClient validates Pi-specific orchestrator settings and encodes them as JSON.
func (*Decoder) DecodeClient(f fields.Fields) ([]byte, error) {
	var (
		tools               []string
		excludeTools        []string
		replaceSystemPrompt bool
	)
	toolsSet := f.Has(orchestratorToolsKey)
	excludeToolsSet := f.Has(orchestratorExcludeToolsKey)
	if err := errors.Join(
		f.Read(orchestratorToolsKey, &tools),
		f.Read(orchestratorExcludeToolsKey, &excludeTools),
		f.Read(orchestratorReplaceSystemPromptKey, &replaceSystemPrompt),
	); err != nil {
		return nil, err
	}
	if err := f.CheckEmpty(); err != nil {
		return nil, err
	}

	var toolsPtr *[]string
	if toolsSet {
		normalized, err := normalizeToolList(orchestratorToolsKey, tools)
		if err != nil {
			return nil, err
		}
		toolsPtr = &normalized
	}

	var excludeToolsPtr *[]string
	if excludeToolsSet {
		normalized, err := normalizeToolList(orchestratorExcludeToolsKey, excludeTools)
		if err != nil {
			return nil, err
		}
		excludeToolsPtr = &normalized
	}

	encoded, err := json.Marshal(clientSettingsWire{
		Tools:               toolsPtr,
		ExcludeTools:        excludeToolsPtr,
		ReplaceSystemPrompt: replaceSystemPrompt,
	})
	if err != nil {
		return nil, fmt.Errorf("encode pi orchestrator settings: %w", err)
	}
	return encoded, nil
}

// DecodeSettings unmarshals Pi orchestrator client settings or returns defaults when absent.
func DecodeSettings(raw mo.Option[[]byte]) (Settings, error) {
	data, ok := raw.Get()
	if !ok || len(data) == 0 {
		return Settings{
			Tools:               mo.None[[]string](),
			ExcludeTools:        mo.None[[]string](),
			ReplaceSystemPrompt: false,
		}, nil
	}
	var wire clientSettingsWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return Settings{}, fmt.Errorf("decode pi orchestrator settings: %w", err)
	}

	tools := mo.None[[]string]()
	if wire.Tools != nil {
		normalized, err := normalizeToolList(orchestratorToolsKey, *wire.Tools)
		if err != nil {
			return Settings{}, err
		}
		tools = mo.Some(normalized)
	}

	excludeTools := mo.None[[]string]()
	if wire.ExcludeTools != nil {
		normalized, err := normalizeToolList(orchestratorExcludeToolsKey, *wire.ExcludeTools)
		if err != nil {
			return Settings{}, err
		}
		excludeTools = mo.Some(normalized)
	}

	return Settings{
		Tools:               tools,
		ExcludeTools:        excludeTools,
		ReplaceSystemPrompt: wire.ReplaceSystemPrompt,
	}, nil
}

// normalizeToolList trims every entry in values and rejects blank entries.
func normalizeToolList(fieldName string, values []string) ([]string, error) {
	normalized := make([]string, len(values))
	for i, raw := range values {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, fmt.Errorf("%s[%d] must not be blank", fieldName, i)
		}
		normalized[i] = trimmed
	}
	return normalized, nil
}
