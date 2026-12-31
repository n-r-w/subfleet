//go:build !integration

package quota

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/samber/mo"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/domain/config"
	domainquota "github.com/n-r-w/subfleet/internal/domain/quota"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/launch"
	quotauc "github.com/n-r-w/subfleet/internal/usecase/quota"
)

// TestResolveHomePrecedenceAndNormalization verifies CODEX_HOME precedence, default consolidation, and relative paths.
func TestResolveHomePrecedenceAndNormalization(t *testing.T) {
	t.Parallel()

	// Arrange injectable host environment and user home directory lookups.
	userHome := func() (string, error) { return "/home/alice", nil }
	unsetHost := func(string) (string, bool) { return "", false }
	emptyHost := func(string) (string, bool) { return "", true }
	customHost := func(key string) (string, bool) {
		if key == launch.HomeEnv {
			return "/srv/codex-host", true
		}
		return "", false
	}

	// Act and assert default resolution across unset, empty, and explicit default paths.
	unsetRes := resolveHomeWith(nil, unsetHost, userHome)
	require.Equal(t, "codex:default", unsetRes.id)
	require.False(t, unsetRes.relative)

	emptyHostRes := resolveHomeWith(nil, emptyHost, userHome)
	require.Equal(t, "codex:default", emptyHostRes.id)
	require.False(t, emptyHostRes.relative)

	// Explicit empty override shadows a non-empty host CODEX_HOME and falls back to the default home.
	clearedHostRes := resolveHomeWith(map[string]string{launch.HomeEnv: ""}, customHost, userHome)
	require.Equal(t, "codex:default", clearedHostRes.id)
	require.False(t, clearedHostRes.relative)

	explicitDefault := resolveHomeWith(
		map[string]string{launch.HomeEnv: "/home/alice/.codex/"},
		customHost,
		userHome,
	)
	require.Equal(t, "codex:default", explicitDefault.id)
	require.False(t, explicitDefault.relative)

	// Act and assert distinct absolute paths consolidate across host and backend overrides.
	fromHost := resolveHomeWith(nil, customHost, userHome)
	fromOverride := resolveHomeWith(
		map[string]string{launch.HomeEnv: "/srv/codex-host/."},
		unsetHost,
		userHome,
	)
	require.Equal(t, fromHost.id, fromOverride.id)
	require.Regexp(t, `^codex:[0-9a-f]{12}$`, fromHost.id)
	require.False(t, fromHost.relative)

	otherAbs := resolveHomeWith(map[string]string{launch.HomeEnv: "/srv/codex-other"}, unsetHost, userHome)
	require.NotEqual(t, fromHost.id, otherAbs.id)
	require.Regexp(t, `^codex:[0-9a-f]{12}$`, otherAbs.id)

	// Act and assert raw tilde in env CODEX_HOME is NOT shell-expanded and relative paths are flagged deterministically.
	tildeRes := resolveHomeWith(map[string]string{launch.HomeEnv: "~/.codex"}, unsetHost, userHome)
	require.True(t, tildeRes.relative)
	require.Equal(t, "~/.codex", tildeRes.raw)
	require.NotEqual(t, "codex:default", tildeRes.id)
	require.Regexp(t, `^codex:[0-9a-f]{12}$`, tildeRes.id)

	relA := resolveHomeWith(map[string]string{launch.HomeEnv: "./local-codex"}, unsetHost, userHome)
	relB := resolveHomeWith(map[string]string{launch.HomeEnv: "local-codex/"}, unsetHost, userHome)
	require.True(t, relA.relative)
	require.Equal(t, relA.id, relB.id)
	require.NotEqual(t, tildeRes.id, relA.id)
}

