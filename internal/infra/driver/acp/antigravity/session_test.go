//go:build !integration

package antigravity

import (
	"context"
	"encoding/json/v2"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/stretchr/testify/require"

	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
)

// TestStartupRetrySettingsValidate verifies bounds checking for retry attempts, multiplier, and float64 durations.
func TestStartupRetrySettingsValidate(t *testing.T) {
	t.Parallel()

	// Arrange valid defaults, valid fractional bounds, and invalid edge cases.
	validCases := []struct {
		name string
		cfg  startupRetrySettings
	}{
		{
			name: "defaults",
			cfg:  defaultStartupRetry(),
		},
		{
			name: "single attempt and fractional delays",
			cfg: startupRetrySettings{
				MaxAttempts:         1,
				InitialDelaySeconds: 0.05,
				Multiplier:          1,
				TimeoutSeconds:      0.5,
			},
		},
		{
			name: "fractional multiplier and integer delays",
			cfg: startupRetrySettings{
				MaxAttempts:         3,
				InitialDelaySeconds: 1,
				Multiplier:          1.5,
				TimeoutSeconds:      10,
			},
		},
	}

	// Act and assert all valid configurations pass validation.
	for _, tc := range validCases {
		t.Run("valid_"+tc.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, tc.cfg.validate())
		})
	}

	overflow := float64(math.MaxInt64)/float64(time.Second) + 1
	invalidCases := []struct {
		name    string
		cfg     startupRetrySettings
		wantKey string
	}{
		{
			name: "zero max attempts",
			cfg: startupRetrySettings{
				MaxAttempts:         0,
				InitialDelaySeconds: 1,
				Multiplier:          1,
				TimeoutSeconds:      5,
			},
			wantKey: startupRetryMaxAttemptsKey,
		},
		{
			name: "negative max attempts",
			cfg: startupRetrySettings{
				MaxAttempts:         -2,
				InitialDelaySeconds: 1,
				Multiplier:          1,
				TimeoutSeconds:      5,
			},
			wantKey: startupRetryMaxAttemptsKey,
		},
		{
			name: "zero initial delay",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: 0,
				Multiplier:          1,
				TimeoutSeconds:      5,
			},
			wantKey: startupRetryInitialDelayKey,
		},
		{
			name: "negative initial delay",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: -0.1,
				Multiplier:          1,
				TimeoutSeconds:      5,
			},
			wantKey: startupRetryInitialDelayKey,
		},
		{
			name: "nan initial delay",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: math.NaN(),
				Multiplier:          1,
				TimeoutSeconds:      5,
			},
			wantKey: startupRetryInitialDelayKey,
		},
		{
			name: "inf initial delay",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: math.Inf(1),
				Multiplier:          1,
				TimeoutSeconds:      5,
			},
			wantKey: startupRetryInitialDelayKey,
		},
		{
			name: "overflow initial delay",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: overflow,
				Multiplier:          1,
				TimeoutSeconds:      5,
			},
			wantKey: startupRetryInitialDelayKey,
		},
		{
			name: "sub-nanosecond initial delay",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: 1e-12,
				Multiplier:          1,
				TimeoutSeconds:      5,
			},
			wantKey: startupRetryInitialDelayKey,
		},
		{
			name: "multiplier below 1",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: 1,
				Multiplier:          0.5,
				TimeoutSeconds:      5,
			},
			wantKey: startupRetryMultiplierKey,
		},
		{
			name: "nan multiplier",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: 1,
				Multiplier:          math.NaN(),
				TimeoutSeconds:      5,
			},
			wantKey: startupRetryMultiplierKey,
		},
		{
			name: "inf multiplier",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: 1,
				Multiplier:          math.Inf(1),
				TimeoutSeconds:      5,
			},
			wantKey: startupRetryMultiplierKey,
		},
		{
			name: "zero timeout",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: 1,
				Multiplier:          1,
				TimeoutSeconds:      0,
			},
			wantKey: startupRetryTimeoutKey,
		},
		{
			name: "negative timeout",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: 1,
				Multiplier:          1,
				TimeoutSeconds:      -5,
			},
			wantKey: startupRetryTimeoutKey,
		},
		{
			name: "nan timeout",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: 1,
				Multiplier:          1,
				TimeoutSeconds:      math.NaN(),
			},
			wantKey: startupRetryTimeoutKey,
		},
		{
			name: "inf timeout",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: 1,
				Multiplier:          1,
				TimeoutSeconds:      math.Inf(-1),
			},
			wantKey: startupRetryTimeoutKey,
		},
		{
			name: "overflow timeout",
			cfg: startupRetrySettings{
				MaxAttempts:         2,
				InitialDelaySeconds: 1,
				Multiplier:          1,
				TimeoutSeconds:      overflow,
			},
			wantKey: startupRetryTimeoutKey,
		},
	}

	// Act and assert each invalid configuration is rejected with the offending key name.
	for _, tc := range invalidCases {
		t.Run("invalid_"+tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.cfg.validate()
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantKey)
		})
	}
}

