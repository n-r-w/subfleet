// Package viewrow decodes the session and current result shared by recovery and inspection.
package viewrow

import (
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
)

const (
	// PromptAttempt follows the current prompt, not a later admission for the next number.
	// Refused attempts can reuse a number; only the last one can own that prompt.
	PromptAttempt = `(SELECT max(p.attempt_id) FROM execution_attempts p
 WHERE p.session_id=s.id AND p.prompt_number=s.prompt_number)`
	// Columns projects the session summary and current turn result.
	Columns = `s.id,s.local_session_id,s.agent,s.description,s.status,s.execution_revision,
 s.attempt_id,coalesce(a.phase,''),s.last_event_seq,s.runtime_json IS NOT NULL,
 s.outcome,r.response,coalesce(r.failure_json,s.last_failure_json),r.stopped_by,a.stopped_by,
 pa.attempt_id,pa.delivered_at_ms IS NOT NULL,a.delivered_at_ms IS NOT NULL,
 s.context_used_tokens,s.context_limit_tokens,
 s.usage_total_tokens,s.usage_input_tokens,s.usage_output_tokens,s.usage_cached_input_tokens,
 s.usage_cost_amount,s.usage_cost_currency`
	// CurrentAttempt joins the most recent admission without loading result data.
	CurrentAttempt = ` FROM sessions s
 LEFT JOIN execution_attempts a ON a.session_id=s.id AND a.attempt_id=s.attempt_id `
	// CurrentResult joins the result for the current prompt, if any.
	CurrentResult = CurrentAttempt + `
 LEFT JOIN turn_results r ON r.session_id=s.id AND r.prompt_number=s.prompt_number
 LEFT JOIN execution_attempts pa ON pa.session_id=s.id
    AND (s.turn_started_at_ms IS NOT NULL OR s.outcome IS NOT NULL)
    AND pa.attempt_id=` + PromptAttempt + ` `
)

// Failure is the stable JSON form of failure facts.
type Failure struct {
	// Code is the machine-readable failure classification.
	Code string `json:"code"`
	// Message is the human-readable failure text.
	Message string `json:"message"`
	// Uncertain reports whether the failure leaves execution state ambiguous.
	Uncertain bool `json:"uncertain"`
	// MayHaveEffects reports whether the failed operation might have produced side effects.
	MayHaveEffects bool `json:"may_have_effects,omitempty"`
}

// NewFailure captures the original diagnostic at the serialization boundary.
func NewFailure(failure execution.FailureError) Failure {
	return Failure{
		Code:           failure.Code,
		Message:        failure.Error(),
		Uncertain:      failure.Uncertain,
		MayHaveEffects: failure.MayHaveEffects,
	}
}

// Scanner reads columns from the current row of a single- or multi-row query.
type Scanner interface {
	Scan(dest ...any) error
}

// Scan decodes the common session view and any fields that the same query includes.
func Scan(rows Scanner, extra ...any) (delegation.View, error) {
	var view delegation.View
	var outcome, response, failure sql.NullString
	var contextUsed, contextLimit mo.Option[int64]
	var usageCols sessionUsageColumns
	const viewColumnCount = 26
	columns := make([]any, 0, viewColumnCount+len(extra))
	columns = append(columns,
		&view.ID, &view.LocalID, &view.Agent, &view.Description, &view.Status,
		&view.Version.Revision, &view.Version.AttemptID, &view.Attempt, &view.LastSeq, &view.HasRuntime,
		&outcome, &response, &failure, &view.StoppedBy, &view.CandidateStop, &view.ResultAttempt,
		&view.Delivered, &view.CandidateDelivered, &contextUsed, &contextLimit,
		&usageCols.totalTokens, &usageCols.inputTokens, &usageCols.outputTokens,
		&usageCols.cachedInputTokens, &usageCols.costAmount, &usageCols.costCurrency,
	)
	if err := rows.Scan(append(columns, extra...)...); err != nil {
		return delegation.View{}, err
	}
	view.Outcome = mo.TupleToOption(execution.Outcome(outcome.String), outcome.Valid)
	view.Response = mo.TupleToOption(response.String, response.Valid)
	u := execution.ContextUsage{
		UsedTokens:  contextUsed,
		LimitTokens: contextLimit.OrEmpty(),
	}
	view.ContextUsage = mo.TupleToOption(u, contextLimit.IsSome() && u.Valid())
	view.SessionUsage = usageCols.sessionUsage()
	if failure.Valid {
		var record Failure
		if err := json.Unmarshal([]byte(failure.String), &record); err != nil {
			return delegation.View{}, fmt.Errorf("decode session %s failure: %w", view.ID, err)
		}
		view.Failure = mo.Some(execution.FailureError{
			Code:           record.Code,
			Cause:          errors.New(record.Message),
			Uncertain:      record.Uncertain,
			MayHaveEffects: record.MayHaveEffects,
		})
	}
	return view, nil
}
