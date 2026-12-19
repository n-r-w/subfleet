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

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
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
		VerificationRetry: defaultVerificationRetry(),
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
			ctx:                       acp.LaunchContext{},
			logPath:                   "",
			logCleanup:                nil,
			logOffset:                 0,
			rawTexts:                  nil,
			keptTexts:                 nil,
			hasBlockFilter:            false,
			verificationRetry:         defaultVerificationRetry(),
			lastTransientVerification: false,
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

	t.Run("missing model option without catalog log error retries and fails", func(t *testing.T) {
		t.Parallel()

		// Arrange a launchSession without a catalog timeout log line.
		sess := &launchSession{
			ctx:                       acp.LaunchContext{},
			logPath:                   "",
			logCleanup:                nil,
			logOffset:                 0,
			rawTexts:                  nil,
			keptTexts:                 nil,
			hasBlockFilter:            false,
			verificationRetry:         defaultVerificationRetry(),
			lastTransientVerification: false,
		}
		calls := 0

		// Act: run openSessionBeforePrompt when model selection is absent.
		_, err := sess.openSessionBeforePrompt(t.Context(), startupRetrySettings{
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

		// Assert all attempts ran and failed with errEmptyModelCatalog.
		require.ErrorIs(t, err, errEmptyModelCatalog)
		require.Equal(t, 3, calls)
	})

	t.Run("OpenSession checks catalog even when default model is empty", func(t *testing.T) {
		t.Parallel()

		// Arrange a launchSession with empty Model and MaxAttempts == 1.
		settings, err := json.Marshal(backendSettings{
			AgentsDir: "",
			StartupRetry: startupRetrySettings{
				MaxAttempts:         1,
				InitialDelaySeconds: 10,
				Multiplier:          1,
				TimeoutSeconds:      30,
			},
			VerificationRetry: defaultVerificationRetry(),
		})
		require.NoError(t, err)
		sess := &launchSession{
			ctx: acp.LaunchContext{
				Snapshot: acp.LaunchSnapshot{
					Profile:         "",
					Executable:      "",
					ExtraArgs:       nil,
					Env:             nil,
					Model:           "",
					Thinking:        "",
					Mode:            "",
					Instructions:    "",
					ManagedAgent:    "",
					BackendSettings: settings,
					RoleSettings:    nil,
				},
				SessionID: "",
				CWD:       "",
			},
			logPath:                   "",
			logCleanup:                nil,
			logOffset:                 0,
			rawTexts:                  nil,
			keptTexts:                 nil,
			hasBlockFilter:            false,
			verificationRetry:         defaultVerificationRetry(),
			lastTransientVerification: false,
		}
		calls := 0
		start := time.Now()

		// Act: call OpenSession returning empty configOptions.
		_, handled, err := sess.OpenSession(
			t.Context(),
			func(context.Context) (handshake.SessionResult, error) {
				calls++
				return handshake.SessionResult{
					SessionID:        "s1",
					ConfigOptions:    nil,
					HasConfigOptions: true,
				}, nil
			},
			func(context.Context, handshake.SessionResult) error {
				t.Fatal("apply must not run when model catalog is empty")
				return nil
			},
		)

		// Assert OpenSession handled the check once without sleeping and rejected the empty catalog.
		require.True(t, handled)
		require.Equal(t, 1, calls)
		require.ErrorIs(t, err, errEmptyModelCatalog)
		require.Less(t, time.Since(start), time.Second)
	})
}

// TestVerificationRetrySettingsAndPlanner verifies verification retry validation, decoding, delays, and decisions.
func TestVerificationRetrySettingsAndPlanner(t *testing.T) {
	t.Parallel()

	t.Run("validate accepts valid bounds and rejects invalid values", func(t *testing.T) {
		t.Parallel()

		// Arrange valid and invalid verificationRetrySettings values.
		require.NoError(t, defaultVerificationRetry().validate())
		require.NoError(t, (verificationRetrySettings{
			MaxAttempts:         1,
			InitialDelaySeconds: 0.05,
			Multiplier:          1,
		}).validate())

		invalid := []struct {
			name    string
			cfg     verificationRetrySettings
			wantKey string
		}{
			{
				name: "max_attempts_zero",
				cfg: verificationRetrySettings{
					MaxAttempts:         0,
					InitialDelaySeconds: 5,
					Multiplier:          2,
				},
				wantKey: verificationRetryMaxAttemptsKey,
			},
			{
				name: "initial_delay_zero",
				cfg: verificationRetrySettings{
					MaxAttempts:         3,
					InitialDelaySeconds: 0,
					Multiplier:          2,
				},
				wantKey: verificationRetryInitialDelayKey,
			},
			{
				name: "multiplier_below_one",
				cfg: verificationRetrySettings{
					MaxAttempts:         3,
					InitialDelaySeconds: 5,
					Multiplier:          0.5,
				},
				wantKey: verificationRetryMultiplierKey,
			},
		}
		for _, tc := range invalid {
			err := tc.cfg.validate()
			require.Error(t, err, tc.name)
			require.Contains(t, err.Error(), tc.wantKey)
		}
	})

	t.Run("loadVerificationRetry defaults on empty or omitted and rejects malformed or invalid", func(t *testing.T) {
		t.Parallel()

		// Act and assert empty/omitted inputs resolve to defaults while malformed/invalid fail.
		gotEmpty, err := loadVerificationRetry(nil)
		require.NoError(t, err)
		require.Equal(t, defaultVerificationRetry(), gotEmpty)

		gotOmitted, err := loadVerificationRetry([]byte(`{"agents_dir":"/tmp/agents"}`))
		require.NoError(t, err)
		require.Equal(t, defaultVerificationRetry(), gotOmitted)

		_, err = loadVerificationRetry([]byte(`not-json`))
		require.Error(t, err)

		_, err = loadVerificationRetry(
			[]byte(`{"verification_retry":{"max_attempts":0,"initial_delay_seconds":5,"multiplier":2}}`),
		)
		require.Error(t, err)

		raw, err := json.Marshal(backendSettings{
			AgentsDir:    "/tmp/agents",
			StartupRetry: defaultStartupRetry(),
			VerificationRetry: verificationRetrySettings{
				MaxAttempts:         4,
				InitialDelaySeconds: 2.5,
				Multiplier:          2,
			},
		})
		require.NoError(t, err)
		gotCustom, err := loadVerificationRetry(raw)
		require.NoError(t, err)
		require.Equal(t, verificationRetrySettings{
			MaxAttempts:         4,
			InitialDelaySeconds: 2.5,
			Multiplier:          2,
		}, gotCustom)
	})

	t.Run("PlanTurnRetry applies backoff, prompt selection, and attempt bounds", func(t *testing.T) {
		t.Parallel()

		// Arrange a launchSession classified with a transient Verification Required failure.
		sess := &launchSession{
			ctx:                       acp.LaunchContext{},
			logPath:                   "",
			logCleanup:                nil,
			logOffset:                 0,
			rawTexts:                  []string{verificationRequiredNotice},
			keptTexts:                 nil,
			hasBlockFilter:            false,
			verificationRetry:         defaultVerificationRetry(),
			lastTransientVerification: false,
		}
		outcome := sess.ClassifyTurn(submission.TurnInput{
			StopReason:      submission.StopReasonEndTurn,
			RPCError:        nil,
			AccumulatedText: "",
		})
		require.Error(t, outcome.Failure)

		// Act and assert attempt 1 without progress resends original prompt after 5s.
		d1 := sess.PlanTurnRetry(submission.TurnRetryRequest{
			Outcome:     outcome,
			Attempt:     1,
			HasProgress: false,
			IsCommand:   false,
		})
		require.True(t, d1.Retry)
		require.Equal(t, 5*time.Second, d1.Delay)
		require.Empty(t, d1.Prompt)
		require.Equal(t, "retrying after transient Verification Required (attempt 1/2 in 5s)", d1.Diagnostic)

		// Act and assert attempt 2 with progress sends continuation prompt after 10s.
		d2 := sess.PlanTurnRetry(submission.TurnRetryRequest{
			Outcome:     outcome,
			Attempt:     2,
			HasProgress: true,
			IsCommand:   false,
		})
		require.True(t, d2.Retry)
		require.Equal(t, 10*time.Second, d2.Delay)
		require.Equal(t, continuePromptText, d2.Prompt)
		require.Equal(t, "retrying after transient Verification Required (attempt 2/2 in 10s)", d2.Diagnostic)

		// Act and assert command turns never switch to continuation prose even if progress was noted.
		dCmd := sess.PlanTurnRetry(submission.TurnRetryRequest{
			Outcome:     outcome,
			Attempt:     1,
			HasProgress: true,
			IsCommand:   true,
		})
		require.True(t, dCmd.Retry)
		require.Empty(t, dCmd.Prompt)

		// Act and assert attempt 3 exhausts MaxAttempts == 3, and MaxAttempts == 1 disables retrying.
		d3 := sess.PlanTurnRetry(submission.TurnRetryRequest{
			Outcome:     outcome,
			Attempt:     3,
			HasProgress: true,
			IsCommand:   false,
		})
		require.False(t, d3.Retry)

		sess.verificationRetry.MaxAttempts = 1
		require.False(t, sess.PlanTurnRetry(submission.TurnRetryRequest{
			Outcome:     outcome,
			Attempt:     1,
			HasProgress: false,
			IsCommand:   false,
		}).Retry)
	})

	t.Run("delay clamps overflow safely and refusal ignores prior attempt text", func(t *testing.T) {
		t.Parallel()

		// Arrange extreme multiplier to trigger duration overflow clamp.
		huge := verificationRetrySettings{
			MaxAttempts:         100,
			InitialDelaySeconds: 1e10,
			Multiplier:          1e10,
		}
		// Act and assert delay clamps to MaxInt64 instead of overflowing negative.
		require.Equal(t, time.Duration(math.MaxInt64), huge.delay(10))

		// Arrange a launchSession after Attempt 1 text where Attempt 2 resets its block filter and produces zero text.
		sess := &launchSession{
			ctx:                       acp.LaunchContext{},
			logPath:                   "",
			logCleanup:                nil,
			logOffset:                 0,
			rawTexts:                  nil,
			keptTexts:                 nil,
			hasBlockFilter:            false,
			verificationRetry:         defaultVerificationRetry(),
			lastTransientVerification: false,
		}
		filter1 := sess.NewBlockFilter()
		_, kept1 := filter1(execution.Text, "verification required example prose from attempt 1")
		require.True(t, kept1)

		// Act: reset filter for Attempt 2 (empty output) and classify a textless StopReasonRefusal.
		_ = sess.NewBlockFilter()
		out := sess.ClassifyTurn(submission.TurnInput{
			StopReason:      submission.StopReasonRefusal,
			RPCError:        nil,
			AccumulatedText: "verification required example prose from attempt 1",
		})

		// Assert Attempt 2 refusal uses the default refusal message and is not misclassified as transient verification.
		require.Error(t, out.Failure)
		require.Equal(t, "Antigravity ACP peer refused turn", out.Failure.Error())
		require.False(t, sess.lastTransientVerification)

		// Act: leave an unclosed Markdown fence in Attempt 1, reset filter for Attempt 2, and emit Verification Required.
		filterFence1 := sess.NewBlockFilter()
		_, keptFence := filterFence1(execution.Text, "```text\npartial code")
		require.True(t, keptFence)
		filterFence2 := sess.NewBlockFilter()
		_, keptNotice := filterFence2(execution.Text, verificationRequiredNotice)

		// Assert Attempt 2's fresh fence tracker filtered and classified the verification notice.
		require.False(t, keptNotice)
		outFence := sess.ClassifyTurn(submission.TurnInput{
			StopReason:      submission.StopReasonEndTurn,
			RPCError:        nil,
			AccumulatedText: "```text\npartial code",
		})
		require.Error(t, outFence.Failure)
		require.True(t, sess.lastTransientVerification)
	})
}
