package settlement

import (
	"context"
	"encoding/json/v2"

	"github.com/n-r-w/subfleet/internal/domain/execution"
	"github.com/n-r-w/subfleet/internal/infra/driver/codex/framing"
	executionuc "github.com/n-r-w/subfleet/internal/usecase/execution"
)

// Attempt identifies the ordinary attempt bound to the current native turn.
func (t *ObservedTurn) Attempt() int64 { return t.attempt }

// StartManagedTurn attributes every observation to the acknowledged ordinary input.
func (t *ObservedTurn) StartManagedTurn(id string, attempt int64) {
	t.StartTurn(id)
	t.attempt = attempt
}

// managedProgress emits streaming deltas, items, and diagnostics attributed to the active attempt.
func (t *ObservedTurn) managedProgress(
	ctx context.Context,
	epoch uint64,
	frame framing.Envelope,
	n framing.Notification,
	emit func(context.Context, executionuc.DriverEvent) error,
) error {
	var p execution.Progress
	var id string
	switch frame.Method {
	case framing.AgentDelta:
		var part struct {
			ID   string `json:"itemId"`
			Text string `json:"delta"`
		}
		if json.Unmarshal(frame.Params, &part) == nil && part.ID != "" && part.Text != "" &&
			!t.items[part.ID].completed {
			id, p.Kind, p.Text = part.ID, execution.Text, part.Text
		}
	case framing.ItemStarted, framing.ItemCompleted:
		var item nativeItem
		if json.Unmarshal(n.Item, &item) == nil && item.ID != "" {
			id = item.ID
			p, _ = t.recordItem(item, frame.Method == framing.ItemStarted)
		}
	case framing.TurnDiagnostic:
		p = diagnostic(n)
	}
	if p.Kind == "" {
		return nil
	}
	event := executionuc.NewOutputEvent(epoch, p).ForAttempt(t.attempt)
	event.ItemID, event.Delta = id, frame.Method == framing.AgentDelta
	return emit(ctx, event)
}

// managedAnswer returns only the final answer item because managed history already holds prior items.
func (a answerText) managedAnswer() (id, text string) {
	if a.final != "" {
		return a.finalID, a.final
	}
	return a.unphasedID, a.unphased
}
