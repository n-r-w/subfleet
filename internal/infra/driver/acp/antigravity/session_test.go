//go:build !integration

package antigravity

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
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

// TestStartupRetryBehavior verifies profile startup retries, error unwrapping, events, and session validation.
func TestStartupRetryBehavior(t *testing.T) {
	t.Parallel()

	encodeSettings := func(t *testing.T, retry startupRetrySettings) acp.LaunchSnapshot {
		t.Helper()
		raw, err := json.Marshal(backendSettings{
			AgentsDir:         "",
			StartupRetry:      retry,
			VerificationRetry: defaultVerificationRetry(),
		})
		require.NoError(t, err)
		return acp.LaunchSnapshot{
			Profile:         "",
			Executable:      "",
			ExtraArgs:       nil,
			Env:             nil,
			Model:           "",
			Thinking:        "",
			Mode:            "",
			Instructions:    "",
			ManagedAgent:    "",
			BackendSettings: raw,
			RoleSettings:    nil,
		}
	}

	t.Run("non-retryable error is not retried and not wrapped in backoff.ErrPermanent", func(t *testing.T) {
		t.Parallel()

		// Arrange an Antigravity profile whose attempt fails with a non-retryable transport error.
		p := &profile{logsDir: ""}
		snap := encodeSettings(t, startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		})
		sentinel := errors.New("rpc transport failed")
		calls := 0

		// Act: run RetryStartup.
		err := p.RetryStartup(t.Context(), snap, "s-perm", func(context.Context) error {
			calls++
			return sentinel
		}, nil)

		// Assert attempt ran once and returned sentinel directly without backoff.ErrPermanent.
		require.Equal(t, 1, calls)
		require.ErrorIs(t, err, sentinel)
		require.NotErrorIs(t, err, backoff.ErrPermanent)
	})

	t.Run("retryable startup error retries to cap, emits events, and unwraps cause", func(t *testing.T) {
		t.Parallel()

		// Arrange an Antigravity profile whose attempts always return RetryableStartupError.
		p := &profile{logsDir: ""}
		snap := encodeSettings(t, startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		})
		calls := 0
		var events []acp.StartupRetryEvent

		// Act: run RetryStartup until max attempts are exhausted.
		err := p.RetryStartup(t.Context(), snap, "s-exhaust", func(context.Context) error {
			calls++
			return &acp.RetryableStartupError{
				Cause:              errEmptyModelCatalog,
				DiscardedSessionID: "disc-1",
			}
		}, func(_ context.Context, ev acp.StartupRetryEvent) {
			events = append(events, ev)
		})

		// Assert all attempts ran, unwrapped errEmptyModelCatalog was returned, and wait/start events fired.
		require.ErrorIs(t, err, errEmptyModelCatalog)
		var retryable *acp.RetryableStartupError
		require.NotErrorAs(t, err, &retryable)
		require.Equal(t, 3, calls)
		require.Len(t, events, 4)
		require.Equal(t, 2, events[0].NextAttempt)
		require.Positive(t, events[0].Delay)
		require.Equal(t, 2, events[1].NextAttempt)
		require.Zero(t, events[1].Delay)
		require.Equal(t, 3, events[2].NextAttempt)
		require.Positive(t, events[2].Delay)
		require.Equal(t, 3, events[3].NextAttempt)
		require.Zero(t, events[3].Delay)
	})

	t.Run(
		"max attempts 1 runs once without sleeping and ValidateOpenedSession rejects empty catalog",
		func(t *testing.T) {
			t.Parallel()

			// Arrange a launchSession without a catalog timeout log and a profile with MaxAttempts == 1.
			p := &profile{logsDir: ""}
			snap := encodeSettings(t, startupRetrySettings{
				MaxAttempts:         1,
				InitialDelaySeconds: 10,
				Multiplier:          1,
				TimeoutSeconds:      30,
			})
			sess := &launchSession{
				ctx: acp.LaunchContext{
					Snapshot:  snap,
					SessionID: "",
					CWD:       "",
				},
				logPath:       "",
				logCleanup:    nil,
				logOffset:     0,
				openLogOffset: 0,
				rawTexts:      nil,
				keptTexts:     nil,
				blockFences: fenceTracker{
					char:   0,
					length: 0,
				},
				verificationRetry:         defaultVerificationRetry(),
				lastTransientVerification: false,
			}
			calls := 0
			start := time.Now()

			// Act: validate an empty-catalog session inside RetryStartup.
			err := p.RetryStartup(t.Context(), snap, "s-once", func(context.Context) error {
				calls++
				sess.BeforeOpenSession()
				return sess.ValidateOpenedSession(handshake.SessionResult{
					SessionID:        "s1",
					ConfigOptions:    nil,
					HasConfigOptions: true,
				})
			}, nil)

			// Assert single attempt rejected the empty catalog immediately without sleeping.
			require.Equal(t, 1, calls)
			require.ErrorIs(t, err, errEmptyModelCatalog)
			require.Less(t, time.Since(start), time.Second)
		},
	)

	t.Run("startup timeout preserves last retryable cause alongside deadline exceeded", func(t *testing.T) {
		t.Parallel()

		// Arrange a startup timeout shorter than the first retry backoff delay.
		p := &profile{logsDir: ""}
		snap := encodeSettings(t, startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 5,
			Multiplier:          1,
			TimeoutSeconds:      0.04,
		})
		calls := 0

		// Act: run RetryStartup where attempt 1 returns a retryable catalog error before entering backoff.
		err := p.RetryStartup(t.Context(), snap, "s-timeout", func(context.Context) error {
			calls++
			return &acp.RetryableStartupError{
				Cause:              errors.New(modelCatalogTimeoutErr),
				DiscardedSessionID: "s1",
			}
		}, nil)

		// Assert startupCtx canceled during backoff after attempt 1 and kept both DeadlineExceeded and the cause.
		require.Equal(t, 1, calls)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Contains(t, err.Error(), modelCatalogTimeoutErr)
	})

	t.Run("joined teardown failure halts retries and preserves both causes", func(t *testing.T) {
		t.Parallel()

		// Arrange a retryable catalog error joined with a process teardown failure.
		p := &profile{logsDir: ""}
		snap := encodeSettings(t, startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      5,
		})
		catalogErr := errors.New(modelCatalogTimeoutErr)
		cleanupErr := errors.New("kill process group: operation not permitted")
		calls := 0

		// Act: return the joined error from attempt 1 inside RetryStartup.
		err := p.RetryStartup(t.Context(), snap, "s-teardown", func(context.Context) error {
			calls++
			return errors.Join(&acp.RetryableStartupError{
				Cause:              catalogErr,
				DiscardedSessionID: "s1",
			}, cleanupErr)
		}, nil)

		// Assert RetryStartup stopped after attempt 1 and preserved both the catalog and cleanup errors.
		require.Equal(t, 1, calls)
		require.ErrorIs(t, err, catalogErr)
		require.ErrorIs(t, err, cleanupErr)
	})

	t.Run("second attempt RPC deadline preserves prior retryable catalog cause", func(t *testing.T) {
		t.Parallel()

		// Arrange attempt 1 returning a retryable catalog error and attempt 2 timing out inside an RPC wait.
		p := &profile{logsDir: ""}
		snap := encodeSettings(t, startupRetrySettings{
			MaxAttempts:         3,
			InitialDelaySeconds: 0.01,
			Multiplier:          1,
			TimeoutSeconds:      0.06,
		})
		calls := 0

		// Act: block attempt 2 until the startup retry context deadline expires.
		err := p.RetryStartup(t.Context(), snap, "s-second-timeout", func(attemptCtx context.Context) error {
			calls++
			if calls == 1 {
				return &acp.RetryableStartupError{
					Cause:              errors.New(modelCatalogTimeoutErr),
					DiscardedSessionID: "s1",
				}
			}
			<-attemptCtx.Done()
			return fmt.Errorf("ACP session/new timed out: %w", attemptCtx.Err())
		}, nil)

		// Assert both the prior catalog error and attempt 2's RPC timeout are preserved.
		require.Equal(t, 2, calls)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Contains(t, err.Error(), modelCatalogTimeoutErr)
		require.Contains(t, err.Error(), "ACP session/new timed out")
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
			ctx:           acp.LaunchContext{},
			logPath:       "",
			logCleanup:    nil,
			logOffset:     0,
			openLogOffset: 0,
			rawTexts:      nil,
			keptTexts:     nil,
			blockFences: fenceTracker{
				char:   0,
				length: 0,
			},
			verificationRetry:         defaultVerificationRetry(),
			lastTransientVerification: false,
		}
		_, kept := sess.NewBlockFilter()(execution.Text, verificationRequiredNotice)
		require.False(t, kept)
		outcome := sess.ClassifyTurn(submission.TurnInput{
			StopReason:      submission.StopReasonEndTurn,
			RPCError:        nil,
			AccumulatedText: "",
			OpenText:        "",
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
			ctx:           acp.LaunchContext{},
			logPath:       "",
			logCleanup:    nil,
			logOffset:     0,
			openLogOffset: 0,
			rawTexts:      nil,
			keptTexts:     nil,
			blockFences: fenceTracker{
				char:   0,
				length: 0,
			},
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
			OpenText:        "",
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
			OpenText:        "",
		})
		require.Error(t, outFence.Failure)
		require.True(t, sess.lastTransientVerification)
	})
}