// TestResolveBackendPrecedenceAndSettings verifies codex_home overrides env CODEX_HOME and host CODEX_HOME.
func TestResolveBackendPrecedenceAndSettings(t *testing.T) {
	// Arrange a custom host CODEX_HOME to verify precedence against backend settings and env.
	t.Setenv(launch.HomeEnv, "/srv/host-home")

	backendFromSettings := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       "codex",
		ExtraArgs: nil,
		Env:       map[string]string{launch.HomeEnv: "/srv/env-home"},
		Settings:  []byte(`{"codex_home":"/srv/settings-home"}`),
	}
	backendFromEnv := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       "codex",
		ExtraArgs: nil,
		Env:       map[string]string{launch.HomeEnv: "/srv/env-home"},
		Settings:  []byte(`{"codex_home":""}`),
	}
	backendFromHost := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       "codex",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	}
	invalidBackend := config.Backend{
		Driver:    "",
		Profile:   "",
		Bin:       "codex",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  []byte(`{invalid`),
	}

	// Act by resolving each backend descriptor.
	descSettings, okSettings := ResolveBackend(backendFromSettings)
	descEnv, okEnv := ResolveBackend(backendFromEnv)
	descHost, okHost := ResolveBackend(backendFromHost)
	_, okInvalid := ResolveBackend(invalidBackend)

	// Assert precedence codex_home > env > host and standard Codex provider labels.
	require.True(t, okSettings)
	require.True(t, okEnv)
	require.True(t, okHost)
	require.False(t, okInvalid)

	require.Equal(t, "Codex", descSettings.ProviderLabel)
	require.Equal(t, "Codex", descSettings.ShortProviderLabel)
	require.Equal(t, ResolveEnv(map[string]string{launch.HomeEnv: "/srv/settings-home"}), descSettings)
	require.Equal(t, ResolveEnv(map[string]string{launch.HomeEnv: "/srv/env-home"}), descEnv)
	require.Equal(t, ResolveEnv(map[string]string{launch.HomeEnv: "/srv/host-home"}), descHost)
	require.NotEqual(t, descSettings.SubscriptionID, descEnv.SubscriptionID)
	require.NotEqual(t, descEnv.SubscriptionID, descHost.SubscriptionID)
}

