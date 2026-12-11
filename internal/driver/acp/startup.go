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

// startupRetrySettings limits retries before the first prompt of a new ACP session.
type startupRetrySettings struct {
	MaxAttempts         int     `json:"max_attempts"`
	InitialDelaySeconds int     `json:"initial_delay_seconds"`
	Multiplier          float64 `json:"multiplier"`
	TimeoutSeconds      int     `json:"timeout_seconds"`
}

// defaultStartupRetry is also used for launch snapshots saved before startup retry was configurable.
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

// decodeStartupRetry consumes the shared ACP backend keys and validates their values.
func decodeStartupRetry(fields config.Fields) (startupRetrySettings, error) {
	opts := defaultStartupRetry()
	const (
		attemptsKey   = "startup_retry_max_attempts"
		delayKey      = "startup_retry_initial_delay_seconds"
		multiplierKey = "startup_retry_multiplier"
		timeoutKey    = "startup_retry_timeout_seconds"
		maxSeconds    = math.MaxInt64 / int64(time.Second)
	)
	if err := errors.Join(
		fields.Read(attemptsKey, &opts.MaxAttempts),
		fields.Read(delayKey, &opts.InitialDelaySeconds),
		fields.Read(multiplierKey, &opts.Multiplier),
		fields.Read(timeoutKey, &opts.TimeoutSeconds),
	); err != nil {
		return startupRetrySettings{}, err
	}
	switch {
	case opts.MaxAttempts < 1:
		return startupRetrySettings{}, fmt.Errorf("%s must be at least 1", attemptsKey)
	case opts.InitialDelaySeconds <= 0 || int64(opts.InitialDelaySeconds) > maxSeconds:
		return startupRetrySettings{}, fmt.Errorf("%s must be positive and at most %d", delayKey, maxSeconds)
	case opts.Multiplier < 1 || math.IsNaN(opts.Multiplier) || math.IsInf(opts.Multiplier, 0):
		return startupRetrySettings{}, fmt.Errorf("%s must be finite and at least 1", multiplierKey)
	case opts.TimeoutSeconds <= 0 || int64(opts.TimeoutSeconds) > maxSeconds:
		return startupRetrySettings{}, fmt.Errorf("%s must be positive and at most %d", timeoutKey, maxSeconds)
	}
	return opts, nil
}

// loadStartupRetry reads retry settings from the saved backend settings.
func loadStartupRetry(raw []byte) (startupRetrySettings, error) {
	settings := backendSettings{StartupRetry: defaultStartupRetry(), ProfileSettings: nil}
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &settings); err != nil {
			return startupRetrySettings{}, fmt.Errorf("decode ACP startup retry settings: %w", err)
		}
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
		InitialInterval:     time.Duration(retry.InitialDelaySeconds) * time.Second,
		RandomizationFactor: 0,
		Multiplier:          retry.Multiplier,
		MaxInterval:         time.Duration(retry.TimeoutSeconds) * time.Second,
	}
	maxAttempts := uint(retry.MaxAttempts)
	result, err := backoff.Retry(ctx, func() (handshake.SessionResult, error) {
		result, openErr := open()
		if openErr != nil {
			return result, backoff.Permanent(openErr)
		}
		if !result.OffersModelSelection() {
			return result, catalog.ModelCatalogStartupError(p.logPath)
		}
		return result, nil
	}, backoff.WithBackOff(delays), backoff.WithMaxTries(maxAttempts), backoff.WithMaxElapsedTime(0))
	if errors.Is(err, backoff.ErrPermanent) {
		return result, backoff.AsRetryError(err).LastErr
	}
	return result, err
}
