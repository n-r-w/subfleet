package inspection

import (
	"context"

	"github.com/samber/mo"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// Child settlement columns and the exact result join are common to task REST/SSE and session REST.
const (
	childSettlementColumns = `cs.id,cs.agent,cs.description,x.prompt_number,` + settlementOutcome + `,
 CASE WHEN cs.id IS NOT NULL AND x.kind IN ` + settlementKinds + ` THEN x.payload_json END,settlement_result.response`
	childSettlementResult = `LEFT JOIN turn_results settlement_result ON cs.id IS NOT NULL
 AND x.kind='` + string(execution.TurnFinished) + `' AND settlement_result.session_id=x.session_id
 AND settlement_result.prompt_number=x.prompt_number`
)

// childSettlementRow carries nullable storage facts from a left join.
type childSettlementRow struct {
	ID, Agent, Description mo.Option[string]            // Child metadata, absent on other activity.
	Prompt                 mo.Option[int64]             // Child's prompt number.
	Outcome                mo.Option[execution.Outcome] // Outcome from the canonical settlement classifier.
	Payload                []byte                       // Original event envelope.
	Response               mo.Option[string]            // Exact result when the event finalized a turn.
}

// decodeChildSettlement retains original diagnostics and the distinction between absent and empty output.
func decodeChildSettlement(row *childSettlementRow) (webmonitor.ChildSettlement, error) {
	facts, err := decodeHistoryFacts(row.Payload)
	if err != nil {
		return webmonitor.ChildSettlement{}, err
	}
	message := facts.Detail
	if failure, ok := facts.Failure.Get(); ok && failure.Message != "" {
		if detail := message.OrEmpty(); detail == "" || detail == failure.Message {
			message = mo.Some(failure.Message)
		} else {
			message = mo.Some(failure.Message + "\n" + detail)
		}
	}
	response := row.Response
	if response.IsNone() {
		response = facts.Response
	}
	return webmonitor.ChildSettlement{
		SessionID:    row.ID.OrEmpty(),
		Agent:        row.Agent.OrEmpty(),
		Description:  row.Description.OrEmpty(),
		PromptNumber: row.Prompt.OrEmpty(),
		Outcome:      row.Outcome.OrEmpty(),
		StoppedBy:    facts.StoppedBy,
		Response:     response,
		Error:        message,
	}, nil
}

// memoryChildSettlement retains the text and outcome shared by managed and delegated Find.
func memoryChildSettlement(result webmonitor.ChildSettlement) memory.ChildSettlement {
	return memory.ChildSettlement{
		Prompt:    result.PromptNumber,
		Outcome:   result.Outcome,
		StoppedBy: result.StoppedBy,
		Response:  result.Response,
		Error:     result.Error,
	}
}

// ReadChildSettlement hydrates a selected immutable terminal event inside the pinned snapshot.
func (s *readSnapshot) ReadChildSettlement(
	ctx context.Context,
	id string,
	seq int64,
) (webmonitor.ChildSettlement, error) {
	const statement = `SELECT ` + childSettlementColumns + ` FROM session_events x
 JOIN sessions cs ON cs.id=x.session_id ` + childSettlementResult + `
 WHERE x.session_id=? AND x.seq=? AND x.kind IN ` + settlementKinds
	var row childSettlementRow
	if err := s.tx.QueryRowContext(ctx, statement, id, seq).Scan(
		&row.ID, &row.Agent, &row.Description, &row.Prompt, &row.Outcome, &row.Payload, &row.Response,
	); err != nil {
		return webmonitor.ChildSettlement{}, err
	}
	return decodeChildSettlement(&row)
}
