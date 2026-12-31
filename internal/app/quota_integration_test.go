//go:build integration

package app

import (
	"context"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/api/operator"
	"github.com/n-r-w/subfleet/internal/domain/config"
)

// TestQuotaWiringAndShutdown verifies assembled quota settings, HTTP endpoints, live SSE invalidation,
// and clean shutdown.
func TestQuotaWiringAndShutdown(t *testing.T) {
	t.Parallel()
	// Arrange a real assembled daemon on an ephemeral port with seeded SQLite state.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "subfleet.yaml")
	const cfgYAML = "server: {port: 0, state_dir: state, log_level: warn}\n"
	require.NoError(t, os.WriteFile(cfgPath, []byte(cfgYAML), 0o600))
	cfg, err := LoadConfig(cfgPath)
	require.NoError(t, err)
	stateSeed.Copy(t, cfg.StateDir)

	service, err := New(ctx, cfg, func() (config.Config, error) {
		return LoadConfig(cfgPath)
	}, new(slog.LevelVar), "test")
	require.NoError(t, err)

	serveCtx, stopDaemon := context.WithCancel(ctx)
	served := make(chan error, 1)
	go func() { served <- service.Serve(serveCtx) }()
	defer func() {
		stopDaemon()
		if served != nil {
			select {
			case <-served:
			case <-ctx.Done():
			}
		}
	}()

	baseURL := "http://" + service.Addr()
	client, err := operator.NewClientWithResponses(baseURL)
	require.NoError(t, err)

	// Act by querying the registered global quota settings namespace and initial quota endpoints.
	namespace := "quota"
	settingsResp, err := client.GetWebSettingsWithResponse(ctx, &operator.GetWebSettingsParams{
		Namespace: &namespace,
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, settingsResp.StatusCode())
	require.NotNil(t, settingsResp.JSON200)
	require.Len(t, settingsResp.JSON200.Namespaces, 1)
	require.Equal(t, namespace, settingsResp.JSON200.Namespaces[0].Namespace)

	summaryResp, err := client.GetWebQuotaWithResponse(ctx, &operator.GetWebQuotaParams{
		Detail: nil,
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, summaryResp.StatusCode())
	require.NotNil(t, summaryResp.JSON200)
	require.Equal(t, operator.Remaining, summaryResp.JSON200.DisplayMode)
	require.Empty(t, summaryResp.JSON200.DisabledSubscriptions)
	require.Empty(t, summaryResp.JSON200.Subscriptions)

	detail := true
	detailResp, err := client.GetWebQuotaWithResponse(ctx, &operator.GetWebQuotaParams{
		Detail: &detail,
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, detailResp.StatusCode())
	require.NotNil(t, detailResp.JSON200)

	// Act by subscribing to the main SSE stream and patching global quota preferences.
	streamCtx, cancelStream := context.WithCancel(ctx)
	defer cancelStream()
	streamResp, reader := openSSEStream(t, streamCtx, baseURL+"/api/v1/web/stream", "", nil)
	defer func() { require.NoError(t, streamResp.Body.Close()) }()
	opening := readSSEFrame(t, reader)
	require.Equal(t, "stream_synced", opening.event)

	usedMode := string(operator.Used)
	disabled := []string{"codex:default"}
	patchValues := map[string]operator.WebSettingValue{
		"display_mode": {
			Kind:            operator.String,
			StringValue:     &usedMode,
			BoolValue:       nil,
			StringListValue: nil,
		},
		"disabled_subscriptions": {
			Kind:            operator.StringList,
			StringValue:     nil,
			BoolValue:       nil,
			StringListValue: &disabled,
		},
	}
	patchResp, err := client.PatchWebSettingsWithResponse(ctx, namespace, operator.PatchWebSettingsJSONRequestBody{
		Reset:  nil,
		Values: &patchValues,
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, patchResp.StatusCode())

	// Assert preference synchronization emits quota_changed over SSE and updates GET /api/v1/web/quota.
	var quotaChanged operator.WebStreamQuotaChanged
	for {
		frame := readSSEFrame(t, reader)
		if frame.event == "quota_changed" {
			require.NoError(t, json.Unmarshal([]byte(frame.data), &quotaChanged))
			break
		}
	}
	require.GreaterOrEqual(t, quotaChanged.QuotaRev, int64(1))

	afterPatch, err := client.GetWebQuotaWithResponse(ctx, &operator.GetWebQuotaParams{
		Detail: nil,
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, afterPatch.StatusCode())
	require.NotNil(t, afterPatch.JSON200)
	require.Equal(t, operator.Used, afterPatch.JSON200.DisplayMode)
	require.Equal(t, disabled, afterPatch.JSON200.DisabledSubscriptions)

	// Act by triggering an asynchronous refresh and shutting down the daemon.
	refreshResp, err := client.RefreshWebQuotaWithResponse(ctx)
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, refreshResp.StatusCode())

	cancelStream()
	stopDaemon()
	serveErr := <-served
	served = nil

	// Assert the daemon drains quota workers and closes storage without error.
	require.NoError(t, serveErr)
}
