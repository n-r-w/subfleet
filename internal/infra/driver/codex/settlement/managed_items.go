package settlement

import (
	"context"
	"encoding/json/v2"

	"github.com/samber/mo"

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
	var delta bool
	switch frame.Method {
	case framing.AgentDelta:
		var part struct {
			ID   string `json:"itemId"`
			Text string `json:"delta"`
		}
		if json.Unmarshal(frame.Params, &part) == nil && part.ID != "" && part.Text != "" &&
			!t.items[part.ID].completed {
			id, p.Kind, p.Text, delta = part.ID, execution.Text, part.Text, true
		}
	case framing.ReasoningSummaryDelta, framing.ReasoningTextDelta:
		id, p, delta = t.reasoningDelta(frame)
	case framing.ItemStarted, framing.ItemCompleted:
		var item nativeItem
		if json.Unmarshal(n.Item, &item) == nil && item.ID != "" {
			id = item.ID
			start := frame.Method == framing.ItemStarted
			completed := t.items[id].completed
			p, _ = t.recordItem(item, start)
			if !start && !completed && item.isAssistantProse() {
				final := mo.TupleToOption(p, p.Text != "")
				return emit(ctx, executionuc.NewBlockClosedEvent(epoch, t.attempt, id, final))
			}
		}
	case framing.TurnDiagnostic:
		p = diagnostic(n)
	}
	if p.Kind == "" {
		return nil
	}
	event := executionuc.NewOutputEvent(epoch, p).ForAttempt(t.attempt)
	event.ItemID, event.Delta = id, delta
	return emit(ctx, event)
}

// reasoningDelta decodes a Codex reasoning delta and separates distinct summary or content sections with a newline.
func (t *ObservedTurn) reasoningDelta(frame framing.Envelope) (string, execution.Progress, bool) {
	var part struct {
		ID           string `json:"itemId"`
		Text         string `json:"delta"`
		SummaryIndex int64  `json:"summaryIndex"`
		ContentIndex int64  `json:"contentIndex"`
	}
	if json.Unmarshal(frame.Params, &part) != nil || part.ID == "" || part.Text == "" ||
		t.items[part.ID].completed {
		return "", execution.Progress{}, false
	}
	idx := part.SummaryIndex
	if frame.Method == framing.ReasoningTextDelta {
		idx = part.ContentIndex
	}
	cursor := reasoningCursor{
		method: frame.Method,
		index:  idx,
	}
	text := part.Text
	if prev, ok := t.reasoning[part.ID]; ok && prev != cursor {
		text = "\n" + text
	}
	if t.reasoning == nil {
		t.reasoning = make(map[string]reasoningCursor)
	}
	t.reasoning[part.ID] = cursor
	return part.ID, execution.Progress{
		NestedTools: nil,
		Background:  false,
		ToolServer:  "",
		ToolOutput:  "",
		Kind:        execution.Thinking,
		Text:        text,
		Tool:        "",
		ToolID:      "",
		Subject:     "",
		Args:        nil,
		Failed:      false,
	}, true
}

// managedAnswer returns only the final answer item because managed history already holds prior items.
func (a answerText) managedAnswer() (id, text string) {
	if a.final != "" {
		return a.finalID, a.final
	}
	return a.unphasedID, a.unphased
}
