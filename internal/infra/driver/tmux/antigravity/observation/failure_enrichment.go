package observation

import (
	"context"
	"errors"
	"strings"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/common"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux"
	"github.com/n-r-w/subfleet/internal/infra/driver/tmux/antigravity/status"
)

// Diagnostic markers and notices appended for verification and poisoned-session failures.
const (
	validationRequiredMarker = "VALIDATION_REQUIRED"
	validationRequiredNotice = "Account verification required (VALIDATION_REQUIRED)."
	verificationURLPrefix    = "Verification URL: "
	poisonedSessionNotice    = "This session is poisoned and cannot be resumed; start a new session."

	poisonedThinkingSignature = "INVALID_THINKING_SIGNATURE"
	poisonedPlaceholderModel  = "MODEL_PLACEHOLDER_"
	poisonedCorruptedThought  = "corrupted thought signature"
	poisonedFailedRebuild     = "failed to rebuild agent"
)

// finalizeFailure enriches a failed settlement from conversation SQLite and turn-scoped launch logs.
func (o *Observer) finalizeFailure(
	ctx context.Context,
	res *tmux.Result,
	preloaded mo.Option[status.TerminalError],
) error {
	primary := res.Failure.Error()
	dbErr, hasDB := preloaded.Get()
	if !hasDB {
		var err error
		dbErr, hasDB, err = o.loadErrorEnrichment(ctx)
		if err != nil {
			return err
		}
	}

	sources := []string{primary}
	var validationURL string
	if hasDB {
		primary = mergePrimaryError(primary, o.checkpoint.Error == "", dbErr.Message)
		sources = append(sources, dbErr.Message, dbErr.Details, dbErr.RPCErrorDetails)
		validationURL = dbErr.ValidationURL
	}
	if validationURL == "" {
		validationURL = status.ExtractValidationURL(sources...)
	}

	var logTail string
	if o.logPath != "" && (!matchesPoisoned(sources...) || validationURL == "") {
		logTail = common.ReadLogTail(o.logPath, o.checkpoint.LogOffset, 0)
		if logTail != "" {
			sources = append(sources, logTail)
			if validationURL == "" {
				validationURL = status.ExtractValidationURL(logTail)
			}
		}
	}

	enriched, nonResumable := formatFailureDiagnostic(primary, sources, validationURL, logTail)
	res.Failure = errors.New(enriched)
	res.NonResumable = nonResumable
	res.Progress = append(res.Progress, execution.Progress{
		NestedTools: nil,
		Background:  false,
		ToolServer:  "",
		ToolOutput:  "",
		Kind:        execution.Diagnostic,
		Text:        enriched,
		Tool:        "",
		ToolID:      "",
		Subject:     "",
		Args:        nil,
		Failed:      false,
	})
	return nil
}

// loadErrorEnrichment fetches CortexErrorDetails for a JSONL error step or a killed turn without JSONL error.
func (o *Observer) loadErrorEnrichment(ctx context.Context) (status.TerminalError, bool, error) {
	if o.checkpoint.ID == "" {
		return status.TerminalError{}, false, nil
	}
	if o.checkpoint.ErrorStep != nil {
		return status.ReadErrorStep(ctx, o.dataDir, o.checkpoint.ID, *o.checkpoint.ErrorStep)
	}
	if o.checkpoint.Killed && o.checkpoint.LastStep != nil {
		return status.ReadTerminalError(ctx, o.dataDir, o.checkpoint.ID, *o.checkpoint.LastStep)
	}
	return status.TerminalError{}, false, nil
}

// mergePrimaryError keeps the original error text verbatim while adding richer database error text.
func mergePrimaryError(primary string, noTranscriptError bool, dbMessage string) string {
	if strings.TrimSpace(dbMessage) == "" {
		return primary
	}
	if noTranscriptError || strings.Contains(dbMessage, primary) {
		return dbMessage
	}
	if strings.Contains(primary, dbMessage) {
		return primary
	}
	return primary + "\n" + dbMessage
}

// formatFailureDiagnostic classifies poisoned and verification failures and appends actionable operator details.
func formatFailureDiagnostic(
	primary string,
	sources []string,
	validationURL string,
	logTail string,
) (message string, nonResumable bool) {
	msg := primary
	poisoned := matchesPoisoned(sources...)
	if poisoned && logTail != "" && !matchesPoisoned(msg) {
		if line := firstPoisonedLine(logTail); line != "" && !strings.Contains(msg, line) {
			msg += "\n" + line
		}
	}
	validationRequired := validationURL != "" || matchesValidationRequired(sources...)
	if validationRequired && !strings.Contains(msg, validationRequiredMarker) {
		msg += "\n" + validationRequiredNotice
	}
	if validationURL != "" && !strings.Contains(msg, validationURL) {
		msg += "\n" + verificationURLPrefix + validationURL
	}
	if poisoned {
		msg += "\n" + poisonedSessionNotice
	}
	return msg, poisoned
}

// matchesPoisoned reports whether any inspected error source matches a poisoned-session pattern.
func matchesPoisoned(texts ...string) bool {
	for _, text := range texts {
		if text == "" {
			continue
		}
		if strings.Contains(text, poisonedThinkingSignature) || strings.Contains(text, poisonedPlaceholderModel) {
			return true
		}
		lower := strings.ToLower(text)
		if strings.Contains(lower, poisonedCorruptedThought) || strings.Contains(lower, poisonedFailedRebuild) {
			return true
		}
	}
	return false
}

// firstPoisonedLine returns the first non-empty line from logTail matching a poisoned-session pattern.
func firstPoisonedLine(logTail string) string {
	for line := range strings.SplitSeq(logTail, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && matchesPoisoned(trimmed) {
			return trimmed
		}
	}
	return ""
}

// matchesValidationRequired reports whether any inspected source contains VALIDATION_REQUIRED.
func matchesValidationRequired(texts ...string) bool {
	for _, text := range texts {
		if strings.Contains(text, validationRequiredMarker) {
			return true
		}
	}
	return false
}