// TestClassifyAccountAuthModes verifies account/read auth classification across supported and unsupported modes.
func TestClassifyAccountAuthModes(t *testing.T) {
	t.Parallel()

	// Arrange representative account/read JSON results.
	cases := []struct {
		name    string
		raw     string
		want    accountStatus
		wantErr bool
	}{
		{name: "chatgpt subscription", raw: `{"account":{"type":"chatgpt"}}`, want: accountProceed, wantErr: false},
		{name: "api key unavailable", raw: `{"account":{"type":"apiKey"}}`, want: accountUnavailable, wantErr: false},
		{
			name:    "amazon bedrock unavailable",
			raw:     `{"account":{"type":"amazonBedrock"}}`,
			want:    accountUnavailable,
			wantErr: false,
		},
		{name: "gcp unavailable", raw: `{"account":{"type":"gcp"}}`, want: accountUnavailable, wantErr: false},
		{
			name:    "null account marks unauthenticated before rate limits error",
			raw:     `{"account":null}`,
			want:    accountUnauthenticated,
			wantErr: false,
		},
		{
			name:    "unknown account type errors",
			raw:     `{"account":{"type":"customSso"}}`,
			want:    accountProceed,
			wantErr: true,
		},
		{name: "empty account type errors", raw: `{"account":{"type":""}}`, want: accountProceed, wantErr: true},
		{name: "malformed json errors", raw: `{bad`, want: accountProceed, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by classifying the account/read payload.
			got, err := classifyAccount(jsontext.Value(tc.raw))

			// Assert the expected status or explicit error.
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

// TestDecodeRateLimitsBucketsAndNaming verifies bucket sorting, naming, plan humanization, and metadata retention.
func TestDecodeRateLimitsBucketsAndNaming(t *testing.T) {
	t.Parallel()

	// Arrange a multi-bucket payload where codex is not first lexically and a later bucket lacks plan/credits.
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	multiRaw := jsontext.Value(`{
		"rateLimitsByLimitId": {
			"z_model": {
				"limitId": "z_model",
				"normalModelSlug": "gpt-5-codex",
				"primary": {"usedPercent": 40, "windowDurationMins": 300, "resetsAt": 1780320000}
			},
			"alpha_spark": {
				"limitId": "alpha_spark",
				"limitName": "Codex Spark",
				"primary": {"usedPercent": 15, "windowDurationMins": 300}
			},
			"codex": {
				"limitId": "codex",
				"primary": {"usedPercent": 20, "windowDurationMins": 10080, "resetsAt": 1780920000},
				"secondary": {"usedPercent": 10, "windowDurationMins": 300, "resetsAt": 1780320000},
				"planType": "prolite",
				"credits": {"hasCredits": true, "unlimited": false, "balance": " 62238.3570750000 "}
			},
			"beta_bucket": {
				"primary": {"usedPercent": 5, "windowDurationMins": 60}
			}
		}
	}`)

	// Act by decoding the multi-bucket response.
	snap, err := decodeRateLimitsRead(multiRaw, now)

	// Assert codex comes first, then lexical order, with expected naming, sorted windows, and retained metadata.
	require.NoError(t, err)
	require.Equal(t, now, snap.UpdatedAt)
	require.Equal(t, mo.Some("Prolite"), snap.Plan)
	require.Equal(t, mo.Some(domainquota.Credits{
		Unlimited: false,
		Balance:   mo.Some("62238.3570750000"),
	}), snap.Credits)
	require.Len(t, snap.Groups, 4)

	require.Equal(t, "codex", snap.Groups[0].ID)
	require.Equal(t, "Codex", snap.Groups[0].Name)
	require.Len(t, snap.Groups[0].Windows, 2)
	require.Equal(t, "5h", snap.Groups[0].Windows[0].Key)
	require.Equal(t, 90, snap.Groups[0].Windows[0].RemainingPercent)
	require.Equal(t, "wk", snap.Groups[0].Windows[1].Key)
	require.Equal(t, 80, snap.Groups[0].Windows[1].RemainingPercent)

	require.Equal(t, "alpha_spark", snap.Groups[1].ID)
	require.Equal(t, "Codex Spark", snap.Groups[1].Name)

	require.Equal(t, "beta_bucket", snap.Groups[2].ID)
	require.Equal(t, "Beta Bucket", snap.Groups[2].Name)

	require.Equal(t, "z_model", snap.Groups[3].ID)
	require.Equal(t, "gpt-5-codex", snap.Groups[3].Name)

	// Arrange a single-bucket fallback response using rateLimits when rateLimitsByLimitId is empty.
	singleRaw := jsontext.Value(`{
		"rateLimitsByLimitId": {},
		"rateLimits": {
			"limitName": "Ignored Single Name",
			"primary": {"usedPercent": 0, "windowDurationMins": 300},
			"planType": "team_plus"
		}
	}`)

	// Act by decoding the single-bucket response.
	singleSnap, err := decodeRateLimitsRead(singleRaw, now)

	// Assert single-bucket group omits Name, defaults ID to codex, and humanizes snake-case planType.
	require.NoError(t, err)
	require.Equal(t, mo.Some("Team Plus"), singleSnap.Plan)
	require.Len(t, singleSnap.Groups, 1)
	require.Equal(t, "codex", singleSnap.Groups[0].ID)
	require.Empty(t, singleSnap.Groups[0].Name)
	require.Len(t, singleSnap.Groups[0].Windows, 1)
	require.Equal(t, 100, singleSnap.Groups[0].Windows[0].RemainingPercent)
}

// TestDecodeRateLimitsWindowsCreditsAndErrors verifies window durations, usedPercent validation, and credits.
func TestDecodeRateLimitsWindowsCreditsAndErrors(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	// Arrange duration mapping cases including 300m, 10080m, 1440m, 60m, 45m, and null/unknown.
	durationCases := []struct {
		name    string
		raw     string
		wantKey string
		wantLbl string
		wantDur time.Duration
	}{
		{
			name:    "5h window",
			raw:     `{"rateLimits":{"primary":{"usedPercent":10,"windowDurationMins":300}}}`,
			wantKey: "5h", wantLbl: "5h", wantDur: 5 * time.Hour,
		},
		{
			name:    "weekly window",
			raw:     `{"rateLimits":{"primary":{"usedPercent":10,"windowDurationMins":10080}}}`,
			wantKey: "wk", wantLbl: "Weekly", wantDur: 7 * 24 * time.Hour,
		},
		{
			name:    "whole day window",
			raw:     `{"rateLimits":{"primary":{"usedPercent":10,"windowDurationMins":1440}}}`,
			wantKey: "1d", wantLbl: "1d", wantDur: 24 * time.Hour,
		},
		{
			name:    "whole hour window",
			raw:     `{"rateLimits":{"primary":{"usedPercent":10,"windowDurationMins":60}}}`,
			wantKey: "1h", wantLbl: "1h", wantDur: time.Hour,
		},
		{
			name:    "minute window",
			raw:     `{"rateLimits":{"primary":{"usedPercent":10,"windowDurationMins":45}}}`,
			wantKey: "45m", wantLbl: "45m", wantDur: 45 * time.Minute,
		},
		{
			name:    "null duration uses primary slot fallback",
			raw:     `{"rateLimits":{"primary":{"usedPercent":10,"windowDurationMins":null}}}`,
			wantKey: "primary", wantLbl: "Window", wantDur: 0,
		},
		{
			name:    "non-positive duration uses secondary slot fallback",
			raw:     `{"rateLimits":{"secondary":{"usedPercent":10,"windowDurationMins":0}}}`,
			wantKey: "secondary", wantLbl: "Window", wantDur: 0,
		},
	}

	for _, tc := range durationCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Act by decoding the single-window snapshot.
			snap, err := decodeRateLimitsRead(jsontext.Value(tc.raw), now)

			// Assert the derived key, label, and duration match the mapping rules.
			require.NoError(t, err)
			require.Len(t, snap.Groups, 1)
			require.Len(t, snap.Groups[0].Windows, 1)
			win := snap.Groups[0].Windows[0]
			require.Equal(t, tc.wantKey, win.Key)
			require.Equal(t, tc.wantLbl, win.Label)
			require.Equal(t, tc.wantDur, win.Duration)
			require.True(t, win.ResetAt.IsNone())
		})
	}

	// Arrange an empty-window credits-only payload with unlimited credits and unknown planType.
	creditsOnlyRaw := jsontext.Value(`{
		"rateLimits": {
			"primary": null,
			"secondary": null,
			"planType": "unknown",
			"credits": {"hasCredits": false, "unlimited": true, "balance": ""}
		}
	}`)
	// Act by decoding the credits-only snapshot.
	creditsSnap, err := decodeRateLimitsRead(creditsOnlyRaw, now)
	// Assert it remains a valid snapshot with Unlimited credits and omitted unknown plan.
	require.NoError(t, err)
	require.True(t, creditsSnap.Plan.IsNone())
	require.Equal(t, mo.Some(domainquota.Credits{
		Unlimited: true,
		Balance:   mo.None[string](),
	}), creditsSnap.Credits)
	require.Len(t, creditsSnap.Groups, 1)
	require.Empty(t, creditsSnap.Groups[0].Windows)

	// Arrange an empty non-unlimited credits payload (hasCredits true with blank balance).
	emptyCreditsRaw := jsontext.Value(`{
		"rateLimits": {
			"primary": {"usedPercent": 25, "windowDurationMins": 300, "resetsAt": 1780320000},
			"credits": {"hasCredits": true, "unlimited": false, "balance": "   "}
		}
	}`)
	// Act and assert blank credits are omitted while positive resetsAt is parsed as UTC.
	emptyCreditsSnap, err := decodeRateLimitsRead(emptyCreditsRaw, now)
	require.NoError(t, err)
	require.True(t, emptyCreditsSnap.Credits.IsNone())
	require.Equal(t, mo.Some(time.Unix(1780320000, 0).UTC()), emptyCreditsSnap.Groups[0].Windows[0].ResetAt)

	// Arrange invalid payloads: missing usedPercent and missing rateLimits snapshot.
	missingUsed := jsontext.Value(`{"rateLimits":{"primary":{"windowDurationMins":300}}}`)
	_, err = decodeRateLimitsRead(missingUsed, now)
	require.Error(t, err)

	missingBoth := jsontext.Value(`{}`)
	_, err = decodeRateLimitsRead(missingBoth, now)
	require.Error(t, err)
}

