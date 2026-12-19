// Package config decodes and validates orchestrator.clients.claude settings.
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
	// DefaultOrchestratorAgentDescription is the default description for the managed Claude orchestrator agent.
	DefaultOrchestratorAgentDescription = "Subfleet orchestrator agent."

	// Claude orchestrator client config keys under orchestrator.clients.claude.
	claudeDescriptionKey     = "description"
	claudeToolsKey           = "tools"
	claudeDisallowedToolsKey = "disallowed_tools"
	claudeModelKey           = "model"
	claudeEffortKey          = "effort"
	claudePermissionModeKey  = "permission_mode"

	// Allowed values for effort.
	effortLow    = "low"
	effortMedium = "medium"
	effortHigh   = "high"
	effortXHigh  = "xhigh"
	effortMax    = "max"

	// Allowed values for permission_mode.
	permissionModeDefault           = "default"
	permissionModeAcceptEdits       = "acceptEdits"
	permissionModeAuto              = "auto"
	permissionModeDontAsk           = "dontAsk"
	permissionModeBypassPermissions = "bypassPermissions"
	permissionModePlan              = "plan"
)

// clientSettingsWire is the JSON encoding of Claude-specific orchestrator settings.
type clientSettingsWire struct {
	Description     string    `json:"description"`               // Description is the orchestrator agent description.
	Tools           *[]string `json:"tools,omitzero"`            // Tools is the optional tools allowlist.
	DisallowedTools *[]string `json:"disallowed_tools,omitzero"` // DisallowedTools is the optional denylist.
	Model           *string   `json:"model,omitzero"`            // Model is the optional Claude model name.
	Effort          *string   `json:"effort,omitzero"`           // Effort is the optional reasoning effort level.
	PermissionMode  *string   `json:"permission_mode,omitzero"`  // PermissionMode is the optional permission mode.
}

// Settings holds Claude-specific orchestrator settings after decoding.
type Settings struct {
	Description     string              // Description is the resolved orchestrator agent description.
	Tools           mo.Option[[]string] // Tools is the optional tools allowlist.
	DisallowedTools mo.Option[[]string] // DisallowedTools is the optional tools denylist.
	Model           mo.Option[string]   // Model is the optional Claude model name.
	Effort          mo.Option[string]   // Effort is the optional reasoning effort level.
	PermissionMode  mo.Option[string]   // PermissionMode is the optional permission mode.
}

// Decoder validates Claude settings under orchestrator.clients.claude.
type Decoder struct{}

var _ appconfig.OrchestratorClientConfigDecoder = (*Decoder)(nil)

// NewConfigDecoder constructs the stateless Claude orchestrator client configuration decoder.
func NewConfigDecoder() *Decoder {
	return &Decoder{}
}

// DecodeClient validates Claude-specific orchestrator settings and encodes them as JSON.
func (*Decoder) DecodeClient(f fields.Fields) ([]byte, error) {
	description := DefaultOrchestratorAgentDescription
	var (
		tools           []string
		disallowedTools []string
		model           string
		effort          string
		permissionMode  string
	)
	hasTools := f.Has(claudeToolsKey)
	hasDisallowed := f.Has(claudeDisallowedToolsKey)
	hasModel := f.Has(claudeModelKey)
	hasEffort := f.Has(claudeEffortKey)
	hasPermissionMode := f.Has(claudePermissionModeKey)

	if err := errors.Join(
		f.ReadNonempty(claudeDescriptionKey, &description),
		f.Read(claudeToolsKey, &tools),
		f.Read(claudeDisallowedToolsKey, &disallowedTools),
		f.ReadNonempty(claudeModelKey, &model),
		f.ReadNonempty(claudeEffortKey, &effort),
		f.ReadNonempty(claudePermissionModeKey, &permissionMode),
	); err != nil {
		return nil, err
	}
	if err := f.CheckEmpty(); err != nil {
		return nil, err
	}

	wire := clientSettingsWire{
		Description:     strings.TrimSpace(description),
		Tools:           nil,
		DisallowedTools: nil,
		Model:           nil,
		Effort:          nil,
		PermissionMode:  nil,
	}
	if hasTools {
		normalized, err := normalizeToolList(claudeToolsKey, tools)
		if err != nil {
			return nil, err
		}
		wire.Tools = &normalized
	}
	if hasDisallowed {
		normalized, err := normalizeToolList(claudeDisallowedToolsKey, disallowedTools)
		if err != nil {
			return nil, err
		}
		wire.DisallowedTools = &normalized
	}
	if hasModel {
		trimmedModel := strings.TrimSpace(model)
		wire.Model = &trimmedModel
	}
	if hasEffort {
		if err := validateEffort(effort); err != nil {
			return nil, err
		}
		wire.Effort = &effort
	}
	if hasPermissionMode {
		if err := validatePermissionMode(permissionMode); err != nil {
			return nil, err
		}
		wire.PermissionMode = &permissionMode
	}

	encoded, err := json.Marshal(wire)
	if err != nil {
		return nil, fmt.Errorf("encode claude orchestrator settings: %w", err)
	}
	return encoded, nil
}

