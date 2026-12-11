//go:build !integration

package acp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/cenkalti/backoff/v7"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/n-r-w/subfleet/internal/config"
	policy "github.com/n-r-w/subfleet/internal/domain/config"
	"github.com/n-r-w/subfleet/internal/domain/driver"
	"github.com/n-r-w/subfleet/internal/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/driver/acp/submission"
)

// catalogStartupProfileMock composes mockgen mocks for profiles with model catalog startup retries and diagnostic logs.
type catalogStartupProfileMock struct {
	*MockProfile
	*MockModelCatalogStartupProfile
	*MockDiagnosticLogProfile
}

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

// TestLoadStartupRetry verifies strict decoding and validation of saved startup retry settings.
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

	// Arrange valid saved backend settings containing startup_retry alongside embedded profile settings.
	raw, err := json.Marshal(backendSettings{
		StartupRetry: startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.25,
			Multiplier:          1.5,
			TimeoutSeconds:      12.5,
		},
		ProfileSettings: []byte(`{"agents_dir":"/tmp/agents"}`),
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

// TestConfigDecoderStartupRetryProfileCapability verifies startup_retry_* keys are only decoded for capable profiles.
func TestConfigDecoderStartupRetryProfileCapability(t *testing.T) {
	t.Parallel()

	// Arrange one profile without ModelCatalogStartupProfile and one profile with it.
	ctrl := gomock.NewController(t)
	plainProfile := NewMockProfile(ctrl)
	plainProfile.EXPECT().DecodeBackend(gomock.Any(), gomock.Any()).Return(BackendConfig{
		Bin:      "/bin/plain",
		Settings: nil,
	}, nil)

	catalogProfile := &catalogStartupProfileMock{
		MockProfile:                    NewMockProfile(ctrl),
		MockModelCatalogStartupProfile: NewMockModelCatalogStartupProfile(ctrl),
		MockDiagnosticLogProfile:       NewMockDiagnosticLogProfile(ctrl),
	}
	catalogProfile.MockProfile.EXPECT().DecodeBackend(gomock.Any(), gomock.Any()).Return(BackendConfig{
		Bin:      "/bin/agy",
		Settings: []byte(`{"agents_dir":"/tmp/agents"}`),
	}, nil)

	dec := NewConfigDecoder(map[driver.ProfileKind]ProfileRegistration{
		driver.Generic:     {Label: "plain", DefaultEnv: nil, Profile: plainProfile},
		driver.Antigravity: {Label: "catalog", DefaultEnv: nil, Profile: catalogProfile},
	})

	// Act: decode plain profile backend without startup_retry capability.
	plainOut, err := dec.DecodeBackend(config.Fields{}, policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Generic,
		Bin:       "/bin/plain",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})

	// Assert plain profile settings are passed through unwrapped (nil).
	require.NoError(t, err)
	require.Equal(t, "/bin/plain", plainOut.Bin)
	require.Nil(t, plainOut.Settings)

	// Act: decode capable profile backend with empty fields (gets default startup retry).
	catalogOut, err := dec.DecodeBackend(config.Fields{}, policy.Backend{
		Driver:    driver.ACP,
		Profile:   driver.Antigravity,
		Bin:       "/bin/agy",
		ExtraArgs: nil,
		Env:       nil,
		Settings:  nil,
	})

	// Assert capable profile gets default startup_retry alongside embedded profile settings.
	require.NoError(t, err)
	require.Equal(t, "/bin/agy", catalogOut.Bin)
	retry, err := loadStartupRetry(catalogOut.Settings)
	require.NoError(t, err)
	require.Equal(t, defaultStartupRetry(), retry)
}

