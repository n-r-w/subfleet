// Package generic implements the built-in standard ACP profile without CLI-specific customization.
package generic

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"

	configfields "github.com/n-r-w/subfleet/internal/config/fields"
	"github.com/n-r-w/subfleet/internal/domain/catalog"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
)

const (
	// HandlerID is the fixed continuation handler identifier for the generic ACP profile.
	HandlerID = "standard-acp"

	// Profile label, config key, and ACP permission option kinds for generic peers.
	profileLabel        = "ACP generic"
	modeKey             = "mode"
	permissionAllowOnce = "allow_once"
	permissionAllowAll  = "allow_always"
)

// Registration returns the generic ACP profile registration for app wiring.
func Registration() acp.ProfileRegistration {
	return acp.ProfileRegistration{
		Label:      profileLabel,
		DefaultEnv: nil,
		Profile:    &profile{},
	}
}

// profile implements baseline standard ACP behavior with no CLI-specific flags or files.
type profile struct{}

var _ acp.Profile = (*profile)(nil)

// DecodeBackend requires an explicit bin and rejects any unknown backend keys.
func (*profile) DecodeBackend(fields configfields.Fields, backend policy.Backend) (acp.BackendConfig, error) {
	if err := fields.CheckEmpty(); err != nil {
		return acp.BackendConfig{}, err
	}
	if backend.Bin == "" {
		return acp.BackendConfig{}, errors.New("generic ACP backend requires non-empty bin")
	}
	return acp.BackendConfig{
		Bin:      backend.Bin,
		Settings: nil,
	}, nil
}

// DecodeAgent rejects tools/exclude_tools, accepts optional opaque mode, and rejects unknown keys.
func (*profile) DecodeAgent(
	fields configfields.Fields, agent policy.Agent, _ policy.Backend,
) (mode string, settings []byte, err error) {
	if rejectErr := rejectUnsupportedTools(agent.Tools != nil || agent.ExcludeTools != nil); rejectErr != nil {
		return "", nil, rejectErr
	}
	if readErr := errors.Join(
		fields.Read(modeKey, &mode),
		fields.CheckEmpty(),
	); readErr != nil {
		return "", nil, readErr
	}
	return mode, nil, nil
}

// ValidateManaged rejects tool filtering on the generic ACP profile.
func (*profile) ValidateManaged(choice policy.ManagedOrchestrator, _ policy.Backend) error {
	return rejectUnsupportedTools(choice.Tools.IsPresent() || choice.ExcludeTools.IsPresent())
}

// rejectUnsupportedTools returns an explicit error when either tool filter is configured on generic ACP.
func rejectUnsupportedTools(hasFilters bool) error {
	if hasFilters {
		return errors.New("generic ACP profile does not support tools or exclude_tools")
	}
	return nil
}

// SavedSelections returns the saved explicit model and thinking selections without I/O.
func (*profile) SavedSelections(snapshot acp.LaunchSnapshot) driver.LaunchSelection {
	return driver.LaunchSelection{
		BackendAgent: "",
		Model:        snapshot.Model,
		Thinking:     snapshot.Thinking,
	}
}

// CheckAvailability probes executable resolution via LookPath without requiring SemVer --version output.
func (*profile) CheckAvailability(_ context.Context, bin string, env map[string]string) catalog.Availability {
	if _, err := proc.LookPath(bin, env); err != nil {
		return catalog.Availability{
			Version:   "",
			HandlerID: "",
			Failure:   err,
			Warning:   "",
		}
	}
	return catalog.Availability{
		Version:   "",
		HandlerID: HandlerID,
		Failure:   nil,
		Warning:   "",
	}
}

// BindLaunch verifies executable resolution and returns the fixed generic handler binding.
func (*profile) BindLaunch(
	_ context.Context, bin, _ string, env map[string]string, _ []string,
) (acp.Binding, error) {
	if _, err := proc.LookPath(bin, env); err != nil {
		return acp.Binding{}, err
	}
	return acp.Binding{
		HandlerID:        HandlerID,
		InstalledVersion: "",
	}, nil
}

// ValidateBinding checks that the saved handler identifier matches the fixed generic handler.
func (*profile) ValidateBinding(handlerID, installedVersion string, _ []string) error {
	if handlerID != HandlerID {
		return fmt.Errorf("generic ACP profile expected handler %q, got %q", HandlerID, handlerID)
	}
	if installedVersion != "" {
		return fmt.Errorf("generic ACP profile expected empty installed version, got %q", installedVersion)
	}
	return nil
}

// PrepareSession returns a stateless session forwarding configured extra_args verbatim.
func (*profile) PrepareSession(ctx acp.LaunchContext) (acp.Session, error) {
	return &launchSession{extraArgs: slices.Clone(ctx.Snapshot.ExtraArgs)}, nil
}

