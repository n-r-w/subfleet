//go:build integration

package tests

import (
	"bufio"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	quotafixture "github.com/n-r-w/subfleet/tests/internal/fixtures/quota"
	"github.com/n-r-w/subfleet/tests/internal/harness"
)

// TestSubscriptionQuotaZeroConfigSentinel verifies a non-quota-only daemon configuration reports no subscriptions
// and never scans or invokes unconfigured agy or codex executables on the daemon PATH.
func TestSubscriptionQuotaZeroConfigSentinel(t *testing.T) {
	// Arrange sentinel agy and codex executables on the daemon PATH and a pi-only configuration.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	sentinelDir := filepath.Join(dir, "path-sentinels")
	require.NoError(t, os.MkdirAll(sentinelDir, 0o700))
	agyCounter := filepath.Join(dir, "sentinel-agy.count")
	codexCounter := filepath.Join(dir, "sentinel-codex.count")
	require.NoError(t, quotafixture.WriteSentinelExecutable(filepath.Join(sentinelDir, "agy"), agyCounter))
	require.NoError(t, quotafixture.WriteSentinelExecutable(filepath.Join(sentinelDir, "codex"), codexCounter))
	t.Setenv("PATH", sentinelDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	h := newRuntimeCase(t, *harness.BuiltDaemon)
	memoryStateSeed.Copy(t, h.daemon.StateDir())
	require.NoError(t, h.pi.Install(piFixture))
	const piOnlyYAML = `server: {port: 0, state_dir: state}
backends:
  pi: {type: pi, bin: ./pi-fixture, session_dir: native}
agents:
  worker: {backend: pi, description: Non-quota worker}
orchestrator: {agents: [worker]}
`
	require.NoError(t, harness.WriteConfig(h.dir, piOnlyYAML))
	_, err = h.daemon.Start(t.Context())
	require.NoError(t, err)

	// Act by opening a Workbench live stream, querying quota, and requesting a manual refresh.
	ctx, cancel := context.WithTimeout(t.Context(), harness.Timeout)
	defer cancel()
	client, err := operator.NewClientWithResponses(h.daemon.Endpoint())
	require.NoError(t, err)

	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	streamReq, err := http.NewRequestWithContext(
		streamCtx,
		http.MethodGet,
		h.daemon.Endpoint()+"/api/v1/web/stream",
		http.NoBody,
	)
	require.NoError(t, err)
	streamReq.Header.Set("Accept", "text/event-stream")
	streamResp, err := http.DefaultClient.Do(streamReq)
	require.NoError(t, err)
	defer func() { require.NoError(t, streamResp.Body.Close()) }()
	require.Equal(t, http.StatusOK, streamResp.StatusCode)
	reader := bufio.NewReader(streamResp.Body)
	for {
		line, readErr := reader.ReadString('\n')
		require.NoError(t, readErr)
		if strings.Contains(strings.TrimSpace(line), "stream_synced") {
			break
		}
	}

	summary, err := client.GetWebQuotaWithResponse(ctx, &operator.GetWebQuotaParams{Detail: nil})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, summary.StatusCode())
	require.NotNil(t, summary.JSON200)

	refresh, err := client.RefreshWebQuotaWithResponse(ctx)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, refresh.StatusCode())

	after, err := client.GetWebQuotaWithResponse(ctx, &operator.GetWebQuotaParams{Detail: nil})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, after.StatusCode())
	require.NotNil(t, after.JSON200)

	// Assert no subscriptions are discovered and neither sentinel executable on PATH was ever invoked.
	require.Equal(t, operator.Remaining, summary.JSON200.DisplayMode)
	require.Empty(t, summary.JSON200.Subscriptions)
	require.Empty(t, summary.JSON200.DisabledSubscriptions)
	require.False(t, summary.JSON200.Refreshing)
	require.Empty(t, after.JSON200.Subscriptions)
	require.False(t, after.JSON200.Refreshing)
	agyCount, err := quotafixture.CountLines(agyCounter)
	require.NoError(t, err)
	require.Zero(t, agyCount)
	codexCount, err := quotafixture.CountLines(codexCounter)
	require.NoError(t, err)
	require.Zero(t, codexCount)
}
