package codex

import (
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/config"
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
	SandboxMode    *string `json:"sandbox_mode,omitzero"`
	ApprovalPolicy *string `json:"approval_policy,omitzero"`
	WebSearch      *string `json:"web_search,omitzero"`
	ShellTool      *bool   `json:"shell_tool,omitzero"`
}

// clientSettings holds decoded Codex-specific orchestrator profile settings.
type clientSettings struct {
	sandboxMode    mo.Option[string]
	approvalPolicy mo.Option[string]
	webSearch      mo.Option[string]
	shellTool      mo.Option[bool]
}

// ConfigDecoder validates Codex settings under orchestrator.clients.codex.
type ConfigDecoder struct{}

var _ config.OrchestratorClientConfigDecoder = (*ConfigDecoder)(nil)

// NewConfigDecoder constructs the stateless Codex orchestrator client configuration decoder.
func NewConfigDecoder() *ConfigDecoder {
	return &ConfigDecoder{}
}

// DecodeClient validates Codex-specific orchestrator settings and encodes them as JSON.
func (*ConfigDecoder) DecodeClient(f fields.Fields) ([]byte, error) {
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

// decodeClientSettings unmarshals Codex orchestrator client settings or returns empty options when absent.
func decodeClientSettings(raw mo.Option[[]byte]) (clientSettings, error) {
	data, ok := raw.Get()
	if !ok || len(data) == 0 {
		return clientSettings{
			sandboxMode:    mo.None[string](),
			approvalPolicy: mo.None[string](),
			webSearch:      mo.None[string](),
			shellTool:      mo.None[bool](),
		}, nil
	}
	var wire clientSettingsWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return clientSettings{}, fmt.Errorf("decode codex orchestrator settings: %w", err)
	}
	settings := clientSettings{
		sandboxMode:    mo.None[string](),
		approvalPolicy: mo.None[string](),
		webSearch:      mo.None[string](),
		shellTool:      mo.None[bool](),
	}
	if wire.SandboxMode != nil {
		if err := validateSandboxMode(*wire.SandboxMode); err != nil {
			return clientSettings{}, err
		}
		settings.sandboxMode = mo.Some(*wire.SandboxMode)
	}
	if wire.ApprovalPolicy != nil {
		if err := validateApprovalPolicy(*wire.ApprovalPolicy); err != nil {
			return clientSettings{}, err
		}
		settings.approvalPolicy = mo.Some(*wire.ApprovalPolicy)
	}
	if wire.WebSearch != nil {
		if err := validateWebSearch(*wire.WebSearch); err != nil {
			return clientSettings{}, err
		}
		settings.webSearch = mo.Some(*wire.WebSearch)
	}
	if wire.ShellTool != nil {
		settings.shellTool = mo.Some(*wire.ShellTool)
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