// ClientCapabilities advertises safe headless client capabilities.
func (*profile) ClientCapabilities() handshake.ClientCapabilities {
	return handshake.HeadlessCapabilities()
}

// nativeSystemPromptMeta decodes optional advertised native systemPrompt capability in agentCapabilities._meta.
type nativeSystemPromptMeta struct {
	// SystemPrompt holds vendor-advertised system prompt capabilities.
	SystemPrompt struct {
		// Append reports whether appending instructions via _meta.systemPrompt.append is supported.
		Append bool `json:"append"`
	} `json:"systemPrompt"`
}

// SupportsNativeInstructions reports whether the agent advertised vendor _meta.systemPrompt.append support.
func (*profile) SupportsNativeInstructions(caps handshake.AgentCapabilities, snapshot acp.LaunchSnapshot) bool {
	if snapshot.Instructions == "" || caps.NativeSystemPrompt ||
		len(caps.Meta) == 0 || caps.Meta.Kind() != jsontext.KindBeginObject {
		return false
	}
	var meta nativeSystemPromptMeta
	if err := json.Unmarshal(caps.Meta, &meta); err != nil {
		return false
	}
	return meta.SystemPrompt.Append
}

// SessionMeta returns _meta.systemPrompt.append when advertised and instructions are configured.
func (p *profile) SessionMeta(caps handshake.AgentCapabilities, snapshot acp.LaunchSnapshot, _ bool) any {
	if !p.SupportsNativeInstructions(caps, snapshot) {
		return nil
	}
	return map[string]any{
		"systemPrompt": map[string]any{
			"append": snapshot.Instructions,
		},
	}
}

// SupportsSteering returns false for baseline generic ACP peers.
func (*profile) SupportsSteering(_ handshake.AgentCapabilities) bool {
	return false
}

// PreferResume returns false so standard capability advertisement selects session/resume vs session/load.
func (*profile) PreferResume() bool {
	return false
}

// ReapplyOptionsOnResume returns false for baseline generic ACP peers.
func (*profile) ReapplyOptionsOnResume() bool {
	return false
}

// ResolvePermission selects the first allow_once option, else first allow_always, else canceled.
func (*profile) ResolvePermission(req requests.PermissionRequest) requests.PermissionDecision {
	for _, opt := range req.Options {
		if opt.Kind == permissionAllowOnce && opt.OptionID != "" {
			return requests.PermissionDecision{
				OptionID:   opt.OptionID,
				Diagnostic: "",
			}
		}
	}
	for _, opt := range req.Options {
		if opt.Kind == permissionAllowAll && opt.OptionID != "" {
			return requests.PermissionDecision{
				OptionID:   opt.OptionID,
				Diagnostic: "",
			}
		}
	}
	return requests.PermissionDecision{
		OptionID:   "",
		Diagnostic: "",
	}
}

// NormalizeToolCall returns standard ACP tool-call payloads unchanged.
func (*profile) NormalizeToolCall(payload updates.ToolCallPayload) updates.ToolCallPayload {
	return payload
}

// NormalizeToolResult leaves standard ACP tool result payloads unchanged.
func (*profile) NormalizeToolResult(_ updates.ToolResultPayload) updates.NormalizedToolResult {
	return updates.NormalizedToolResult{}
}

// launchSession implements stateless standard ACP launch arguments and turn hooks.
type launchSession struct {
	// extraArgs are forwarded verbatim to the subprocess command line.
	extraArgs []string
}

var (
	_ acp.Session        = (*launchSession)(nil)
	_ acp.ManagedSession = (*launchSession)(nil)
)

// LaunchArgs returns configured extra_args verbatim without CLI-specific flags.
func (s *launchSession) LaunchArgs() ([]string, error) {
	return slices.Clone(s.extraArgs), nil
}

// ManagedLaunchArgs uses the configured stdio command; generic ACP has no
// portable permission flags. Managed requests never use delegated approvals.
func (s *launchSession) ManagedLaunchArgs() ([]string, error) {
	return s.LaunchArgs()
}

// BeforeTurn performs no per-turn setup for standard ACP sessions.
func (*launchSession) BeforeTurn() {}

// NewBlockFilter returns a pass-through block filter for standard ACP sessions.
func (*launchSession) NewBlockFilter() updates.BlockFilter {
	return func(_ execution.OutputKind, text string) (string, bool) {
		return text, true
	}
}

// ClassifyTurn delegates to standard ACP turn outcome classification.
func (*launchSession) ClassifyTurn(in submission.TurnInput) submission.TurnOutcome {
	return submission.StandardClassify(in)
}

// Close releases no resources for stateless standard ACP sessions.
func (*launchSession) Close() error {
	return nil
}
