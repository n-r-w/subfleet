// Package antigravity implements the dedicated Antigravity ACP profile.
package antigravity

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
	"time"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/catalog"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	infraag "github.com/n-r-w/subfleet/internal/infra/antigravity"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/infra/driver/compat"
	"github.com/n-r-w/subfleet/internal/infra/driver/proc"
)

const (
	// HandlerID identifies the Antigravity ACP compatibility handler for saved continuations.
	HandlerID = "antigravity-acp"

	// Environment defaults, profile metadata, and CLI compatibility bounds.
	disableAutoUpdateEnv     = "AGY_CLI_DISABLE_AUTO_UPDATE"
	disableAutoUpdateDefault = "true"
	profileLabel             = "ACP Antigravity"
	antigravityMetaKey       = "antigravity"
	fallbackThinkingID       = "thinking_level"
	minimumCLIVersion        = "1.6.6"
	verifiedCLIVersion       = "1.6.6"
	// compactCommand is the exact native prompt recognized by Antigravity.
	compactCommand = "/compact"
)

// compatibility returns the supported Antigravity CLI version-routing table for ACP mode.
func compatibility() compat.Compatibility[struct{}] {
	return compat.MustNewCompatibility(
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
		[]compat.Route[struct{}]{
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
		Profile: &profile{
			logsDir: logsDir,
		},
	}
}

// profile implements Antigravity-specific ACP configuration, probing, launch, and protocol policies.
type profile struct {
	// logsDir holds per-launch private diagnostic log files.
	logsDir string
}

// Optional and required ACP profile contracts implemented by Antigravity.
var (
	_ acp.CompactionProfile          = (*profile)(nil)
	_ acp.CommandProfile             = (*profile)(nil)
	_ acp.Profile                    = (*profile)(nil)
	_ acp.StartupRetrier             = (*profile)(nil)
	_ acp.WaitLimitedProfile         = (*profile)(nil)
	_ acp.ProtectedPathsProfile      = (*profile)(nil)
	_ acp.ManagedDefinitionProfile   = (*profile)(nil)
	_ acp.OptionFallbackProfile      = (*profile)(nil)
	_ acp.ModelThinkingProfile       = (*profile)(nil)
	_ acp.CatalogProbeProfile        = (*profile)(nil)
	_ acp.StartupCleaner             = (*profile)(nil)
	_ acp.PromptBoundCommandsProfile = (*profile)(nil)
	_ acp.TurnUsageMetaProfile       = (*profile)(nil)
	_ acp.QuotaProfile               = (*profile)(nil)
	_ acp.TextGenProfile             = (*profile)(nil)
)

// ManagedWaitLimit leaves 30 seconds for overhead before the native 180-second MCP deadline.
func (*profile) ManagedWaitLimit() mo.Option[time.Duration] {
	const safeWait = 150 * time.Second
	return mo.Some(safeWait)
}

// ProtectedRoots reports environment and flag overrides; ACP has no separate data directory setting.
func (*profile) ProtectedRoots(_ []byte, env map[string]string, args []string) []string {
	return infraag.ProtectedEnvAndFlagRoots(env, args)
}

// CheckAvailability probes agy --version against the Antigravity ACP compatibility table.
func (*profile) CheckAvailability(ctx context.Context, bin string, env map[string]string) catalog.Availability {
	return compat.ProbeVersion(ctx, policy.Backend{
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
	resolved, err := proc.LookPath(bin, env)
	if err != nil {
		return acp.Binding{}, err
	}
	avail, _ := compat.ProbeExecutable(ctx, resolved, cwd, env, compatibility())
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
	verificationRetry, err := loadVerificationRetry(ctx.Snapshot.BackendSettings)
	if err != nil {
		return nil, err
	}
	logPath, cleanup, err := prepareLogFile(p.logsDir, ctx.SessionID)
	if err != nil {
		return nil, err
	}
	return &launchSession{
		ctx:           ctx,
		logPath:       logPath,
		logCleanup:    cleanup,
		logOffset:     0,
		openLogOffset: 0,
		rawTexts:      nil,
		keptTexts:     nil,
		blockFences: fenceTracker{
			char:   0,
			length: 0,
		},
		verificationRetry:         verificationRetry,
		lastTransientVerification: false,
	}, nil
}

// ClientCapabilities advertises headless client capabilities so Antigravity keeps native file edits and shell.
func (*profile) ClientCapabilities() handshake.ClientCapabilities {
	return handshake.HeadlessCapabilities()
}

// antigravityCapsMeta decodes agentCapabilities._meta.antigravity.systemPrompt.append.
type antigravityCapsMeta struct {
	// Antigravity groups Antigravity-specific agent capability flags.
	Antigravity struct {
		// SystemPrompt configures system prompt delivery extensions.
		SystemPrompt struct {
			// Append reports whether the peer accepts appended system prompt text.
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

// PromptBoundCommands marks Antigravity ACP availableCommands as prompt-bound skills/workflows
// so they run as visible conversational turns rather than silent standalone commands.
func (*profile) PromptBoundCommands() bool {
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
	return resolvePermission(req)
}

// NormalizeToolCall normalizes Antigravity mixed-case tool keys and preserves title fallback.
func (*profile) NormalizeToolCall(payload updates.ToolCallPayload) updates.ToolCallPayload {
	return normalizeToolCall(payload)
}

// NormalizeToolResult preserves Antigravity diagnostics and interprets MCP result envelopes.
func (*profile) NormalizeToolResult(payload updates.ToolResultPayload) updates.NormalizedToolResult {
	return normalizeToolResult(payload)
}

// DefinitionExtension returns Antigravity's managed agent definition file suffix (.md).
func (*profile) DefinitionExtension() string {
	return infraag.DefinitionExtension
}

// RenderDefinition renders an Antigravity Markdown managed agent definition.
func (*profile) RenderDefinition(input acp.DefinitionInput) (string, error) {
	return infraag.RenderAgentDefinition(infraag.AgentDefinition{
		Name:          input.Name,
		Description:   input.Description,
		Tools:         infraag.EffectiveTools(input.Tools, input.ExcludeTools),
		HeaderComment: "",
		Body:          input.Body,
	})
}

// OptionFallbackIDs supplies Antigravity's vendor thinking option ID fallback when category metadata is omitted.
func (*profile) OptionFallbackIDs() map[string][]string {
	return map[string][]string{
		handshake.CategoryThoughtLevel: {fallbackThinkingID},
	}
}

// CleanupStale removes leftover Antigravity diagnostic log files from previous daemon runs.
func (p *profile) CleanupStale(ctx context.Context) error {
	return sweepStaleLogs(ctx, p.logsDir)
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

// CompactionCommand returns Antigravity's bare native compaction command.
func (*profile) CompactionCommand() string {
	return compactCommand
}

// SuppressCompactionUsage reports that usage during Antigravity compaction describes the old context.
func (*profile) SuppressCompactionUsage() bool {
	return true
}

// ExtractTurnUsageMeta returns the live per-turn token usage object from usage_update _meta.antigravity.turnUsage.
func (*profile) ExtractTurnUsageMeta(meta jsontext.Value) jsontext.Value {
	if len(meta) == 0 || meta.Kind() != jsontext.KindBeginObject {
		return nil
	}
	var parsed struct {
		Antigravity struct {
			TurnUsage jsontext.Value `json:"turnUsage"`
		} `json:"antigravity"`
	}
	if json.Unmarshal(meta, &parsed) != nil || parsed.Antigravity.TurnUsage.Kind() != jsontext.KindBeginObject {
		return nil
	}
	return parsed.Antigravity.TurnUsage
}

// IsCommand preserves bare compaction even before the first command notification.
func (*profile) IsCommand(text string) bool {
	return strings.TrimSpace(text) == compactCommand
}
