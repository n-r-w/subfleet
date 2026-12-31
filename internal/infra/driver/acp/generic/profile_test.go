//go:build !integration

package generic

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/chat"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/requests"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// TestGenericProfileBehavior verifies permissions, native instruction detection, binding validation, and optional caps.
func TestGenericProfileBehavior(t *testing.T) {
	t.Parallel()

	// Arrange the registered generic profile.
	reg := Registration()
	p := reg.Profile

	// Assert generic omits managed-definition, option-fallback, startup-cleaner, and catalog-probe capabilities.
	_, hasManaged := p.(acp.ManagedDefinitionProfile)
	_, hasOptionFallbacks := p.(acp.OptionFallbackProfile)
	_, hasCleaner := p.(acp.StartupCleaner)
	_, hasCatalogProbe := p.(acp.CatalogProbeProfile)
	require.False(t, hasManaged)
	require.False(t, hasOptionFallbacks)
	require.False(t, hasCleaner)
	require.False(t, hasCatalogProbe)

	// Assert ACP Service reports generic as non-probeable and refuses ProbeModelCatalog.
	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Generic: reg,
	}, "test")
	settings := executionuc.ManagedSettings{
		Choice: policy.ManagedOrchestrator{
			Backend:        "generic-acp",
			Model:          "",
			Thinking:       "",
			Instructions:   "",
			Tools:          mo.None[[]string](),
			ExcludeTools:   mo.None[[]string](),
			MaxWaitSeconds: mo.None[int](),
		},
		Backend: policy.Backend{
			Driver:    driver.ACP,
			Profile:   driver.Generic,
			Bin:       "/bin/true",
			ExtraArgs: nil,
			Env:       nil,
			Settings:  nil,
		},
		ServerSettings: nil,
		IdleTTLSeconds: 0,
		ManagedAgent:   "",
		LaunchOverride: mo.None[chat.Selection](),
	}
	require.False(t, svc.SupportsCatalogProbe(settings))
	_, probeErr := svc.ProbeModelCatalog(t.Context(), settings)
	require.ErrorContains(t, probeErr, "does not support model catalog probing")

	// Assert SavedSelections extracts explicit model and thinking without I/O.
	require.Equal(t, driver.LaunchSelection{
		BackendAgent: "",
		Model:        "claude-sonnet",
		Thinking:     "medium",
	}, p.SavedSelections(acp.LaunchSnapshot{
		Profile:         driver.Generic,
		Executable:      "/bin/true",
		ExtraArgs:       nil,
		Env:             nil,
		Model:           "claude-sonnet",
		Thinking:        "medium",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	}))

	// Assert binding validation accepts standard-acp with empty version and rejects others.
	require.NoError(t, p.ValidateBinding(HandlerID, "", nil))
	require.Error(t, p.ValidateBinding("other", "", nil))
	require.Error(t, p.ValidateBinding(HandlerID, "1.0.0", nil))

	// Assert PrepareSession returns a stateless session forwarding extra_args verbatim without startup retry hooks.
	sess, err := p.PrepareSession(acp.LaunchContext{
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
		SessionID: "",
		CWD:       "",
	})
	require.NoError(t, err)
	_, hasValidator := sess.(acp.SessionValidator)
	require.False(t, hasValidator)
	_, hasRetrier := p.(acp.StartupRetrier)
	require.False(t, hasRetrier)
	args, err := sess.LaunchArgs()
	require.NoError(t, err)
	require.Equal(t, []string{"--stdio", "--custom"}, args)
	require.NoError(t, sess.Close())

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
		Images:             false,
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
