//go:build !integration

package antigravity

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/samber/mo"

	"github.com/stretchr/testify/require"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
)

// TestCompatibilityVersionRouting verifies SemVer probing rules for Antigravity ACP CLI versions.
func TestCompatibilityVersionRouting(t *testing.T) {
	t.Parallel()

	// Arrange version outputs spanning minimum, verified, newer, below-minimum, and malformed inputs.
	cases := []struct {
		name        string
		output      string
		wantVersion string
		wantHandler string
		wantErr     bool
	}{
		{
			name:        "minimum version accepted",
			output:      "antigravity CLI version: 1.5.15",
			wantVersion: "1.5.15",
			wantHandler: HandlerID,
			wantErr:     false,
		},
		{
			name:        "verified version accepted without warning",
			output:      "agy version: 1.5.25",
			wantVersion: "1.5.25",
			wantHandler: HandlerID,
			wantErr:     false,
		},
		{
			name:        "newer version accepted",
			output:      "antigravity 1.6.0",
			wantVersion: "1.6.0",
			wantHandler: HandlerID,
			wantErr:     false,
		},
		{
			name:        "below minimum rejected",
			output:      "antigravity CLI version: 1.5.14",
			wantVersion: "1.5.14",
			wantHandler: "",
			wantErr:     true,
		},
		{
			name:        "malformed output rejected",
			output:      "unexpected banner",
			wantVersion: "",
			wantHandler: "",
			wantErr:     true,
		},
	}

	// Act and assert each version output routes as expected.
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			avail, _ := compatibility().Select(t.Context(), tc.output)
			require.Equal(t, tc.wantVersion, avail.Version)
			require.Equal(t, tc.wantHandler, avail.HandlerID)
			if tc.wantErr {
				require.Error(t, avail.Failure)
			} else {
				require.NoError(t, avail.Failure)
			}
			require.Empty(t, avail.Warning)
		})
	}
}

// TestRegistrationAndCapabilities verifies registration metadata, optional interfaces, and steering/resume flags.
func TestRegistrationAndCapabilities(t *testing.T) {
	t.Parallel()

	// Arrange the registered Antigravity ACP profile.
	reg := Registration("")
	p := reg.Profile

	// Assert default environment disables auto-update and optional capabilities are implemented.
	require.Equal(t, "true", reg.DefaultEnv[disableAutoUpdateEnv])
	_, hasManaged := p.(acp.ManagedDefinitionProfile)
	ofp, hasOptionFallbacks := p.(acp.OptionFallbackProfile)
	_, hasCleaner := p.(acp.StartupCleaner)
	require.True(t, hasManaged)
	require.True(t, hasOptionFallbacks)
	require.True(t, hasCleaner)
	require.Equal(t, map[string][]string{
		handshake.CategoryThoughtLevel: {"thinking_level"},
	}, ofp.OptionFallbackIDs())

	// Act on installation overrides through the optional profile capability.
	protected, ok := p.(acp.ProtectedPathsProfile)
	require.True(t, ok)
	roots := protected.ProtectedRoots(
		nil,
		map[string]string{"GEMINI_CLI_HOME": "/env"},
		[]string{"--gemini-dir", "/flag"},
	)
	// Assert the ACP profile forwards both override sources.
	require.ElementsMatch(t, []string{"/env", "/flag"}, roots)

	// Assert headless client capabilities, steering, resume preference, and resume option re-application.
	caps := p.ClientCapabilities()
	require.False(t, caps.FS.ReadTextFile)
	require.False(t, caps.FS.WriteTextFile)
	require.False(t, caps.Terminal)
	require.True(t, p.SupportsSteering(handshake.AgentCapabilities{}))
	pbc, ok := p.(acp.PromptBoundCommandsProfile)
	require.True(t, ok)
	require.True(t, pbc.PromptBoundCommands())
	require.True(t, p.PreferResume())
	require.True(t, p.ReapplyOptionsOnResume())

	// Assert ValidateBinding validates handler, version, and forbidden extra_args.
	require.NoError(t, p.ValidateBinding(HandlerID, "1.5.25", []string{"--add-dir", "/tmp"}))
	require.Error(t, p.ValidateBinding("other-handler", "1.5.25", nil))
	require.Error(t, p.ValidateBinding(HandlerID, "1.5.14", nil))
	require.Error(t, p.ValidateBinding(HandlerID, "1.5.25", []string{"--stdio"}))
}

