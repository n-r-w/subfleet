package antigravity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v7"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

// Continuation prompt, diagnostic format, and structured startup retry log messages.
const (
	continuePromptText       = "Continue from where you stopped."
	verificationRetryDiagFmt = "retrying after transient Verification Required (attempt %d/%d in %s)"
	startupRetryLogMsg       = "retrying Antigravity ACP startup in fresh process"
	startupRecoveredLogMsg   = "Antigravity ACP startup recovered after retries"
)

// launchSession owns per-launch Antigravity diagnostic log state, session validation, and turn classification.
type launchSession struct {
	// ctx carries the launch snapshot and session identifiers.
	ctx acp.LaunchContext
	// logPath points to the private diagnostic log file for this launch.
	logPath string
	// logCleanup removes the private diagnostic log file when the session closes.
	logCleanup func() error
	// logOffset records the diagnostic log byte offset at the start of the current turn.
	logOffset int64
	// openLogOffset records the diagnostic log byte offset immediately before session open/resume.
	openLogOffset int64
	// rawTexts accumulates unfiltered assistant text chunks for the current attempt.
	rawTexts []string
	// keptTexts accumulates assistant text chunks retained by the block filter.
	keptTexts []string
	// blockFences tracks Markdown fenced code block state across completed filtered blocks.
	blockFences fenceTracker
	// verificationRetry holds validated in-turn verification retry bounds.
	verificationRetry verificationRetrySettings
	// lastTransientVerification records whether the last turn failed with a retryable verification error.
	lastTransientVerification bool
}

// Optional and required ACP session contracts implemented by Antigravity.
var (
	_ acp.CompactionSession = (*launchSession)(nil)
	_ acp.Session           = (*launchSession)(nil)
	_ acp.ManagedSession    = (*launchSession)(nil)
	_ acp.StreamFilter      = (*launchSession)(nil)
	_ acp.SessionValidator  = (*launchSession)(nil)
	_ acp.TurnRetrier       = (*launchSession)(nil)
)

// LaunchArgs builds the agy acp CLI arguments including its private diagnostic log file and optional --agent flag.
func (s *launchSession) LaunchArgs() ([]string, error) {
	selectedAgent := s.ctx.Snapshot.ManagedAgent
	if selectedAgent == "" {
		selectedAgent = decodeRoleSettings(s.ctx.Snapshot.RoleSettings).UseAgent
	}
	return buildLaunchArgs(s.ctx, selectedAgent, s.logPath)
}

// ManagedLaunchArgs uses the unattended ACP flags and any materialized managed agent definition.
func (s *launchSession) ManagedLaunchArgs() ([]string, error) {
	return buildLaunchArgs(s.ctx, s.ctx.Snapshot.ManagedAgent, s.logPath)
}

// RetryStartup bounds and retries retryable Antigravity startup attempts across fresh subprocesses.
func (*profile) RetryStartup(
	ctx context.Context,
	snapshot acp.LaunchSnapshot,
	sessionID string,
	attempt func(context.Context) error,
	onEvent func(context.Context, acp.StartupRetryEvent),
) error {
	retry, err := loadStartupRetry(snapshot.BackendSettings)
	if err != nil {
		return err
	}
	startupCtx, cancelStartup := context.WithTimeout(ctx, seconds(retry.TimeoutSeconds))
	defer cancelStartup()
	delays := &backoff.ExponentialBackOff{
		InitialInterval:     seconds(retry.InitialDelaySeconds),
		RandomizationFactor: 0,
		Multiplier:          retry.Multiplier,
		MaxInterval:         max(seconds(retry.TimeoutSeconds), seconds(retry.InitialDelaySeconds)),
	}
	maxAttempts := uint(max(retry.MaxAttempts, 1))
	startedAt := time.Now()
	attempts := 0
	var lastRetry *acp.StartupRetryEvent
	_, err = backoff.Retry(
		startupCtx,
		func() (struct{}, error) {
			attempts++
			if lastRetry != nil && onEvent != nil {
				onEvent(startupCtx, *lastRetry)
			}
			attemptErr := attempt(startupCtx)
			if attemptErr == nil {
				return struct{}{}, nil
			}
			// Retry only a bare RetryableStartupError; joined sibling errors (such as teardown failures) stay terminal.
			if _, joined := attemptErr.(interface{ Unwrap() []error }); !joined {
				if retryable, ok := errors.AsType[*acp.RetryableStartupError](attemptErr); ok {
					lastRetry = &acp.StartupRetryEvent{
						Attempt:            attempts,
						NextAttempt:        attempts + 1,
						MaxAttempts:        retry.MaxAttempts,
						Delay:              0,
						Cause:              retryable.Cause,
						DiscardedSessionID: retryable.DiscardedSessionID,
					}
					return struct{}{}, retryable
				}
			}
			return struct{}{}, backoff.Permanent(attemptErr)
		},
		backoff.WithBackOff(delays),
		backoff.WithMaxTries(maxAttempts),
		backoff.WithMaxElapsedTime(0),
		backoff.WithNotify(func(_ error, nextDelay time.Duration) {
			if lastRetry != nil {
				notifyStartupRetry(startupCtx, sessionID, *lastRetry, nextDelay, onEvent)
			}
		}),
	)
	if err == nil {
		if attempts > 1 {
			slog.InfoContext(
				ctx,
				startupRecoveredLogMsg,
				"session_id", sessionID,
				"attempts", attempts,
				"duration", time.Since(startedAt),
			)
		}
		return nil
	}
	return finalizeStartupRetryError(ctx, err, lastRetry)
}

