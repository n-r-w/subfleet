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

// Continuation prompt and diagnostic format for transient verification retries.
const (
	continuePromptText       = "Continue from where you stopped."
	verificationRetryDiagFmt = "retrying after transient Verification Required (attempt %d/%d in %s)"
)

// launchSession owns per-launch Antigravity diagnostic log state, startup retry, and turn classification context.
type launchSession struct {
	// ctx carries the launch snapshot and session identifiers.
	ctx acp.LaunchContext
	// logPath points to the private diagnostic log file for this launch.
	logPath string
	// logCleanup removes the private diagnostic log file when the session closes.
	logCleanup func() error
	// logOffset records the diagnostic log byte offset at the start of the current turn.
	logOffset int64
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
	_ acp.SessionOpener     = (*launchSession)(nil)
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

// ManagedLaunchArgs uses the unattended ACP flags without a delegated agent.
func (s *launchSession) ManagedLaunchArgs() ([]string, error) {
	return buildLaunchArgs(s.ctx, "", s.logPath)
}

// OpenSession retries when Antigravity returns an empty model catalog before sending any prompt.
func (s *launchSession) OpenSession(
	ctx context.Context,
	open func(context.Context) (handshake.SessionResult, error),
	apply func(context.Context, handshake.SessionResult) error,
) (res handshake.SessionResult, handled bool, err error) {
	retry, err := loadStartupRetry(s.ctx.Snapshot.BackendSettings)
	if err != nil {
		return handshake.SessionResult{}, false, err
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

// openSessionBeforePrompt retries session open/resume when Antigravity advertises no selectable models.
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
	maxAttempts := uint(max(retry.MaxAttempts, 1))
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
			if catalogErr := modelCatalogStartupError(s.logPath, logOffset); catalogErr != nil {
				return result, catalogErr
			}
			return result, errEmptyModelCatalog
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