// TestExtraArgsValidation verifies transport-conflicting and TUI-only flags are rejected.
func TestExtraArgsValidation(t *testing.T) {
	t.Parallel()

	// Arrange forbidden flags in both standalone and --flag=value forms.
	forbidden := [][]string{
		{"--stdio"},
		{"--log-file", "/tmp/a.log"},
		{"--log-file=/tmp/a.log"},
		{"--cli_log_file", "/tmp/a.log"},
		{"--resume", "id"},
		{"--mode", "plan"},
		{"--settings", "/tmp/s.json"},
		{"--worker"},
		{"--process-per-session"},
		{"--help"},
		{"-h"},
		{"--login"},
		{"--model", "gemini-2.5-pro"},
		{"--model=gemini-2.5-pro"},
		{"--effort", "high"},
		{"--print"},
		{"--conversation", "c1"},
		{"--prompt", "hi"},
		{"-p", "hi"},
		{"-p=hi"},
		{"--prompt-interactive", "hi"},
		{"-i", "hi"},
		{"-r", "c1"},
		{"--continue"},
		{"-c"},
	}

	// Act and assert each forbidden flag is rejected.
	for _, args := range forbidden {
		require.Error(t, validateExtraArgs(args), "expected rejection for %v", args)
	}

	// Assert valid flags and flags after "--" are accepted.
	require.NoError(t, validateExtraArgs([]string{"--add-dir", "/extra", "--sandbox"}))
	require.NoError(t, validateExtraArgs([]string{"--", "--stdio", "--mode"}))
}

// TestInstructionDeliverySelection verifies native _meta append, first-prompt fallback, and managed .md suppression.
func TestInstructionDeliverySelection(t *testing.T) {
	t.Parallel()

	// Arrange profile and capability fixtures.
	p := &profile{}
	withAppend := handshake.AgentCapabilities{
		Images:             false,
		LoadSession:        true,
		SupportsResume:     true,
		NativeSystemPrompt: false,
		Meta:               jsontext.Value(`{"antigravity":{"systemPrompt":{"append":true}}}`),
	}
	withoutAppend := handshake.AgentCapabilities{
		Images:             false,
		LoadSession:        true,
		SupportsResume:     true,
		NativeSystemPrompt: false,
		Meta:               jsontext.Value(`{"antigravity":{"systemPrompt":{"append":false}}}`),
	}

	// Act and assert instruction-only role with advertised append uses _meta.antigravity.systemPrompt.append.
	snap := acp.LaunchSnapshot{
		Profile:         "antigravity",
		Executable:      "agy",
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "Follow Antigravity rules.",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	}
	require.True(t, p.SupportsNativeInstructions(withAppend, snap))
	require.Equal(t, map[string]any{
		"antigravity": map[string]any{
			"systemPrompt": map[string]any{
				"append": "Follow Antigravity rules.",
			},
		},
	}, p.SessionMeta(withAppend, snap, false))
	require.Nil(t, p.SessionMeta(withAppend, snap, true))

	// Act and assert instruction-only role without advertised append allows first-prompt fallback.
	require.False(t, p.SupportsNativeInstructions(withoutAppend, snap))
	require.Nil(t, p.SessionMeta(withoutAppend, snap, false))
	require.Nil(t, p.SessionMeta(withoutAppend, snap, true))

	// Act and assert managed .md agent suppresses both _meta and first-prompt fallback (no double-delivery).
	snap.ManagedAgent = "subfleet-acp-worker-12345678"
	require.True(t, p.SupportsNativeInstructions(withAppend, snap))
	require.Nil(t, p.SessionMeta(withAppend, snap, false))
	require.True(t, p.SupportsNativeInstructions(withoutAppend, snap))
	require.Nil(t, p.SessionMeta(withoutAppend, snap, false))
}