// TestLoadStartupRetry verifies strict decoding and validation of saved Antigravity startup retry settings.
func TestLoadStartupRetry(t *testing.T) {
	t.Parallel()

	// Act and assert empty settings, malformed JSON, and missing/invalid retry objects are rejected.
	_, err := loadStartupRetry(nil)
	require.Error(t, err)
	_, err = loadStartupRetry([]byte(`not-json`))
	require.Error(t, err)
	_, err = loadStartupRetry([]byte(`{"agents_dir":"/tmp/agents"}`))
	require.Error(t, err)
	_, err = loadStartupRetry(
		[]byte(`{"startup_retry":{"max_attempts":0,"initial_delay_seconds":1,"multiplier":1,"timeout_seconds":5}}`),
	)
	require.Error(t, err)

	// Arrange valid saved backend settings containing startup_retry alongside agents_dir.
	raw, err := json.Marshal(backendSettings{
		AgentsDir: "/tmp/agents",
		StartupRetry: startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.25,
			Multiplier:          1.5,
			TimeoutSeconds:      12.5,
		},
	})
	require.NoError(t, err)

	// Act and assert valid settings decode cleanly.
	got, err := loadStartupRetry(raw)
	require.NoError(t, err)
	require.Equal(t, startupRetrySettings{
		MaxAttempts:         3,
		InitialDelaySeconds: 0.25,
		Multiplier:          1.5,
		TimeoutSeconds:      12.5,
	}, got)
}

// TestOpenSessionBeforePromptBehavior verifies non-retryable open errors and unrecognized missing-model results.
func TestOpenSessionBeforePromptBehavior(t *testing.T) {
	t.Parallel()

	t.Run("open error is not retried and not wrapped in backoff.ErrPermanent", func(t *testing.T) {
		t.Parallel()

		// Arrange a launchSession whose open() fails immediately.
		sess := &launchSession{
			ctx:        acp.LaunchContext{},
			logPath:    "",
			logCleanup: nil,
			logOffset:  0,
			rawTexts:   nil,
		}
		sentinel := errors.New("rpc transport failed")
		calls := 0

		// Act: run openSessionBeforePrompt.
		_, err := sess.openSessionBeforePrompt(t.Context(), startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		}, func(context.Context) (handshake.SessionResult, error) {
			calls++
			return handshake.SessionResult{}, sentinel
		})

		// Assert open() ran once and returned sentinel directly without backoff.ErrPermanent.
		require.Equal(t, 1, calls)
		require.ErrorIs(t, err, sentinel)
		require.NotErrorIs(t, err, backoff.ErrPermanent)
	})

	t.Run("missing model option without catalog log error is not retried", func(t *testing.T) {
		t.Parallel()

		// Arrange a launchSession without a catalog timeout log line.
		sess := &launchSession{
			ctx:        acp.LaunchContext{},
			logPath:    "",
			logCleanup: nil,
			logOffset:  0,
			rawTexts:   nil,
		}
		calls := 0

		// Act: run openSessionBeforePrompt when model selection is absent.
		res, err := sess.openSessionBeforePrompt(t.Context(), startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		}, func(context.Context) (handshake.SessionResult, error) {
			calls++
			return handshake.SessionResult{
				SessionID:        "s1",
				ConfigOptions:    nil,
				HasConfigOptions: true,
			}, nil
		})

		// Assert open() ran once and returned the result without error so ApplyOptions can reject the missing model.
		require.NoError(t, err)
		require.Equal(t, 1, calls)
		require.Equal(t, "s1", res.SessionID)
		require.False(t, offersModelSelection(res.ConfigOptions))
	})
}
