package inspection

import (
	"cmp"
	"context"
	"database/sql"
	"slices"

	"github.com/n-r-w/subfleet/internal/domain/delegation"
	"github.com/n-r-w/subfleet/internal/domain/execution"
	policy "github.com/n-r-w/subfleet/internal/domain/memory"
	"github.com/n-r-w/subfleet/internal/pkg/projection/transcript"
	"github.com/n-r-w/subfleet/internal/usecase/memory"
	"github.com/n-r-w/subfleet/internal/usecase/webmonitor"
)

// ReadDelegatedConversation loads affected native history and independent timeline points.
func (s *Service) ReadDelegatedConversation(
	ctx context.Context,
	read memory.ConversationRead,
) (memory.DelegatedConversation, error) {
	var out memory.DelegatedConversation
	err := s.withReadSnapshot(ctx, func(snapshot *readSnapshot) error {
		identity, err := snapshot.memoryIdentity(ctx, read.Key)
		if err != nil {
			return err
		}
		conversation, found := identity.Get()
		if !found || conversation.ParentID.IsNone() {
			return policy.ErrTargetNotFound
		}
		out.Conversation, out.Watermark = conversation, read.After
		return snapshot.readDelegatedMemory(ctx, read, &out)
	})
	return out, err
}

// readDelegatedMemory combines immutable native windows and independent journal points in one snapshot.
func (s *readSnapshot) readDelegatedMemory(
	ctx context.Context,
	read memory.ConversationRead,
	out *memory.DelegatedConversation,
) error {
	const upperQuery = `SELECT last_event_seq FROM sessions WHERE id=?`
	var upper int64
	if err := s.tx.QueryRowContext(ctx, upperQuery, read.Key).Scan(&upper); err != nil {
		return err
	}
	spans, err := memoryPromptSpans(ctx, s.tx, read, upper)
	if err != nil {
		return err
	}
	points, err := readSessionPoints(ctx, s.tx, read.Key)
	if err != nil {
		return err
	}
	const selected = `SELECT id FROM managed_calls WHERE caller_session=?`
	actions, err := readActions(ctx, s.tx, selected, read.Key)
	if err != nil {
		return err
	}
	allowed := make(map[int64]bool, len(spans))
	for _, span := range spans {
		allowed[span.Prompt] = true
	}
	if read.SettledOnly {
		actions = slices.DeleteFunc(actions, func(action delegation.Action) bool {
			prompt := action.CallerPrompt.OrEmpty()
			return prompt != 0 && !allowed[prompt]
		})
	}
	first := delegatedReplayStart(read.After, spans, points, actions)
	out.Positions = make(map[int64]transcript.SessionPosition)
	out.Settlements = make(map[memory.ChildPointKey]memory.ChildSettlement)
	selectedPrompts := make(map[int64]bool, len(spans))
	for _, span := range spans {
		if span.Cursor.Last < first {
			continue
		}
		selectedPrompts[span.Prompt] = true
		if readErr := s.appendDelegatedSpan(ctx, read.Key, span, out); readErr != nil {
			return readErr
		}
	}
	slices.SortFunc(out.Events, compareMemoryEvent)
	keepCalls := make(map[string]bool, len(actions))
	for i := range actions {
		action := &actions[i]
		if action.Invoked < first && !selectedPrompts[action.CallerPrompt.OrEmpty()] &&
			latestActionCursor(action) <= read.After.SourceCursor {
			continue
		}
		out.Actions = append(out.Actions, *action)
		keepCalls[action.ID] = true
		out.Watermark.SourceCursor = max(out.Watermark.SourceCursor, latestActionCursor(action))
	}
	return s.appendDelegatedPoints(ctx, points, first, keepCalls, out)
}

// memoryPromptSpans limits indexed text to settled prompts, including legacy failed or refused attempts.
func memoryPromptSpans(
	ctx context.Context,
	tx *sql.Tx,
	read memory.ConversationRead,
	upper int64,
) ([]webmonitor.PromptSpan, error) {
	if !read.SettledOnly {
		return readPromptSpans(ctx, tx, read.Key, upper)
	}
	// Without a result, a terminal event covers only the prefix through that event.
	// A later retry can reuse the same prompt number.
	const settled = `WITH terminal AS (
  SELECT prompt_number,max(seq) AS seq FROM session_events WHERE session_id=?1 AND kind IN ` + settlementKinds + `
  GROUP BY prompt_number
 ) ` + promptSpanSelect + ` LEFT JOIN terminal t ON t.prompt_number=` + nativePrompt +
		` ` + sessionNativeScope + ` AND (` + nativePrompt + `=0 OR a.seq<=t.seq OR EXISTS (
 SELECT 1 FROM turn_results r WHERE r.session_id=?1 AND r.prompt_number=` + nativePrompt + `))` + promptSpanOrder
	return readCheckoutRows(ctx, tx, settled, scanPromptSpan, read.Key, upper)
}