// TestOpenSessionBeforePromptBehavior verifies non-retryable open errors, missing model option without catalog error,
// MaxAttempts == 1, context timeout cancellation, and logOffset capture across retry attempts.
func TestOpenSessionBeforePromptBehavior(t *testing.T) {
	t.Parallel()

	t.Run("open error is not retried and not wrapped in backoff.ErrPermanent", func(t *testing.T) {
		t.Parallel()

		// Arrange a protocol whose open() fails immediately.
		ctrl := gomock.NewController(t)
		prof := &catalogStartupProfileMock{
			MockProfile:                    NewMockProfile(ctrl),
			MockModelCatalogStartupProfile: NewMockModelCatalogStartupProfile(ctrl),
			MockDiagnosticLogProfile:       NewMockDiagnosticLogProfile(ctrl),
		}
		prof.MockDiagnosticLogProfile.EXPECT().LogOffset("/tmp/agy.log").Return(int64(10)).Times(1)
		p := &protocol{
			handle:         nil,
			snapshot:       LaunchSnapshot{},
			profile:        prof,
			timeouts:       defaultTimeouts(),
			logPath:        "/tmp/agy.log",
			logOffset:      0,
			nextID:         0,
			caps:           handshake.AgentCapabilities{},
			sessionID:      "",
			suppressReplay: false,
			coalescer:      nil,
			sub:            submission.State{},
			loss:           nil,
			draining:       false,
			drained:        nil,
		}
		sentinel := errors.New("rpc transport failed")
		calls := 0

		// Act: run openSessionBeforePrompt.
		_, err := p.openSessionBeforePrompt(t.Context(), startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		}, prof, func() (handshake.SessionResult, error) {
			calls++
			return handshake.SessionResult{}, sentinel
		})

		// Assert open() ran once and returned sentinel directly without backoff.ErrPermanent.
		require.Equal(t, 1, calls)
		require.ErrorIs(t, err, sentinel)
		require.NotErrorIs(t, err, backoff.ErrPermanent)
	})

	t.Run("missing model option without catalog error is not retried", func(t *testing.T) {
		t.Parallel()

		// Arrange a session result without model selection and a profile that returns nil (unrecognized cause).
		ctrl := gomock.NewController(t)
		prof := &catalogStartupProfileMock{
			MockProfile:                    NewMockProfile(ctrl),
			MockModelCatalogStartupProfile: NewMockModelCatalogStartupProfile(ctrl),
			MockDiagnosticLogProfile:       NewMockDiagnosticLogProfile(ctrl),
		}
		prof.MockDiagnosticLogProfile.EXPECT().LogOffset("/tmp/agy.log").Return(int64(42)).Times(1)
		prof.MockModelCatalogStartupProfile.EXPECT().
			ModelCatalogStartupError("/tmp/agy.log", int64(42)).
			Return(nil).
			Times(1)
		p := &protocol{
			handle:         nil,
			snapshot:       LaunchSnapshot{},
			profile:        prof,
			timeouts:       defaultTimeouts(),
			logPath:        "/tmp/agy.log",
			logOffset:      0,
			nextID:         0,
			caps:           handshake.AgentCapabilities{},
			sessionID:      "",
			suppressReplay: false,
			coalescer:      nil,
			sub:            submission.State{},
			loss:           nil,
			draining:       false,
			drained:        nil,
		}
		calls := 0

		// Act: run openSessionBeforePrompt.
		res, err := p.openSessionBeforePrompt(t.Context(), startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		}, prof, func() (handshake.SessionResult, error) {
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
		require.False(t, res.OffersModelSelection())
	})

	t.Run("max attempts 1 runs once without sleeping", func(t *testing.T) {
		t.Parallel()

		// Arrange a transient catalog error with MaxAttempts == 1 and a large delay that must not be slept.
		ctrl := gomock.NewController(t)
		prof := &catalogStartupProfileMock{
			MockProfile:                    NewMockProfile(ctrl),
			MockModelCatalogStartupProfile: NewMockModelCatalogStartupProfile(ctrl),
			MockDiagnosticLogProfile:       NewMockDiagnosticLogProfile(ctrl),
		}
		catalogErr := errors.New("model catalog unavailable: TLS handshake timeout")
		prof.MockDiagnosticLogProfile.EXPECT().LogOffset("/tmp/agy.log").Return(int64(0)).Times(1)
		prof.MockModelCatalogStartupProfile.EXPECT().
			ModelCatalogStartupError("/tmp/agy.log", int64(0)).
			Return(catalogErr).
			Times(1)
		p := &protocol{
			handle:         nil,
			snapshot:       LaunchSnapshot{},
			profile:        prof,
			timeouts:       defaultTimeouts(),
			logPath:        "/tmp/agy.log",
			logOffset:      0,
			nextID:         0,
			caps:           handshake.AgentCapabilities{},
			sessionID:      "",
			suppressReplay: false,
			coalescer:      nil,
			sub:            submission.State{},
			loss:           nil,
			draining:       false,
			drained:        nil,
		}
		calls := 0
		start := time.Now()

		// Act: run openSessionBeforePrompt with MaxAttempts == 1 and a 10s initial delay.
		_, err := p.openSessionBeforePrompt(t.Context(), startupRetrySettings{
			MaxAttempts:         1,
			InitialDelaySeconds: 10,
			Multiplier:          1,
			TimeoutSeconds:      30,
		}, prof, func() (handshake.SessionResult, error) {
			calls++
			return handshake.SessionResult{
				SessionID:        "s1",
				ConfigOptions:    nil,
				HasConfigOptions: true,
			}, nil
		})

		// Assert exactly one attempt ran without sleeping.
		require.Equal(t, 1, calls)
		require.ErrorIs(t, err, catalogErr)
		require.Less(t, time.Since(start), time.Second)
	})

	t.Run("context timeout cancels wait between attempts", func(t *testing.T) {
		t.Parallel()

		// Arrange a short context timeout and a long retry delay between attempts.
		ctrl := gomock.NewController(t)
		prof := &catalogStartupProfileMock{
			MockProfile:                    NewMockProfile(ctrl),
			MockModelCatalogStartupProfile: NewMockModelCatalogStartupProfile(ctrl),
			MockDiagnosticLogProfile:       NewMockDiagnosticLogProfile(ctrl),
		}
		catalogErr := errors.New("model catalog unavailable: TLS handshake timeout")
		prof.MockDiagnosticLogProfile.EXPECT().LogOffset("/tmp/agy.log").Return(int64(0)).Times(1)
		prof.MockModelCatalogStartupProfile.EXPECT().
			ModelCatalogStartupError("/tmp/agy.log", int64(0)).
			Return(catalogErr).
			Times(1)
		p := &protocol{
			handle:         nil,
			snapshot:       LaunchSnapshot{},
			profile:        prof,
			timeouts:       defaultTimeouts(),
			logPath:        "/tmp/agy.log",
			logOffset:      0,
			nextID:         0,
			caps:           handshake.AgentCapabilities{},
			sessionID:      "",
			suppressReplay: false,
			coalescer:      nil,
			sub:            submission.State{},
			loss:           nil,
			draining:       false,
			drained:        nil,
		}
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
		defer cancel()
		calls := 0
		start := time.Now()

		// Act: run openSessionBeforePrompt with a 5s delay that gets interrupted by ctx timeout.
		_, err := p.openSessionBeforePrompt(ctx, startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 5,
			Multiplier:          1,
			TimeoutSeconds:      10,
		}, prof, func() (handshake.SessionResult, error) {
			calls++
			return handshake.SessionResult{
				SessionID:        "s1",
				ConfigOptions:    nil,
				HasConfigOptions: true,
			}, nil
		})

		// Assert wait was interrupted promptly by context expiration after the first attempt.
		require.Equal(t, 1, calls)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Less(t, time.Since(start), time.Second)
	})

	t.Run("captures fresh logOffset before each attempt and recovers on attempt 2", func(t *testing.T) {
		t.Parallel()

		// Arrange a profile whose logOffset advances before each attempt and whose catalog recovers on attempt 2.
		ctrl := gomock.NewController(t)
		prof := &catalogStartupProfileMock{
			MockProfile:                    NewMockProfile(ctrl),
			MockModelCatalogStartupProfile: NewMockModelCatalogStartupProfile(ctrl),
			MockDiagnosticLogProfile:       NewMockDiagnosticLogProfile(ctrl),
		}
		catalogErr := errors.New("model catalog unavailable: TLS handshake timeout")
		gomock.InOrder(
			prof.MockDiagnosticLogProfile.EXPECT().LogOffset("/tmp/agy.log").Return(int64(100)),
			prof.MockModelCatalogStartupProfile.EXPECT().
				ModelCatalogStartupError("/tmp/agy.log", int64(100)).
				Return(catalogErr),
			prof.MockDiagnosticLogProfile.EXPECT().LogOffset("/tmp/agy.log").Return(int64(250)),
		)
		p := &protocol{
			handle:         nil,
			snapshot:       LaunchSnapshot{},
			profile:        prof,
			timeouts:       defaultTimeouts(),
			logPath:        "/tmp/agy.log",
			logOffset:      0,
			nextID:         0,
			caps:           handshake.AgentCapabilities{},
			sessionID:      "",
			suppressReplay: false,
			coalescer:      nil,
			sub:            submission.State{},
			loss:           nil,
			draining:       false,
			drained:        nil,
		}
		calls := 0

		// Act: run openSessionBeforePrompt where attempt 1 lacks model selection and attempt 2 offers it.
		res, err := p.openSessionBeforePrompt(t.Context(), startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.005,
			Multiplier:          1,
			TimeoutSeconds:      5,
		}, prof, func() (handshake.SessionResult, error) {
			calls++
			if calls == 1 {
				return handshake.SessionResult{
					SessionID:        "s1",
					ConfigOptions:    nil,
					HasConfigOptions: true,
				}, nil
			}
			return handshake.SessionResult{
				SessionID: "s2",
				ConfigOptions: []handshake.ConfigOption{
					{ID: "model", Category: "model", CurrentValue: "m1"},
				},
				HasConfigOptions: true,
			}, nil
		})

		// Assert recovery succeeded on attempt 2 with the second session ID.
		require.NoError(t, err)
		require.Equal(t, 2, calls)
		require.Equal(t, "s2", res.SessionID)
		require.True(t, res.OffersModelSelection())
	})
}