// TestDecodeRateLimitsNotification verifies sparse push decoding, normalization, and rejection of unusable payloads.
func TestDecodeRateLimitsNotification(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 6, 1, 12, 30, 0, 0, time.UTC)

	// Arrange a sparse notification with unordered windows, plan, and credits.
	validRaw := jsontext.Value(`{
		"rateLimits": {
			"limitId": "codex",
			"primary": {"usedPercent": 60, "windowDurationMins": 10080, "resetsAt": 1780920000},
			"secondary": {"usedPercent": 35, "windowDurationMins": 300, "resetsAt": 1780320000},
			"planType": "plus",
			"credits": {"hasCredits": true, "unlimited": false, "balance": "42.5"}
		}
	}`)

	// Act by decoding the notification.
	obs, err := DecodeRateLimitsNotification("codex:default", validRaw, now)

	// Assert group ID, normalized window order, plan, and credits match.
	require.NoError(t, err)
	require.Equal(t, quotauc.PushObservation{
		SubscriptionID: "codex:default",
		ObservedAt:     now,
		Group: mo.Some(domainquota.Group{
			ID:          "codex",
			Name:        "",
			Description: mo.None[string](),
			Windows: []domainquota.Window{
				{
					Key:              "5h",
					Label:            "5h",
					Duration:         5 * time.Hour,
					RemainingPercent: 65,
					ResetAt:          mo.Some(time.Unix(1780320000, 0).UTC()),
				},
				{
					Key:              "wk",
					Label:            "Weekly",
					Duration:         7 * 24 * time.Hour,
					RemainingPercent: 40,
					ResetAt:          mo.Some(time.Unix(1780920000, 0).UTC()),
				},
			},
		}),
		Plan: mo.Some("Plus"),
		Credits: mo.Some(domainquota.Credits{
			Unlimited: false,
			Balance:   mo.Some("42.5"),
		}),
	}, obs)

	// Arrange a credits-only push notification without windows.
	creditsOnlyRaw := jsontext.Value(`{
		"rateLimits": {
			"credits": {"hasCredits": false, "unlimited": true}
		}
	}`)
	creditsObs, err := DecodeRateLimitsNotification("codex:default", creditsOnlyRaw, now)
	require.NoError(t, err)
	require.True(t, creditsObs.Group.IsNone())
	require.Equal(t, mo.Some(domainquota.Credits{
		Unlimited: true,
		Balance:   mo.None[string](),
	}), creditsObs.Credits)

	// Arrange unusable notifications: missing rateLimits, empty rateLimits, missing usedPercent, malformed JSON.
	for _, bad := range []string{
		`{}`,
		`{"rateLimits":null}`,
		`{"rateLimits":{"planType":"unknown"}}`,
		`{"rateLimits":{"primary":{"windowDurationMins":300}}}`,
		`{invalid`,
	} {
		_, err = DecodeRateLimitsNotification("codex:default", jsontext.Value(bad), now)
		require.Error(t, err, bad)
	}
}

