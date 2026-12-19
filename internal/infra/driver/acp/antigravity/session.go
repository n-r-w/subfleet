package antigravity

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cenkalti/backoff/v7"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/handshake"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/submission"
	"github.com/n-r-w/subfleet/internal/infra/driver/acp/updates"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
)

const (
	continuePromptText       = "Continue from where you stopped."
	verificationRetryDiagFmt = "retrying after transient Verification Required (attempt %d/%d in %s)"
)

// launchSession owns per-launch Antigravity diagnostic log state, startup retry, and turn classification context.
type launchSession struct {
	ctx                       acp.LaunchContext
	logPath                   string
	logCleanup                func() error
	logOffset                 int64
	rawTexts                  []string
	keptTexts                 []string
	hasBlockFilter            bool
	verificationRetry         verificationRetrySettings
	lastTransientVerification bool
}

var (
	_ acp.Session        = (*launchSession)(nil)
	_ acp.ManagedSession = (*launchSession)(nil)
	_ acp.StreamFilter   = (*launchSession)(nil)
	_ acp.SessionOpener  = (*launchSession)(nil)
	_ acp.TurnRetrier    = (*launchSession)(nil)
)

// LaunchArgs builds the agy acp CLI arguments including its private diagnostic log file and optional --agent flag.
func (s *launchSession) LaunchArgs() ([]string, error) {
	selectedAgent := s.ctx.Snapshot.ManagedAgent
	if selectedAgent == "" {
		selectedAgent = decodeRoleSettings(s.ctx.Snapshot.RoleSettings).UseAgent
	}
	return buildLaunchArgs(s.ctx, selectedAgent, s.logPath)
}

// ManagedLaunchArgs uses the unattended ACP flags without a delegated agent.
func (s *launchSession) ManagedLaunchArgs() ([]string, error) {
	return buildLaunchArgs(s.ctx, "", s.logPath)
}

// OpenSession retries transient Antigravity model catalog timeouts when explicit model selection and retries apply.
func (s *launchSession) OpenSession(
	ctx context.Context,
	open func(context.Context) (handshake.SessionResult, error),
	apply func(context.Context, handshake.SessionResult) error,
) (res handshake.SessionResult, handled bool, err error) {
	if s.ctx.Snapshot.Model == "" {
		return handshake.SessionResult{}, false, nil
	}
	retry, err := loadStartupRetry(s.ctx.Snapshot.BackendSettings)
	if err != nil {
		return handshake.SessionResult{}, false, err
	}
	if retry.MaxAttempts <= 1 {
		return handshake.SessionResult{}, false, nil
	}
	startupCtx, cancelStartup := context.WithTimeout(ctx, seconds(retry.TimeoutSeconds))
	defer cancelStartup()
	res, err = s.openSessionBeforePrompt(startupCtx, retry, open)
	if err != nil {
		return handshake.SessionResult{}, true, err
	}
	if applyErr := apply(startupCtx, res); applyErr != nil {
		return handshake.SessionResult{}, true, applyErr
	}
	return res, true, nil
}

// openSessionBeforePrompt retries session/new only when Antigravity logs a transient model catalog timeout.
func (s *launchSession) openSessionBeforePrompt(
	ctx context.Context,
	retry startupRetrySettings,
	open func(context.Context) (handshake.SessionResult, error),
) (handshake.SessionResult, error) {
	delays := &backoff.ExponentialBackOff{
		InitialInterval:     seconds(retry.InitialDelaySeconds),
		RandomizationFactor: 0,
		Multiplier:          retry.Multiplier,
		MaxInterval:         seconds(retry.TimeoutSeconds),
	}
	maxAttempts := uint(retry.MaxAttempts)
	result, err := backoff.Retry(ctx, func() (handshake.SessionResult, error) {
		var logOffset int64
		if s.logPath != "" {
			logOffset = common.LogOffset(s.logPath)
		}
		result, openErr := open(ctx)
		if openErr != nil {
			return result, backoff.Permanent(openErr)
		}
		if !offersModelSelection(result.ConfigOptions) {
			return result, modelCatalogStartupError(s.logPath, logOffset)
		}
		return result, nil
	}, backoff.WithBackOff(delays), backoff.WithMaxTries(maxAttempts), backoff.WithMaxElapsedTime(0))
	if errors.Is(err, backoff.ErrPermanent) {
		return result, backoff.AsRetryError(err).LastErr
	}
	return result, err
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
	s.hasBlockFilter = true
	s.lastTransientVerification = false
	inner := newBlockFilter()
	return func(kind execution.OutputKind, text string) (string, bool) {
		if kind == execution.Text {
			s.rawTexts = append(s.rawTexts, text)
		}
		filtered, keep := inner(kind, text)
		if kind == execution.Text && keep {
			s.keptTexts = append(s.keptTexts, filtered)
		}
		return filtered, keep
	}
}

// ClassifyTurn classifies an Antigravity turn using captured raw assistant text and the private diagnostic log tail.
func (s *launchSession) ClassifyTurn(in submission.TurnInput) submission.TurnOutcome {
	rawText := strings.Join(s.rawTexts, "\n")
	attemptText := strings.Join(s.keptTexts, "\n")
	if !s.hasBlockFilter {
		if rawText == "" {
			rawText = in.AccumulatedText
		}
		attemptText = in.AccumulatedText
	}
	result := classifyTurn(in, rawText, attemptText, s.logPath, s.logOffset)
	s.lastTransientVerification = result.transientVerification
	return result.outcome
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
