package acp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/cenkalti/backoff/v7"

	"github.com/n-r-w/subfleet/internal/config"
	"github.com/n-r-w/subfleet/internal/driver/acp/handshake"
)

const (
	startupRetryMaxAttemptsKey  = "startup_retry_max_attempts"
	startupRetryInitialDelayKey = "startup_retry_initial_delay_seconds"
	startupRetryMultiplierKey   = "startup_retry_multiplier"
	startupRetryTimeoutKey      = "startup_retry_timeout_seconds"
)

// startupRetrySettings limits retries before the first prompt of a new ACP session.
type startupRetrySettings struct {
	MaxAttempts         int     `json:"max_attempts"`
	InitialDelaySeconds float64 `json:"initial_delay_seconds"`
	Multiplier          float64 `json:"multiplier"`
	TimeoutSeconds      float64 `json:"timeout_seconds"`
}

// defaultStartupRetry returns the default retry bounds for ACP profiles that support startup retries.
func defaultStartupRetry() startupRetrySettings {
	const (
		attempts            = 4
		initialDelaySeconds = 2
		multiplier          = 2
		timeoutSeconds      = 60
	)
	return startupRetrySettings{
		MaxAttempts:         attempts,
		InitialDelaySeconds: initialDelaySeconds,
		Multiplier:          multiplier,
		TimeoutSeconds:      timeoutSeconds,
	}
}

// validate checks that retry attempt count, backoff multiplier, and durations are valid.
func (s startupRetrySettings) validate() error {
	switch {
	case s.MaxAttempts < 1:
		return fmt.Errorf("%s must be at least 1", startupRetryMaxAttemptsKey)
	case !validPositiveDuration(s.InitialDelaySeconds):
		return fmt.Errorf("%s must be finite, positive, and within duration limits", startupRetryInitialDelayKey)
	case math.IsNaN(s.Multiplier) || math.IsInf(s.Multiplier, 0) || s.Multiplier < 1:
		return fmt.Errorf("%s must be finite and at least 1", startupRetryMultiplierKey)
	case !validPositiveDuration(s.TimeoutSeconds):
		return fmt.Errorf("%s must be finite, positive, and within duration limits", startupRetryTimeoutKey)
	default:
		return nil
	}
}

// seconds converts a configured seconds value to a time.Duration.
func seconds(value float64) time.Duration {
	return time.Duration(value * float64(time.Second))
}

// validPositiveDuration reports whether value is finite, fits in time.Duration, and produces a positive duration.
func validPositiveDuration(value float64) bool {
	const maxDuration = float64(math.MaxInt64) / float64(time.Second)
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value > 0 && value < maxDuration && seconds(value) > 0
}

// decodeStartupRetry consumes the ACP startup retry backend keys and validates their values.
func decodeStartupRetry(fields config.Fields) (startupRetrySettings, error) {
	opts := defaultStartupRetry()
	if err := errors.Join(
		fields.Read(startupRetryMaxAttemptsKey, &opts.MaxAttempts),
		fields.Read(startupRetryInitialDelayKey, &opts.InitialDelaySeconds),
		fields.Read(startupRetryMultiplierKey, &opts.Multiplier),
		fields.Read(startupRetryTimeoutKey, &opts.TimeoutSeconds),
	); err != nil {
		return startupRetrySettings{}, err
	}
	if err := opts.validate(); err != nil {
		return startupRetrySettings{}, err
	}
	return opts, nil
}

// loadStartupRetry reads and validates retry settings from the saved backend settings.
func loadStartupRetry(raw []byte) (startupRetrySettings, error) {
	if len(raw) == 0 {
		return startupRetrySettings{}, errors.New("missing ACP startup retry settings")
	}
	var settings backendSettings
	if err := json.Unmarshal(raw, &settings); err != nil {
		return startupRetrySettings{}, fmt.Errorf("decode ACP startup retry settings: %w", err)
	}
	if err := settings.StartupRetry.validate(); err != nil {
		return startupRetrySettings{}, fmt.Errorf("invalid ACP startup retry settings: %w", err)
	}
	return settings.StartupRetry, nil
}

// openSessionBeforePrompt retries only when the profile recognizes why the model option is missing.
func (p *protocol) openSessionBeforePrompt(
	ctx context.Context,
	retry startupRetrySettings,
	catalog ModelCatalogStartupProfile,
	open func() (handshake.SessionResult, error),
) (handshake.SessionResult, error) {
	delays := &backoff.ExponentialBackOff{
		InitialInterval:     seconds(retry.InitialDelaySeconds),
		RandomizationFactor: 0,
		Multiplier:          retry.Multiplier,
		MaxInterval:         seconds(retry.TimeoutSeconds),
	}
	diag, hasDiag := p.profile.(DiagnosticLogProfile)
	maxAttempts := uint(retry.MaxAttempts)
	result, err := backoff.Retry(ctx, func() (handshake.SessionResult, error) {
		var logOffset int64
		if hasDiag && p.logPath != "" {
			logOffset = diag.LogOffset(p.logPath)
		}
		result, openErr := open()
		if openErr != nil {
			return result, backoff.Permanent(openErr)
		}
		if !result.OffersModelSelection() {
			return result, catalog.ModelCatalogStartupError(p.logPath, logOffset)
		}
		return result, nil
	}, backoff.WithBackOff(delays), backoff.WithMaxTries(maxAttempts), backoff.WithMaxElapsedTime(0))
	if errors.Is(err, backoff.ErrPermanent) {
		return result, backoff.AsRetryError(err).LastErr
	}
	return result, err
}