// TestFormatProbeErrorUnwrapsRPCClutter verifies JSON-RPC wrappers are stripped while preserving diagnostics.
func TestFormatProbeErrorUnwrapsRPCClutter(t *testing.T) {
	t.Parallel()

	// Arrange wrapped RPCError variants (message-only, JSON object data, string data) and non-RPC errors.
	code := -32600
	rpcOnly := fmt.Errorf("request Codex account/rateLimits/read: %w", framing.RPCError{
		Code:    &code,
		Message: "codex account authentication required to read rate limits",
		Data:    nil,
	})
	rpcWithData := fmt.Errorf("request Codex account/rateLimits/read: %w", framing.RPCError{
		Code:    &code,
		Message: "rate limit lookup failed",
		Data:    jsontext.Value(`{"reason":"upstream timeout"}`),
	})
	rpcWithStringData := fmt.Errorf("request Codex account/rateLimits/read: %w", framing.RPCError{
		Code:    &code,
		Message: "rate limit lookup failed",
		Data:    jsontext.Value(`"try again later"`),
	})
	plainErr := errors.New("broken pipe")

	// Act by formatting each error.
	cleanOnly := formatProbeError(t.Context(), rpcOnly)
	cleanWithData := formatProbeError(t.Context(), rpcWithData)
	cleanWithString := formatProbeError(t.Context(), rpcWithStringData)
	cleanPlain := formatProbeError(t.Context(), plainErr)

	// Assert wrapper text is stripped, provider text and data remain intact, and RPCError remains unwrappable.
	require.Equal(t, "codex account authentication required to read rate limits", cleanOnly.Error())
	var target framing.RPCError
	require.ErrorAs(t, cleanOnly, &target)
	require.Equal(t, "rate limit lookup failed\n{\"reason\":\"upstream timeout\"}", cleanWithData.Error())
	require.ErrorAs(t, cleanWithData, &target)
	require.Equal(t, "rate limit lookup failed\ntry again later", cleanWithString.Error())
	require.ErrorAs(t, cleanWithString, &target)
	require.ErrorIs(t, cleanPlain, plainErr)

	// Arrange a canceled context with a secondary pipe error.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	pipeErr := errors.New("read closed pipe")

	// Act and assert context cancellation remains identifiable via errors.Is.
	canceledErr := formatProbeError(ctx, pipeErr)
	require.ErrorIs(t, canceledErr, context.Canceled)
}

