// Package antigravity implements the dedicated Antigravity ACP profile.
package antigravity

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/driver/acp"
	"github.com/n-r-w/subfleet/internal/driver/acp/antigravity/agents"
	"github.com/n-r-w/subfleet/internal/driver/acp/antigravity/launch"
	"github.com/n-r-w/subfleet/internal/driver/acp/antigravity/permissions"
	"github.com/n-r-w/subfleet/internal/driver/acp/antigravity/tools"
	"github.com/n-r-w/subfleet/internal/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/driver/common"
)

const (
	// HandlerID identifies the Antigravity ACP compatibility handler for saved continuations.
	HandlerID = "antigravity-acp"

	disableAutoUpdateEnv     = "AGY_CLI_DISABLE_AUTO_UPDATE"
	disableAutoUpdateDefault = "true"
	profileLabel             = "ACP Antigravity"
	antigravityMetaKey       = "antigravity"
	fallbackThinkingID       = "thinking_level"
	minimumCLIVersion        = "1.5.15"
	verifiedCLIVersion       = "1.5.25"
)

// compatibility returns the supported Antigravity CLI version-routing table for ACP mode.
func compatibility() common.Compatibility[struct{}] {
	return common.MustNewCompatibility(
		minimumCLIVersion,
		[]string{
			"antigravity CLI version:",
			"antigravity CLI version",
			"antigravity CLI",
			"antigravity version:",
			"antigravity version",
			antigravityMetaKey,
			"agy version:",
			"agy version",
			"agy",
		},
		[]common.Route[struct{}]{
			{
				Since:      minimumCLIVersion,
				HandlerID:  HandlerID,
				Verified:   []string{verifiedCLIVersion},
				Operations: struct{}{},
			},
		},
	)
}

// Registration returns the Antigravity ACP profile registration for app wiring.
func Registration(logsDir string) acp.ProfileRegistration {
	return acp.ProfileRegistration{
		Label: profileLabel,
		DefaultEnv: map[string]string{
			disableAutoUpdateEnv: disableAutoUpdateDefault,
		},
		Profile: &profile{logsDir: logsDir},
	}
}

// profile implements Antigravity-specific ACP configuration, probing, launch, and protocol policies.
type profile struct {
	logsDir string
}

var (
	_ acp.CommandProfile           = (*profile)(nil)
	_ acp.Profile                  = (*profile)(nil)
	_ acp.ManagedDefinitionProfile = (*profile)(nil)
	_ acp.OptionFallbackProfile    = (*profile)(nil)
	_ acp.StartupCleaner           = (*profile)(nil)
)

// CheckAvailability probes agy --version against the Antigravity ACP compatibility table.
func (*profile) CheckAvailability(ctx context.Context, bin string, env map[string]string) catalog.Availability {
	return common.ProbeVersion(ctx, policy.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       bin,
		ExtraArgs: nil,
		Env:       env,
		Settings:  nil,
	}, compatibility())
}

// BindLaunch resolves the executable, probes its installed version, and validates extra_args.
func (*profile) BindLaunch(
	ctx context.Context, bin, cwd string, env map[string]string, extraArgs []string,
) (acp.Binding, error) {
	if err := validateExtraArgs(extraArgs); err != nil {
		return acp.Binding{}, err
	}
	resolved, err := common.LookPath(bin, env)
	if err != nil {
		return acp.Binding{}, err
	}
	avail, _ := common.ProbeExecutable(ctx, resolved, cwd, env, compatibility())
	if avail.Failure != nil {
		return acp.Binding{}, avail.Failure
	}
	return acp.Binding{
		HandlerID:        avail.HandlerID,
		InstalledVersion: avail.Version,
	}, nil
}

// ValidateBinding verifies a saved Antigravity ACP handler binding and extra_args.
func (*profile) ValidateBinding(handlerID, installedVersion string, extraArgs []string) error {
	if err := validateExtraArgs(extraArgs); err != nil {
		return err
	}
	_, err := compatibility().ResolveBinding(handlerID, installedVersion)
	return err
}

// PrepareSession allocates Antigravity's per-launch private diagnostic log and session hooks.
func (p *profile) PrepareSession(ctx acp.LaunchContext) (acp.Session, error) {
	logPath, cleanup, err := launch.PrepareLogFile(p.logsDir, ctx.SessionID)
	if err != nil {
		return nil, err
	}
	return &launchSession{
		ctx:        ctx,
		logPath:    logPath,
		logCleanup: cleanup,
		logOffset:  0,
		rawTexts:   nil,
	}, nil
}

