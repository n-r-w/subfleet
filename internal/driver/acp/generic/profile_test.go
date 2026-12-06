//go:build !integration

package generic_test

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/driver/acp"
	"github.com/n-r-w/subfleet/internal/driver/acp/generic"
	"github.com/n-r-w/subfleet/internal/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/driver/acp/requests"
)

// TestGenericProfileBehavior verifies permissions, native instruction detection, binding validation, and optional caps.
func TestGenericProfileBehavior(t *testing.T) {
	t.Parallel()

	// Arrange the registered generic profile.
	reg := generic.Registration()
	p := reg.Profile

	// Assert generic does not implement optional managed-definition or diagnostic-log capabilities.
	_, hasManaged := p.(acp.ManagedDefinitionProfile)
	_, hasDiagLog := p.(acp.DiagnosticLogProfile)
	require.False(t, hasManaged)
	require.False(t, hasDiagLog)

	// Assert binding validation accepts standard-acp with empty version and rejects others.
	require.NoError(t, p.ValidateBinding(generic.HandlerID, "", nil))
	require.Error(t, p.ValidateBinding("other", "", nil))
	require.Error(t, p.ValidateBinding(generic.HandlerID, "1.0.0", nil))

	// Assert LaunchArgs forwards extra_args verbatim.
	args, err := p.LaunchArgs(acp.LaunchContext{
		Snapshot: acp.LaunchSnapshot{
			Profile:         "",
			Executable:      "",
			ExtraArgs:       []string{"--stdio", "--custom"},
			Env:             nil,
			Model:           "",
			Thinking:        "",
			Mode:            "",
			Instructions:    "",
			ManagedAgent:    "",
			BackendSettings: nil,
			RoleSettings:    nil,
		},
		CWD:     "",
		LogPath: "",
	})
	require.NoError(t, err)
	require.Equal(t, []string{"--stdio", "--custom"}, args)

	// Assert native system prompt detection and SessionMeta generation.
	snap := acp.LaunchSnapshot{
		Profile:         "",
		Executable:      "",
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "be helpful",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	}
	noNativeCaps := handshake.AgentCapabilities{}
	require.False(t, p.SupportsNativeInstructions(noNativeCaps, snap))
	require.Nil(t, p.SessionMeta(noNativeCaps, snap, false))
	require.Nil(t, p.SessionMeta(noNativeCaps, snap, true))

	nativeCaps := handshake.AgentCapabilities{
		LoadSession:        false,
		SupportsResume:     false,
		NativeSystemPrompt: false,
		Meta:               jsontext.Value(`{"systemPrompt":{"append":true}}`),
	}
	require.True(t, p.SupportsNativeInstructions(nativeCaps, snap))
	require.NotNil(t, p.SessionMeta(nativeCaps, snap, false))
	require.NotNil(t, p.SessionMeta(nativeCaps, snap, true))

	// Assert permission resolution prefers allow_once, falls back to allow_always, else empty (canceled).
	dec1 := p.ResolvePermission(requests.PermissionRequest{
		SessionID: "",
		ToolCall:  requests.PermissionToolCall{},
		Options: []requests.PermissionOption{
			{OptionID: "always-1", Name: "", Kind: "allow_always", Meta: nil},
			{OptionID: "once-1", Name: "", Kind: "allow_once", Meta: nil},
		},
	})
	require.Equal(t, "once-1", dec1.OptionID)

	dec2 := p.ResolvePermission(requests.PermissionRequest{
		SessionID: "",
		ToolCall:  requests.PermissionToolCall{},
		Options: []requests.PermissionOption{
			{OptionID: "always-1", Name: "", Kind: "allow_always", Meta: nil},
		},
	})
	require.Equal(t, "always-1", dec2.OptionID)

	dec3 := p.ResolvePermission(requests.PermissionRequest{
		SessionID: "",
		ToolCall:  requests.PermissionToolCall{},
		Options: []requests.PermissionOption{
			{OptionID: "reject-1", Name: "", Kind: "reject_once", Meta: nil},
		},
	})
	require.Empty(t, dec3.OptionID)
}