// DecodeSettings unmarshals Claude orchestrator client settings or returns defaults when absent.
func DecodeSettings(raw mo.Option[[]byte]) (Settings, error) {
	data, ok := raw.Get()
	if !ok || len(data) == 0 {
		return defaultSettings(), nil
	}
	var wire clientSettingsWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return Settings{}, fmt.Errorf("decode claude orchestrator settings: %w", err)
	}
	settings := defaultSettings()
	if trimmedDesc := strings.TrimSpace(wire.Description); trimmedDesc != "" {
		settings.Description = trimmedDesc
	}
	if wire.Tools != nil {
		normalized, err := normalizeToolList(claudeToolsKey, *wire.Tools)
		if err != nil {
			return Settings{}, err
		}
		settings.Tools = mo.Some(normalized)
	}
	if wire.DisallowedTools != nil {
		normalized, err := normalizeToolList(claudeDisallowedToolsKey, *wire.DisallowedTools)
		if err != nil {
			return Settings{}, err
		}
		settings.DisallowedTools = mo.Some(normalized)
	}
	if wire.Model != nil {
		if trimmedModel := strings.TrimSpace(*wire.Model); trimmedModel != "" {
			settings.Model = mo.Some(trimmedModel)
		}
	}
	if wire.Effort != nil {
		if err := validateEffort(*wire.Effort); err != nil {
			return Settings{}, err
		}
		settings.Effort = mo.Some(*wire.Effort)
	}
	if wire.PermissionMode != nil {
		if err := validatePermissionMode(*wire.PermissionMode); err != nil {
			return Settings{}, err
		}
		settings.PermissionMode = mo.Some(*wire.PermissionMode)
	}
	return settings, nil
}

// defaultSettings returns Settings initialized with default description and absent optional fields.
func defaultSettings() Settings {
	return Settings{
		Description:     DefaultOrchestratorAgentDescription,
		Tools:           mo.None[[]string](),
		DisallowedTools: mo.None[[]string](),
		Model:           mo.None[string](),
		Effort:          mo.None[string](),
		PermissionMode:  mo.None[string](),
	}
}

// normalizeToolList trims tool names and rejects empty or whitespace-only items.
func normalizeToolList(key string, items []string) ([]string, error) {
	if len(items) == 0 {
		return []string{}, nil
	}
	normalized := make([]string, 0, len(items))
	for i, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			return nil, fmt.Errorf("%s[%d]: must not be empty", key, i)
		}
		normalized = append(normalized, trimmed)
	}
	return normalized, nil
}

// validateEffort checks that value is a supported Claude effort enum value.
func validateEffort(value string) error {
	switch value {
	case effortLow, effortMedium, effortHigh, effortXHigh, effortMax:
		return nil
	default:
		return fmt.Errorf(
			"unsupported %s %q (supported: %s, %s, %s, %s, %s)",
			claudeEffortKey, value, effortLow, effortMedium, effortHigh, effortXHigh, effortMax,
		)
	}
}

// validatePermissionMode checks that value is a supported Claude permission_mode enum value.
func validatePermissionMode(value string) error {
	switch value {
	case permissionModeDefault,
		permissionModeAcceptEdits,
		permissionModeAuto,
		permissionModeDontAsk,
		permissionModeBypassPermissions,
		permissionModePlan:
		return nil
	default:
		return fmt.Errorf(
			"unsupported %s %q (supported: %s, %s, %s, %s, %s, %s)",
			claudePermissionModeKey,
			value,
			permissionModeDefault,
			permissionModeAcceptEdits,
			permissionModeAuto,
			permissionModeDontAsk,
			permissionModeBypassPermissions,
			permissionModePlan,
		)
	}
}