// ClientCapabilities advertises headless client capabilities so Antigravity keeps native file edits and shell.
func (*profile) ClientCapabilities() handshake.ClientCapabilities {
	return handshake.HeadlessCapabilities()
}

// antigravityCapsMeta decodes agentCapabilities._meta.antigravity.systemPrompt.append.
type antigravityCapsMeta struct {
	Antigravity struct {
		SystemPrompt struct {
			Append bool `json:"append"`
		} `json:"systemPrompt"`
	} `json:"antigravity"`
}

// SupportsNativeInstructions reports whether instructions are delivered via a managed .md file or _meta append.
func (*profile) SupportsNativeInstructions(caps handshake.AgentCapabilities, snapshot acp.LaunchSnapshot) bool {
	if snapshot.ManagedAgent != "" {
		return true
	}
	if snapshot.Instructions == "" {
		return false
	}
	return hasSystemPromptAppend(caps.Meta)
}

// SessionMeta returns _meta.antigravity.systemPrompt.append on session/new when advertised and unmanaged.
func (*profile) SessionMeta(caps handshake.AgentCapabilities, snapshot acp.LaunchSnapshot, resuming bool) any {
	if resuming || snapshot.ManagedAgent != "" || snapshot.Instructions == "" || !hasSystemPromptAppend(caps.Meta) {
		return nil
	}
	return map[string]any{
		antigravityMetaKey: map[string]any{
			"systemPrompt": map[string]any{
				"append": snapshot.Instructions,
			},
		},
	}
}

// SupportsSteering enables concurrent prompt steering for Antigravity ACP sessions.
func (*profile) SupportsSteering(_ handshake.AgentCapabilities) bool {
	return true
}

// PreferResume prefers session/resume over session/load to avoid replaying history.
func (*profile) PreferResume() bool {
	return true
}

// ReapplyOptionsOnResume re-applies model, thinking, and mode after session/resume.
func (*profile) ReapplyOptionsOnResume() bool {
	return true
}

// ResolvePermission intercepts interaction_* user questions and avoids agy.security.warning options.
func (*profile) ResolvePermission(req requests.PermissionRequest) requests.PermissionDecision {
	return permissions.Resolve(req)
}

// NormalizeToolCall normalizes Antigravity mixed-case tool keys and preserves title fallback.
func (*profile) NormalizeToolCall(payload updates.ToolCallPayload) updates.ToolCallPayload {
	return tools.Normalize(payload)
}

// NormalizeToolResult normalizes Antigravity structured rawOutput objects (combinedOutput/exitCode).
func (*profile) NormalizeToolResult(raw jsontext.Value) string {
	return tools.NormalizeResult(raw)
}

// IgnoreUpdate accepts standard active updates; idle and non-session/update frames are dropped by core ACP.
func (*profile) IgnoreUpdate(_, _ string, _ jsontext.Value) bool {
	return false
}

// DefinitionExtension returns Antigravity's managed agent definition file suffix (.md).
func (*profile) DefinitionExtension() string {
	return agents.DefinitionExtension()
}

// RenderDefinition renders an Antigravity Markdown managed agent definition.
func (*profile) RenderDefinition(input acp.DefinitionInput) (string, error) {
	return agents.RenderDefinition(input)
}

// OptionFallbackIDs supplies Antigravity's vendor thinking option ID fallback when category metadata is omitted.
func (*profile) OptionFallbackIDs() map[string][]string {
	return map[string][]string{
		handshake.CategoryThoughtLevel: {fallbackThinkingID},
	}
}

// CleanupStale removes leftover Antigravity diagnostic log files from previous daemon runs.
func (p *profile) CleanupStale(ctx context.Context) error {
	return launch.SweepStaleLogs(ctx, p.logsDir)
}

// hasSystemPromptAppend reports whether agentCapabilities._meta advertises antigravity.systemPrompt.append.
func hasSystemPromptAppend(raw jsontext.Value) bool {
	if len(raw) == 0 || raw.Kind() != jsontext.KindBeginObject {
		return false
	}
	var meta antigravityCapsMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return false
	}
	return meta.Antigravity.SystemPrompt.Append
}

// IsCommand preserves bare compaction even before the first command notification.
func (*profile) IsCommand(text string) bool {
	const compact = "/compact"
	return strings.TrimSpace(text) == compact
}
