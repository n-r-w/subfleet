//go:build !integration

package web

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/api/operator/webapi"
	"github.com/n-r-w/subfleet/internal/domain/quota"
)

// Quota routes shared by the HTTP scenarios.
const (
	quotaURL        = "/api/v1/web/quota"
	quotaRefreshURL = quotaURL + "/refresh"
)

// TestGetWebQuota separates bounded summaries from requested details and preserves empty arrays.
func TestGetWebQuota(t *testing.T) {
	t.Parallel()
	// Arrange a snapshot with optional values and an enabled subscription without any data.
	uc := NewMockQuotaUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc)
	at := time.Date(2026, 8, 1, 15, 0, 0, 0, time.UTC)
	window := quota.Window{
		Key:              "5h",
		Label:            "Five hours",
		Duration:         5 * time.Hour,
		RemainingPercent: 42,
		ResetAt:          mo.Some(at),
	}
	view := QuotaView{
		DisplayMode:           quota.DisplayModeUsed,
		UpdatedAt:             mo.Some(at),
		Refreshing:            true,
		DisabledSubscriptions: nil,
		Subscriptions: []QuotaSubscriptionView{{
			ID: "primary", Name: "Primary", ShortName: "P", Enabled: true, Plan: mo.Some("Pro"),
			UpdatedAt: mo.Some(at), HasError: true, SummaryWindows: []quota.Window{window},
			Credits: mo.Some(quota.Credits{
				Unlimited: false,
				Balance:   mo.Some("12.50"),
			}),
			Error: mo.Some("provider error\nwith cause"),
			Groups: []quota.Group{
				{ID: "models", Name: "Models", Description: mo.Some("A and B"), Windows: []quota.Window{
					window,
					{
						Key:              "unknown",
						Label:            "Unknown",
						Duration:         0,
						RemainingPercent: 65,
						ResetAt:          mo.None[time.Time](),
					},
				}},
				{ID: "empty", Name: "Empty", Description: mo.None[string](), Windows: nil},
			},
		}, {
			ID: "secondary", Name: "Secondary", ShortName: "S", Enabled: true, Plan: mo.None[string](),
			UpdatedAt: mo.None[time.Time](), HasError: false, SummaryWindows: nil,
			Credits: mo.None[quota.Credits](), Error: mo.None[string](), Groups: nil,
		}},
	}
	uc.EXPECT().GetQuota(gomock.Any(), false).Return(view, nil)
	uc.EXPECT().GetQuota(gomock.Any(), true).Return(view, nil)

	// Act by reading each depth through the generated router.
	summary := settingsRequest(t, svc, http.MethodGet, quotaURL, "")
	detail := settingsRequest(t, svc, http.MethodGet, quotaURL+"?detail=1", "")

	// Assert exact wire fields, including detail omission and empty arrays rather than nulls.
	require.Equal(t, http.StatusOK, summary.Code)
	require.JSONEq(t, `{
		"display_mode":"used","updated_at":"2026-08-01T15:00:00Z","refreshing":true,"disabled_subscriptions":[],
		"subscriptions":[{"id":"primary","name":"Primary","short_name":"P","enabled":true,"plan":"Pro",
		"updated_at":"2026-08-01T15:00:00Z","has_error":true,"summary_windows":[{"key":"5h","label":"Five hours",
		"duration_seconds":18000,"remaining_percent":42,"reset_at":"2026-08-01T15:00:00Z"}]},
		{"id":"secondary","name":"Secondary","short_name":"S","enabled":true,
		"has_error":false,"summary_windows":[]}]}`, summary.Body.String())
	require.Equal(t, http.StatusOK, detail.Code)
	var response webapi.WebQuotaResponse
	require.NoError(t, json.Unmarshal(detail.Body.Bytes(), &response))
	require.Len(t, response.Subscriptions, 2)
	primary := response.Subscriptions[0]
	require.NotNil(t, primary.Error)
	require.Equal(t, "provider error\nwith cause", *primary.Error)
	require.NotNil(t, primary.Credits)
	require.NotNil(t, primary.Credits.Balance)
	require.Equal(t, "12.50", *primary.Credits.Balance)
	require.NotNil(t, primary.Groups)
	groups := *primary.Groups
	require.Len(t, groups, 2)
	require.NotNil(t, groups[0].Description)
	require.Equal(t, "A and B", *groups[0].Description)
	require.Len(t, groups[0].Windows, 2)
	require.Equal(t, primary.SummaryWindows[0], groups[0].Windows[0])
	require.Nil(t, groups[0].Windows[1].DurationSeconds)
	require.Nil(t, groups[0].Windows[1].ResetAt)
	require.Contains(t, detail.Body.String(), `"windows":[]`)
	require.Contains(t, detail.Body.String(), `"groups":[]`)
}