// TestSavedSelectionsAndAgentNames verifies BackendAgent, Model, and Thinking extraction across snapshot sources.
func TestSavedSelectionsAndAgentNames(t *testing.T) {
	t.Parallel()

	// Arrange encoded role settings with use_agent.
	p := &profile{}
	rawRole, err := json.Marshal(roleSettings{UseAgent: "reviewer"})
	require.NoError(t, err)

	// Act and assert use_agent and snapshot.Model take precedence.
	sel := p.SavedSelections(acp.LaunchSnapshot{
		Profile:         "antigravity",
		Executable:      "agy",
		ExtraArgs:       []string{"--model", "fallback-model"},
		Env:             nil,
		Model:           "primary-model",
		Thinking:        "high",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    rawRole,
	})
	require.Equal(t, driver.LaunchSelection{
		BackendAgent: "reviewer",
		Model:        "primary-model",
		Thinking:     "high",
	}, sel)

	// Act and assert managed agent clears BackendAgent, preserves Thinking, and ignores extra_args --model/--effort.
	sel = p.SavedSelections(acp.LaunchSnapshot{
		Profile:         "antigravity",
		Executable:      "agy",
		ExtraArgs:       []string{"--agent", "arg-agent", "--model=extra-model", "--effort", "low"},
		Env:             nil,
		Model:           "",
		Thinking:        "medium",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "subfleet-acp-worker-12345678",
		BackendSettings: nil,
		RoleSettings:    rawRole,
	})
	require.Equal(t, driver.LaunchSelection{
		BackendAgent: "",
		Model:        "",
		Thinking:     "medium",
	}, sel)

	// Act and assert --agent from extra_args is returned when neither managed nor use_agent is set.
	sel = p.SavedSelections(acp.LaunchSnapshot{
		Profile:         "antigravity",
		Executable:      "agy",
		ExtraArgs:       []string{"--agent", "arg-agent"},
		Env:             nil,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	})
	require.Equal(t, driver.LaunchSelection{
		BackendAgent: "arg-agent",
		Model:        "",
		Thinking:     "",
	}, sel)

	// Assert AgentNames returns native names from both role settings and extra_args without duplicates.
	require.Equal(t, []string{"reviewer", "arg-agent"}, p.AgentNames(rawRole, []string{"--agent", "arg-agent"}))
	require.Equal(t, []string{"reviewer"}, p.AgentNames(rawRole, []string{"--agent=reviewer"}))

	// Assert NeedsManagedDefinition triggers only when tools or exclude_tools is non-nil.
	require.False(t, p.NeedsManagedDefinition(policy.Agent{
		MemoryScope:      memory.ScopeNone,
		MaxWaitSeconds:   mo.None[int](),
		Permissions:      policy.Permissions{},
		InitialWorkflow:  mo.None[string](),
		Backend:          "",
		Description:      "",
		Model:            "",
		Thinking:         "",
		Instructions:     "rules",
		InstructionsFile: "",
		Tools:            nil,
		ExcludeTools:     nil,
		Tags:             nil,
		IdleTTLSeconds:   0,
		Settings:         nil,
	}))
	require.True(t, p.NeedsManagedDefinition(policy.Agent{
		MemoryScope:      memory.ScopeNone,
		MaxWaitSeconds:   mo.None[int](),
		Permissions:      policy.Permissions{},
		InitialWorkflow:  mo.None[string](),
		Backend:          "",
		Description:      "",
		Model:            "",
		Thinking:         "",
		Instructions:     "",
		InstructionsFile: "",
		Tools:            []string{"read_file"},
		ExcludeTools:     nil,
		Tags:             nil,
		IdleTTLSeconds:   0,
		Settings:         nil,
	}))
	require.True(t, p.NeedsManagedDefinition(policy.Agent{
		MemoryScope:      memory.ScopeNone,
		MaxWaitSeconds:   mo.None[int](),
		Permissions:      policy.Permissions{},
		InitialWorkflow:  mo.None[string](),
		Backend:          "",
		Description:      "",
		Model:            "",
		Thinking:         "",
		Instructions:     "",
		InstructionsFile: "",
		Tools:            nil,
		ExcludeTools:     []string{"schedule"},
		Tags:             nil,
		IdleTTLSeconds:   0,
		Settings:         nil,
	}))
}