// TestResolvePushSubscriptionIDDeclinesRelativeHome verifies passive push resolution rejects relative homes only.
func TestResolvePushSubscriptionIDDeclinesRelativeHome(t *testing.T) {
	// Arrange a clean host CODEX_HOME environment.
	t.Setenv(launch.HomeEnv, "")

	// Act by resolving default, absolute, relative override, and tilde paths.
	defaultID, defaultOK := ResolvePushSubscriptionID(nil)
	absID, absOK := ResolvePushSubscriptionID(map[string]string{launch.HomeEnv: "/srv/codex-abs"})
	relID, relOK := ResolvePushSubscriptionID(map[string]string{launch.HomeEnv: "./relative-codex"})
	tildeID, tildeOK := ResolvePushSubscriptionID(map[string]string{launch.HomeEnv: "~/.codex"})

	// Assert default and absolute homes resolve while relative and raw-tilde homes decline passive pushes.
	require.True(t, defaultOK)
	require.Equal(t, "codex:default", defaultID)
	require.True(t, absOK)
	require.Equal(t, ResolveEnv(map[string]string{launch.HomeEnv: "/srv/codex-abs"}).SubscriptionID, absID)
	require.False(t, relOK)
	require.Empty(t, relID)
	require.False(t, tildeOK)
	require.Empty(t, tildeID)
}

