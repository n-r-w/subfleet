//go:build !integration

package antigravity

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/generic"
)

// TestACPServiceAntigravityQuotaResolution verifies end-to-end subscription resolution for ACP Antigravity vs generic.
func TestACPServiceAntigravityQuotaResolution(t *testing.T) {
	// Arrange clean daemon env and an ACP service wired with real Antigravity and generic profiles.
	t.Setenv("GEMINI_CLI_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")

	svc := acp.New(map[driver.ProfileKind]acp.ProfileRegistration{
		driver.Antigravity: Registration(""),
		driver.Generic:     generic.Registration(),
	}, "test")

	// Act by resolving default Antigravity, custom --gemini-dir Antigravity, prepared snapshot, and generic backends.
	defaultDesc, ok := svc.ResolveSubscription(policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       "agy",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})
	require.True(t, ok)

	customBackend := policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       "agy",
		ExtraArgs: []string{"--gemini-dir", "/tmp/alt-agy"},
		Env:       map[string]string{"CUSTOM": "1"},
		Settings:  nil,
	}
	customDesc, ok := svc.ResolveSubscription(customBackend)
	require.True(t, ok)

	snapBytes, err := json.Marshal(acp.LaunchSnapshot{
		Profile:         driver.Antigravity,
		Executable:      customBackend.Bin,
		ExtraArgs:       []string{"--gemini_dir=/tmp/alt-agy/"},
		Env:             customBackend.Env,
		Model:           "",
		Thinking:        "",
		Mode:            "",
		Instructions:    "",
		ManagedAgent:    "",
		BackendSettings: nil,
		RoleSettings:    nil,
	})
	require.NoError(t, err)
	preparedDesc, ok := svc.ResolvePreparedSubscription(snapBytes)
	require.True(t, ok)

	_, genericOK := svc.ResolveSubscription(policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Generic,
		Bin:       "/bin/echo",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})

	// Assert Antigravity resolves default and prepared custom identities identically, while generic returns false.
	require.Equal(t, "antigravity:default", defaultDesc.SubscriptionID)
	require.Equal(t, "Antigravity", defaultDesc.ProviderLabel)
	require.Equal(t, "AGY", defaultDesc.ShortProviderLabel)
	require.NotEqual(t, defaultDesc.SubscriptionID, customDesc.SubscriptionID)
	require.Equal(t, customDesc, preparedDesc)
	require.False(t, genericOK)
}