// notifyStartupRetry logs a scheduled fresh-process retry and publishes its backoff wait status.
func notifyStartupRetry(
	ctx context.Context,
	sessionID string,
	ev acp.StartupRetryEvent,
	nextDelay time.Duration,
	onEvent func(context.Context, acp.StartupRetryEvent),
) {
	ev.Delay = nextDelay
	slog.WarnContext(
		ctx,
		startupRetryLogMsg,
		"session_id", sessionID,
		"attempt", ev.Attempt,
		"next_attempt", ev.NextAttempt,
		"max_attempts", ev.MaxAttempts,
		"next_delay", ev.Delay,
		"discarded_backend_session_id", ev.DiscardedSessionID,
		"error", ev.Cause,
	)
	if onEvent != nil {
		onEvent(ctx, ev)
	}
}

// finalizeStartupRetryError unwraps backoff wrappers while preserving catalog causes across timeouts.
func finalizeStartupRetryError(ctx context.Context, err error, lastRetry *acp.StartupRetryEvent) error {
	if errors.Is(err, backoff.ErrPermanent) {
		cause := backoff.AsRetryError(err).LastErr
		if errors.Is(cause, context.DeadlineExceeded) && !errors.Is(ctx.Err(), context.Canceled) &&
			lastRetry != nil && lastRetry.Cause != nil {
			return fmt.Errorf("%w: %w", lastRetry.Cause, cause)
		}
		return cause
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		if lastRetry != nil && lastRetry.Cause != nil {
			return fmt.Errorf("%w: %w", lastRetry.Cause, context.DeadlineExceeded)
		}
		return context.DeadlineExceeded
	}
	if retryable, ok := errors.AsType[*acp.RetryableStartupError](err); ok {
		return retryable.Cause
	}
	return err
}

// BeforeOpenSession snapshots the diagnostic log byte offset immediately before opening a session.
func (s *launchSession) BeforeOpenSession() {
	if s.logPath != "" {
		s.openLogOffset = common.LogOffset(s.logPath)
	}
}

// ValidateOpenedSession rejects sessions that did not advertise any selectable models.
func (s *launchSession) ValidateOpenedSession(res handshake.SessionResult) error {
	if offersModelSelection(res.ConfigOptions) {
		return nil
	}
	cause := modelCatalogStartupError(s.logPath, s.openLogOffset)
	if cause == nil {
		cause = errEmptyModelCatalog
	}
	return &acp.RetryableStartupError{
		Cause:              cause,
		DiscardedSessionID: res.SessionID,
	}
}

// BeforeTurn snapshots the private diagnostic log byte offset before dispatching a prompt.
func (s *launchSession) BeforeTurn() {
	s.lastTransientVerification = false
	if s.logPath != "" {
		s.logOffset = common.LogOffset(s.logPath)
	}
}

