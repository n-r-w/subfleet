//go:build !integration

package codex

import (
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
)

// TestServiceQuotaIdentity verifies configured and frozen subscription identity resolution.
func TestServiceQuotaIdentity(t *testing.T) {
	t.Parallel()

	// Arrange a Codex service, backend config with custom codex_home, and matching frozen launch snapshot.
	svc := New("dev-test")
	backend := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       "codex",
		ExtraArgs: nil,
		Env:       map[string]string{launch.HomeEnv: "/srv/ignored-env"},
		Settings:  []byte(`{"codex_home":"/srv/team-codex"}`),
	}
	snapshotBytes, err := json.Marshal(launch.Snapshot{
		Executable:   "/usr/local/bin/codex",
		ExtraArgs:    nil,
		Env:          map[string]string{launch.HomeEnv: "/srv/team-codex"},
		Mode:         launch.WorkspaceWrite,
		Model:        "",
		Effort:       "",
		Instructions: "",
	})
	require.NoError(t, err)

	// Act by resolving both configured and frozen subscription descriptors and invalid snapshots.
	fromBackend, okBackend := svc.ResolveSubscription(backend)
	fromPrepared, okPrepared := svc.ResolvePreparedSubscription(snapshotBytes)
	_, okInvalid := svc.ResolvePreparedSubscription([]byte(`null`))
	_, okMalformed := svc.ResolvePreparedSubscription([]byte(`{bad`))
	_, okEmpty := svc.ResolvePreparedSubscription(nil)

	// Assert both resolutions agree on the canonical ID and reject invalid snapshots.
	require.True(t, okBackend)
	require.True(t, okPrepared)
	require.Equal(t, fromBackend, fromPrepared)
	require.Equal(t, "Codex", fromBackend.ProviderLabel)
	require.Equal(t, "Codex", fromBackend.ShortProviderLabel)
	require.False(t, okInvalid)
	require.False(t, okMalformed)
	require.False(t, okEmpty)
}
