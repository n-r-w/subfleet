// Package config decodes and validates orchestrator.clients.codex settings.
package config

import (
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/samber/mo"

	appconfig "github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/config/fields"
)

const (
	// Codex orchestrator client config keys under orchestrator.clients.codex.
	codexSandboxModeKey    = "sandbox_mode"
	codexApprovalPolicyKey = "approval_policy"
	codexWebSearchKey      = "web_search"
	codexShellToolKey      = "shell_tool"

	// Allowed values for sandbox_mode.
	sandboxModeReadOnly         = "read-only"
	sandboxModeWorkspaceWrite   = "workspace-write"
	sandboxModeDangerFullAccess = "danger-full-access"

	// Allowed values for approval_policy.
	approvalPolicyUntrusted = "untrusted"
	approvalPolicyOnRequest = "on-request"
	approvalPolicyNever     = "never"

	// Allowed values for web_search.
	webSearchDisabled = "disabled"
	webSearchCached   = "cached"
	webSearchLive     = "live"
)

// clientSettingsWire is the JSON encoding of Codex-specific orchestrator settings.
type clientSettingsWire struct {
	SandboxMode    *string `json:"sandbox_mode,omitzero"`    // SandboxMode is the optional Codex sandbox mode.
	ApprovalPolicy *string `json:"approval_policy,omitzero"` // ApprovalPolicy is the optional approval policy.
	WebSearch      *string `json:"web_search,omitzero"`      // WebSearch is the optional web search mode.
	ShellTool      *bool   `json:"shell_tool,omitzero"`      // ShellTool toggles the Codex shell tool.
}

// Settings holds decoded Codex-specific orchestrator profile settings.
type Settings struct {
	SandboxMode    mo.Option[string] // SandboxMode is the optional Codex sandbox mode.
	ApprovalPolicy mo.Option[string] // ApprovalPolicy is the optional approval policy.
	WebSearch      mo.Option[string] // WebSearch is the optional web search mode.
	ShellTool      mo.Option[bool]   // ShellTool toggles the Codex shell tool.
}

// Decoder validates Codex settings under orchestrator.clients.codex.
type Decoder struct{}

var _ appconfig.OrchestratorClientConfigDecoder = (*Decoder)(nil)

// NewConfigDecoder constructs the stateless Codex orchestrator client configuration decoder.
func NewConfigDecoder() *Decoder {
	return &Decoder{}
}

// DecodeClient validates Codex-specific orchestrator settings and encodes them as JSON.
func (*Decoder) DecodeClient(f fields.Fields) ([]byte, error) {
	var (
		sandboxMode    string
		approvalPolicy string
		webSearch      string
		shellTool      bool
	)
	hasSandbox := f.Has(codexSandboxModeKey)
	hasApproval := f.Has(codexApprovalPolicyKey)
	hasWebSearch := f.Has(codexWebSearchKey)
	hasShellTool := f.Has(codexShellToolKey)

	if err := errors.Join(
		f.ReadNonempty(codexSandboxModeKey, &sandboxMode),
		f.ReadNonempty(codexApprovalPolicyKey, &approvalPolicy),
		f.ReadNonempty(codexWebSearchKey, &webSearch),
		f.Read(codexShellToolKey, &shellTool),
	); err != nil {
		return nil, err
	}
	if err := f.CheckEmpty(); err != nil {
		return nil, err
	}

	wire := clientSettingsWire{
		SandboxMode:    nil,
		ApprovalPolicy: nil,
		WebSearch:      nil,
		ShellTool:      nil,
	}
	if hasSandbox {
		if err := validateSandboxMode(sandboxMode); err != nil {
			return nil, err
		}
		wire.SandboxMode = &sandboxMode
	}
	if hasApproval {
		if err := validateApprovalPolicy(approvalPolicy); err != nil {
			return nil, err
		}
		wire.ApprovalPolicy = &approvalPolicy
	}
	if hasWebSearch {
		if err := validateWebSearch(webSearch); err != nil {
			return nil, err
		}
		wire.WebSearch = &webSearch
	}
	if hasShellTool {
		wire.ShellTool = &shellTool
	}

	encoded, err := json.Marshal(wire)
	if err != nil {
		return nil, fmt.Errorf("encode codex orchestrator settings: %w", err)
	}
	return encoded, nil
}

// DecodeSettings unmarshals Codex orchestrator client settings or returns empty options when absent.
func DecodeSettings(raw mo.Option[[]byte]) (Settings, error) {
	data, ok := raw.Get()
	if !ok || len(data) == 0 {
		return Settings{
			SandboxMode:    mo.None[string](),
			ApprovalPolicy: mo.None[string](),
			WebSearch:      mo.None[string](),
			ShellTool:      mo.None[bool](),
		}, nil
	}
	var wire clientSettingsWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return Settings{}, fmt.Errorf("decode codex orchestrator settings: %w", err)
	}
	settings := Settings{
		SandboxMode:    mo.None[string](),
		ApprovalPolicy: mo.None[string](),
		WebSearch:      mo.None[string](),
		ShellTool:      mo.None[bool](),
	}
	if wire.SandboxMode != nil {
		if err := validateSandboxMode(*wire.SandboxMode); err != nil {
			return Settings{}, err
		}
		settings.SandboxMode = mo.Some(*wire.SandboxMode)
	}
	if wire.ApprovalPolicy != nil {
		if err := validateApprovalPolicy(*wire.ApprovalPolicy); err != nil {
			return Settings{}, err
		}
		settings.ApprovalPolicy = mo.Some(*wire.ApprovalPolicy)
	}
	if wire.WebSearch != nil {
		if err := validateWebSearch(*wire.WebSearch); err != nil {
			return Settings{}, err
		}
		settings.WebSearch = mo.Some(*wire.WebSearch)
	}
	if wire.ShellTool != nil {
		settings.ShellTool = mo.Some(*wire.ShellTool)
	}
	return settings, nil
}

// validateSandboxMode checks that value is a supported Codex sandbox_mode enum value.
func validateSandboxMode(value string) error {
	switch value {
	case sandboxModeReadOnly, sandboxModeWorkspaceWrite, sandboxModeDangerFullAccess:
		return nil
	default:
		return fmt.Errorf(
			"unsupported %s %q (supported: %s, %s, %s)",
			codexSandboxModeKey, value, sandboxModeReadOnly, sandboxModeWorkspaceWrite, sandboxModeDangerFullAccess,
		)
	}
}

// validateApprovalPolicy checks that value is a supported Codex approval_policy enum value.
func validateApprovalPolicy(value string) error {
	switch value {
	case approvalPolicyUntrusted, approvalPolicyOnRequest, approvalPolicyNever:
		return nil
	default:
		return fmt.Errorf(
			"unsupported %s %q (supported: %s, %s, %s)",
			codexApprovalPolicyKey, value, approvalPolicyUntrusted, approvalPolicyOnRequest, approvalPolicyNever,
		)
	}
}

// validateWebSearch checks that value is a supported Codex web_search enum value.
func validateWebSearch(value string) error {
	switch value {
	case webSearchDisabled, webSearchCached, webSearchLive:
		return nil
	default:
		return fmt.Errorf(
			"unsupported %s %q (supported: %s, %s, %s)",
			codexWebSearchKey, value, webSearchDisabled, webSearchCached, webSearchLive,
		)
	}
}
