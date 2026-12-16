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
	Description     string    `json:"description"`
	Tools           *[]string `json:"tools,omitzero"`
	DisallowedTools *[]string `json:"disallowed_tools,omitzero"`
	Model           *string   `json:"model,omitzero"`
	Effort          *string   `json:"effort,omitzero"`
	PermissionMode  *string   `json:"permission_mode,omitzero"`
}

// Settings holds Claude-specific orchestrator settings after decoding.
type Settings struct {
	Description     string
	Tools           mo.Option[[]string]
	DisallowedTools mo.Option[[]string]
	Model           mo.Option[string]
	Effort          mo.Option[string]
	PermissionMode  mo.Option[string]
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
		Description:     description,
		Tools:           nil,
		DisallowedTools: nil,
		Model:           nil,
		Effort:          nil,
		PermissionMode:  nil,
	}
	if hasTools {
		if tools == nil {
			tools = []string{}
		}
		wire.Tools = &tools
	}
	if hasDisallowed {
		if disallowedTools == nil {
			disallowedTools = []string{}
		}
		wire.DisallowedTools = &disallowedTools
	}
	if hasModel {
		wire.Model = &model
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
	if strings.TrimSpace(wire.Description) != "" {
		settings.Description = wire.Description
	}
	if wire.Tools != nil {
		copied := append([]string{}, *wire.Tools...)
		settings.Tools = mo.Some(copied)
	}
	if wire.DisallowedTools != nil {
		copied := append([]string{}, *wire.DisallowedTools...)
		settings.DisallowedTools = mo.Some(copied)
	}
	if wire.Model != nil && strings.TrimSpace(*wire.Model) != "" {
		settings.Model = mo.Some(*wire.Model)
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