// TestQuotaRouteFailures verifies typed errors for invalid input and unavailable quota data.
func TestQuotaRouteFailures(t *testing.T) {
	t.Parallel()
	// Arrange an unwired service and a use case that reports internal errors.
	unwired := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	uc := NewMockQuotaUsecase(gomock.NewController(t))
	wired := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc)
	cause := errors.New("quota state unavailable")
	uc.EXPECT().GetQuota(gomock.Any(), false).Return(QuotaView{}, cause)
	uc.EXPECT().RefreshQuota(gomock.Any()).Return(cause)

	for _, tc := range []struct {
		svc          *Service
		method, path string
		status       int
	}{
		{wired, http.MethodGet, quotaURL + "?detail=bad", http.StatusBadRequest},
		{wired, http.MethodGet, quotaURL, http.StatusInternalServerError},
		{wired, http.MethodPost, quotaRefreshURL, http.StatusInternalServerError},
		{unwired, http.MethodGet, quotaURL, http.StatusInternalServerError},
		{unwired, http.MethodPost, quotaRefreshURL, http.StatusInternalServerError},
	} {
		// Act by issuing the failing request.
		response := settingsRequest(t, tc.svc, tc.method, tc.path, "")
		// Assert the transport and quota failures are diagnostic JSON, not successful responses.
		require.Equal(t, tc.status, response.Code)
		var detail webapi.ErrorDetail
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &detail))
		require.NotEmpty(t, detail.Error)
		if tc.svc == wired && tc.status == http.StatusInternalServerError {
			require.Equal(t, cause.Error(), detail.Error)
		}
	}
}

// TestRefreshWebQuota returns an empty acknowledgment and leaves cached reads independent.
func TestRefreshWebQuota(t *testing.T) {
	t.Parallel()
	// Arrange a quota use case in the process of discovering subscriptions.
	uc := NewMockQuotaUsecase(gomock.NewController(t))
	svc := New(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, uc)
	uc.EXPECT().RefreshQuota(gomock.Any()).Return(nil)
	uc.EXPECT().GetQuota(gomock.Any(), false).Return(QuotaView{
		DisplayMode:           quota.DisplayModeRemaining,
		UpdatedAt:             mo.None[time.Time](),
		Refreshing:            true,
		DisabledSubscriptions: []string{"disabled"},
		Subscriptions:         nil,
	}, nil)

	// Act by requesting a refresh and then reading the cache.
	refresh := settingsRequest(t, svc, http.MethodPost, quotaRefreshURL, "")
	cached := settingsRequest(t, svc, http.MethodGet, quotaURL+"?detail=false", "")

	// Assert that acceptance carries no body and the summary still describes the cache.
	require.Equal(t, http.StatusAccepted, refresh.Code)
	require.Empty(t, refresh.Body.String())
	require.Equal(t, http.StatusOK, cached.Code)
	require.JSONEq(
		t,
		`{"display_mode":"remaining","refreshing":true,"disabled_subscriptions":["disabled"],"subscriptions":[]}`,
		cached.Body.String(),
	)
}