// TestFinalizeProbeErrorTranslatesRuntimeAndPreservesDiagnostics verifies user-facing text and raw causes.
func TestFinalizeProbeErrorTranslatesRuntimeAndPreservesDiagnostics(t *testing.T) {
	t.Parallel()

	// Arrange timeout, RPC, missing executable, unexpected close, and canceled failures.
	deadlineErr := fmt.Errorf("await Codex account/rateLimits/read response: %w", context.DeadlineExceeded)
	const tail = "auth proxy stalled"
	code := -32600
	rpcErr := formatProbeError(t.Context(), framing.RPCError{
		Code:    &code,
		Message: "rate limit lookup failed",
		Data:    nil,
	})
	closeErr := errors.New("signal group failed")
	missingErr := fmt.Errorf("spawn Codex app-server: %w", exec.ErrNotFound)
	permErr := fmt.Errorf("spawn Codex app-server: %w", &os.PathError{
		Op:   "fork/exec",
		Path: "/restricted/codex",
		Err:  os.ErrPermission,
	})
	eofErr := errors.New("await Codex initialize response: EOF")
	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()

	// Act by finalizing each error category.
	timedOutNoStderr := finalizeProbeError(t.Context(), deadlineErr, nil, "", "codex", 20*time.Second)
	timedOutWithStderr := finalizeProbeError(t.Context(), deadlineErr, closeErr, tail+"\n", "codex", 20*time.Second)
	withRPC := finalizeProbeError(t.Context(), rpcErr, closeErr, tail, "codex", 20*time.Second)
	withRPCNoClose := finalizeProbeError(t.Context(), rpcErr, nil, "", "codex", 20*time.Second)
	withMissing := finalizeProbeError(t.Context(), missingErr, nil, "", "/bad/codex", 20*time.Second)
	withPerm := finalizeProbeError(t.Context(), permErr, nil, "", "/restricted/codex", 20*time.Second)
	withEOF := finalizeProbeError(t.Context(), eofErr, nil, "", "codex", 20*time.Second)
	withEOFStderr := finalizeProbeError(t.Context(), eofErr, nil, tail, "codex", 20*time.Second)
	withCancel := finalizeProbeError(canceledCtx, eofErr, closeErr, "", "codex", 20*time.Second)
	withoutProbe := finalizeProbeError(t.Context(), nil, closeErr, tail, "codex", 20*time.Second)

	// Assert Go runtime/RPC wrappers stay out of user-facing strings while raw causes and stderr remain preserved.
	require.Equal(t, "Codex quota check timed out after 20s", timedOutNoStderr.Error())
	require.ErrorIs(t, timedOutNoStderr, context.DeadlineExceeded)
	require.Equal(t, "Codex quota check timed out after 20s\n"+tail, timedOutWithStderr.Error())
	require.ErrorIs(t, timedOutWithStderr, context.DeadlineExceeded)
	require.ErrorIs(t, timedOutWithStderr, closeErr)

	require.Equal(t, "rate limit lookup failed\n"+tail, withRPC.Error())
	require.ErrorIs(t, withRPC, closeErr)
	require.Equal(t, "rate limit lookup failed", withRPCNoClose.Error())
	unwrappedRPC := errors.Unwrap(withRPCNoClose)
	require.Error(t, unwrappedRPC)
	require.NotEqual(t, withRPCNoClose.Error(), unwrappedRPC.Error())
	var directRPC framing.RPCError
	require.ErrorAs(t, unwrappedRPC, &directRPC)
	require.Equal(t, "rate limit lookup failed", directRPC.Message)
	require.Equal(t, "Codex CLI executable \"/bad/codex\" was not found", withMissing.Error())
	require.ErrorIs(t, withMissing, exec.ErrNotFound)
	require.Equal(t, "fork/exec /restricted/codex: permission denied", withPerm.Error())
	require.ErrorIs(t, withPerm, os.ErrPermission)

	require.Equal(t, unexpectedCloseMessage, withEOF.Error())
	require.ErrorIs(t, withEOF, eofErr)
	require.Equal(t, tail, withEOFStderr.Error())
	require.ErrorIs(t, withEOFStderr, eofErr)

	require.ErrorIs(t, withCancel, context.Canceled)
	require.ErrorIs(t, withCancel, closeErr)
	require.NoError(t, withoutProbe)
}