// StreamPrefix keeps potential warning lines provisional until the full block is classified.
func (*launchSession) StreamPrefix(text string) int {
	if prefix, _, found := strings.Cut(text, noticeWarningPrefix); found {
		text = strings.TrimRight(prefix, " \t\r\n")
	}
	if strings.TrimSpace(text) == "" {
		return 0
	}
	return len(text)
}

// NewBlockFilter constructs a turn-scoped filter that suppresses Antigravity notices while retaining raw text locally.
func (s *launchSession) NewBlockFilter() updates.BlockFilter {
	s.rawTexts = nil
	s.keptTexts = nil
	s.blockFences = fenceTracker{
		char:   0,
		length: 0,
	}
	s.lastTransientVerification = false
	return func(kind execution.OutputKind, text string) (string, bool) {
		if kind != execution.Text {
			return text, true
		}
		s.rawTexts = append(s.rawTexts, text)
		filtered, keep := filterTextBlock(&s.blockFences, text)
		if keep {
			s.keptTexts = append(s.keptTexts, filtered)
		}
		return filtered, keep
	}
}

// ClassifyTurn classifies an Antigravity turn using captured raw assistant text, any unfinished open prose,
// and the private diagnostic log tail without mutating filter state.
func (s *launchSession) ClassifyTurn(in submission.TurnInput) submission.TurnOutcome {
	rawText := appendTextBlock(strings.Join(s.rawTexts, "\n"), in.OpenText)
	attemptText := strings.Join(s.keptTexts, "\n")
	if in.OpenText != "" {
		// Copy fence state by value so peeking open text never alters the active block filter.
		fences := s.blockFences
		if keptOpen, keep := filterTextBlock(&fences, in.OpenText); keep {
			attemptText = appendTextBlock(attemptText, keptOpen)
		}
	}
	result := classifyTurn(in, rawText, attemptText, s.logPath, s.logOffset)
	s.lastTransientVerification = result.transientVerification
	return result.outcome
}

// appendTextBlock joins two assistant text segments with a newline when both are non-empty.
func appendTextBlock(existing, extra string) string {
	if extra == "" {
		return existing
	}
	if existing == "" {
		return extra
	}
	return existing + "\n" + extra
}

// ClassifyCompaction classifies a native compaction response.
func (s *launchSession) ClassifyCompaction(in submission.TurnInput) submission.TurnOutcome {
	out := s.ClassifyTurn(in)
	// Antigravity replies with text on an otherwise successful end_turn to reject compaction.
	text := strings.TrimSpace(in.AccumulatedText)
	if out.Failure == nil && in.StopReason == submission.StopReasonEndTurn && text != "" {
		out.Failure = errors.New(text)
	}
	return out
}

// PlanTurnRetry schedules an in-turn retry when the previous attempt failed with transient Verification Required.
func (s *launchSession) PlanTurnRetry(req submission.TurnRetryRequest) submission.TurnRetryDecision {
	if !s.lastTransientVerification ||
		req.Outcome.Failure == nil ||
		req.Outcome.Stopped ||
		req.Outcome.NonResumable ||
		req.Attempt < 1 ||
		req.Attempt >= s.verificationRetry.MaxAttempts {
		return submission.TurnRetryDecision{}
	}
	delay := s.verificationRetry.delay(req.Attempt)
	maxRetries := s.verificationRetry.MaxAttempts - 1
	prompt := ""
	if req.HasProgress && !req.IsCommand {
		prompt = continuePromptText
	}
	return submission.TurnRetryDecision{
		Retry:      true,
		Delay:      delay,
		Prompt:     prompt,
		Diagnostic: fmt.Sprintf(verificationRetryDiagFmt, req.Attempt, maxRetries, delay),
	}
}

// Close removes the per-launch private diagnostic log file.
func (s *launchSession) Close() error {
	if s.logCleanup == nil {
		return nil
	}
	return s.logCleanup()
}

// offersModelSelection reports whether session/new advertised an option for selecting a model.
func offersModelSelection(options []handshake.ConfigOption) bool {
	for _, opt := range options {
		if (opt.Category == handshake.CategoryModel && opt.ID != "") || opt.ID == handshake.CategoryModel {
			return true
		}
	}
	return false
}