// latestActionCursor includes later phases that can change an older invocation's displayed result.
func latestActionCursor(action *delegation.Action) int64 {
	return max(action.Invoked, action.Effect.OrEmpty(), action.Returned.OrEmpty(), action.TargetCursor.OrEmpty())
}

// delegatedReplayStart backs up to a complete affected prompt or a changed independent point.
func delegatedReplayStart(
	after memory.Watermark,
	spans []webmonitor.PromptSpan,
	points []webmonitor.SessionPoint,
	actions []delegation.Action,
) int64 {
	start := int64(1<<63 - 1)
	changedPrompts := make(map[int64]bool)
	for i := range actions {
		action := &actions[i]
		if latestActionCursor(action) > after.SourceCursor {
			changedPrompts[action.CallerPrompt.OrEmpty()] = true
			start = min(start, action.Invoked)
		}
	}
	for _, point := range points {
		if point.Seq != 0 && point.Cursor > after.SourceCursor {
			start = min(start, point.Cursor)
		}
	}
	for _, span := range spans {
		if span.Last > after.EventSeq || span.Cursor.Last > after.SourceCursor || changedPrompts[span.Prompt] {
			start = min(start, span.Cursor.First)
		}
	}
	return start
}

// appendDelegatedSpan decodes the complete affected span, keeping only its own prompt when spans overlap.
func (s *readSnapshot) appendDelegatedSpan(
	ctx context.Context,
	id string,
	span webmonitor.PromptSpan,
	out *memory.DelegatedConversation,
) error {
	const pageSize = 256
	positions, err := s.ReadPositions(ctx, id, span.First-1, span.Last)
	if err != nil {
		return err
	}
	for after := span.First - 1; after < span.Last; {
		events, readErr := s.ReadWebEventPage(
			ctx,
			webmonitor.WebEventQuery{ID: id, After: after, Upper: span.Last, Limit: pageSize},
		)
		if readErr != nil {
			return readErr
		}
		if len(events) == 0 {
			break
		}
		for i := range events {
			event := &events[i]
			if event.PromptNumber != span.Prompt {
				continue
			}
			out.Events = append(out.Events, *event)
			position := positions[event.Seq]
			out.Positions[event.Seq] = position
			out.Watermark.SourceCursor = max(out.Watermark.SourceCursor, position.Cursor)
			out.Watermark.EventSeq = max(out.Watermark.EventSeq, event.Seq)
		}
		after = events[len(events)-1].Seq
	}
	return nil
}

// compareMemoryEvent orders native replay by sequence even when independent prompt spans overlap.
func compareMemoryEvent(a, b execution.HistoryEvent) int {
	return cmp.Compare(a.Seq, b.Seq)
}

// appendDelegatedPoints hydrates exact child settlements and retains all selected call anchors.
func (s *readSnapshot) appendDelegatedPoints(
	ctx context.Context,
	points []webmonitor.SessionPoint,
	first int64,
	keepCalls map[string]bool,
	out *memory.DelegatedConversation,
) error {
	for _, point := range points {
		if point.Seq == 0 {
			if !keepCalls[point.ID] {
				continue
			}
		} else {
			if point.Cursor < first {
				continue
			}
			result, err := s.ReadChildSettlement(ctx, point.ID, point.Seq)
			if err != nil {
				return err
			}
			out.Settlements[memory.ChildPointKey{SessionID: point.ID, Seq: point.Seq}] = memory.ChildSettlement{
				Prompt:    result.PromptNumber,
				Outcome:   result.Outcome,
				StoppedBy: result.StoppedBy,
				Response:  result.Response,
				Error:     result.Error,
			}
		}
		out.Points = append(out.Points, point)
		out.Watermark.SourceCursor = max(out.Watermark.SourceCursor, point.Cursor)
	}
	return nil
}
